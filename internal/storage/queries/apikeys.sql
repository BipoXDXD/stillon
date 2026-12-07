-- API Keys por projeto. CRUD roda sob storage.InProjectTx (somente owner);
-- autenticação e last_used_at rodam sob storage.InAPIKeyAuthTx (app.scope = 'apikey_auth').

-- Os nomes dizem "ChaveProjeto", não "APIKey": o gosec lê as constantes geradas como credencial embutida, G101.
-- name: LockChavesProjeto :exec
SELECT pg_advisory_xact_lock(hashtextextended('stillon.apikeys:' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CountChavesProjetoAtivas :one
SELECT count(*) FROM project_api_keys
 WHERE project_id = sqlc.arg(project_id)::uuid AND revoked_at IS NULL;

-- name: InsertChaveProjeto :one
INSERT INTO project_api_keys (id, project_id, name, prefix, key_hash, scope, created_by, created_at)
VALUES (sqlc.arg(id), sqlc.arg(project_id)::uuid, sqlc.arg(name), sqlc.arg(prefix),
        sqlc.arg(key_hash), sqlc.arg(scope),
        NULLIF(sqlc.arg(created_by)::uuid, '00000000-0000-0000-0000-000000000000'::uuid),
        sqlc.arg(created_at))
RETURNING id, project_id, name, prefix, scope, created_by, last_used_at, revoked_at, created_at;

-- name: ListChavesProjeto :many
SELECT id, project_id, name, prefix, scope, created_by, last_used_at, revoked_at, created_at
  FROM project_api_keys
 WHERE project_id = sqlc.arg(project_id)::uuid AND revoked_at IS NULL
 ORDER BY created_at DESC, id DESC;

-- Exportação LGPD: inclui ativas e revogadas; nunca seleciona key_hash.
-- name: ListTodasChavesProjeto :many
SELECT id, project_id, name, prefix, scope, created_by, last_used_at, revoked_at, created_at
  FROM project_api_keys
 WHERE project_id = sqlc.arg(project_id)::uuid
 ORDER BY created_at DESC, id DESC;

-- name: RevokeChaveProjeto :execrows
UPDATE project_api_keys
   SET revoked_at = sqlc.arg(now)::timestamptz
 WHERE project_id = sqlc.arg(project_id)::uuid
   AND id = sqlc.arg(id)
   AND revoked_at IS NULL;

-- name: AutenticarChaveProjeto :one
SELECT k.id, k.project_id, k.scope,
       (t.email_verified_at IS NOT NULL)::boolean AS email_verified
  FROM project_api_keys k
  JOIN projects p ON p.id = k.project_id
  JOIN users t ON t.id = p.titular_id
 WHERE k.key_hash = sqlc.arg(key_hash)
   AND k.revoked_at IS NULL
   AND t.suspended_at IS NULL;

-- name: MarcarUsoChaveProjeto :exec
UPDATE project_api_keys
   SET last_used_at = sqlc.arg(now)::timestamptz
 WHERE key_hash = sqlc.arg(key_hash)
   AND revoked_at IS NULL
   AND (last_used_at IS NULL OR last_used_at < sqlc.arg(now)::timestamptz);
