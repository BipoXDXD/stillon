-- Vinculação com o Discord (00057). As tentativas de OAuth rodam no escopo do
-- dono (storage.InUserTx) ou no do callback (storage.InDiscordCallbackTx, que
-- acha o dono pela prova dupla e liga o escopo dele). Toda query que parte de
-- um usuário filtra também por user_id: o WHERE e a RLS são duas barreiras.

-- name: DiscordAttemptInsert :exec
INSERT INTO discord_oauth_attempts (id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(family_id), sqlc.arg(state_hash), sqlc.arg(browser_hash),
        sqlc.arg(expires_at), sqlc.arg(created_at));

-- Um início novo vence as tentativas abertas da mesma família (expires_at =
-- now, sem consumo nem result): só o callback da última vincula, e a aba
-- anterior lê expired, não cancelled, que é a recusa no Discord.
-- name: DiscordAttemptExpireOpenForFamily :execrows
UPDATE discord_oauth_attempts SET expires_at = sqlc.arg(now)::timestamptz
 WHERE user_id = sqlc.arg(user_id) AND family_id = sqlc.arg(family_id)
   AND consumed_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz;

-- name: DiscordAttemptCancelOpenForUser :execrows
UPDATE discord_oauth_attempts SET consumed_at = sqlc.arg(now)::timestamptz, result = 'cancelled'
 WHERE user_id = sqlc.arg(user_id) AND consumed_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz;

-- O dono da tentativa, lido SEM trava, como SessionUserByHash: serve só para
-- saber qual trava de usuário pegar antes da reserva. A política do callback
-- só deixa ver a linha em que os dois hashes batem.
-- name: DiscordAttemptOwnerByHashes :one
SELECT user_id FROM discord_oauth_attempts
 WHERE state_hash = sqlc.arg(state_hash) AND browser_hash = sqlc.arg(browser_hash);

-- Consumo único: a segunda reserva da mesma prova não acha linha aberta.
-- name: DiscordAttemptReserve :one
UPDATE discord_oauth_attempts SET consumed_at = sqlc.arg(now)::timestamptz
 WHERE state_hash = sqlc.arg(state_hash) AND browser_hash = sqlc.arg(browser_hash)
   AND user_id = sqlc.arg(owner) AND consumed_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz
RETURNING id, user_id, family_id, expires_at;

-- name: DiscordAttemptCancelByProof :execrows
UPDATE discord_oauth_attempts SET consumed_at = sqlc.arg(now)::timestamptz, result = 'cancelled'
 WHERE state_hash = sqlc.arg(state_hash) AND browser_hash = sqlc.arg(browser_hash)
   AND user_id = sqlc.arg(owner) AND consumed_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz;

-- name: DiscordAttemptMarkLinked :execrows
UPDATE discord_oauth_attempts SET result = 'linked'
 WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
   AND consumed_at IS NOT NULL AND result IS NULL;

-- A última tentativa encerrada (consumida ou vencida): uma aberta ainda no
-- prazo não apaga o desfecho da anterior.
-- name: DiscordAttemptLatestClosedForUser :one
SELECT expires_at, consumed_at, result FROM discord_oauth_attempts
 WHERE user_id = sqlc.arg(user_id)
   AND (consumed_at IS NOT NULL OR expires_at <= sqlc.arg(now)::timestamptz)
 ORDER BY created_at DESC, id DESC
 LIMIT 1;

-- Sem alvo no ON CONFLICT: DO UPDATE sob RLS vira erro de política quando a
-- linha em conflito é de outra conta (invisível), e DO NOTHING devolve zero
-- linhas tanto para o DiscordID alheio quanto para o segundo vínculo da conta.
-- name: DiscordLinkInsert :execrows
INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(discord_id), sqlc.arg(user_id), sqlc.arg(display_name), sqlc.arg(guild_id),
        sqlc.arg(role_id), sqlc.arg(desired), sqlc.arg(created_at), sqlc.arg(updated_at))
ON CONFLICT DO NOTHING;

-- name: DiscordLinkByUser :one
SELECT id, discord_id, user_id, display_name, guild_id, role_id, desired, observed, confirmed_at,
       next_attempt_at, last_failure, paused_at, attempts, created_at, updated_at
  FROM discord_links WHERE user_id = sqlc.arg(user_id);
