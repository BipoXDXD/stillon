-- Escopos da RLS ligados no MEIO de uma transação, quando ela só descobre o
-- usuário depois de começar (login, refresh, logout, set-password, reset-2fa)
-- ou quando o código de auth precisa do pgx.Tx cru. Quem já sabe o usuário
-- antes de abrir a transação usa storage.InUserTx. set_config(..., true) é o
-- SET LOCAL: o valor morre no fim da transação.

-- A transação passa a ser do usuário: enxerga e grava só as linhas dele.
-- name: ScopeToUser :exec
SELECT set_config('app.user_id', sqlc.arg(user_id)::uuid::text, true);

-- Pré-autenticação do refresh e do logout: a transação LÊ só a linha de
-- sessions cujo token_hash é este (política sessions_by_token_select), e só
-- para descobrir o dono. Em hexadecimal porque GUC é texto.
-- name: ScopeToSessionHash :exec
SELECT set_config('app.session_token_hash', encode(sqlc.arg(token_hash)::bytea, 'hex'), true);

-- app.project_id CONCEDE acesso: as permissivas <t>_do_projeto (00044) e as
-- de posse indireta liberam as linhas deste projeto, e as restritivas da
-- 00042 barram as dos outros. Por isso só o ligam storage.InProjectTx, depois
-- de ActiveMembershipRole, e storage.InAccountDeletionTx, depois de
-- MembershipRoleForAccountDeletion, conferirem a pertença na mesma transação.
-- name: ScopeToProject :exec
SELECT set_config('app.project_id', sqlc.arg(project_id)::uuid::text, true);

-- O papel de user_id no projeto, se for membro, a conta dele não estiver
-- suspensa e a do titular também não. Sem linha: não membro, projeto
-- inexistente ou suspensão, que a aplicação trata igual (404). Sem FOR SHARE,
-- de propósito: o pedido em voo de um membro removido conclui, e o seguinte
-- dá 404, como na revogação de sessão (TestRemovalLetsInFlightRequestFinish).
-- name: ActiveMembershipRole :one
SELECT m.role
  FROM project_members m
  JOIN users u ON u.id = m.user_id
  JOIN projects p ON p.id = m.project_id
  JOIN users t ON t.id = p.titular_id
 WHERE m.project_id = sqlc.arg(project_id) AND m.user_id = sqlc.arg(user_id)
   AND u.suspended_at IS NULL AND t.suspended_at IS NULL;

-- A pertença para a exclusão da conta: SEM o filtro de suspensão de
-- ActiveMembershipRole. Quem exclui a conta tem sessão viva (não está
-- suspensa), e o projeto de um titular suspenso ainda tem os canais dela (D4).
-- Roda no escopo do usuário (project_members_own_select): só a linha dele.
-- name: MembershipRoleForAccountDeletion :one
SELECT role FROM project_members WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id);

-- Escopos da RLS para chaves do projeto ("ChaveProjeto", não "APIKey", para evitar G101 no código gerado).
-- name: ScopeToChaveProjetoLookup :exec
SELECT set_config('app.scope', 'apikey_auth', true),
       set_config('app.apikey_id', sqlc.arg(api_key_id)::uuid::text, true),
       set_config('app.apikey_project_id', sqlc.arg(project_id)::uuid::text, true);

-- name: ClearAppScope :exec
SELECT set_config('app.scope', '', true),
       set_config('app.apikey_id', '', true);

-- name: ActiveChaveProjetoScope :one
SELECT k.scope
  FROM project_api_keys k
  JOIN projects p ON p.id = k.project_id
  JOIN users t ON t.id = p.titular_id
 WHERE k.id = sqlc.arg(id) AND k.project_id = sqlc.arg(project_id)
   AND k.revoked_at IS NULL AND t.suspended_at IS NULL;
