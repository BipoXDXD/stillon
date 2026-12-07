-- Janelas de manutenção programada e atualizações manuais de status.
-- Todas as queries de projeto rodam sob InProjectTx e filtram por project_id;
-- HasActiveMaintenanceForTarget roda sob InProberTx; as leituras públicas
-- rodam sob InPublicTx.

-- Serializa criações de manutenção no projeto para a cota de janelas ativas/futuras.
-- name: LockProjectMaintenances :exec
SELECT pg_advisory_xact_lock(hashtextextended('stillon.maintenances:' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CountActiveOrUpcomingMaintenances :one
SELECT count(*)
  FROM maintenance_windows
 WHERE project_id = sqlc.arg(project_id)::uuid
   AND ends_at > sqlc.arg(now)::timestamptz;

-- name: InsertMaintenanceWindow :exec
INSERT INTO maintenance_windows (id, project_id, title, message, starts_at, ends_at, scope, created_by, created_at)
VALUES (sqlc.arg(id), sqlc.arg(project_id)::uuid, sqlc.arg(title), sqlc.arg(message),
        sqlc.arg(starts_at), sqlc.arg(ends_at), sqlc.arg(scope),
        NULLIF(sqlc.arg(created_by)::uuid, '00000000-0000-0000-0000-000000000000'::uuid), sqlc.arg(created_at));

-- name: InsertMaintenanceWindowTarget :exec
INSERT INTO maintenance_window_targets (maintenance_id, target_id)
VALUES (sqlc.arg(maintenance_id), sqlc.arg(target_id));

-- name: GetMaintenanceWindow :one
SELECT id, project_id, title, message, starts_at, ends_at, scope, created_by, created_at
  FROM maintenance_windows
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: ListMaintenanceWindows :many
SELECT id, project_id, title, message, starts_at, ends_at, scope, created_by, created_at
  FROM maintenance_windows
 WHERE project_id = sqlc.arg(project_id)::uuid
 ORDER BY starts_at DESC, id DESC
 LIMIT sqlc.arg(max_rows)::int;

-- name: ListAllMaintenanceWindowsForExport :many
SELECT id, project_id, title, message, starts_at, ends_at, scope, created_by, created_at
  FROM maintenance_windows
 WHERE project_id = sqlc.arg(project_id)::uuid
 ORDER BY starts_at DESC, id DESC;

-- name: ListMaintenanceWindowTargets :many
SELECT mwt.maintenance_id, mwt.target_id
  FROM maintenance_window_targets mwt
  JOIN maintenance_windows mw ON mw.id = mwt.maintenance_id
 WHERE mw.project_id = sqlc.arg(project_id)::uuid
   AND mwt.maintenance_id = ANY(sqlc.arg(maintenance_ids)::uuid[])
 ORDER BY mwt.maintenance_id, mwt.target_id;

-- name: DeleteMaintenanceWindow :execrows
DELETE FROM maintenance_windows
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: GetIncidentInProject :one
SELECT i.id
  FROM incidents i
  LEFT JOIN targets t ON t.id = i.target_id
  LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
 WHERE i.id = sqlc.arg(id)
   AND COALESCE(t.project_id, h.project_id) = sqlc.arg(project_id)::uuid;

-- name: InsertStatusUpdate :one
INSERT INTO status_updates (id, project_id, incident_id, maintenance_id, status, body, created_by, created_at)
VALUES (sqlc.arg(id), sqlc.arg(project_id)::uuid, sqlc.narg(incident_id), sqlc.narg(maintenance_id),
        sqlc.arg(status), sqlc.arg(body),
        NULLIF(sqlc.arg(created_by)::uuid, '00000000-0000-0000-0000-000000000000'::uuid), sqlc.arg(created_at))
RETURNING id, project_id, incident_id, maintenance_id, status, body, created_by, created_at;

-- name: ListStatusUpdatesByMaintenances :many
SELECT id, project_id, incident_id, maintenance_id, status, body, created_by, created_at
  FROM status_updates
 WHERE project_id = sqlc.arg(project_id)::uuid
   AND maintenance_id = ANY(sqlc.arg(maintenance_ids)::uuid[])
 ORDER BY created_at DESC, id DESC;

-- name: ListStatusUpdatesByIncidents :many
SELECT id, project_id, incident_id, maintenance_id, status, body, created_by, created_at
  FROM status_updates
 WHERE project_id = sqlc.arg(project_id)::uuid
   AND incident_id = ANY(sqlc.arg(incident_ids)::uuid[])
 ORDER BY created_at DESC, id DESC;

-- name: ListAllStatusUpdatesForExport :many
SELECT id, project_id, incident_id, maintenance_id, status, body, created_by, created_at
  FROM status_updates
 WHERE project_id = sqlc.arg(project_id)::uuid
 ORDER BY created_at DESC, id DESC;

-- Sondador (app.scope = 'prober'): verifica se há janela de manutenção ativa
-- cobrindo target_id no instante do check.
-- name: HasActiveMaintenanceForTarget :one
SELECT EXISTS (
    SELECT 1
      FROM maintenance_windows mw
      JOIN targets t ON t.project_id = mw.project_id
     WHERE t.id = sqlc.arg(target_id)::uuid
       AND mw.starts_at <= sqlc.arg(at)::timestamptz
       AND mw.ends_at > sqlc.arg(at)::timestamptz
       AND (
           mw.scope = 'all'
           OR EXISTS (
               SELECT 1
                 FROM maintenance_window_targets mwt
                WHERE mwt.maintenance_id = mw.id
                  AND mwt.target_id = t.id
           )
       )
)::bool AS active;

-- Página pública (app.public_slug): manutenções em andamento ou agendadas
-- para os próximos 7 dias que se aplicam a todos os alvos ou a pelo menos um
-- serviço listado na página publicada.
-- name: ListPublicMaintenances :many
SELECT mw.id, mw.title, mw.message, mw.starts_at, mw.ends_at, mw.scope
  FROM maintenance_windows mw
  JOIN status_pages p ON p.project_id = mw.project_id AND p.published
 WHERE p.id = sqlc.arg(page_id)
   AND mw.ends_at > sqlc.arg(now)::timestamptz
   AND mw.starts_at <= sqlc.arg(until)::timestamptz
   AND (
       mw.scope = 'all'
       OR EXISTS (
           SELECT 1
             FROM maintenance_window_targets mwt
             JOIN status_page_items i ON i.target_id = mwt.target_id
            WHERE mwt.maintenance_id = mw.id
              AND i.status_page_id = p.id
       )
   )
 ORDER BY mw.starts_at ASC, mw.id ASC;

-- name: ListPublicMaintenanceTargets :many
SELECT mwt.maintenance_id, i.display_name
  FROM maintenance_window_targets mwt
  JOIN status_page_items i ON i.target_id = mwt.target_id
  JOIN status_pages p ON p.id = i.status_page_id AND p.published
 WHERE i.status_page_id = sqlc.arg(page_id)
   AND mwt.maintenance_id = ANY(sqlc.arg(maintenance_ids)::uuid[])
 ORDER BY mwt.maintenance_id, i.position;

-- name: ListPublicMaintenanceUpdates :many
SELECT su.maintenance_id, su.status, su.body, su.created_at
  FROM status_updates su
  JOIN status_pages p ON p.project_id = su.project_id AND p.published
 WHERE p.id = sqlc.arg(page_id)
   AND su.maintenance_id = ANY(sqlc.arg(maintenance_ids)::uuid[])
 ORDER BY su.created_at DESC, su.id DESC;

-- Atualizações manuais de incidentes dos serviços da página publicada
-- (abertos ou resolvidos dentro da janela de 90 dias).
-- name: ListPublicIncidentUpdates :many
SELECT su.incident_id, i.display_name, x.started_at, x.resolved_at,
       su.status, su.body, su.created_at
  FROM status_updates su
  JOIN incidents x ON x.id = su.incident_id
  JOIN status_page_items i ON i.target_id = x.target_id AND i.status_page_id = sqlc.arg(page_id)
  JOIN status_pages p ON p.id = i.status_page_id AND p.published
 WHERE (x.resolved_at IS NULL OR x.resolved_at >= sqlc.arg(since)::timestamptz)
 ORDER BY x.started_at DESC, x.id DESC, su.created_at DESC, su.id DESC;
