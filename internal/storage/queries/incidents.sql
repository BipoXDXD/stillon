-- Detecção (spec §7): estas rodam só sob InProberTx, na MESMA transação do
-- INSERT do check (prober.Scheduler.avaliar).

-- name: EnsureTargetHealth :exec
INSERT INTO target_health (target_id) VALUES ($1) ON CONFLICT DO NOTHING;

-- A trava da linha serializa duas sondas do mesmo alvo gravando ao mesmo
-- tempo: a segunda lê o estado que a primeira gravou.
-- name: LockTargetHealth :one
SELECT target_id, consecutive_failures, consecutive_successes, streak_since,
       last_checked_at
  FROM target_health WHERE target_id = $1 FOR UPDATE;

-- name: SaveTargetHealth :exec
UPDATE target_health
   SET consecutive_failures = $2, consecutive_successes = $3,
       streak_since = $4, last_checked_at = sqlc.arg(last_checked_at)::timestamptz
 WHERE target_id = $1;

-- name: GetOpenIncident :one
SELECT id, target_id, started_at, resolved_at, cause, ack_at, open_notified_at,
       close_notified_at, heartbeat_id, closed_by_resume
  FROM incidents WHERE target_id = sqlc.arg(target_id)::uuid AND resolved_at IS NULL;

-- name: OpenIncident :exec
INSERT INTO incidents (id, target_id, started_at, cause)
VALUES (sqlc.arg(id), sqlc.arg(target_id)::uuid, sqlc.arg(started_at), sqlc.arg(cause));

-- name: ResolveIncident :execrows
UPDATE incidents SET resolved_at = sqlc.arg(resolved_at)::timestamptz
 WHERE id = sqlc.arg(id) AND resolved_at IS NULL;

-- Idempotência no banco (spec §8): a corrida é resolvida pelo Postgres.
-- Quem vê 0 linhas não enfileira.
-- name: MarkOpenNotified :execrows
UPDATE incidents SET open_notified_at = sqlc.arg(now)::timestamptz
 WHERE id = sqlc.arg(id) AND open_notified_at IS NULL;

-- name: MarkCloseNotified :execrows
UPDATE incidents SET close_notified_at = sqlc.arg(now)::timestamptz
 WHERE id = sqlc.arg(id) AND close_notified_at IS NULL;

-- Fan-out (spec §8): canais habilitados E verificados do PROJETO do recurso
-- do incidente. Fallback legado (sai no PR 7, com o NOT NULL): recurso ou
-- canal sem project_id casa por user_id, a regra antiga.
-- Recurso ou canal sem criador (user_id NULL desde a 00055, quando ele
-- exclui a conta) não casa por esse ramo: NULL = NULL não é verdadeiro, e o
-- aviso não sai (fail closed). O ramo é inalcançável desde o backfill da 00044.
--
-- Sem filtro de suspensão, de propósito: a marca de abertura/fechamento
-- avisado já foi gravada antes daqui, e uma suspensão que comitasse entre as
-- duas apagaria o aviso para sempre. A notificação do titular suspenso é
-- gravada e espera pending em ClaimDueNotifications até a reativação.
-- name: ListDeliverableChannelsForIncident :many
SELECT c.id
  FROM incidents i
  LEFT JOIN targets t    ON t.id = i.target_id
  LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
  JOIN notif_channels c
    ON c.project_id = COALESCE(t.project_id, h.project_id)
    OR ((c.project_id IS NULL OR COALESCE(t.project_id, h.project_id) IS NULL)
        AND c.user_id = COALESCE(t.user_id, h.user_id))
 WHERE i.id = sqlc.arg(incident_id) AND c.enabled AND c.verified_at IS NOT NULL
 ORDER BY c.id;

-- name: EnqueueNotification :exec
INSERT INTO notifications (id, incident_id, channel_id, event, next_attempt_at, created_at, target_name)
VALUES (sqlc.arg(id), sqlc.arg(incident_id), sqlc.arg(channel_id), sqlc.arg(event),
        sqlc.arg(now), sqlc.arg(now),
        (SELECT COALESCE(t.name, h.name) FROM incidents i
           LEFT JOIN targets t ON t.id = i.target_id
           LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
          WHERE i.id = sqlc.arg(incident_id)))
ON CONFLICT (incident_id, channel_id, event, seq) DO NOTHING;

-- Reconciliação das métricas do sondador: quantos incidentes estão abertos.
-- name: CountOpenIncidents :one
SELECT count(*) FROM incidents WHERE resolved_at IS NULL;

-- name: ExistingTargetIDs :many
SELECT id FROM targets WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- Histórico (API): rodam sob InProjectTx e filtram pelo project_id do alvo,
-- como as de targets.sql. open NULL lista tudo; true só abertos; false só resolvidos.
-- target_id NULL lista todos os alvos; um id de alvo de outro projeto não
-- casa com nada e devolve a lista vazia.
-- O id é UUIDv7, gerado quando o incidente abre: ordenar por ele é ordenar
-- pela abertura, e o cursor é o último id da página anterior.
-- O JOIN deixa de fora os incidentes de heartbeat, que têm rotas próprias: o
-- painel exige target_id em cada item (spec de heartbeats). t.id, e não
-- i.target_id, porque a coluna agora aceita NULL e a saída aqui nunca é nula.
-- name: ListIncidents :many
SELECT i.id, t.id AS target_id, t.name AS target_name, i.started_at, i.resolved_at, i.cause, i.ack_at
  FROM incidents i
  JOIN targets t ON t.id = i.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
   AND (sqlc.narg(open)::bool IS NULL OR (i.resolved_at IS NULL) = sqlc.narg(open)::bool)
   AND (sqlc.narg(before)::uuid IS NULL OR i.id < sqlc.narg(before)::uuid)
   AND (sqlc.narg(target_id)::uuid IS NULL OR i.target_id = sqlc.narg(target_id)::uuid)
 ORDER BY i.id DESC
 LIMIT sqlc.arg(max_rows)::int;

-- Reconhecer é idempotente: o COALESCE preserva o primeiro ack.
-- name: AckIncident :one
UPDATE incidents i
   SET ack_at = COALESCE(i.ack_at, sqlc.arg(now)::timestamptz)
  FROM targets t
 WHERE t.id = i.target_id AND t.project_id = sqlc.arg(project_id)::uuid AND i.id = sqlc.arg(id)
RETURNING i.id, t.id AS target_id, t.name AS target_name, i.started_at, i.resolved_at, i.cause, i.ack_at;
