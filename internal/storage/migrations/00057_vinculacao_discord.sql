-- +goose Up
-- Vinculação com o Discord (D.1): as tentativas de OAuth e o vínculo da conta.
-- Só expande: tabelas novas, sem leitor no binário anterior.
--
-- 1. discord_oauth_attempts guarda o hash do state e o do cookie de ponte
--    (browser). O callback chega sem sessão: storage.InDiscordCallbackTx liga
--    os dois hashes, e a política do callback só deixa LER a linha em que os
--    dois batem. Achado o dono, a transação liga app.user_id, e a reserva
--    (UPDATE) passa pela política do dono.
-- 2. discord_links: um vínculo por conta e uma conta por DiscordID (os dois
--    UNIQUE). O dono não apaga: a remoção do cargo é do worker, que apaga a
--    linha depois de tirar o cargo. A FK com RESTRICT segura a exclusão da
--    conta enquanto houver vínculo (o nome da constraint é contrato).
-- 3. O gatilho recusa trocar dono, identidade, servidor, cargo e criação.
-- 4. Políticas por comando (o padrão desde a 00034). Com FORCE RLS, UPDATE,
--    DELETE ... WHERE e RETURNING leem pela política de SELECT: sem ela, o
--    worker apagaria 0 linhas em silêncio.
--
-- NULLIF pelo motivo da 00004 (GUC vira '' na conexão reusada).
SET LOCAL lock_timeout = '5s';

CREATE TABLE discord_oauth_attempts (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    family_id    uuid NOT NULL,
    state_hash   bytea NOT NULL UNIQUE CHECK (octet_length(state_hash) = 32),
    browser_hash bytea NOT NULL CHECK (octet_length(browser_hash) = 32),
    expires_at   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL,
    consumed_at  timestamptz,
    result       text CHECK (result IN ('cancelled', 'linked'))
);

CREATE INDEX discord_oauth_attempts_user_id_idx ON discord_oauth_attempts (user_id);

CREATE TABLE discord_links (
    id              uuid PRIMARY KEY,
    discord_id      text NOT NULL UNIQUE CHECK (discord_id ~ '^[1-9][0-9]{16,19}$'),
    user_id         uuid NOT NULL UNIQUE,
    display_name    text NOT NULL CHECK (char_length(display_name) <= 100 AND display_name !~ '[[:cntrl:]]'),
    guild_id        text NOT NULL CHECK (guild_id ~ '^[1-9][0-9]{16,19}$'),
    role_id         text NOT NULL CHECK (role_id ~ '^[1-9][0-9]{16,19}$'),
    desired         text NOT NULL CHECK (desired IN ('present', 'absent')),
    observed        text NOT NULL DEFAULT 'unknown'
                    CHECK (observed IN ('unknown', 'awaiting_member', 'awaiting_screening', 'present')),
    confirmed_at    timestamptz,
    next_attempt_at timestamptz,
    last_failure    text,
    paused_at       timestamptz,
    attempts        int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    CONSTRAINT discord_links_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT
);

-- +goose StatementBegin
CREATE FUNCTION guard_discord_links_imutavel() RETURNS trigger
LANGUAGE plpgsql
SET search_path = public, pg_temp
AS $$
BEGIN
    IF NEW.user_id IS DISTINCT FROM OLD.user_id
       OR NEW.discord_id IS DISTINCT FROM OLD.discord_id
       OR NEW.guild_id IS DISTINCT FROM OLD.guild_id
       OR NEW.role_id IS DISTINCT FROM OLD.role_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'em discord_links, dono, identidade, servidor e cargo não mudam' USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER guard_discord_links_imutavel BEFORE UPDATE ON discord_links
    FOR EACH ROW EXECUTE FUNCTION guard_discord_links_imutavel();

ALTER TABLE discord_oauth_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE discord_oauth_attempts FORCE ROW LEVEL SECURITY;
ALTER TABLE discord_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE discord_links FORCE ROW LEVEL SECURITY;

-- Dono: lê, cria e atualiza as próprias linhas. Sem DELETE.
CREATE POLICY discord_oauth_attempts_dono_select ON discord_oauth_attempts FOR SELECT
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY discord_oauth_attempts_dono_insert ON discord_oauth_attempts FOR INSERT
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY discord_oauth_attempts_dono_update ON discord_oauth_attempts FOR UPDATE
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY discord_links_dono_select ON discord_links FOR SELECT
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY discord_links_dono_insert ON discord_links FOR INSERT
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY discord_links_dono_update ON discord_links FOR UPDATE
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);

-- Callback: só lê, e só a tentativa da prova dupla (state e browser).
CREATE POLICY discord_oauth_attempts_callback_select ON discord_oauth_attempts FOR SELECT
    USING (state_hash = decode(NULLIF(current_setting('app.discord_state_hash', true), ''), 'hex')
           AND browser_hash = decode(NULLIF(current_setting('app.discord_browser_hash', true), ''), 'hex'));

-- Worker: concilia e apaga vínculos; lê e apaga as tentativas vencidas.
CREATE POLICY discord_links_worker_select ON discord_links FOR SELECT
    USING (NULLIF(current_setting('app.scope', true), '') = 'discord_worker');
CREATE POLICY discord_links_worker_update ON discord_links FOR UPDATE
    USING (NULLIF(current_setting('app.scope', true), '') = 'discord_worker')
    WITH CHECK (NULLIF(current_setting('app.scope', true), '') = 'discord_worker');
CREATE POLICY discord_links_worker_delete ON discord_links FOR DELETE
    USING (NULLIF(current_setting('app.scope', true), '') = 'discord_worker');
CREATE POLICY discord_oauth_attempts_worker_select ON discord_oauth_attempts FOR SELECT
    USING (NULLIF(current_setting('app.scope', true), '') = 'discord_worker');
CREATE POLICY discord_oauth_attempts_worker_delete ON discord_oauth_attempts FOR DELETE
    USING (NULLIF(current_setting('app.scope', true), '') = 'discord_worker');

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP TABLE discord_links;
DROP TABLE discord_oauth_attempts;
DROP FUNCTION guard_discord_links_imutavel();
