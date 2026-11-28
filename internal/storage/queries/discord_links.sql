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
-- O vínculo nasce agendado para agora: o worker concede o cargo na rodada
-- seguinte, sem esperar um clique em Verificar participação.
-- name: DiscordLinkInsert :execrows
INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, next_attempt_at,
                           created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(discord_id), sqlc.arg(user_id), sqlc.arg(display_name), sqlc.arg(guild_id),
        sqlc.arg(role_id), sqlc.arg(desired), sqlc.arg(created_at)::timestamptz, sqlc.arg(created_at), sqlc.arg(updated_at))
ON CONFLICT DO NOTHING;

-- name: DiscordLinkByUser :one
SELECT id, discord_id, user_id, display_name, guild_id, role_id, desired, observed, confirmed_at,
       next_attempt_at, last_failure, paused_at, attempts, created_at, updated_at
  FROM discord_links WHERE user_id = sqlc.arg(user_id);

-- A exportação da conta (escopo do dono): só o que é dado pessoal dela. O
-- servidor, o cargo, a falha e o contador ficam de fora.
-- name: DiscordLinkForExport :one
SELECT discord_id, display_name, desired, confirmed_at, created_at
  FROM discord_links WHERE user_id = sqlc.arg(user_id);

-- Verificar participação (escopo do dono). Só agenda o que não tem trabalho:
-- uma linha sem prazo e sem pausa vai para agora; uma pausada só retoma
-- depois de 15 min da pausa e do prazo guardado, com orçamento novo. Trabalho
-- ativo não muda: o clique não antecipa backoff nem Retry-After. Ao agendar,
-- o observado de quem quer o cargo volta a unknown (role_pending): a resposta
-- do clique não anuncia o cargo antes da próxima leitura.
-- name: DiscordLinkCheck :execrows
UPDATE discord_links
   SET next_attempt_at = sqlc.arg(now)::timestamptz,
       observed = CASE WHEN desired = 'present' THEN 'unknown' ELSE observed END,
       attempts = CASE WHEN paused_at IS NULL THEN attempts ELSE 0 END,
       paused_at = NULL,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE user_id = sqlc.arg(user_id)
   AND ((paused_at IS NULL AND next_attempt_at IS NULL)
        OR (paused_at IS NOT NULL
            AND paused_at + interval '15 minutes' <= sqlc.arg(now)::timestamptz
            AND COALESCE(next_attempt_at, sqlc.arg(now)::timestamptz) <= sqlc.arg(now)::timestamptz));

-- Desvincular (escopo do dono): absent, sem pausa nem contador, e a remoção
-- agendada sem antecipar um prazo já informado (GREATEST ignora o NULL).
-- Repetir não acha linha present e não muda nada.
-- name: DiscordLinkUnlink :one
UPDATE discord_links
   SET desired = 'absent', paused_at = NULL, attempts = 0,
       next_attempt_at = GREATEST(next_attempt_at, sqlc.arg(now)::timestamptz),
       updated_at = sqlc.arg(now)::timestamptz
 WHERE user_id = sqlc.arg(user_id) AND desired = 'present'
RETURNING id;

-- Worker (storage.InDiscordWorkerTx). O lote: vencidas e não pausadas, na
-- ordem do prazo. Sem índice de fila: a tabela tem uma linha por conta
-- vinculada, e as rodadas não se sobrepõem.
-- name: DiscordLinkDue :many
SELECT id, user_id, discord_id, guild_id, role_id, desired, observed, attempts
  FROM discord_links
 WHERE next_attempt_at <= sqlc.arg(now)::timestamptz AND paused_at IS NULL
 ORDER BY next_attempt_at, id
 LIMIT sqlc.arg(max_rows);

-- O membro fora do servidor ou na triagem: nada agendado até a próxima
-- verificação explícita. confirmed_at fica com a última confirmação. Toda
-- gravação do worker é condicional ao desired lido: um desvínculo durante a
-- chamada faz a escrita afetar 0 linhas.
-- name: DiscordLinkMarkAwaiting :execrows
UPDATE discord_links
   SET observed = sqlc.arg(observed), next_attempt_at = NULL, attempts = 0, last_failure = NULL,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE id = sqlc.arg(id) AND desired = sqlc.arg(desired);

-- Cargo confirmado pela releitura: zera a agenda, o contador e o erro.
-- name: DiscordLinkConfirm :execrows
UPDATE discord_links
   SET observed = 'present', confirmed_at = sqlc.arg(now)::timestamptz, next_attempt_at = NULL,
       attempts = 0, last_failure = NULL, updated_at = sqlc.arg(now)::timestamptz
 WHERE id = sqlc.arg(id) AND desired = 'present';

-- name: DiscordLinkRecordFailure :execrows
UPDATE discord_links
   SET attempts = sqlc.arg(attempts), next_attempt_at = sqlc.arg(next_attempt_at)::timestamptz,
       last_failure = sqlc.arg(last_failure), paused_at = sqlc.narg(paused_at)::timestamptz,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE id = sqlc.arg(id) AND desired = sqlc.arg(desired);

-- A remoção confirmada apaga a linha; só a de desired absent.
-- name: DiscordLinkDeleteRemoved :execrows
DELETE FROM discord_links WHERE id = sqlc.arg(id) AND desired = 'absent';

-- Limpeza das tentativas, consumidas ou não, vencidas antes do corte.
-- name: DiscordAttemptDeleteExpired :execrows
DELETE FROM discord_oauth_attempts WHERE expires_at < sqlc.arg(cutoff)::timestamptz;
