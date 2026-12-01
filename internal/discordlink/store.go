package discordlink

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

// store é a persistência do vínculo e das tentativas de OAuth. Todo uso de
// escopo de RLS do pacote fica neste arquivo.
type store struct{ pool *pgxpool.Pool }

// tentativa é a tentativa reservada pelo callback.
type tentativa struct {
	ID, UserID, FamilyID uuid.UUID
	ExpiresAt            time.Time
}

// linha é o vínculo gravado, com os campos da tabela discord_links.
type linha db.DiscordLink

// Ações e entidade da auditoria do vínculo, e os valores de desired e
// observed que o pacote grava.
const (
	acaoVinculado         = "discord.linked"
	acaoDesvinculoPedido  = "discord.unlink_requested"
	acaoCargoConfirmado   = "discord.role_confirmed"
	acaoRemocaoConfirmada = "discord.unlinked_confirmed"
	entidadeVinculo       = "discord_link"
	desejadoPresente      = "present"

	observadoPresente          = "present"
	observadoAguardandoMembro  = "awaiting_member"
	observadoAguardandoTriagem = "awaiting_screening"
)

// criarTentativa abre a tentativa da família de p. Uma conta com vínculo, em
// qualquer estado, não começa outra; as tentativas abertas da mesma família
// vencem agora (a aba anterior lê expired), e só o callback da última vincula.
func (s *store) criarTentativa(ctx context.Context, p Principal, stateHash, browserHash []byte,
	expiresAt, now time.Time) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da tentativa: %w", err)
	}
	return storage.InUserTx(ctx, s.pool, p.UserID, func(q *db.Queries) error {
		if err := familiaViva(ctx, q, p.UserID, p.FamilyID, now); err != nil {
			return err
		}
		if _, err := q.DiscordLinkByUser(ctx, p.UserID); err == nil {
			return ErrAlreadyLinked
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("ler o vínculo: %w", err)
		}
		if _, err := q.DiscordAttemptExpireOpenForFamily(ctx, db.DiscordAttemptExpireOpenForFamilyParams{
			Now: now, UserID: p.UserID, FamilyID: p.FamilyID,
		}); err != nil {
			return fmt.Errorf("vencer as tentativas abertas da família: %w", err)
		}
		if err := q.DiscordAttemptInsert(ctx, db.DiscordAttemptInsertParams{
			ID: id, UserID: p.UserID, FamilyID: p.FamilyID, StateHash: stateHash, BrowserHash: browserHash,
			ExpiresAt: expiresAt, CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("gravar a tentativa: %w", err)
		}
		return nil
	})
}

// reservarTentativa consome a tentativa da prova dupla. A família é conferida
// depois da reserva, na mesma transação: família morta desfaz o consumo.
func (s *store) reservarTentativa(ctx context.Context, stateHash, browserHash []byte, now time.Time) (tentativa, error) {
	var t tentativa
	err := storage.InDiscordCallbackTx(ctx, s.pool, stateHash, browserHash, func(q *db.Queries, owner uuid.UUID) error {
		if err := q.LockUserSessions(ctx, owner); err != nil {
			return fmt.Errorf("travar as sessões: %w", err)
		}
		r, err := q.DiscordAttemptReserve(ctx, db.DiscordAttemptReserveParams{
			Now: now, StateHash: stateHash, BrowserHash: browserHash, Owner: owner,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidAttempt
		}
		if err != nil {
			return fmt.Errorf("reservar a tentativa: %w", err)
		}
		viva, err := q.FamilyIsLive(ctx, db.FamilyIsLiveParams{UserID: owner, FamilyID: r.FamilyID, Now: now})
		if err != nil {
			return fmt.Errorf("conferir a família: %w", err)
		}
		if !viva {
			return ErrSessionGone
		}
		t = tentativa{ID: r.ID, UserID: r.UserID, FamilyID: r.FamilyID, ExpiresAt: r.ExpiresAt}
		return nil
	})
	if errors.Is(err, storage.ErrNoAttempt) {
		return tentativa{}, ErrInvalidAttempt
	}
	if err != nil {
		return tentativa{}, err
	}
	return t, nil
}

// cancelarTentativa consome a tentativa da prova dupla com result='cancelled'
// (a pessoa recusou no Discord).
func (s *store) cancelarTentativa(ctx context.Context, stateHash, browserHash []byte, now time.Time) error {
	err := storage.InDiscordCallbackTx(ctx, s.pool, stateHash, browserHash, func(q *db.Queries, owner uuid.UUID) error {
		n, err := q.DiscordAttemptCancelByProof(ctx, db.DiscordAttemptCancelByProofParams{
			Now: now, StateHash: stateHash, BrowserHash: browserHash, Owner: owner,
		})
		if err != nil {
			return fmt.Errorf("cancelar a tentativa: %w", err)
		}
		if n == 0 {
			return ErrInvalidAttempt
		}
		return nil
	})
	if errors.Is(err, storage.ErrNoAttempt) {
		return ErrInvalidAttempt
	}
	return err
}

// gravarVinculo grava o vínculo da tentativa reservada, marca a tentativa
// como linked e audita, tudo na mesma transação. Zero linhas no INSERT é
// DiscordID de outra conta ou segundo vínculo da conta: ErrIdentityInUse, sem
// dizer qual.
func (s *store) gravarVinculo(ctx context.Context, t tentativa, discordID, displayName, guildID, roleID string,
	ipHash []byte, now time.Time) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id do vínculo: %w", err)
	}
	auditoria, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}
	return storage.InUserTx(ctx, s.pool, t.UserID, func(q *db.Queries) error {
		if err := familiaViva(ctx, q, t.UserID, t.FamilyID, now); err != nil {
			return err
		}
		n, err := q.DiscordLinkInsert(ctx, db.DiscordLinkInsertParams{
			ID: id, DiscordID: discordID, UserID: t.UserID, DisplayName: displayName, GuildID: guildID,
			RoleID: roleID, Desired: desejadoPresente, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("gravar o vínculo: %w", err)
		}
		if n == 0 {
			return ErrIdentityInUse
		}
		marcadas, err := q.DiscordAttemptMarkLinked(ctx, db.DiscordAttemptMarkLinkedParams{ID: t.ID, UserID: t.UserID})
		if err != nil {
			return fmt.Errorf("marcar a tentativa: %w", err)
		}
		if marcadas != 1 {
			return fmt.Errorf("marcar a tentativa %s: %d linhas, queria 1 reservada", t.ID, marcadas)
		}
		return auditar(ctx, q, auditoria, t.UserID, id, acaoVinculado, ipHash, now)
	})
}

// linhaDoUsuario devolve o vínculo da conta; false quando não há.
func (s *store) linhaDoUsuario(ctx context.Context, userID uuid.UUID) (linha, bool, error) {
	var l linha
	var ok bool
	err := storage.InUserTx(ctx, s.pool, userID, func(q *db.Queries) error {
		r, err := q.DiscordLinkByUser(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("ler o vínculo: %w", err)
		}
		l, ok = linha(r), true
		return nil
	})
	return l, ok, err
}

// ultimoResultado é o desfecho da tentativa encerrada mais recente da conta
// (uma aberta no prazo não conta): o result gravado; consumida sem result,
// failed; vencida sem consumo, expired; nenhuma encerrada, vazio.
func (s *store) ultimoResultado(ctx context.Context, userID uuid.UUID, now time.Time) (LastResult, error) {
	var res LastResult
	err := storage.InUserTx(ctx, s.pool, userID, func(q *db.Queries) error {
		r, err := q.DiscordAttemptLatestClosedForUser(ctx, db.DiscordAttemptLatestClosedForUserParams{UserID: userID, Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("ler a última tentativa: %w", err)
		}
		switch {
		case r.Result != nil:
			res = LastResult(*r.Result)
		case r.ConsumedAt != nil:
			res = LastResultFailed
		case !r.ExpiresAt.After(now):
			res = LastResultExpired
		}
		return nil
	})
	return res, err
}

// familiaViva pega a trava de sessões da conta e confere que a família ainda
// vale: a revogação concorrente espera a trava ou já está visível.
func familiaViva(ctx context.Context, q *db.Queries, userID, familyID uuid.UUID, now time.Time) error {
	if err := q.LockUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("travar as sessões: %w", err)
	}
	viva, err := q.FamilyIsLive(ctx, db.FamilyIsLiveParams{UserID: userID, FamilyID: familyID, Now: now})
	if err != nil {
		return fmt.Errorf("conferir a família: %w", err)
	}
	if !viva {
		return ErrSessionGone
	}
	return nil
}

// pendente é a linha vencida do lote do worker.
type pendente db.DiscordLinkDueRow

// verificar agenda a reconferência da conta, se não houver trabalho ativo
// (DiscordLinkCheck), com a família viva conferida sob a trava das sessões,
// na mesma transação. Sem linha, nada muda.
func (s *store) verificar(ctx context.Context, p Principal, now time.Time) error {
	return storage.InUserTx(ctx, s.pool, p.UserID, func(q *db.Queries) error {
		if err := familiaViva(ctx, q, p.UserID, p.FamilyID, now); err != nil {
			return err
		}
		if _, err := q.DiscordLinkCheck(ctx, db.DiscordLinkCheckParams{Now: now, UserID: p.UserID}); err != nil {
			return fmt.Errorf("agendar a verificação: %w", err)
		}
		return nil
	})
}

// desvincular confere a família viva, grava desired=absent, cancela as
// tentativas abertas da conta e audita, na mesma transação. Sem linha present (sem vínculo, ou remoção já
// pedida), nada muda.
func (s *store) desvincular(ctx context.Context, p Principal, ipHash []byte, now time.Time) error {
	auditoria, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}
	userID := p.UserID
	return storage.InUserTx(ctx, s.pool, userID, func(q *db.Queries) error {
		if err := familiaViva(ctx, q, userID, p.FamilyID, now); err != nil {
			return err
		}
		id, err := q.DiscordLinkUnlink(ctx, db.DiscordLinkUnlinkParams{Now: now, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("pedir a remoção: %w", err)
		}
		if _, err := q.DiscordAttemptCancelOpenForUser(ctx, db.DiscordAttemptCancelOpenForUserParams{
			Now: now, UserID: userID,
		}); err != nil {
			return fmt.Errorf("cancelar as tentativas abertas: %w", err)
		}
		return auditar(ctx, q, auditoria, userID, id, acaoDesvinculoPedido, ipHash, now)
	})
}

// lote são as linhas vencidas e não pausadas, em transação curta do escopo
// do worker.
func (s *store) lote(ctx context.Context, now time.Time, max int32) ([]pendente, error) {
	var out []pendente
	err := storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		rows, err := q.DiscordLinkDue(ctx, db.DiscordLinkDueParams{Now: now, MaxRows: max})
		if err != nil {
			return fmt.Errorf("ler o lote do worker: %w", err)
		}
		for _, r := range rows {
			out = append(out, pendente(r))
		}
		return nil
	})
	return out, err
}

// marcarAguardando grava awaiting_member ou awaiting_screening, sem agenda.
func (s *store) marcarAguardando(ctx context.Context, p pendente, observado string, now time.Time) error {
	return storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.DiscordLinkMarkAwaiting(ctx, db.DiscordLinkMarkAwaitingParams{
			Observed: observado, Now: now, ID: p.ID, Desired: p.Desired,
		}); err != nil {
			return fmt.Errorf("gravar %s: %w", observado, err)
		}
		return nil
	})
}

// confirmar grava o cargo confirmado e, só na transição para present,
// audita com IP nulo na mesma transação. Zero linhas é um desvínculo durante
// a chamada: nada a gravar, a rodada seguinte concilia.
func (s *store) confirmar(ctx context.Context, p pendente, now time.Time) error {
	auditoria, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}
	return storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		n, err := q.DiscordLinkConfirm(ctx, db.DiscordLinkConfirmParams{Now: now, ID: p.ID})
		if err != nil {
			return fmt.Errorf("confirmar o cargo: %w", err)
		}
		if n == 0 || p.Observed == observadoPresente {
			return nil
		}
		return auditar(ctx, q, auditoria, p.UserID, p.ID, acaoCargoConfirmado, nil, now)
	})
}

// registrarFalha grava o contador, o prazo, a categoria e a pausa (nil sem
// pausa), condicionado ao desired lido.
func (s *store) registrarFalha(ctx context.Context, p pendente, tentativas int, proxima time.Time, categoria string,
	pausa *time.Time, now time.Time) error {
	return storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.DiscordLinkRecordFailure(ctx, db.DiscordLinkRecordFailureParams{
			Attempts: int32(min(tentativas, falhasAtePausar)), NextAttemptAt: proxima, LastFailure: &categoria, // #nosec G115 -- limitado a falhasAtePausar
			PausedAt: pausa, Now: now, ID: p.ID, Desired: p.Desired,
		}); err != nil {
			return fmt.Errorf("gravar a falha: %w", err)
		}
		return nil
	})
}

// apagarRemovido apaga a linha absent cuja remoção se confirmou e audita com
// IP nulo, na mesma transação.
func (s *store) apagarRemovido(ctx context.Context, p pendente, now time.Time) error {
	auditoria, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}
	return storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		n, err := q.DiscordLinkDeleteRemoved(ctx, p.ID)
		if err != nil {
			return fmt.Errorf("apagar o vínculo removido: %w", err)
		}
		if n == 0 {
			return nil
		}
		return auditar(ctx, q, auditoria, p.UserID, p.ID, acaoRemocaoConfirmada, nil, now)
	})
}

// limparTentativas apaga as tentativas vencidas antes do corte.
func (s *store) limparTentativas(ctx context.Context, corte time.Time) (int64, error) {
	var n int64
	err := storage.InDiscordWorkerTx(ctx, s.pool, func(q *db.Queries) error {
		var err error
		if n, err = q.DiscordAttemptDeleteExpired(ctx, corte); err != nil {
			return fmt.Errorf("limpar as tentativas vencidas: %w", err)
		}
		return nil
	})
	return n, err
}

// auditar grava a entrada do vínculo id da conta userID.
func auditar(ctx context.Context, q *db.Queries, auditoria, userID, id uuid.UUID, acao string, ipHash []byte,
	now time.Time) error {
	entidade := entidadeVinculo
	if err := q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
		ID: auditoria, UserID: &userID, Action: acao, Entity: &entidade, EntityID: &id, IpHash: ipHash, At: now,
	}); err != nil {
		return fmt.Errorf("auditar %s: %w", acao, err)
	}
	return nil
}
