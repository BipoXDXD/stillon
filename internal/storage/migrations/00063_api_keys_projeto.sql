-- +goose Up
-- API Keys por projeto (read / write).
-- NULLIF pelo motivo da 00004 (GUC vira '' na conexão reusada).
SET LOCAL lock_timeout = '5s';

CREATE TABLE project_api_keys (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name         text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    prefix       text        NOT NULL CHECK (char_length(prefix) BETWEEN 12 AND 24),
    key_hash     bytea       NOT NULL UNIQUE CHECK (octet_length(key_hash) = 32),
    scope        text        NOT NULL CHECK (scope IN ('read', 'write')),
    created_by   uuid        REFERENCES users(id) ON DELETE SET NULL,
    last_used_at timestamptz,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL
);

CREATE INDEX project_api_keys_project_revoked_idx ON project_api_keys (project_id, revoked_at);
CREATE INDEX project_api_keys_created_by_idx ON project_api_keys (created_by) WHERE created_by IS NOT NULL;

ALTER TABLE project_api_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE project_api_keys FORCE ROW LEVEL SECURITY;

-- Restritiva: dentro do escopo de projeto, só linhas desse projeto.
-- Quando app.project_id está vazio (escopo de autenticação da chave via
-- app.scope = 'apikey_auth'), vale true.
CREATE POLICY project_api_keys_so_projeto_do_escopo ON project_api_keys AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

-- Permissiva do projeto (CRUD sob InProjectTx).
CREATE POLICY project_api_keys_do_projeto ON project_api_keys FOR ALL
    USING (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

-- Permissiva de autenticação por API Key (lookup restrito pelo hash ou id
-- colocado na GUC antes de saber o project_id).
CREATE POLICY project_api_keys_auth_select ON project_api_keys FOR SELECT
    USING (
        current_setting('app.scope', true) = 'apikey_auth'
        AND (
            key_hash = decode(NULLIF(current_setting('app.apikey_token_hash', true), ''), 'hex')
            OR id = NULLIF(current_setting('app.apikey_id', true), '')::uuid
        )
    );

CREATE POLICY project_api_keys_auth_update ON project_api_keys FOR UPDATE
    USING (
        current_setting('app.scope', true) = 'apikey_auth'
        AND key_hash = decode(NULLIF(current_setting('app.apikey_token_hash', true), ''), 'hex')
    )
    WITH CHECK (
        current_setting('app.scope', true) = 'apikey_auth'
        AND key_hash = decode(NULLIF(current_setting('app.apikey_token_hash', true), ''), 'hex')
    );

-- Guarda contra alteração de campos imutáveis e impede apikey_auth de alterar revoked_at.
-- +goose StatementBegin
CREATE FUNCTION guard_project_api_keys_imutavel() RETURNS trigger
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.project_id IS DISTINCT FROM OLD.project_id
       OR NEW.name IS DISTINCT FROM OLD.name
       OR NEW.prefix IS DISTINCT FROM OLD.prefix
       OR NEW.key_hash IS DISTINCT FROM OLD.key_hash
       OR NEW.scope IS DISTINCT FROM OLD.scope
       OR (NEW.created_by IS DISTINCT FROM OLD.created_by
           AND NOT (NEW.created_by IS NULL
                    AND NOT EXISTS (SELECT 1 FROM users WHERE id = OLD.created_by)))
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'campos imutáveis de project_api_keys não mudam' USING ERRCODE = '42501';
    END IF;
    IF current_setting('app.scope', true) = 'apikey_auth'
       AND NEW.revoked_at IS DISTINCT FROM OLD.revoked_at THEN
        RAISE EXCEPTION 'escopo apikey_auth não revoga chave' USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER guard_project_api_keys_imutavel BEFORE UPDATE ON project_api_keys
    FOR EACH ROW EXECUTE FUNCTION guard_project_api_keys_imutavel();

-- Leitura de projects para autenticação via API Key (restrita ao projeto da
-- chave identificada por token_hash, mediado pela RLS de project_api_keys que
-- exige app.scope = 'apikey_auth') e cota_do_titular sob escopo de API Key.
-- Evita citar app.scope aqui para preservar a invariante de TestProjectsVisibleToProberOnlyThroughPolicy.
CREATE POLICY projects_do_projeto_select ON projects FOR SELECT
    USING (
        id = NULLIF(current_setting('app.project_id', true), '')::uuid
        OR id = NULLIF(current_setting('app.apikey_project_id', true), '')::uuid
        OR (
            NULLIF(current_setting('app.apikey_token_hash', true), '') IS NOT NULL
            AND EXISTS (
                SELECT 1 FROM project_api_keys k
                WHERE k.project_id = projects.id
                  AND k.key_hash = decode(NULLIF(current_setting('app.apikey_token_hash', true), ''), 'hex')
            )
        )
    );

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP POLICY projects_do_projeto_select ON projects;
DROP TRIGGER guard_project_api_keys_imutavel ON project_api_keys;
DROP FUNCTION guard_project_api_keys_imutavel();
DROP TABLE project_api_keys;
