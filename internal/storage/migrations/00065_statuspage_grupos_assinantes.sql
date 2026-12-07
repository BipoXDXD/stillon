-- +goose Up
-- Grupos de serviços, configuração de assinaturas, assinantes double opt-in,
-- teto diário anti-abuso e outbox dedicado para notificações de status page.
-- NULLIF pelo motivo da 00004 (GUC vira '' na conexão reusada).
SET LOCAL lock_timeout = '5s';

ALTER TABLE status_pages
    ADD COLUMN allow_subscriptions bool NOT NULL DEFAULT false;

ALTER TABLE status_page_items
    ADD COLUMN group_name text NOT NULL DEFAULT '' CHECK (char_length(group_name) <= 60);

CREATE TABLE status_page_subscribers (
    id                 uuid        PRIMARY KEY,
    status_page_id     uuid        NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
    email_enc          bytea       NOT NULL,
    email_hash         bytea       NOT NULL CHECK (octet_length(email_hash) = 32),
    confirmed_at       timestamptz,
    confirm_token_hash bytea       UNIQUE CHECK (confirm_token_hash IS NULL OR octet_length(confirm_token_hash) = 32),
    confirm_expires_at timestamptz,
    unsub_token_hash   bytea       NOT NULL UNIQUE CHECK (octet_length(unsub_token_hash) = 32),
    unsub_token_enc    bytea       NOT NULL,
    created_at         timestamptz NOT NULL,
    UNIQUE (status_page_id, email_hash)
);

CREATE INDEX status_page_subscribers_page_confirmed_idx
    ON status_page_subscribers (status_page_id)
    WHERE confirmed_at IS NOT NULL;

CREATE TABLE status_page_subscriber_daily (
    status_page_id uuid    NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
    day            date    NOT NULL,
    sent           integer NOT NULL CHECK (sent >= 0),
    PRIMARY KEY (status_page_id, day)
);

CREATE INDEX status_page_subscriber_daily_day_idx
    ON status_page_subscriber_daily (day);

CREATE TABLE status_page_subscriber_deliveries (
    id               uuid        PRIMARY KEY,
    status_page_id   uuid        NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
    subscriber_id    uuid        NOT NULL REFERENCES status_page_subscribers(id) ON DELETE CASCADE,
    incident_id      uuid        REFERENCES incidents(id) ON DELETE CASCADE,
    status_update_id uuid        REFERENCES status_updates(id) ON DELETE CASCADE,
    event_kind       text        NOT NULL CHECK (event_kind IN ('incident_opened', 'incident_resolved', 'status_update')),
    subject          text        NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 200),
    body             text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'cancelled')),
    attempts         int         NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at  timestamptz NOT NULL,
    last_error       text,
    sent_at          timestamptz,
    created_at       timestamptz NOT NULL,
    CHECK ((incident_id IS NOT NULL) <> (status_update_id IS NOT NULL))
);

CREATE UNIQUE INDEX status_page_sub_deliv_inc_uniq
    ON status_page_subscriber_deliveries (subscriber_id, incident_id, event_kind)
    WHERE incident_id IS NOT NULL;
CREATE UNIQUE INDEX status_page_sub_deliv_upd_uniq
    ON status_page_subscriber_deliveries (subscriber_id, status_update_id)
    WHERE status_update_id IS NOT NULL;
CREATE INDEX status_page_sub_deliv_due_idx
    ON status_page_subscriber_deliveries (next_attempt_at)
    WHERE status = 'pending';
CREATE INDEX status_page_sub_deliv_page_idx
    ON status_page_subscriber_deliveries (status_page_id, created_at DESC);

-- O sondador lê status_pages e status_page_items para enfileirar e entregar
-- avisos de incidentes aos assinantes sem nunca poder alterar itens da página.
-- Políticas ficam apenas em status_pages/status_page_items (nunca em projects).
CREATE POLICY status_pages_prober_select ON status_pages FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY status_page_items_prober_nao_escreve ON status_page_items AS RESTRICTIVE FOR INSERT
    WITH CHECK (current_setting('app.scope', true) IS DISTINCT FROM 'prober');
CREATE POLICY status_page_items_prober_nao_altera ON status_page_items AS RESTRICTIVE FOR UPDATE
    USING (current_setting('app.scope', true) IS DISTINCT FROM 'prober');
CREATE POLICY status_page_items_prober_nao_apaga ON status_page_items AS RESTRICTIVE FOR DELETE
    USING (current_setting('app.scope', true) IS DISTINCT FROM 'prober');

-- RLS em status_page_subscribers
ALTER TABLE status_page_subscribers ENABLE ROW LEVEL SECURITY;
ALTER TABLE status_page_subscribers FORCE ROW LEVEL SECURITY;

CREATE POLICY status_page_subscribers_so_projeto_do_escopo ON status_page_subscribers AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM status_pages p
                       WHERE p.id = status_page_subscribers.status_page_id
                         AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM status_pages p
                            WHERE p.id = status_page_subscribers.status_page_id
                              AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscribers_do_projeto_select ON status_page_subscribers FOR SELECT
    USING (EXISTS (SELECT 1 FROM status_pages p
                    WHERE p.id = status_page_subscribers.status_page_id
                      AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscribers_prober_select ON status_page_subscribers FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY status_page_subscribers_subscribe_rw ON status_page_subscribers FOR ALL
    USING (
        current_setting('app.scope', true) = 'public_subscribe'
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    )
    WITH CHECK (
        current_setting('app.scope', true) = 'public_subscribe'
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    );

CREATE POLICY status_page_subscribers_token_select ON status_page_subscribers FOR SELECT
    USING (
        NULLIF(current_setting('app.subscriber_token_hash', true), '') IS NOT NULL
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND (
                   (
                       status_page_subscribers.confirm_token_hash = decode(NULLIF(current_setting('app.subscriber_token_hash', true), ''), 'hex')
                       AND p.allow_subscriptions
                       AND NOT projeto_suspenso(p.project_id)
                   )
                   OR status_page_subscribers.unsub_token_hash = decode(NULLIF(current_setting('app.subscriber_token_hash', true), ''), 'hex')
               )
        )
    );

CREATE POLICY status_page_subscribers_token_confirm ON status_page_subscribers FOR UPDATE
    USING (
        NULLIF(current_setting('app.subscriber_token_hash', true), '') IS NOT NULL
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND confirm_token_hash = decode(NULLIF(current_setting('app.subscriber_token_hash', true), ''), 'hex')
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    )
    WITH CHECK (
        NULLIF(current_setting('app.subscriber_token_hash', true), '') IS NOT NULL
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND confirm_token_hash = decode(NULLIF(current_setting('app.subscriber_token_hash', true), ''), 'hex')
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    );

CREATE POLICY status_page_subscribers_token_unsub ON status_page_subscribers FOR DELETE
    USING (
        NULLIF(current_setting('app.subscriber_token_hash', true), '') IS NOT NULL
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND unsub_token_hash = decode(NULLIF(current_setting('app.subscriber_token_hash', true), ''), 'hex')
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscribers.status_page_id
               AND p.published
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
        )
    );

-- RLS em status_page_subscriber_daily
ALTER TABLE status_page_subscriber_daily ENABLE ROW LEVEL SECURITY;
ALTER TABLE status_page_subscriber_daily FORCE ROW LEVEL SECURITY;

CREATE POLICY status_page_subscriber_daily_so_projeto_do_escopo ON status_page_subscriber_daily AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM status_pages p
                       WHERE p.id = status_page_subscriber_daily.status_page_id
                         AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM status_pages p
                            WHERE p.id = status_page_subscriber_daily.status_page_id
                              AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscriber_daily_do_projeto_select ON status_page_subscriber_daily FOR SELECT
    USING (EXISTS (SELECT 1 FROM status_pages p
                    WHERE p.id = status_page_subscriber_daily.status_page_id
                      AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscriber_daily_subscribe_rw ON status_page_subscriber_daily FOR ALL
    USING (
        current_setting('app.scope', true) = 'public_subscribe'
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscriber_daily.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    )
    WITH CHECK (
        current_setting('app.scope', true) = 'public_subscribe'
        AND NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
        AND EXISTS (
            SELECT 1 FROM status_pages p
             WHERE p.id = status_page_subscriber_daily.status_page_id
               AND p.published
               AND p.allow_subscriptions
               AND p.slug = NULLIF(current_setting('app.public_slug', true), '')
               AND NOT projeto_suspenso(p.project_id)
        )
    );

-- RLS em status_page_subscriber_deliveries
ALTER TABLE status_page_subscriber_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE status_page_subscriber_deliveries FORCE ROW LEVEL SECURITY;

CREATE POLICY status_page_subscriber_deliveries_so_projeto_do_escopo ON status_page_subscriber_deliveries AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM status_pages p
                       WHERE p.id = status_page_subscriber_deliveries.status_page_id
                         AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM status_pages p
                            WHERE p.id = status_page_subscriber_deliveries.status_page_id
                              AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscriber_deliveries_do_projeto_select ON status_page_subscriber_deliveries FOR SELECT
    USING (EXISTS (SELECT 1 FROM status_pages p
                    WHERE p.id = status_page_subscriber_deliveries.status_page_id
                      AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY status_page_subscriber_deliveries_do_projeto_insert ON status_page_subscriber_deliveries FOR INSERT
    WITH CHECK (EXISTS (SELECT 1 FROM status_pages p
                         WHERE p.id = status_page_subscriber_deliveries.status_page_id
                           AND p.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
                AND EXISTS (SELECT 1 FROM status_page_subscribers s
                             WHERE s.id = status_page_subscriber_deliveries.subscriber_id
                               AND s.status_page_id = status_page_subscriber_deliveries.status_page_id));

CREATE POLICY status_page_subscriber_deliveries_prober ON status_page_subscriber_deliveries FOR ALL
    USING (current_setting('app.scope', true) = 'prober')
    WITH CHECK (current_setting('app.scope', true) = 'prober');

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS status_page_subscriber_deliveries;
DROP TABLE IF EXISTS status_page_subscriber_daily;
DROP TABLE IF EXISTS status_page_subscribers;

DROP POLICY IF EXISTS status_page_items_prober_nao_apaga ON status_page_items;
DROP POLICY IF EXISTS status_page_items_prober_nao_altera ON status_page_items;
DROP POLICY IF EXISTS status_page_items_prober_nao_escreve ON status_page_items;
DROP POLICY IF EXISTS status_pages_prober_select ON status_pages;

ALTER TABLE status_page_items DROP COLUMN IF EXISTS group_name;
ALTER TABLE status_pages DROP COLUMN IF EXISTS allow_subscriptions;
