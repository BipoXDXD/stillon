-- +goose Up
SET LOCAL lock_timeout = '5s';

-- O dono sob FORCE não vê linhas sem escopo. A contagem desliga o FORCE
-- apenas dentro desta transação e o restaura antes de recusar a C.
-- +goose StatementBegin
DO $$
DECLARE
    tabela text;
    n bigint;
BEGIN
    FOREACH tabela IN ARRAY ARRAY['targets', 'heartbeats', 'notif_channels', 'status_pages'] LOOP
        EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', tabela);
        EXECUTE format('SELECT count(*) FROM %I WHERE project_id IS NULL', tabela) INTO n;
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tabela);
        IF n > 0 THEN
            RAISE EXCEPTION 'contract: % linha(s) de % sem project_id', n, tabela;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP TRIGGER targets_project_id_padrao ON targets;
DROP TRIGGER heartbeats_project_id_padrao ON heartbeats;
DROP TRIGGER notif_channels_project_id_padrao ON notif_channels;
DROP TRIGGER status_pages_project_id_padrao ON status_pages;
DROP FUNCTION preencher_project_id_padrao();

ALTER TABLE targets ADD CONSTRAINT targets_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE heartbeats ADD CONSTRAINT heartbeats_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE notif_channels ADD CONSTRAINT notif_channels_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;
ALTER TABLE status_pages ADD CONSTRAINT status_pages_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '5s';

ALTER TABLE targets DROP CONSTRAINT targets_project_id_presente;
ALTER TABLE heartbeats DROP CONSTRAINT heartbeats_project_id_presente;
ALTER TABLE notif_channels DROP CONSTRAINT notif_channels_project_id_presente;
ALTER TABLE status_pages DROP CONSTRAINT status_pages_project_id_presente;

-- +goose StatementBegin
CREATE FUNCTION preencher_project_id_padrao() RETURNS trigger
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.project_id IS NULL
       AND NULLIF(current_setting('app.project_id', true), '') IS NULL THEN
        SELECT p.id INTO NEW.project_id
          FROM projects p
         WHERE p.titular_id = NEW.user_id AND p.is_default;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER targets_project_id_padrao BEFORE INSERT ON targets
    FOR EACH ROW EXECUTE FUNCTION preencher_project_id_padrao();
CREATE TRIGGER heartbeats_project_id_padrao BEFORE INSERT ON heartbeats
    FOR EACH ROW EXECUTE FUNCTION preencher_project_id_padrao();
CREATE TRIGGER notif_channels_project_id_padrao BEFORE INSERT ON notif_channels
    FOR EACH ROW EXECUTE FUNCTION preencher_project_id_padrao();
CREATE TRIGGER status_pages_project_id_padrao BEFORE INSERT ON status_pages
    FOR EACH ROW EXECUTE FUNCTION preencher_project_id_padrao();
