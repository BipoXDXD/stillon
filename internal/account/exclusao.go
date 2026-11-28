package account

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

// ErrContaDoOperador: a conta do operador (is_operator) não se exclui pela
// API. Sem ela, ninguém administra a instância pelo CLI.
var ErrContaDoOperador = errors.New("account: a conta do operador não se exclui pela API")

// ErrVinculoDiscordAtivo: a conta tem vínculo Discord (vivo ou com a remoção
// do cargo pendente). A FK RESTRICT de discord_links segura a exclusão até o
// worker tirar o cargo e apagar a linha.
var ErrVinculoDiscordAtivo = errors.New("account: a conta tem vínculo Discord; desvincule e aguarde a remoção do cargo")

// errRefazerExclusao: a lista de projetos mudou entre a primeira listagem e a
// trava de projetos da pessoa (um projeto novo, um aceite de transferência).
// A transação desiste e recomeça, sem repetir as provas.
var errRefazerExclusao = errors.New("a lista de projetos mudou durante a exclusão")

// tentativasDaExclusao é o teto de recomeços por errRefazerExclusao.
const tentativasDaExclusao = 3

// ProjetoResumo é um projeto que a exclusão apaga: a pessoa é a titular e
// não há outro membro.
type ProjetoResumo struct {
	ID   uuid.UUID
	Nome string
}

// ProjetoBloqueante é um projeto de que a pessoa é titular e que tem outros
// membros: a exclusão espera que ela o transfira ou tire os membros.
type ProjetoBloqueante struct {
	ID   uuid.UUID
	Nome string
	// Padrao: o remédio é remover os membros (o padrão não se transfere).
	Padrao bool
	// TransferenciaPendente: ela já propôs; falta o outro aceitar.
	TransferenciaPendente bool
}

// PreviaDaExclusao é o que a exclusão faria agora. As listas saem vazias,
// nunca nil.
type PreviaDaExclusao struct {
	Operador    bool
	Bloqueantes []ProjetoBloqueante
	Apagados    []ProjetoResumo
}

// ErroDeExclusaoBloqueada: a pessoa é titular de projetos com outros membros.
// Error() é fixo e não traz os nomes, que podem ir para log.
type ErroDeExclusaoBloqueada struct{ Projetos []ProjetoBloqueante }

func (ErroDeExclusaoBloqueada) Error() string {
	return "account: a conta é titular de projetos com outros membros"
}

// Exclusao é a exclusão da conta pela própria pessoa. É um tipo à parte, e
// não métodos de Service, porque o D4 abre o config_enc dos canais e precisa
// do cofre, que nenhum dos chamadores de NewService tem.
type Exclusao struct {
	contas *Service
	cofre  *crypto.Box
	mailer AccountMailer
	// antesDaTransacao é o gancho dos testes (SetAntesDaTransacao): roda
	// depois das provas e antes da transação.
	antesDaTransacao func()
}

// NovaExclusao recusa dependência nil com panic: é erro de montagem, no boot.
func NovaExclusao(contas *Service, cofre *crypto.Box, mailer AccountMailer) *Exclusao {
	if contas == nil || cofre == nil || mailer == nil {
		panic("account: NovaExclusao sem serviço de contas, cofre ou mailer")
	}
	return &Exclusao{contas: contas, cofre: cofre, mailer: mailer}
}

// Previa diz o que Excluir faria agora, numa transação só de leitura e sem
// travas: se a conta é do operador, os projetos que bloqueiam e os que seriam
// apagados. Usuário que não existe mais é ErrSessionGone.
func (e *Exclusao) Previa(ctx context.Context, userID uuid.UUID) (PreviaDaExclusao, error) {
	var p PreviaDaExclusao
	err := storage.InAccountDeletionTx(ctx, e.contas.pool, userID, func(q *db.Queries, entrar storage.EntrarNoProjeto) error {
		operador, err := operadorDaConta(ctx, q, userID)
		if err != nil {
			return err
		}
		vinculos, err := q.ListMembershipsForAccountDeletion(ctx, userID)
		if err != nil {
			return fmt.Errorf("listar os vínculos da conta: %w", err)
		}
		bloqueantes, apagados, err := classificar(ctx, q, entrar, vinculos)
		if err != nil {
			return err
		}
		p = PreviaDaExclusao{Operador: operador, Bloqueantes: bloqueantes, Apagados: apagados}
		return nil
	})
	if err != nil {
		return PreviaDaExclusao{}, err
	}
	return p, nil
}

// Excluir apaga a conta de userID, pedida pela sessão da família familyID, na
// ordem do ChangePassword:
//
//  1. a família viva (leitura barata; a verdade vem dentro da transação);
//  2. a prévia: operador ou projeto bloqueante recusam ANTES das provas, sem
//     gastar código de recuperação;
//  3. a senha (verifyPassword) e o segundo fator (provarSegundoFator);
//  4. a transação (apagar), recomeçada até 3 vezes se a lista de projetos
//     mudar no meio;
//  5. o aviso por e-mail, depois do commit.
//
// Devolve ErrSessionGone, ErrInvalidCredentials, ErroDeExclusaoBloqueada,
// ErrContaDoOperador, ErrVinculoDiscordAtivo ou auth.ErrArgon2Busy; o resto é
// erro interno. O vínculo Discord não entra na prévia: o handler pergunta
// antes das provas (LinkService.HasLink), e a FK cobre a corrida.
func (e *Exclusao) Excluir(ctx context.Context, userID, familyID uuid.UUID, senha, codigo string) error {
	s := e.contas
	if s.totp == nil {
		return errors.New("account: Excluir sem segundo fator")
	}
	now := s.clk.Now()

	vivo, err := s.FamilyIsLive(ctx, userID, familyID)
	if err != nil {
		return err
	}
	if !vivo {
		return ErrSessionGone
	}
	previa, err := e.Previa(ctx, userID)
	if err != nil {
		return err
	}
	if previa.Operador {
		return ErrContaDoOperador
	}
	if len(previa.Bloqueantes) > 0 {
		return ErroDeExclusaoBloqueada{Projetos: previa.Bloqueantes}
	}
	u, err := s.users.ByID(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return ErrSessionGone
	}
	if err != nil {
		return err
	}
	ok, _, err := s.verifyPassword(ctx, u.PasswordHash, senha)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	if err := s.provarSegundoFator(ctx, userID, codigo, now); err != nil {
		return err
	}
	if e.antesDaTransacao != nil {
		e.antesDaTransacao()
	}

	var email string
	for tentativa := 1; ; tentativa++ {
		email, err = e.apagar(ctx, userID, familyID, u.PasswordHash, s.clk.Now())
		if !errors.Is(err, errRefazerExclusao) {
			break
		}
		if tentativa == tentativasDaExclusao {
			return fmt.Errorf("account: a lista de projetos mudou durante a exclusão %d vezes seguidas", tentativa)
		}
	}
	if err != nil {
		return err
	}

	// D8: a conta já não existe, então o aviso vai sem conta (uuid.Nil): só
	// o teto global vale, e a reserva com o id apagado daria 23503. Falha no
	// enfileiramento só vai para o log; a exclusão já aconteceu.
	assunto, corpo := emailDeContaExcluida()
	enviarEmailDeConta(ctx, e.mailer, email, assunto, corpo, EntregaDeEmail{})
	return nil
}

// apagar é a transação da exclusão. A ordem das travas é a do 6.2: sessões,
// as travas de membros de TODOS os vínculos em ordem crescente, e só então a
// de projetos da pessoa. O aceite de uma transferência para ela pega
// members:p e depois projects:<ela>; a ordem inversa aqui daria deadlock.
// Como a trava de projetos vem por último, um projeto criado (ou recebido)
// entre a primeira listagem e ela fica sem a trava de membros: a relistagem o
// vê, e a transação recomeça (errRefazerExclusao).
//
// Devolve o e-mail da conta, para o aviso depois do commit.
func (e *Exclusao) apagar(ctx context.Context, userID, familyID uuid.UUID, hashVerificado string, now time.Time) (string, error) {
	var email string
	err := storage.InAccountDeletionTx(ctx, e.contas.pool, userID, func(q *db.Queries, entrar storage.EntrarNoProjeto) error {
		vivo, err := travarFamiliaViva(ctx, q, userID, familyID, now)
		if err != nil {
			return err
		}
		if !vivo {
			return ErrSessionGone
		}
		operador, err := operadorDaConta(ctx, q, userID)
		if err != nil {
			return err
		}
		if operador {
			return ErrContaDoOperador
		}
		conta, err := q.GetAccount(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSessionGone
		}
		if err != nil {
			return fmt.Errorf("ler a conta: %w", err)
		}
		email = conta.Email

		travados, err := q.ListMembershipsForAccountDeletion(ctx, userID)
		if err != nil {
			return fmt.Errorf("listar os vínculos da conta: %w", err)
		}
		comTrava := make(map[uuid.UUID]bool, len(travados))
		for _, v := range travados { // ORDER BY p.id: a ordem crescente
			if err := q.LockProjectMembers(ctx, v.ID); err != nil {
				return fmt.Errorf("travar membros do projeto: %w", err)
			}
			comTrava[v.ID] = true
		}
		if err := q.LockTitularProjects(ctx, userID); err != nil {
			return fmt.Errorf("travar projetos da conta: %w", err)
		}
		atual, err := q.ListMembershipsForAccountDeletion(ctx, userID)
		if err != nil {
			return fmt.Errorf("relistar os vínculos da conta: %w", err)
		}
		for _, v := range atual {
			if !comTrava[v.ID] {
				return errRefazerExclusao
			}
		}

		// A contagem que vale: sob as travas de membros, nenhum aceite de
		// convite entra num projeto que vai ser apagado.
		bloqueantes, apagados, err := classificar(ctx, q, entrar, atual)
		if err != nil {
			return err
		}
		if len(bloqueantes) > 0 {
			return ErroDeExclusaoBloqueada{Projetos: bloqueantes}
		}
		for _, p := range apagados {
			if err := apagarProjeto(ctx, q, entrar, p.ID, now); err != nil {
				return err
			}
		}
		for _, v := range atual {
			if v.IsTitular {
				continue
			}
			if err := entrar(ctx, v.ID); err != nil {
				return fmt.Errorf("entrar no projeto alheio: %w", err)
			}
			if err := e.tratarCanaisDeEmail(ctx, q, v.ID, userID, email); err != nil {
				return err
			}
		}

		n, err := q.DeleteUserAccount(ctx, db.DeleteUserAccountParams{ID: userID, PasswordHash: hashVerificado})
		if vinculoDiscordSegura(err) {
			// O vínculo nasceu depois da pré-checagem do handler (HasLink).
			return ErrVinculoDiscordAtivo
		}
		if err != nil {
			// RESTRICT de projects_titular_id_fkey aqui é defeito: sobrou
			// projeto dela depois das travas e da relistagem.
			return fmt.Errorf("apagar a conta: %w", err)
		}
		if n == 0 {
			// A senha mudou depois de verificada (CAS): nada fica apagado.
			return ErrInvalidCredentials
		}
		return auditarSemConta(ctx, q, "user.deleted", "user", userID, now)
	})
	if err != nil {
		return "", err
	}
	return email, nil
}

// fkDoVinculoDiscord é a FK RESTRICT de discord_links para users. O nome é
// contrato da migration 00057.
const fkDoVinculoDiscord = "discord_links_user_id_fkey"

// vinculoDiscordSegura diz se err é a FK do vínculo Discord recusando o
// DELETE da conta: 23503 até o PG17, 23001 (restrict_violation) no PG18.
func vinculoDiscordSegura(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001") &&
		pgErr.ConstraintName == fkDoVinculoDiscord
}

// operadorDaConta lê is_operator; usuário que não existe mais é ErrSessionGone.
func operadorDaConta(ctx context.Context, q *db.Queries, userID uuid.UUID) (bool, error) {
	operador, err := q.UserIsOperator(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrSessionGone
	}
	if err != nil {
		return false, fmt.Errorf("ler se a conta é do operador: %w", err)
	}
	return operador, nil
}

// classificar separa os projetos de que a pessoa é titular: com outro membro
// bloqueiam, sem membro são apagados. Os vínculos não titulares ficam de fora
// (a exclusão só sai deles). As listas saem vazias, nunca nil.
func classificar(ctx context.Context, q *db.Queries, entrar storage.EntrarNoProjeto,
	vinculos []db.ListMembershipsForAccountDeletionRow) ([]ProjetoBloqueante, []ProjetoResumo, error) {
	bloqueantes, apagados := []ProjetoBloqueante{}, []ProjetoResumo{}
	for _, v := range vinculos {
		if !v.IsTitular {
			continue
		}
		if err := entrar(ctx, v.ID); err != nil {
			return nil, nil, fmt.Errorf("entrar no projeto da conta: %w", err)
		}
		outros, err := q.CountMembersBesidesTitular(ctx, v.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("contar os membros do projeto: %w", err)
		}
		if outros > 0 {
			bloqueantes = append(bloqueantes, ProjetoBloqueante{
				ID: v.ID, Nome: v.Name, Padrao: v.IsDefault, TransferenciaPendente: v.TransferPending,
			})
			continue
		}
		apagados = append(apagados, ProjetoResumo{ID: v.ID, Nome: v.Name})
	}
	return bloqueantes, apagados, nil
}

// apagarProjeto apaga um projeto só dela; os recursos saem pela cascata do
// project_id. n != 1 é defeito: a trava de membros impede o 6.2 de apagar o
// mesmo projeto em paralelo.
func apagarProjeto(ctx context.Context, q *db.Queries, entrar storage.EntrarNoProjeto, projeto uuid.UUID, now time.Time) error {
	if err := entrar(ctx, projeto); err != nil {
		return fmt.Errorf("entrar no projeto a apagar: %w", err)
	}
	n, err := q.DeleteProject(ctx, projeto)
	if err != nil {
		return fmt.Errorf("apagar o projeto: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("apagar o projeto: %d linhas, queria 1", n)
	}
	return auditarSemConta(ctx, q, "project.deleted", "project", projeto, now)
}

// tratarCanaisDeEmail é o D4 num projeto alheio: o canal de e-mail que ela
// criou para o próprio endereço sai (com as notificações e o channel_health,
// pela cascata); os outros de e-mail que ela criou ficam desligados. Os de
// outro tipo continuam como estão, com user_id NULL pela FK.
func (e *Exclusao) tratarCanaisDeEmail(ctx context.Context, q *db.Queries, projeto, userID uuid.UUID, email string) error {
	canais, err := q.ListEmailChannelsCreatedBy(ctx, db.ListEmailChannelsCreatedByParams{ProjectID: projeto, UserID: userID})
	if err != nil {
		return fmt.Errorf("listar os canais de e-mail da conta: %w", err)
	}
	for _, c := range canais {
		// Apagar às cegas não serve: sem abrir o selo, não há como saber se
		// o canal é o endereço dela.
		_, endereco, err := notify.DestinoExportavel(e.cofre, c.ID, "email", c.ConfigEnc)
		if err != nil {
			return fmt.Errorf("abrir o canal de e-mail: %w", err)
		}
		if !strings.EqualFold(endereco, email) {
			continue
		}
		if _, err := q.DeleteChannel(ctx, db.DeleteChannelParams{ProjectID: projeto, ID: c.ID}); err != nil {
			return fmt.Errorf("apagar o canal do e-mail da conta: %w", err)
		}
	}
	if _, err := q.DisableEmailChannelsCreatedBy(ctx, db.DisableEmailChannelsCreatedByParams{
		ProjectID: &projeto, UserID: userID,
	}); err != nil {
		return fmt.Errorf("desligar os canais de e-mail da conta: %w", err)
	}
	return nil
}

// auditarSemConta grava a auditoria da exclusão sem user_id e sem ip_hash
// (D3): a conta some no fim da transação, e o rastro não guarda dado pessoal.
func auditarSemConta(ctx context.Context, q *db.Queries, acao, entidade string, entityID uuid.UUID, at time.Time) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id de auditoria: %w", err)
	}
	if err := q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
		ID: id, UserID: nil, Action: acao, Entity: &entidade, EntityID: &entityID, IpHash: nil, At: at,
	}); err != nil {
		return fmt.Errorf("auditar %s: %w", acao, err)
	}
	return nil
}
