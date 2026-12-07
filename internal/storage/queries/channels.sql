-- Canais (spec §8, §5.8). As do dono rodam sob InProjectTx e filtram por
-- project_id; a exceção é a trava da cota do titular do projeto
-- (LockTitularChannels). FindChannelByVerification e ConfirmChannel rodam sob
-- InVerifyTx.

-- Serializa as criações de canal do titular, em todos os projetos dele, para
-- que o limite valha também contra duas requisições simultâneas. Chave
-- advisory: não depende da RLS de users (invisível ao membro no PR 4).
-- name: LockTitularChannels :exec
SELECT pg_advisory_xact_lock(hashtextextended('stillon.channels:' || sqlc.arg(titular_id)::uuid::text, 0));

-- A cota de canais é por projeto (tenancy.Limites.CanaisPorProjeto). Roda
-- no escopo do projeto: a RLS só mostra os canais dele.
-- name: CountProjectChannels :one
SELECT count(*) FROM notif_channels WHERE project_id = sqlc.arg(project_id)::uuid;

-- user_id é quem criou o canal; project_id é NOT NULL e obrigatório no escopo
-- de projeto (a RLS também recusa outro projeto).
-- name: InsertChannel :exec
INSERT INTO notif_channels (id, user_id, kind, config_enc, signing_secret_enc, verified_at,
                            verify_token_hash, verify_expires_at, enabled, created_at,
                            project_id)
VALUES (sqlc.arg(id), NULLIF(sqlc.arg(user_id)::uuid, '00000000-0000-0000-0000-000000000000'::uuid), sqlc.arg(kind), sqlc.arg(config_enc),
        sqlc.narg(signing_secret_enc), sqlc.narg(verified_at),
        sqlc.narg(verify_token_hash), sqlc.narg(verify_expires_at),
        true, sqlc.arg(created_at), sqlc.arg(project_id)::uuid);

-- Sem paginação: a listagem traz os canais do projeto, que nunca passam do
-- limite pequeno por projeto (tenancy.Limites.CanaisPorProjeto).
-- name: ListChannels :many
SELECT c.id, c.kind, c.config_enc, c.verified_at, c.verify_expires_at, c.enabled, c.created_at,
       c.route_scope, c.route_events,
       h.last_success_at, h.last_failure_at, h.last_error
  FROM notif_channels c
  LEFT JOIN channel_health h ON h.channel_id = c.id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
 ORDER BY c.id DESC;

-- Um canal no formato da listagem (ListChannels), para a resposta do PATCH
-- /channels/{id}.
-- name: GetChannelView :one
SELECT c.id, c.kind, c.config_enc, c.verified_at, c.verify_expires_at, c.enabled, c.created_at,
       c.route_scope, c.route_events,
       h.last_success_at, h.last_failure_at, h.last_error
  FROM notif_channels c
  LEFT JOIN channel_health h ON h.channel_id = c.id
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.id = sqlc.arg(id);

-- Pausar e retomar. O despacho lê enabled na hora do envio
-- (semEnvio): pausado, o aviso é cancelado, e retomar não o reenvia. Gravar o
-- valor que já está afeta a linha do mesmo jeito: a rota é idempotente.
-- name: SetChannelEnabled :execrows
UPDATE notif_channels SET enabled = sqlc.arg(enabled)
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: GetChannel :one
SELECT id, user_id, kind, config_enc, verified_at, verify_token_hash,
       verify_expires_at, enabled, created_at, project_id, signing_secret_enc,
       route_scope, route_events
  FROM notif_channels WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: DeleteChannel :execrows
DELETE FROM notif_channels WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- Reenvio: troca o token. O antigo deixa de casar com qualquer linha.
-- name: RenewVerification :execrows
UPDATE notif_channels
   SET verify_token_hash = sqlc.arg(token_hash), verify_expires_at = sqlc.arg(expires_at)::timestamptz
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id)
   AND kind = 'email' AND verified_at IS NULL;

-- name: FindChannelByVerification :one
SELECT id, verified_at, verify_expires_at FROM notif_channels
 WHERE verify_token_hash = sqlc.arg(token_hash);

-- Idempotente: confirmar de novo um canal já verificado não muda nada e
-- afeta a linha, então o segundo clique também vê sucesso. Token vencido e
-- ainda não usado não afeta nada.
-- name: ConfirmChannel :execrows
UPDATE notif_channels
   SET verified_at = COALESCE(verified_at, sqlc.arg(now)::timestamptz)
 WHERE verify_token_hash = sqlc.arg(token_hash)
   AND (verified_at IS NOT NULL OR verify_expires_at > sqlc.arg(now)::timestamptz);

-- Conferência da MASTER_KEY na subida (notify.CheckMasterKey), sob
-- InProberTx: os selos mais recentes de qualquer dono, só para tentar abrir.
-- name: LatestChannelSeals :many
SELECT id, config_enc FROM notif_channels ORDER BY created_at DESC, id DESC LIMIT $1;

-- Membro removido (ou que sai) do projeto: os canais de e-mail que ele criou
-- ali param de avisar, porque o endereço é dele (decisão 5 do 2b). Os de
-- outros tipos e os de outros projetos ficam como estão. O ::uuid mantém o
-- parâmetro uuid.UUID com a coluna anulável (00055); NULL nunca casa.
-- name: DisableEmailChannelsCreatedBy :execrows
UPDATE notif_channels SET enabled = false
 WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id)::uuid
   AND kind = 'email' AND enabled;

-- Roteamento de canais (PATCH /channels/{id}/routing e leitura em lote na
-- listagem). Todas rodam sob InProjectScopeTx e filtram por project_id.
-- name: ListProjectChannelTags :many
SELECT t.channel_id, t.tag
  FROM notif_channel_tags t
  JOIN notif_channels c ON c.id = t.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
 ORDER BY t.channel_id, t.tag;

-- name: ListProjectChannelTargets :many
SELECT t.channel_id, t.target_id
  FROM notif_channel_targets t
  JOIN notif_channels c ON c.id = t.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
 ORDER BY t.channel_id, t.target_id;

-- name: ListProjectChannelHeartbeats :many
SELECT h.channel_id, h.heartbeat_id
  FROM notif_channel_heartbeats h
  JOIN notif_channels c ON c.id = h.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
 ORDER BY h.channel_id, h.heartbeat_id;

-- name: ListChannelTags :many
SELECT t.tag
  FROM notif_channel_tags t
  JOIN notif_channels c ON c.id = t.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND t.channel_id = sqlc.arg(channel_id)
 ORDER BY t.tag;

-- name: ListChannelTargets :many
SELECT t.target_id
  FROM notif_channel_targets t
  JOIN notif_channels c ON c.id = t.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND t.channel_id = sqlc.arg(channel_id)
 ORDER BY t.target_id;

-- name: ListChannelHeartbeats :many
SELECT h.heartbeat_id
  FROM notif_channel_heartbeats h
  JOIN notif_channels c ON c.id = h.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND h.channel_id = sqlc.arg(channel_id)
 ORDER BY h.heartbeat_id;

-- name: UpdateChannelRouting :execrows
UPDATE notif_channels
   SET route_scope = sqlc.arg(route_scope),
       route_events = sqlc.arg(route_events)::text[]
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: DeleteChannelTags :exec
DELETE FROM notif_channel_tags t
 USING notif_channels c
 WHERE c.id = t.channel_id AND c.project_id = sqlc.arg(project_id)::uuid AND t.channel_id = sqlc.arg(channel_id);

-- name: InsertChannelTags :exec
INSERT INTO notif_channel_tags (channel_id, tag)
SELECT c.id, unnest(sqlc.arg(tags)::text[])
  FROM notif_channels c
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.id = sqlc.arg(channel_id);

-- name: DeleteChannelTargets :exec
DELETE FROM notif_channel_targets t
 USING notif_channels c
 WHERE c.id = t.channel_id AND c.project_id = sqlc.arg(project_id)::uuid AND t.channel_id = sqlc.arg(channel_id);

-- name: InsertChannelTargets :exec
INSERT INTO notif_channel_targets (channel_id, target_id)
SELECT c.id, t.id
  FROM notif_channels c
  JOIN targets t ON t.project_id = c.project_id AND t.id = ANY(sqlc.arg(target_ids)::uuid[])
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.id = sqlc.arg(channel_id);

-- name: DeleteChannelHeartbeats :exec
DELETE FROM notif_channel_heartbeats h
 USING notif_channels c
 WHERE c.id = h.channel_id AND c.project_id = sqlc.arg(project_id)::uuid AND h.channel_id = sqlc.arg(channel_id);

-- name: InsertChannelHeartbeats :exec
INSERT INTO notif_channel_heartbeats (channel_id, heartbeat_id)
SELECT c.id, hb.id
  FROM notif_channels c
  JOIN heartbeats hb ON hb.project_id = c.project_id AND hb.id = ANY(sqlc.arg(heartbeat_ids)::uuid[])
 WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.id = sqlc.arg(channel_id);

-- name: OwnHeartbeatIDs :many
SELECT id FROM heartbeats
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = ANY(sqlc.arg(ids)::uuid[]);
