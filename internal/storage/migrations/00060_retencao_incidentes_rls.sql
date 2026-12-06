-- +goose Up
-- Retenção de incidents pela manutenção (job do papel prober): permite DELETE
-- pelo sondador apenas para incidentes já resolvidos (resolved_at IS NOT NULL).
-- Incidentes abertos continuam protegidos por RLS, e notificações pendentes são
-- preservadas pela query de retenção.
SET LOCAL lock_timeout = '5s';

CREATE POLICY incidents_prober_delete ON incidents FOR DELETE
    USING (current_setting('app.scope', true) = 'prober' AND resolved_at IS NOT NULL);

CREATE INDEX incidents_resolved_at_idx ON incidents (resolved_at)
    WHERE resolved_at IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP INDEX IF EXISTS incidents_resolved_at_idx;
DROP POLICY IF EXISTS incidents_prober_delete ON incidents;
