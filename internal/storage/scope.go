package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// Beginner é o mínimo que uma transação com escopo precisa. *pgxpool.Pool e
// *pgxpool.Conn satisfazem; aceitar a conexão avulsa é o que permite provar
// o comportamento numa conexão REUSADA (TestScopeSurvivesConnectionReuse).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

var (
	ErrNoUser    = errors.New("transação de usuário sem usuário")
	ErrNoProject = errors.New("transação de projeto sem projeto")
	ErrNoToken   = errors.New("transação sem hash de token")
	ErrNoSlug    = errors.New("transação pública sem slug")
	// ErrNoAttempt: a prova dupla do callback do Discord não acha tentativa.
	ErrNoAttempt = errors.New("callback do Discord sem tentativa da prova")
)

// InUserTx roda fn numa transação em que a RLS só enxerga as linhas de userID.
//
// set_config(..., true) é o SET LOCAL: o valor morre no fim da transação e
// não vaza para o próximo uso da conexão no pool. Ver a migration 00004 para
// o motivo do NULLIF nas políticas.
func InUserTx(ctx context.Context, b Beginner, userID uuid.UUID, fn func(*db.Queries) error) error {
	if userID == uuid.Nil {
		// uuid.Nil nunca é usuário. Aceitá-lo produziria uma transação que
		// não enxerga nada, e o erro apareceria longe daqui, como "não
		// encontrado".
		return ErrNoUser
	}
	return inTx(ctx, b, `SELECT set_config('app.user_id', $1, true)`, userID.String(), fn)
}

// InProjectTx roda fn no escopo do projeto projectID, agindo como userID. Na
// MESMA transação, liga app.user_id, confere a pertença (membro com a conta
// ativa, titular com a conta ativa) e só então liga app.project_id: com
// InProjectPgxTx, que ela embrulha, e InAccountDeletionTx (a exclusão de
// conta), são os ÚNICOS caminhos do código que ligam app.project_id, e nunca
// antes da conferência.
//
// Sem pertença, o erro é tenancy.ErrProjectNotFound, o mesmo de um projeto
// inexistente, para a API não revelar que o projeto existe; fn não roda. fn
// recebe o escopo lido aqui: a permissão vale pelo papel desta transação,
// nunca pelo de quem chamou.
func InProjectTx(ctx context.Context, b Beginner, userID, projectID uuid.UUID,
	fn func(*db.Queries, tenancy.ProjectScope) error) error {
	return InProjectPgxTx(ctx, b, userID, projectID, func(tx pgx.Tx, escopo tenancy.ProjectScope) error {
		return fn(db.New(tx), escopo)
	})
}

// InProjectScopeTx executa fn no escopo do projeto de scope: por sessão de
// usuário (InProjectTx) ou por API Key do projeto (inAPIKeyProjectTx).
func InProjectScopeTx(ctx context.Context, b Beginner, scope tenancy.ProjectScope,
	fn func(*db.Queries, tenancy.ProjectScope) error) error {
	if scope.APIKeyID != uuid.Nil {
		return inAPIKeyProjectTx(ctx, b, scope.APIKeyID, scope.ProjectID, fn)
	}
	return InProjectTx(ctx, b, scope.UserID, scope.ProjectID, fn)
}

func inAPIKeyProjectTx(ctx context.Context, b Beginner, apiKeyID, projectID uuid.UUID,
	fn func(*db.Queries, tenancy.ProjectScope) error) error {
	if projectID == uuid.Nil {
		return ErrNoProject
	}
	if apiKeyID == uuid.Nil {
		return ErrNoToken
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	q := db.New(tx)
	if err := q.ScopeToChaveProjetoLookup(ctx, db.ScopeToChaveProjetoLookupParams{
		ApiKeyID:  apiKeyID,
		ProjectID: projectID,
	}); err != nil {
		return fmt.Errorf("definir escopo de lookup da API key: %w", err)
	}
	keyScope, err := q.ActiveChaveProjetoScope(ctx, db.ActiveChaveProjetoScopeParams{ID: apiKeyID, ProjectID: projectID})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrProjectNotFound
	}
	if err != nil {
		return fmt.Errorf("conferir API key do projeto: %w", err)
	}
	var papel tenancy.Role
	switch keyScope {
	case "read":
		papel = tenancy.RoleViewer
	case "write":
		papel = tenancy.RoleMember
	default:
		return fmt.Errorf("escopo gravado em project_api_keys: %q", keyScope)
	}
	if err := q.ClearAppScope(ctx); err != nil {
		return fmt.Errorf("limpar escopo de autenticação da API key: %w", err)
	}
	if err := q.ScopeToProject(ctx, projectID); err != nil {
		return fmt.Errorf("definir escopo do projeto: %w", err)
	}
	if err := fn(q, tenancy.ProjectScope{ProjectID: projectID, APIKeyID: apiKeyID, Role: papel}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InAPIKeyAuthTx roda fn no escopo estrito de autenticação de API Key: expõe
// apenas a linha de project_api_keys com key_hash = tokenHash e o projeto dela.
func InAPIKeyAuthTx(ctx context.Context, b Beginner, tokenHash []byte, fn func(*db.Queries) error) error {
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	return inTx(ctx, b,
		`SELECT set_config('app.scope', 'apikey_auth', true), set_config('app.apikey_token_hash', $1, true)`,
		hex.EncodeToString(tokenHash), fn)
}

// InProjectPgxTx é InProjectTx com o pgx.Tx cru, para o SQL sem query gerada
// (as sementes dos testes): a mesma conferência de pertença, o mesmo erro e o
// mesmo escopo. É aqui que app.project_id é ligado.
func InProjectPgxTx(ctx context.Context, b Beginner, userID, projectID uuid.UUID,
	fn func(pgx.Tx, tenancy.ProjectScope) error) error {
	if userID == uuid.Nil {
		return ErrNoUser
	}
	if projectID == uuid.Nil {
		return ErrNoProject
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	q := db.New(tx)
	if err := q.ScopeToUser(ctx, userID); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	texto, err := q.ActiveMembershipRole(ctx, db.ActiveMembershipRoleParams{ProjectID: projectID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrProjectNotFound
	}
	if err != nil {
		return fmt.Errorf("conferir a pertença ao projeto: %w", err)
	}
	papel, err := tenancy.ParseRole(texto)
	if err != nil {
		// O CHECK da tabela só aceita papéis conhecidos: chegar aqui é
		// defeito, não pedido inválido.
		return fmt.Errorf("papel gravado em project_members: %w", err)
	}
	if err := q.ScopeToProject(ctx, projectID); err != nil {
		return fmt.Errorf("definir escopo do projeto: %w", err)
	}
	if err := fn(tx, tenancy.ProjectScope{ProjectID: projectID, UserID: userID, Role: papel}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EntrarNoProjeto liga app.project_id num projeto de que o usuário da
// transação é membro. Sem vínculo: tenancy.ErrNotMember, sem tocar no GUC.
type EntrarNoProjeto func(ctx context.Context, projectID uuid.UUID) error

// InAccountDeletionTx roda fn na transação da exclusão da conta de userID: liga
// app.user_id e entrega a fn, além das queries, entrar, que passa a transação
// para um projeto de que a pessoa é membro. entrar pode ser chamada várias
// vezes (troca de projeto) e só liga app.project_id depois de conferir o
// vínculo na mesma transação, como InProjectTx.
//
// A diferença para InProjectTx é de propósito: a conferência
// (MembershipRoleForAccountDeletion) não filtra a suspensão. Quem exclui a
// conta tem sessão viva, e o projeto de um titular suspenso ainda guarda os
// canais dela, que a exclusão desliga (D4).
func InAccountDeletionTx(ctx context.Context, b Beginner, userID uuid.UUID,
	fn func(q *db.Queries, entrar EntrarNoProjeto) error) error {
	if userID == uuid.Nil {
		return ErrNoUser
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	q := db.New(tx)
	if err := q.ScopeToUser(ctx, userID); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	entrar := func(ctx context.Context, projectID uuid.UUID) error {
		if projectID == uuid.Nil {
			return ErrNoProject
		}
		_, err := q.MembershipRoleForAccountDeletion(ctx, db.MembershipRoleForAccountDeletionParams{
			ProjectID: projectID, UserID: userID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotMember
		}
		if err != nil {
			return fmt.Errorf("conferir a pertença ao projeto: %w", err)
		}
		if err := q.ScopeToProject(ctx, projectID); err != nil {
			return fmt.Errorf("definir escopo do projeto: %w", err)
		}
		return nil
	}
	if err := fn(q, entrar); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InProberTx roda fn com o escopo do sondador: lê e reagenda alvos de todos
// os usuários e grava checks, mas não cria nem apaga alvos (políticas
// targets_prober_*). É o ÚNICO lugar do código que liga esse escopo.
func InProberTx(ctx context.Context, b Beginner, fn func(*db.Queries) error) error {
	return inTx(ctx, b, `SELECT set_config('app.scope', $1, true)`, "prober", fn)
}

// InIPRateLimitTx roda fn no escopo do limite por IP (login e /totp/verify):
// a RLS abre só ip_rate_limits, a tabela sem dono que o limite lê e grava
// antes de existir usuário, e nada de outra tabela. É o único lugar do código
// que liga esse escopo.
func InIPRateLimitTx(ctx context.Context, b Beginner, fn func(*db.Queries) error) error {
	return inTx(ctx, b, `SELECT set_config('app.scope', $1, true)`, "ip_rate_limit", fn)
}

// InVerifyTx roda fn no escopo de verificação de canal (GET/POST
// /verify/{token}): a RLS enxerga só a linha de notif_channels cujo
// verify_token_hash é tokenHash, e nada de outra tabela. É o único lugar do
// código que liga esse escopo.
//
// O hash vai em hexadecimal porque GUC é texto; a política o decodifica.
func InVerifyTx(ctx context.Context, b Beginner, tokenHash []byte, fn func(*db.Queries) error) error {
	if len(tokenHash) != sha256.Size {
		// Um hash vazio casaria com nada, e o erro apareceria longe daqui
		// como "link inválido". Um tamanho errado é defeito de quem chama.
		return ErrNoToken
	}
	return inTx(ctx, b, `SELECT set_config('app.verify_token_hash', $1, true)`, hex.EncodeToString(tokenHash), fn)
}

// InAccountTokenTx roda fn no escopo do link de conta (confirmação de e-mail
// e redefinição de senha). Em account_tokens, o escopo do hash permite ler e
// atualizar a linha correspondente. Inserções e remoções exigem o escopo do
// dono (app.user_id). Quem clica no link não tem sessão. É o único lugar do
// código que liga app.account_token_hash.
func InAccountTokenTx(ctx context.Context, b Beginner, tokenHash []byte, fn func(*db.Queries) error) error {
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	return inTx(ctx, b, `SELECT set_config('app.account_token_hash', $1, true)`, hex.EncodeToString(tokenHash), fn)
}

// InInvitationTokenTx roda fn no escopo do link de convite, sem sessão: em
// project_invitations a RLS enxerga só a linha do próprio hash, e nada de
// outra tabela de projeto. Serve para espiar o convite (o e-mail antes do
// envio, o aceite antes de consumir). Com InInvitationAcceptTx, é o único
// lugar do código que liga app.invitation_token_hash.
func InInvitationTokenTx(ctx context.Context, b Beginner, tokenHash []byte, fn func(*db.Queries) error) error {
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	return inTx(ctx, b, `SELECT set_config('app.invitation_token_hash', $1, true)`, hex.EncodeToString(tokenHash), fn)
}

// InInvitationAcceptTx roda fn no escopo do aceite do convite: app.user_id
// (quem aceita, com sessão) e app.invitation_token_hash, ligados no mesmo
// comando. As políticas por_token_update e project_members_por_convite_insert
// (00049) só deixam consumir o convite do hash à conta com o e-mail dele, e só
// deixam essa conta entrar no projeto e com o papel do convite que aceitou.
func InInvitationAcceptTx(ctx context.Context, b Beginner, userID uuid.UUID, tokenHash []byte, fn func(*db.Queries) error) error {
	if userID == uuid.Nil {
		return ErrNoUser
	}
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true), set_config('app.invitation_token_hash', $2, true)`,
		userID.String(), hex.EncodeToString(tokenHash)); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InAccountEmailTx roda fn no escopo do teto diário de e-mails de conta: a
// RLS abre só account_email_daily, a contagem sem dono que todas as réplicas
// dividem, e account_email_daily_by_user, a contagem por conta. É o único lugar do código que liga esse escopo.
func InAccountEmailTx(ctx context.Context, b Beginner, fn func(*db.Queries) error) error {
	return inTx(ctx, b, `SELECT set_config('app.scope', $1, true)`, "account_email", fn)
}

// InPingTx roda fn no escopo do ping público (POST /ping/{token}): a RLS
// enxerga só a linha de heartbeats cujo ping_token_hash é tokenHash e os
// eventos dela. Incidentes ficam de fora: quem os abre é o avaliador. É o
// único lugar do código que liga esse escopo.
func InPingTx(ctx context.Context, b Beginner, tokenHash []byte, fn func(*db.Queries) error) error {
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	return inTx(ctx, b, `SELECT set_config('app.ping_token_hash', $1, true)`, hex.EncodeToString(tokenHash), fn)
}

// InDiscordCallbackTx roda fn no escopo do callback do OAuth do Discord, que
// chega sem sessão. Liga os hashes do state e do cookie de ponte (a política
// do callback só deixa LER a tentativa em que os dois batem), acha o dono da
// tentativa e só então liga o escopo dele: a reserva e o resto de fn passam
// pelas políticas do dono. Sem tentativa, ErrNoAttempt, e fn não roda. É o
// único lugar do código que liga app.discord_state_hash e
// app.discord_browser_hash.
func InDiscordCallbackTx(ctx context.Context, b Beginner, stateHash, browserHash []byte,
	fn func(q *db.Queries, owner uuid.UUID) error) error {
	if len(stateHash) != sha256.Size || len(browserHash) != sha256.Size {
		return ErrNoToken
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx, `SELECT set_config('app.discord_state_hash', $1, true), set_config('app.discord_browser_hash', $2, true)`,
		hex.EncodeToString(stateHash), hex.EncodeToString(browserHash)); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	q := db.New(tx)
	owner, err := q.DiscordAttemptOwnerByHashes(ctx, db.DiscordAttemptOwnerByHashesParams{
		StateHash: stateHash, BrowserHash: browserHash,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoAttempt
	}
	if err != nil {
		return fmt.Errorf("achar a tentativa: %w", err)
	}
	if err := q.ScopeToUser(ctx, owner); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(q, owner); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InDiscordWorkerTx roda fn no escopo do worker do Discord: lê, concilia e
// apaga vínculos de todas as contas, e lê e apaga tentativas, mas não cria
// nada (políticas discord_*_worker_*). É o único lugar do código que liga
// esse escopo.
func InDiscordWorkerTx(ctx context.Context, b Beginner, fn func(*db.Queries) error) error {
	return inTx(ctx, b, `SELECT set_config('app.scope', $1, true)`, "discord_worker", fn)
}

// InPublicTx roda fn no escopo público da status page (GET /p/{slug}): a
// RLS enxerga a página publicada daquele slug, os itens dela e, por
// delegação, os alvos, checks, rollups e incidentes desses itens. Nada mais.
//
// A transação é READ ONLY. Desde as políticas por comando (migrations 00034
// e 00035), nenhuma política dá escrita ao escopo público: as de checks,
// incidents, target_health e check_rollup_1h só deixam ler quem enxerga o
// alvo e gravar o sondador ou o dono nomeado. O READ ONLY fica como segunda
// barreira, para uma política futura que delegue a targets sem nomear o
// escopo: o Postgres recusa qualquer escrita com 25006, seja qual for a
// política.
func InPublicTx(ctx context.Context, b Beginner, slug string, fn func(*db.Queries) error) error {
	if slug == "" {
		return ErrNoSlug
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	// Tem de ser o primeiro comando da transação.
	if _, err := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); err != nil {
		return fmt.Errorf("transação somente leitura: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.public_slug', $1, true)`, slug); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InPublicSubscribeTx roda fn no escopo de inscrição pública de uma status page
// publicada (POST /p/{slug}/subscribe): abre app.public_slug e app.scope =
// 'public_subscribe' para gravar apenas em status_page_subscribers e
// status_page_subscriber_daily daquela página.
func InPublicSubscribeTx(ctx context.Context, b Beginner, slug string, fn func(*db.Queries) error) error {
	if slug == "" {
		return ErrNoSlug
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx,
		`SELECT set_config('app.public_slug', $1, true), set_config('app.scope', 'public_subscribe', true)`, slug); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InSubscriberTokenTx roda fn no escopo do token de confirmação ou descadastro
// de assinante de status page (GET /confirm/{token}, GET/POST /unsubscribe/{token}).
func InSubscriberTokenTx(ctx context.Context, b Beginner, slug string, tokenHash []byte, fn func(*db.Queries) error) error {
	if slug == "" {
		return ErrNoSlug
	}
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx,
		`SELECT set_config('app.public_slug', $1, true), set_config('app.subscriber_token_hash', $2, true)`,
		slug, hex.EncodeToString(tokenHash)); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InSubscriberConfirmTx roda fn no escopo do token de confirmação de assinante
// (POST /p/{slug}/confirm/{token}), fornecendo contarAtivos para verificar a
// cota da página sob trava advisory antes de confirmar.
func InSubscriberConfirmTx(ctx context.Context, b Beginner, slug string, tokenHash []byte,
	fn func(q *db.Queries, contarAtivos func(pageID uuid.UUID) (int64, error)) error) error {
	if slug == "" {
		return ErrNoSlug
	}
	if len(tokenHash) != sha256.Size {
		return ErrNoToken
	}
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx,
		`SELECT set_config('app.public_slug', $1, true), set_config('app.subscriber_token_hash', $2, true)`,
		slug, hex.EncodeToString(tokenHash)); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	q := db.New(tx)
	contarAtivos := func(pageID uuid.UUID) (int64, error) {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended('stillon.sp_subs:' || $1::uuid::text, 0))`, pageID); err != nil {
			return 0, fmt.Errorf("travar assinantes da página: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.scope', 'public_subscribe', true)`); err != nil {
			return 0, fmt.Errorf("abrir contagem de assinantes: %w", err)
		}
		n, err := q.CountActiveStatusPageSubscribers(ctx, pageID)
		if _, errClear := tx.Exec(ctx, `SELECT set_config('app.scope', '', true)`); errClear != nil && err == nil {
			return 0, fmt.Errorf("fechar contagem de assinantes: %w", errClear)
		}
		return n, err
	}
	if err := fn(q, contarAtivos); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func inTx(ctx context.Context, b Beginner, setSQL, valor string, fn func(*db.Queries) error) error {
	tx, err := b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir transação: %w", err)
	}
	defer tx.Rollback(ctx) // no-op depois de Commit

	if _, err := tx.Exec(ctx, setSQL, valor); err != nil {
		return fmt.Errorf("definir escopo da RLS: %w", err)
	}
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
