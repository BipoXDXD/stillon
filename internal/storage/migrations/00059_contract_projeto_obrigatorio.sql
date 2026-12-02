-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Validar sob SHARE UPDATE EXCLUSIVE antes de pedir ACCESS EXCLUSIVE.
ALTER TABLE targets VALIDATE CONSTRAINT targets_project_id_presente;
ALTER TABLE heartbeats VALIDATE CONSTRAINT heartbeats_project_id_presente;
ALTER TABLE notif_channels VALIDATE CONSTRAINT notif_channels_project_id_presente;
ALTER TABLE status_pages VALIDATE CONSTRAINT status_pages_project_id_presente;

ALTER TABLE targets ALTER COLUMN project_id SET NOT NULL;
ALTER TABLE heartbeats ALTER COLUMN project_id SET NOT NULL;
ALTER TABLE notif_channels ALTER COLUMN project_id SET NOT NULL;
ALTER TABLE status_pages ALTER COLUMN project_id SET NOT NULL;

ALTER TABLE targets DROP CONSTRAINT targets_project_id_presente;
ALTER TABLE heartbeats DROP CONSTRAINT heartbeats_project_id_presente;
ALTER TABLE notif_channels DROP CONSTRAINT notif_channels_project_id_presente;
ALTER TABLE status_pages DROP CONSTRAINT status_pages_project_id_presente;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.guardar_notificacao_no_projeto() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = public, pg_temp AS $function$
DECLARE
    recurso_projeto uuid;
    canal_projeto uuid;
BEGIN
    IF NEW.incident_id IS NULL THEN
        RETURN NEW;
    END IF;

    SELECT COALESCE(t.project_id, h.project_id) INTO recurso_projeto
      FROM incidents i
      LEFT JOIN targets t ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.id = NEW.incident_id;
    -- NULL identifica o recurso invisível pela RLS ou o incidente ausente.
    IF recurso_projeto IS NULL THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;

    SELECT c.project_id INTO canal_projeto FROM notif_channels c WHERE c.id = NEW.channel_id;
    IF recurso_projeto IS DISTINCT FROM canal_projeto THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %',
            NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;
    RETURN NEW;
END
$function$
;
-- +goose StatementEnd

-- notif_channels_cota_select permanece porque cota_do_receptor (00051) e
-- uso_do_titular (00054) ainda lêem notif_channels via app.cota_projetos.
DROP FUNCTION public.cota_canais_do_titular(uuid);

COMMENT ON COLUMN targets.user_id IS 'Quem criou. NULL depois da exclusão da conta. Não concede acesso.';
COMMENT ON COLUMN heartbeats.user_id IS 'Quem criou. NULL depois da exclusão da conta. Não concede acesso.';
COMMENT ON COLUMN notif_channels.user_id IS 'Quem criou. NULL depois da exclusão da conta. Não concede acesso.';
COMMENT ON COLUMN status_pages.user_id IS 'Quem criou. NULL depois da exclusão da conta. Não concede acesso.';

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- Os corpos abaixo são pg_get_functiondef da C58 capturada, sem reconstituir o Up antigo.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.cota_canais_do_titular(projeto uuid)
 RETURNS bigint
 LANGUAGE plpgsql
 SET search_path TO 'public', 'pg_temp'
AS $function$
DECLARE
    escopo   text;
    titular  uuid;
    projetos uuid[];
    n        bigint;
BEGIN
    escopo := COALESCE(current_setting('app.project_id', true), '');
    PERFORM set_config('app.project_id', '', true);
    SELECT p.titular_id INTO titular FROM projects p WHERE p.id = projeto;
    IF titular IS NULL THEN
        RAISE EXCEPTION 'projeto fora do escopo da contagem de cota' USING ERRCODE = '42501';
    END IF;
    PERFORM set_config('app.cota_titular_id', titular::text, true);
    SELECT array_agg(p.id) INTO projetos FROM projects p WHERE p.titular_id = titular;
    PERFORM set_config('app.cota_projetos', projetos::text, true);
    SELECT count(*) INTO n FROM notif_channels WHERE project_id = ANY (projetos);
    PERFORM set_config('app.cota_projetos', '', true);
    PERFORM set_config('app.cota_titular_id', '', true);
    PERFORM set_config('app.project_id', escopo, true);
    RETURN n;
END
$function$
;
-- +goose StatementEnd
-- ACL capturada: apenas o dono executa; CURRENT_USER preserva o papel de migration.
REVOKE ALL ON FUNCTION public.cota_canais_do_titular(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.cota_canais_do_titular(uuid) TO CURRENT_USER;
COMMENT ON FUNCTION public.cota_canais_do_titular(uuid) IS NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.guardar_notificacao_no_projeto()
 RETURNS trigger
 LANGUAGE plpgsql
 SET search_path TO 'public', 'pg_temp'
AS $function$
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
$function$
;
-- +goose StatementEnd
-- CREATE OR REPLACE conserva a ACL da guarda; na C capturada ela é NULL (padrão).
COMMENT ON FUNCTION public.guardar_notificacao_no_projeto() IS NULL;

COMMENT ON COLUMN targets.user_id IS NULL;
COMMENT ON COLUMN heartbeats.user_id IS NULL;
COMMENT ON COLUMN notif_channels.user_id IS NULL;
COMMENT ON COLUMN status_pages.user_id IS NULL;

ALTER TABLE targets ADD CONSTRAINT targets_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE heartbeats ADD CONSTRAINT heartbeats_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE notif_channels ADD CONSTRAINT notif_channels_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE status_pages ADD CONSTRAINT status_pages_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;

ALTER TABLE targets ALTER COLUMN project_id DROP NOT NULL;
ALTER TABLE heartbeats ALTER COLUMN project_id DROP NOT NULL;
ALTER TABLE notif_channels ALTER COLUMN project_id DROP NOT NULL;
ALTER TABLE status_pages ALTER COLUMN project_id DROP NOT NULL;
