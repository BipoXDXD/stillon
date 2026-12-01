package discordlink

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/discordapi"
)

const (
	// rodadaACada é o intervalo entre rodadas.
	rodadaACada = 10 * time.Second
	// tamanhoDoLote é o máximo de linhas vencidas por rodada.
	tamanhoDoLote = 25
	// prazoPadraoDaRodada é o prazo total de uma rodada: ao estourar, a rodada
	// sai do lote e solta a lock, e o resto fica para a seguinte.
	prazoPadraoDaRodada = 60 * time.Second
	// prazoDoDesbloqueio vale para soltar a lock, mesmo com a rodada vencida.
	prazoDoDesbloqueio = 5 * time.Second
	// falhasAtePausar é o orçamento de tentativas antes da pausa.
	falhasAtePausar = 10
	// limpezaACada é de quantas em quantas rodadas as tentativas vencidas
	// são apagadas (a primeira rodada também limpa).
	limpezaACada = 60
	// retencaoDasTentativas é quanto uma tentativa vencida fica no banco.
	retencaoDasTentativas = 24 * time.Hour

	// Uma advisory lock de sessão serializa as rodadas entre réplicas: quem
	// não a pega pula a rodada, e a queda do processo a solta.
	sqlBloqueio          = `SELECT pg_try_advisory_lock(hashtextextended('stillon.discord_worker', 0))`
	sqlDesbloqueioPadrao = `SELECT pg_advisory_unlock(hashtextextended('stillon.discord_worker', 0))`
)

// Worker concilia o cargo de verificado com o estado desejado de cada
// vínculo: concede, confirma, retira e apaga a linha removida. Age só com a
// guild e o cargo gravados na linha, nunca com os da configuração atual.
// Nenhuma transação fica aberta durante uma chamada ao Discord.
type Worker struct {
	store store
	api   API
	clk   clock.Clock
	// prazoDaRodada é o prazoPadraoDaRodada; os testes o encurtam.
	prazoDaRodada time.Duration
	// sqlDesbloqueio é o sqlDesbloqueioPadrao; um teste o troca para provar
	// que a conexão fecha quando o unlock falha.
	sqlDesbloqueio string
	rodadas        atomic.Int64
}

func NewWorker(pool *pgxpool.Pool, api API, clk clock.Clock) *Worker {
	return &Worker{store: store{pool: pool}, api: api, clk: clk, prazoDaRodada: prazoPadraoDaRodada,
		sqlDesbloqueio: sqlDesbloqueioPadrao}
}

// Run roda uma rodada na subida e depois a cada 10 s, até ctx acabar. Uma
// rodada que falha fica no log, e a seguinte tenta de novo: o estado está
// todo no banco.
func (w *Worker) Run(ctx context.Context) error {
	tiques := time.NewTicker(rodadaACada)
	defer tiques.Stop()
	for {
		if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			slog.Error("worker do Discord", "erro", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tiques.C:
		}
	}
}

// RunOnce roda uma rodada, se esta instância pegar a lock. A lock fica numa
// conexão dedicada e sem transação; o lote e cada gravação usam transações
// curtas em outras conexões, fechadas antes de qualquer chamada HTTP.
func (w *Worker) RunOnce(ctx context.Context) (err error) {
	ctx, cancel := context.WithTimeout(ctx, w.prazoDaRodada)
	defer cancel()
	conn, err := w.store.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("conexão da lock do worker: %w", err)
	}
	var pegou bool
	if err := conn.QueryRow(ctx, sqlBloqueio).Scan(&pegou); err != nil {
		conn.Release()
		return fmt.Errorf("pegar a lock do worker: %w", err)
	}
	if !pegou {
		conn.Release()
		return nil
	}
	defer func() { err = errors.Join(err, w.soltar(ctx, conn)) }()
	return w.rodar(ctx)
}

// soltar devolve a lock, com prazo próprio: a rodada pode ter vencido. Se o
// unlock falha, a conexão fecha em vez de voltar ao pool com a lock presa.
func (w *Worker) soltar(ctx context.Context, conn *pgxpool.Conn) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), prazoDoDesbloqueio)
	defer cancel()
	var solta bool
	err := conn.QueryRow(ctx, w.sqlDesbloqueio).Scan(&solta)
	if err == nil && solta {
		conn.Release()
		return nil
	}
	if err == nil {
		err = errors.New("a sessão não tinha a lock")
	}
	if errFechar := conn.Hijack().Close(ctx); errFechar != nil {
		err = errors.Join(err, errFechar)
	}
	return fmt.Errorf("soltar a lock do worker: %w", err)
}

// rodar limpa as tentativas vencidas (na primeira rodada e a cada 60) e
// concilia o lote. Ao estourar o prazo, ou num 429, sai do lote; as linhas
// restantes continuam vencidas para a rodada seguinte.
func (w *Worker) rodar(ctx context.Context) error {
	now := w.clk.Now()
	if w.rodadas.Add(1)%limpezaACada == 1 {
		if _, err := w.store.limparTentativas(ctx, now.Add(-retencaoDasTentativas)); err != nil {
			return err
		}
	}
	lote, err := w.store.lote(ctx, now, tamanhoDoLote)
	if err != nil {
		return err
	}
	for _, p := range lote {
		if ctx.Err() != nil {
			return nil
		}
		encerrar, err := w.conciliar(ctx, p)
		if err != nil {
			return err
		}
		if encerrar {
			return nil
		}
	}
	return nil
}

// conciliar lê o membro, aplica no máximo um efeito e relê. O resultado é
// gravado condicionado ao desired lido no lote.
func (w *Worker) conciliar(ctx context.Context, p pendente) (encerrar bool, err error) {
	m, err := w.api.Member(ctx, p.GuildID, p.DiscordID)
	if err != nil {
		return w.falhou(ctx, p, err)
	}
	if p.Desired == desejadoPresente {
		return w.conceder(ctx, p, m)
	}
	return w.retirar(ctx, p, m)
}

// conceder: fora do servidor ou na triagem, aguarda sem agenda; com o cargo,
// confirma; sem ele, PUT e releitura. Releitura sem o cargo é falha.
func (w *Worker) conceder(ctx context.Context, p pendente, m discordapi.Member) (bool, error) {
	for efeito := false; ; efeito = true {
		switch {
		case !m.Exists:
			return false, w.store.marcarAguardando(ctx, p, observadoAguardandoMembro, w.clk.Now())
		case m.Pending:
			return false, w.store.marcarAguardando(ctx, p, observadoAguardandoTriagem, w.clk.Now())
		case slices.Contains(m.Roles, p.RoleID):
			return false, w.store.confirmar(ctx, p, w.clk.Now())
		case efeito:
			return w.falhou(ctx, p, &discordapi.Failure{Kind: discordapi.FailureInvalidResponse})
		}
		if err := w.api.AddRole(ctx, p.GuildID, p.DiscordID, p.RoleID); err != nil {
			if eMembroDesconhecido(err) {
				return false, w.store.marcarAguardando(ctx, p, observadoAguardandoMembro, w.clk.Now())
			}
			return w.falhou(ctx, p, err)
		}
		var err error
		if m, err = w.api.Member(ctx, p.GuildID, p.DiscordID); err != nil {
			return w.falhou(ctx, p, err)
		}
	}
}

// retirar: fora do servidor ou sem o cargo, a remoção está confirmada e a
// linha é apagada; com o cargo, DELETE e releitura. O 404 do membro no DELETE
// conta como cargo fora.
func (w *Worker) retirar(ctx context.Context, p pendente, m discordapi.Member) (bool, error) {
	for efeito := false; ; efeito = true {
		switch {
		case !m.Exists || !slices.Contains(m.Roles, p.RoleID):
			return false, w.store.apagarRemovido(ctx, p, w.clk.Now())
		case efeito:
			return w.falhou(ctx, p, &discordapi.Failure{Kind: discordapi.FailureInvalidResponse})
		}
		if err := w.api.RemoveRole(ctx, p.GuildID, p.DiscordID, p.RoleID); err != nil {
			if eMembroDesconhecido(err) {
				return false, w.store.apagarRemovido(ctx, p, w.clk.Now())
			}
			return w.falhou(ctx, p, err)
		}
		var err error
		if m, err = w.api.Member(ctx, p.GuildID, p.DiscordID); err != nil {
			return w.falhou(ctx, p, err)
		}
	}
}

func eMembroDesconhecido(err error) bool {
	var f *discordapi.Failure
	return errors.As(err, &f) && f.Kind == discordapi.FailureNotFound
}

// falhou agenda a próxima tentativa com backoff e o prazo do provedor. A
// décima falha, 401, 403 e configuração inválida pausam, com o prazo
// guardado em next_attempt_at; o 429 encerra a rodada. Com o prazo da rodada
// estourado, nada é gravado: a linha segue vencida. O log leva só a
// categoria.
func (w *Worker) falhou(ctx context.Context, p pendente, err error) (encerrar bool, _ error) {
	if ctx.Err() != nil {
		return true, nil
	}
	var f *discordapi.Failure
	if !errors.As(err, &f) {
		slog.Error("worker do Discord: erro fora das categorias do cliente", "erro", err)
		f = &discordapi.Failure{Kind: discordapi.FailureServer}
	}
	now := w.clk.Now()
	tentativas := int(p.Attempts) + 1
	var pausa *time.Time
	switch {
	case f.Kind == discordapi.FailureUnauthorized, f.Kind == discordapi.FailureForbidden,
		f.Kind == discordapi.FailureConfig, tentativas >= falhasAtePausar:
		pausa = &now
	}
	slog.Warn("worker do Discord: falha", "falha", string(f.Kind), "pausado", pausa != nil)
	if err := w.store.registrarFalha(ctx, p, tentativas, nextAttempt(now, tentativas, f.RetryAfter),
		string(f.Kind), pausa, now); err != nil {
		return false, err
	}
	return f.Kind == discordapi.FailureRateLimited, nil
}
