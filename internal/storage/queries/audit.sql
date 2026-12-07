-- Auditoria por projeto (RLS app.project_id). Nunca seleciona ip_hash.
-- name: ListProjectAuditLogs :many
SELECT a.id, a.user_id, a.project_id, a.api_key_id, a.action, a.entity, a.entity_id, a.at,
       COALESCE(u.email::text, '')::text AS actor_email,
       k.name AS api_key_name,
       k.prefix AS api_key_prefix
  FROM audit_log a
  LEFT JOIN users u ON u.id = a.user_id
  LEFT JOIN project_api_keys k ON k.id = a.api_key_id
 WHERE a.project_id = sqlc.arg(project_id)::uuid
   AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action)::text)
   AND (sqlc.narg(entity)::text IS NULL OR a.entity = sqlc.narg(entity)::text)
   AND (
       sqlc.narg(cursor_at)::timestamptz IS NULL
       OR (a.at, a.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid)
   )
 ORDER BY a.at DESC, a.id DESC
 LIMIT sqlc.arg(max_rows)::int;
