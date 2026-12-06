-- +goose Up
-- Janelas de manutenção programada e atualizações manuais na status page.
SET LOCAL lock_timeout = '5s';

CREATE TABLE maintenance_windows (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title      text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    message    text NOT NULL DEFAULT '' CHECK (char_length(message) <= 2000),
    starts_at  timestamptz NOT NULL,
    ends_at    timestamptz NOT NULL,
    scope      text NOT NULL CHECK (scope IN ('all', 'targets')),
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    CHECK (ends_at > starts_at)
);

CREATE INDEX maintenance_windows_project_starts_idx
    ON maintenance_windows (project_id, starts_at DESC, id DESC);
CREATE INDEX maintenance_windows_project_active_idx
    ON maintenance_windows (project_id, starts_at, ends_at);

CREATE TABLE maintenance_window_targets (
    maintenance_id uuid NOT NULL REFERENCES maintenance_windows(id) ON DELETE CASCADE,
    target_id      uuid NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    PRIMARY KEY (maintenance_id, target_id)
);

CREATE INDEX maintenance_window_targets_target_idx
    ON maintenance_window_targets (target_id);

CREATE TABLE status_updates (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    incident_id    uuid REFERENCES incidents(id) ON DELETE CASCADE,
    maintenance_id uuid REFERENCES maintenance_windows(id) ON DELETE CASCADE,
    status         text NOT NULL CHECK (status IN ('investigating', 'identified', 'monitoring', 'resolved', 'scheduled', 'in_progress', 'completed')),
    body           text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
    created_by     uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL,
    CHECK ((incident_id IS NOT NULL) <> (maintenance_id IS NOT NULL))
);

CREATE INDEX status_updates_incident_idx
    ON status_updates (incident_id, created_at DESC, id DESC)
    WHERE incident_id IS NOT NULL;
CREATE INDEX status_updates_maintenance_idx
    ON status_updates (maintenance_id, created_at DESC, id DESC)
    WHERE maintenance_id IS NOT NULL;
CREATE INDEX status_updates_project_created_idx
    ON status_updates (project_id, created_at DESC);

ALTER TABLE maintenance_windows ENABLE ROW LEVEL SECURITY;
ALTER TABLE maintenance_windows FORCE ROW LEVEL SECURITY;

CREATE POLICY maintenance_windows_so_projeto_do_escopo ON maintenance_windows AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

CREATE POLICY maintenance_windows_do_projeto ON maintenance_windows FOR ALL
    USING (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

CREATE POLICY maintenance_windows_prober_select ON maintenance_windows FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY maintenance_windows_public_select ON maintenance_windows FOR SELECT
    USING (NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
           AND EXISTS (SELECT 1 FROM status_pages s
                        WHERE s.project_id = maintenance_windows.project_id
                          AND s.published
                          AND s.slug = NULLIF(current_setting('app.public_slug', true), '')));

ALTER TABLE maintenance_window_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE maintenance_window_targets FORCE ROW LEVEL SECURITY;

CREATE POLICY maintenance_window_targets_so_projeto_do_escopo ON maintenance_window_targets AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR EXISTS (SELECT 1 FROM maintenance_windows mw
                       WHERE mw.id = maintenance_window_targets.maintenance_id
                         AND mw.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR EXISTS (SELECT 1 FROM maintenance_windows mw
                            WHERE mw.id = maintenance_window_targets.maintenance_id
                              AND mw.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY maintenance_window_targets_do_projeto ON maintenance_window_targets FOR ALL
    USING (EXISTS (SELECT 1 FROM maintenance_windows mw
                    WHERE mw.id = maintenance_window_targets.maintenance_id
                      AND mw.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))
    WITH CHECK (EXISTS (SELECT 1 FROM maintenance_windows mw
                         WHERE mw.id = maintenance_window_targets.maintenance_id
                           AND mw.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
                AND EXISTS (SELECT 1 FROM targets t
                             WHERE t.id = maintenance_window_targets.target_id
                               AND t.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid));

CREATE POLICY maintenance_window_targets_prober_select ON maintenance_window_targets FOR SELECT
    USING (current_setting('app.scope', true) = 'prober');

CREATE POLICY maintenance_window_targets_public_select ON maintenance_window_targets FOR SELECT
    USING (NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
           AND EXISTS (SELECT 1 FROM maintenance_windows mw
                         JOIN status_pages s ON s.project_id = mw.project_id
                        WHERE mw.id = maintenance_window_targets.maintenance_id
                          AND s.published
                          AND s.slug = NULLIF(current_setting('app.public_slug', true), '')));

ALTER TABLE status_updates ENABLE ROW LEVEL SECURITY;
ALTER TABLE status_updates FORCE ROW LEVEL SECURITY;

CREATE POLICY status_updates_so_projeto_do_escopo ON status_updates AS RESTRICTIVE FOR ALL
    USING (NULLIF(current_setting('app.project_id', true), '') IS NULL
           OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (NULLIF(current_setting('app.project_id', true), '') IS NULL
                OR project_id = NULLIF(current_setting('app.project_id', true), '')::uuid);

CREATE POLICY status_updates_do_projeto ON status_updates FOR ALL
    USING (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid)
    WITH CHECK (project_id = NULLIF(current_setting('app.project_id', true), '')::uuid
                AND ((incident_id IS NOT NULL
                      AND EXISTS (SELECT 1 FROM incidents i
                                    LEFT JOIN targets t ON t.id = i.target_id
                                    LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
                                   WHERE i.id = status_updates.incident_id
                                     AND COALESCE(t.project_id, h.project_id) = NULLIF(current_setting('app.project_id', true), '')::uuid))
                     OR (maintenance_id IS NOT NULL
                         AND EXISTS (SELECT 1 FROM maintenance_windows mw
                                      WHERE mw.id = status_updates.maintenance_id
                                        AND mw.project_id = NULLIF(current_setting('app.project_id', true), '')::uuid))));

CREATE POLICY status_updates_public_select ON status_updates FOR SELECT
    USING (NULLIF(current_setting('app.public_slug', true), '') IS NOT NULL
           AND EXISTS (SELECT 1 FROM status_pages s
                        WHERE s.project_id = status_updates.project_id
                          AND s.published
                          AND s.slug = NULLIF(current_setting('app.public_slug', true), '')));

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP POLICY IF EXISTS status_updates_public_select ON status_updates;
DROP POLICY IF EXISTS status_updates_do_projeto ON status_updates;
DROP POLICY IF EXISTS status_updates_so_projeto_do_escopo ON status_updates;
DROP TABLE IF EXISTS status_updates;

DROP POLICY IF EXISTS maintenance_window_targets_public_select ON maintenance_window_targets;
DROP POLICY IF EXISTS maintenance_window_targets_prober_select ON maintenance_window_targets;
DROP POLICY IF EXISTS maintenance_window_targets_do_projeto ON maintenance_window_targets;
DROP POLICY IF EXISTS maintenance_window_targets_so_projeto_do_escopo ON maintenance_window_targets;
DROP TABLE IF EXISTS maintenance_window_targets;

DROP POLICY IF EXISTS maintenance_windows_public_select ON maintenance_windows;
DROP POLICY IF EXISTS maintenance_windows_prober_select ON maintenance_windows;
DROP POLICY IF EXISTS maintenance_windows_do_projeto ON maintenance_windows;
DROP POLICY IF EXISTS maintenance_windows_so_projeto_do_escopo ON maintenance_windows;
DROP TABLE IF EXISTS maintenance_windows;
