-- +goose Up
-- Exclusão de conta, fase expand (PR 6.2). Quem criou um recurso num projeto
-- alheio pode excluir a conta sem levar o recurso junto: ele fica no projeto,
-- com user_id NULL. A conta que ainda é titular de projetos não sai pela FK:
-- o fluxo de exclusão (6.3) apaga os projetos dela antes.
--
-- Um arquivo só, porque o goose roda cada arquivo numa transação. Sem NOT
-- VALID + VALIDATE: na mesma transação o ACCESS EXCLUSIVE do DROP CONSTRAINT
-- fica até o commit de qualquer jeito, e as tabelas são pequenas. Se o
-- lock_timeout estourar (o sondador segura linhas de targets), a migration
-- desiste inteira, o boot do binário novo cai, o anterior segue servindo e
-- rodar de novo resolve.
SET LOCAL lock_timeout = '5s';

-- 1. O recurso fica no projeto, com user_id NULL. A ação da FK é um UPDATE
--    feito pelo dono da tabela e não passa pela RLS (nem com FORCE).
ALTER TABLE targets ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT targets_user_id_fkey,
    ADD CONSTRAINT targets_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE heartbeats ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT heartbeats_user_id_fkey,
    ADD CONSTRAINT heartbeats_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE notif_channels ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT notif_channels_user_id_fkey,
    ADD CONSTRAINT notif_channels_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE status_pages ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT status_pages_user_id_fkey,
    ADD CONSTRAINT status_pages_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;

-- 2. Segunda barreira (B5): apagar o titular sem apagar antes os projetos
--    dele é recusado, em vez de levar os projetos (e os recursos) junto.
--    RESTRICT recusa na hora: 23001 no Postgres 18, 23503 no 17.
ALTER TABLE projects DROP CONSTRAINT projects_titular_id_fkey,
    ADD CONSTRAINT projects_titular_id_fkey
        FOREIGN KEY (titular_id) REFERENCES users(id) ON DELETE RESTRICT;

-- 3. 00031: a troca de dono continua proibida; NULL só quando a conta já não
--    existe, que é exatamente a ação da FK. users não tem RLS: o NOT EXISTS
--    vê qualquer conta. status_pages continua sem este gatilho.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guard_user_id_imutavel() RETURNS trigger
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.user_id IS DISTINCT FROM OLD.user_id
       AND NOT (NEW.user_id IS NULL
                AND NOT EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id)) THEN
        RAISE EXCEPTION 'O dono (user_id) de % não muda.', TG_TABLE_NAME
            USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- 4. 00043 (R1 do plano do PR 7): "recurso escondido" passa a ser "nenhum
--    alvo ou heartbeat casou" (recurso_id NULL), e não user_id NULL, que
--    agora é o recurso cujo criador excluiu a conta. IF NOT FOUND não serve:
--    com o incidente visível, o LEFT JOIN devolve uma linha mesmo com o
--    recurso escondido. No ramo legado (algum project_id NULL), recurso sem
--    criador descarta: NULL IS DISTINCT FROM NULL é falso e entregaria o
--    aviso em qualquer canal sem criador.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guardar_notificacao_no_projeto() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = public, pg_temp AS $$
DECLARE
    recurso_id      uuid;
    recurso_projeto uuid;
    recurso_dono    uuid;
    canal_projeto   uuid;
    canal_dono      uuid;
BEGIN
    IF NEW.incident_id IS NULL THEN
        RETURN NEW;
    END IF;

    SELECT COALESCE(t.id, h.id), COALESCE(t.project_id, h.project_id), COALESCE(t.user_id, h.user_id)
      INTO recurso_id, recurso_projeto, recurso_dono
      FROM incidents i
      LEFT JOIN targets t    ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.id = NEW.incident_id;
    -- Nenhum alvo ou heartbeat casou: o recurso que a RLS escondeu (ou o
    -- incidente que não existe).
    IF recurso_id IS NULL THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;

    SELECT c.project_id, c.user_id INTO canal_projeto, canal_dono
      FROM notif_channels c
     WHERE c.id = NEW.channel_id;
    IF NOT FOUND
       OR (recurso_projeto IS NOT NULL AND canal_projeto IS NOT NULL
           AND recurso_projeto IS DISTINCT FROM canal_projeto)
       OR ((recurso_projeto IS NULL OR canal_projeto IS NULL)
           AND (recurso_dono IS NULL OR recurso_dono IS DISTINCT FROM canal_dono)) THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;

    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- 5. Excluir projeto (Task 4) e os projetos da conta (Task 6), sob
--    InProjectTx. Quem pode excluir decide a aplicação (owner).
CREATE POLICY projects_do_projeto_delete ON projects FOR DELETE
    USING (id = NULLIF(current_setting('app.project_id', true), '')::uuid);

-- +goose Down
-- Sem bloco DO para contar as linhas com user_id NULL: a migration roda como
-- dono das tabelas, sob FORCE ROW LEVEL SECURITY e sem escopo, e a contagem
-- veria zero. O SET NOT NULL do fim varre a tabela sem RLS e falha sozinho
-- com 'column "user_id" of relation "<t>" contains null values' (23502).
-- Como é tudo uma transação, nada fica pela metade.
SET LOCAL lock_timeout = '5s';

DROP POLICY projects_do_projeto_delete ON projects;

-- Corpos literais da 00043 e da 00031.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guardar_notificacao_no_projeto() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = public, pg_temp AS $$
DECLARE
    recurso_projeto uuid;
    recurso_dono    uuid;
    canal_projeto   uuid;
    canal_dono      uuid;
BEGIN
    IF NEW.incident_id IS NULL THEN
        RETURN NEW;
    END IF;

    SELECT COALESCE(t.project_id, h.project_id), COALESCE(t.user_id, h.user_id)
      INTO recurso_projeto, recurso_dono
      FROM incidents i
      LEFT JOIN targets t    ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.id = NEW.incident_id;
    -- user_id é NOT NULL em targets e heartbeats: NULL aqui é o recurso que
    -- a RLS escondeu (ou o incidente que não existe).
    IF recurso_dono IS NULL THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;

    SELECT c.project_id, c.user_id INTO canal_projeto, canal_dono
      FROM notif_channels c
     WHERE c.id = NEW.channel_id;
    IF NOT FOUND
       OR (recurso_projeto IS NOT NULL AND canal_projeto IS NOT NULL
           AND recurso_projeto IS DISTINCT FROM canal_projeto)
       OR ((recurso_projeto IS NULL OR canal_projeto IS NULL)
           AND recurso_dono IS DISTINCT FROM canal_dono) THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;

    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guard_user_id_imutavel() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.user_id IS DISTINCT FROM OLD.user_id THEN
        RAISE EXCEPTION 'O dono (user_id) de % não muda.', TG_TABLE_NAME
            USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
-- (CREATE OR REPLACE sem SET também tira o search_path que o Up gravou.)

ALTER TABLE projects DROP CONSTRAINT projects_titular_id_fkey,
    ADD CONSTRAINT projects_titular_id_fkey
        FOREIGN KEY (titular_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE status_pages DROP CONSTRAINT status_pages_user_id_fkey,
    ADD CONSTRAINT status_pages_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE notif_channels DROP CONSTRAINT notif_channels_user_id_fkey,
    ADD CONSTRAINT notif_channels_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE heartbeats DROP CONSTRAINT heartbeats_user_id_fkey,
    ADD CONSTRAINT heartbeats_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE targets DROP CONSTRAINT targets_user_id_fkey,
    ADD CONSTRAINT targets_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

-- Por último: com alguma linha de user_id NULL, falha aqui (23502).
ALTER TABLE targets ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE heartbeats ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE notif_channels ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE status_pages ALTER COLUMN user_id SET NOT NULL;
