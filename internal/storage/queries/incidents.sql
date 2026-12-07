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

-- Fan-out (spec §8): canais habilitados, verificados, inscritos no evento e
-- cuja regra de roteamento (todos os monitores ou filtro OR por tags, alvos e
-- heartbeats) casa com o recurso do incidente.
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
 WHERE i.id = sqlc.arg(incident_id)
   AND c.enabled
   AND c.verified_at IS NOT NULL
   AND sqlc.arg(event)::text = ANY(c.route_events)
   AND (
       c.route_scope = 'all'
       OR (
           c.route_scope = 'filtered'
           AND (
               (i.target_id IS NOT NULL AND (
                   EXISTS (
                       SELECT 1 FROM notif_channel_targets nct
                        WHERE nct.channel_id = c.id AND nct.target_id = i.target_id
                   )
                   OR EXISTS (
                       SELECT 1 FROM notif_channel_tags nctag
                         JOIN target_tags tt ON tt.tag = nctag.tag
                        WHERE nctag.channel_id = c.id AND tt.target_id = i.target_id
                   )
               ))
               OR (i.heartbeat_id IS NOT NULL AND (
                   EXISTS (
                       SELECT 1 FROM notif_channel_heartbeats nch
                        WHERE nch.channel_id = c.id AND nch.heartbeat_id = i.heartbeat_id
                   )
                   OR EXISTS (
                       SELECT 1 FROM notif_channel_tags nctag
                         JOIN heartbeat_tags ht ON ht.tag = nctag.tag
                        WHERE nctag.channel_id = c.id AND ht.heartbeat_id = i.heartbeat_id
                   )
               ))
           )
       )
   )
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
