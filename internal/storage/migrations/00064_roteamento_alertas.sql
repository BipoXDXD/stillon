-- +goose Up
-- Roteamento seletivo de alertas por canal e índice para histórico de entregas.
-- NULLIF pelo motivo da 00004 (GUC vira '' na conexão reusada).
SET LOCAL lock_timeout = '5s';

ALTER TABLE notif_channels
    ADD COLUMN route_scope text NOT NULL DEFAULT 'all'
        CHECK (route_scope IN ('all', 'filtered')),
    ADD COLUMN route_events text[] NOT NULL DEFAULT ARRAY['opened', 'resolved', 'tls_expiring']::text[]
        CHECK (
            cardinality(route_events) BETWEEN 1 AND 3
            AND route_events <@ ARRAY['opened', 'resolved', 'tls_expiring']::text[]
            AND array_position(route_events, NULL) IS NULL
        );

CREATE TABLE notif_channel_tags (
    channel_id uuid NOT NULL REFERENCES notif_channels(id) ON DELETE CASCADE,
    tag        text NOT NULL,
    PRIMARY KEY (channel_id, tag),
    CONSTRAINT notif_channel_tags_tag_valida
        CHECK (char_length(tag) BETWEEN 1 AND 24 AND tag !~ '[[:space:][:cntrl:],]')
);

CREATE TABLE notif_channel_targets (
    channel_id uuid NOT NULL REFERENCES notif_channels(id) ON DELETE CASCADE,
    target_id  uuid NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    PRIMARY KEY (channel_id, target_id)
);

CREATE INDEX notif_channel_targets_target_idx ON notif_channel_targets (target_id);

CREATE TABLE notif_channel_heartbeats (
    channel_id   uuid NOT NULL REFERENCES notif_channels(id) ON DELETE CASCADE,
    heartbeat_id uuid NOT NULL REFERENCES heartbeats(id) ON DELETE CASCADE,
    PRIMARY KEY (channel_id, heartbeat_id)
);

CREATE INDEX notif_channel_heartbeats_heartbeat_idx ON notif_channel_heartbeats (heartbeat_id);

CREATE INDEX notifications_channel_created_idx ON notifications (channel_id, created_at DESC, id DESC);

ALTER TABLE notif_channel_tags ENABLE ROW LEVEL SECURITY;
ALTER TABLE notif_channel_tags FORCE ROW LEVEL SECURITY;

CREATE POLICY notif_channel_tags_so_projeto_do_escopo ON notif_channel_tags AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM notif_channels c
                       WHERE c.id = notif_channel_tags.channel_id
                         AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM notif_channels c
                            WHERE c.id = notif_channel_tags.channel_id
                              AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY notif_channel_tags_do_projeto ON notif_channel_tags FOR ALL
    USING (EXISTS (SELECT 1 FROM notif_channels c
                    WHERE c.id = notif_channel_tags.channel_id
                      AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (EXISTS (SELECT 1 FROM notif_channels c
                         WHERE c.id = notif_channel_tags.channel_id
                           AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY notif_channel_tags_prober_select ON notif_channel_tags FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

ALTER TABLE notif_channel_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE notif_channel_targets FORCE ROW LEVEL SECURITY;

CREATE POLICY notif_channel_targets_so_projeto_do_escopo ON notif_channel_targets AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM notif_channels c
                       WHERE c.id = notif_channel_targets.channel_id
                         AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM notif_channels c
                            WHERE c.id = notif_channel_targets.channel_id
                              AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY notif_channel_targets_do_projeto ON notif_channel_targets FOR ALL
    USING (EXISTS (SELECT 1 FROM notif_channels c
                    WHERE c.id = notif_channel_targets.channel_id
                      AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (EXISTS (SELECT 1 FROM notif_channels c
                          JOIN targets t ON t.id = notif_channel_targets.target_id
                         WHERE c.id = notif_channel_targets.channel_id
                           AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid
                           AND t.project_id = c.project_id));

CREATE POLICY notif_channel_targets_prober_select ON notif_channel_targets FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

ALTER TABLE notif_channel_heartbeats ENABLE ROW LEVEL SECURITY;
ALTER TABLE notif_channel_heartbeats FORCE ROW LEVEL SECURITY;

CREATE POLICY notif_channel_heartbeats_so_projeto_do_escopo ON notif_channel_heartbeats AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM notif_channels c
                       WHERE c.id = notif_channel_heartbeats.channel_id
                         AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM notif_channels c
                            WHERE c.id = notif_channel_heartbeats.channel_id
                              AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY notif_channel_heartbeats_do_projeto ON notif_channel_heartbeats FOR ALL
    USING (EXISTS (SELECT 1 FROM notif_channels c
                    WHERE c.id = notif_channel_heartbeats.channel_id
                      AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (EXISTS (SELECT 1 FROM notif_channels c
                          JOIN heartbeats h ON h.id = notif_channel_heartbeats.heartbeat_id
                         WHERE c.id = notif_channel_heartbeats.channel_id
                           AND c.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid
                           AND h.project_id = c.project_id));

CREATE POLICY notif_channel_heartbeats_prober_select ON notif_channel_heartbeats FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

-- O sondador lê as tags dos monitores no fan-out seletivo dos canais.
CREATE POLICY target_tags_prober_select ON target_tags FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY heartbeat_tags_prober_select ON heartbeat_tags FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP POLICY IF EXISTS heartbeat_tags_prober_select ON heartbeat_tags;
DROP POLICY IF EXISTS target_tags_prober_select ON target_tags;

DROP POLICY IF EXISTS notif_channel_heartbeats_prober_select ON notif_channel_heartbeats;
DROP POLICY IF EXISTS notif_channel_heartbeats_do_projeto ON notif_channel_heartbeats;
DROP POLICY IF EXISTS notif_channel_heartbeats_so_projeto_do_escopo ON notif_channel_heartbeats;
DROP TABLE IF EXISTS notif_channel_heartbeats;

DROP POLICY IF EXISTS notif_channel_targets_prober_select ON notif_channel_targets;
DROP POLICY IF EXISTS notif_channel_targets_do_projeto ON notif_channel_targets;
DROP POLICY IF EXISTS notif_channel_targets_so_projeto_do_escopo ON notif_channel_targets;
DROP TABLE IF EXISTS notif_channel_targets;

DROP POLICY IF EXISTS notif_channel_tags_prober_select ON notif_channel_tags;
DROP POLICY IF EXISTS notif_channel_tags_do_projeto ON notif_channel_tags;
DROP POLICY IF EXISTS notif_channel_tags_so_projeto_do_escopo ON notif_channel_tags;
DROP TABLE IF EXISTS notif_channel_tags;

DROP INDEX IF EXISTS notifications_channel_created_idx;

ALTER TABLE notif_channels
    DROP COLUMN IF EXISTS route_events,
    DROP COLUMN IF EXISTS route_scope;
