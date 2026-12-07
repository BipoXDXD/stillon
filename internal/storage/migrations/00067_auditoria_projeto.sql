-- +goose Up
-- Auditoria por projeto: colunas project_id e api_key_id + índice composto + RLS
-- forçada mantendo retrocompatibilidade com fluxos de conta, prober e worker.
-- NULLIF pelo motivo da 00004 (GUC vira '' na conexão reusada).
SET LOCAL lock_timeout = '5s';

ALTER TABLE audit_log
    ADD COLUMN project_id uuid REFERENCES projects(id) ON DELETE SET NULL,
    ADD COLUMN api_key_id uuid REFERENCES project_api_keys(id) ON DELETE SET NULL;

CREATE INDEX audit_log_project_at_idx ON audit_log (project_id, at DESC, id DESC);

ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

-- Restritiva de leitura: dentro do escopo de projeto, apenas eventos daquele projeto.
CREATE POLICY audit_log_so_projeto_do_escopo ON audit_log AS RESTRICTIVE FOR SELECT
    USING (
        NULLIF(current_setting('app.project_id', true), '') IS NULL
        OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid
    );

-- Leitura da própria conta (exportação LGPD, bloqueio de login/TOTP): somente eventos sem projeto e fora de escopo de projeto.
CREATE POLICY audit_log_do_usuario_select ON audit_log FOR SELECT
    USING (
        project_id IS NULL
        AND NULLIF(current_setting('app.project_id', true), '') IS NULL
        AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
    );

-- Leitura no escopo do projeto (GET /audit-logs e exportação LGPD por projeto).
CREATE POLICY audit_log_do_projeto_select ON audit_log FOR SELECT
    USING (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

-- Leitura e retenção pelo job de manutenção (app.scope = 'prober').
CREATE POLICY audit_log_prober_select ON audit_log FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY audit_log_prober_delete ON audit_log FOR DELETE
    USING (current_setting('app.scope', true) = 'prober');

-- Escrita em fluxos de conta (login, 2FA, cadastro, exportação, exclusão).
CREATE POLICY audit_log_do_usuario_insert ON audit_log FOR INSERT
    WITH CHECK (
        (
            NULLIF(current_setting('app.project_id', true), '') IS NULL
            AND project_id IS NULL
            AND api_key_id IS NULL
            AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
        )
        OR (
            NULLIF(current_setting('app.user_id', true), '') IS NOT NULL
            AND user_id IS NULL
            AND project_id IS NULL
            AND api_key_id IS NULL
            AND action IN ('user.deleted', 'project.deleted')
        )
    );

-- Escrita no escopo do projeto (sessão humana ou API Key) e trilha de exclusão do projeto.
CREATE POLICY audit_log_do_projeto_insert ON audit_log FOR INSERT
    WITH CHECK (
        (
            project_id = NULLIF(current_setting('app.project_id', true), '')::uuid
            AND (
                (
                    NULLIF(current_setting('app.user_id', true), '') IS NOT NULL
                    AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
                    AND api_key_id IS NULL
                )
                OR (
                    NULLIF(current_setting('app.user_id', true), '') IS NULL
                    AND user_id IS NULL
                    AND api_key_id IS NOT NULL
                )
            )
        )
        OR (
            project_id IS NULL
            AND api_key_id IS NULL
            AND user_id = NULLIF(current_setting('app.user_id', true), '')::uuid
            AND action = 'project.deleted'
        )
    );

-- Escrita pelos workers internos (dispatcher e worker Discord).
CREATE POLICY audit_log_sistema_insert ON audit_log FOR INSERT
    WITH CHECK (current_setting('app.scope', true) IN ('prober', 'discord_worker'));

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP POLICY IF EXISTS audit_log_sistema_insert ON audit_log;
DROP POLICY IF EXISTS audit_log_do_projeto_insert ON audit_log;
DROP POLICY IF EXISTS audit_log_do_usuario_insert ON audit_log;
DROP POLICY IF EXISTS audit_log_prober_delete ON audit_log;
DROP POLICY IF EXISTS audit_log_prober_select ON audit_log;
DROP POLICY IF EXISTS audit_log_do_projeto_select ON audit_log;
DROP POLICY IF EXISTS audit_log_do_usuario_select ON audit_log;
DROP POLICY IF EXISTS audit_log_so_projeto_do_escopo ON audit_log;

ALTER TABLE audit_log NO FORCE ROW LEVEL SECURITY;
ALTER TABLE audit_log DISABLE ROW LEVEL SECURITY;

DROP INDEX IF EXISTS audit_log_project_at_idx;

ALTER TABLE audit_log
    DROP COLUMN IF EXISTS api_key_id,
    DROP COLUMN IF EXISTS project_id;
