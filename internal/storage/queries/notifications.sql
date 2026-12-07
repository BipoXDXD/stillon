-- Dispatcher (spec §8). Rodam só sob InProberTx.

-- Reivindicação com lease, no mesmo molde de ClaimDueTargets: o UPDATE
-- empurra next_attempt_at para lease_until e conta a tentativa na mesma
-- instrução que trava as linhas, e o commit acontece antes do envio. A
-- CTE devolve, na mesma ida ao banco, tudo o que o envio precisa.
--
-- O lote fica numa CTE MATERIALIZED pelo mesmo motivo de ClaimDueTargets.
-- name: ClaimDueNotifications :many
WITH lote AS MATERIALIZED (
    SELECT n.id FROM notifications n
      JOIN notif_channels c ON c.id = n.channel_id
      JOIN incidents i ON i.id = n.incident_id
      LEFT JOIN targets t ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE n.status = 'pending' AND n.next_attempt_at <= sqlc.arg(now)::timestamptz
       -- Piso de rollback: uma versão futura grava aviso de
       -- certificado sem incidente. Contá-lo aqui o faria sumir no JOIN com
       -- incidents e somar tentativas até fechar como failed sem ter saído.
       -- O filtro sai quando o JOIN com incidents virar LEFT JOIN.
       AND n.incident_id IS NOT NULL
       -- Piso de rollback: tipo de canal ou evento que este
       -- binário não sabe entregar fica pending, sem gastar tentativa. As
       -- listas vêm de notify.kindsConhecidos e notify.eventosConhecidos.
       AND c.kind = ANY(sqlc.arg(kinds)::text[])
       AND n.event = ANY(sqlc.arg(events)::text[])
       -- Titular suspenso: fica pending, sem gastar tentativa, até a
       -- suspensão sair.
       AND NOT projeto_suspenso(COALESCE(t.project_id, h.project_id))
     ORDER BY n.next_attempt_at
     LIMIT sqlc.arg(max_rows)::int
       FOR UPDATE OF n SKIP LOCKED
), claimed AS (
    UPDATE notifications n
       SET next_attempt_at = sqlc.arg(lease_until)::timestamptz, attempts = n.attempts + 1
     WHERE n.id IN (SELECT id FROM lote)
    RETURNING n.id, n.incident_id, n.channel_id, n.event, n.attempts, n.created_at, n.target_name,
              n.xmin::text AS lease_token
)
SELECT cl.id, cl.event, cl.attempts, cl.created_at, cl.lease_token::text AS lease_token,
       c.id AS channel_id, c.user_id, c.project_id, c.kind, c.config_enc, c.signing_secret_enc,
       c.enabled, c.verified_at,
       i.id AS incident_id, i.started_at, i.resolved_at, i.ack_at, i.cause, i.closed_by_resume,
       COALESCE(cl.target_name, t.name, h.name)::text AS target_name,
       COALESCE(t.enabled, h.enabled)::bool AS target_enabled
  FROM claimed cl
  JOIN notif_channels c ON c.id = cl.channel_id
  JOIN incidents i ON i.id = cl.incident_id
  LEFT JOIN targets t ON t.id = i.target_id
  LEFT JOIN heartbeats h ON h.id = i.heartbeat_id;

-- As três gravações de desfecho abaixo só valem para o dono da
-- reivindicação: lease_token é o xmin da versão da linha que
-- ClaimDueNotifications gravou, e qualquer gravação seguinte (outra
-- reivindicação, o desfecho do dono novo) o troca por um xid maior, que não
-- se repete. Zero linhas quer dizer que o lease venceu e outro dispatcher é o
-- dono agora, ou que a notificação sumiu com o canal (ON DELETE CASCADE).
-- Nem attempts nem next_attempt_at servem de cerca: o 429 do dono novo
-- devolve a tentativa, e o "agora" dele pode ser o lease_until antigo.
-- name: MarkNotificationSent :execrows
UPDATE notifications SET status = 'sent', sent_at = sqlc.arg(now)::timestamptz, last_error = NULL
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;

-- refund devolve a tentativa que a reivindicação contou: um 429 é o
-- provedor pedindo espera, não uma falha do envio (caso típico: um apagão em massa).
-- name: RetryNotification :execrows
UPDATE notifications
   SET next_attempt_at = sqlc.arg(next_attempt_at), last_error = sqlc.narg(last_error),
       attempts = attempts - CASE WHEN sqlc.arg(refund)::bool THEN 1 ELSE 0 END
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;

-- status é 'failed' ou 'cancelled'.
-- name: CloseNotification :execrows
UPDATE notifications SET status = sqlc.arg(status), last_error = sqlc.narg(last_error)
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;

-- Falha definitiva vai para a trilha de auditoria (spec §8), sob InProberTx.
-- name: InsertAudit :exec
INSERT INTO audit_log (id, user_id, project_id, action, entity, entity_id, at)
VALUES (sqlc.arg(id), sqlc.narg(user_id), sqlc.narg(project_id), sqlc.arg(action), sqlc.narg(entity), sqlc.narg(entity_id), sqlc.arg(at));

-- Saúde do canal: o último sucesso e a última falha definitiva.
-- name: MarkChannelSuccess :exec
INSERT INTO channel_health (channel_id, last_success_at) VALUES (sqlc.arg(channel_id), sqlc.arg(now)::timestamptz)
ON CONFLICT (channel_id) DO UPDATE SET last_success_at = EXCLUDED.last_success_at;

-- name: MarkChannelFailure :exec
INSERT INTO channel_health (channel_id, last_failure_at, last_error)
VALUES (sqlc.arg(channel_id), sqlc.arg(now)::timestamptz, sqlc.arg(last_error))
ON CONFLICT (channel_id) DO UPDATE
   SET last_failure_at = EXCLUDED.last_failure_at, last_error = EXCLUDED.last_error;

-- Lembretes de incidente aberto (migration 00012). Rodam só sob InProberTx.
-- Um par (incidente, canal) é candidato enquanto o incidente segue aberto,
-- sem ack e com a abertura avisada, o alvo ou o heartbeat não está pausado
-- (sem sonda ou avaliação, o incidente dele não fecha) e o canal está habilitado e verificado agora.
-- Só pares que já receberam a abertura entram: o fan-out continua
-- acontecendo só na transição. base_at é o enfileiramento do aviso mais
-- recente entre abertura e lembretes; last_seq, o maior seq de lembrete
-- (0 sem lembrete). A paginação é por chave, e quem chama segue até a
-- página vir menor que max_rows.
-- name: ListReminderCandidates :many
SELECT n.incident_id, n.channel_id, c.kind, i.started_at,
       max(n.seq)::int AS last_seq,
       max(n.created_at)::timestamptz AS base_at
  FROM notifications n
  JOIN incidents i ON i.id = n.incident_id
  LEFT JOIN targets t ON t.id = i.target_id
  LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
  JOIN notif_channels c ON c.id = n.channel_id
 WHERE n.event IN ('opened', 'reminder')
   AND i.resolved_at IS NULL AND i.ack_at IS NULL AND i.open_notified_at IS NOT NULL
   AND COALESCE(t.enabled, h.enabled)
   AND NOT projeto_suspenso(COALESCE(t.project_id, h.project_id))
   AND c.enabled AND c.verified_at IS NOT NULL
   AND (n.incident_id, n.channel_id) > (sqlc.arg(after_incident)::uuid, sqlc.arg(after_channel)::uuid)
 GROUP BY n.incident_id, n.channel_id, c.kind, i.started_at
 ORDER BY n.incident_id, n.channel_id
 LIMIT sqlc.arg(max_rows)::int;

-- O UNIQUE (incident_id, channel_id, event, seq) faz de dois sondadores que
-- calculam o mesmo lembrete uma inserção só.
-- name: EnqueueReminder :execrows
INSERT INTO notifications (id, incident_id, channel_id, event, seq, next_attempt_at, created_at, target_name)
VALUES (sqlc.arg(id), sqlc.arg(incident_id), sqlc.arg(channel_id), 'reminder', sqlc.arg(seq),
        sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz,
        (SELECT COALESCE(t.name, h.name) FROM incidents i
           LEFT JOIN targets t ON t.id = i.target_id
           LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
          WHERE i.id = sqlc.arg(incident_id)))
ON CONFLICT (incident_id, channel_id, event, seq) DO NOTHING;

-- Canais entregáveis para avisos de certificado TLS prestes a vencer: roda sob
-- InProberTx e respeita route_events ('tls_expiring') e route_scope (lógica
-- OR entre alvos e tags).
-- name: ListDeliverableChannelsForTLS :many
SELECT c.id
  FROM targets t
  JOIN notif_channels c ON c.project_id = t.project_id
 WHERE t.id = sqlc.arg(target_id)::uuid
   AND c.enabled
   AND c.verified_at IS NOT NULL
   AND 'tls_expiring' = ANY(c.route_events)
   AND (
       c.route_scope = 'all'
       OR (
           c.route_scope = 'filtered'
           AND (
               EXISTS (
                   SELECT 1 FROM notif_channel_targets nct
                    WHERE nct.channel_id = c.id AND nct.target_id = t.id
               )
               OR EXISTS (
                   SELECT 1 FROM notif_channel_tags nctag
                     JOIN target_tags tt ON tt.tag = nctag.tag
                    WHERE nctag.channel_id = c.id AND tt.target_id = t.id
               )
           )
       )
   )
 ORDER BY c.id;

-- Histórico de entregas do canal (GET /projects/{projectID}/channels/{id}/deliveries).
-- Roda sob InProjectScopeTx e filtra por project_id além da RLS.
-- name: GetChannelDeliveryCursor :one
SELECT n.created_at
  FROM notifications n
  JOIN notif_channels c ON c.id = n.channel_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
   AND n.channel_id = sqlc.arg(channel_id)::uuid
   AND n.id = sqlc.arg(id)::uuid;

-- name: ListChannelDeliveries :many
SELECT n.id, n.incident_id,
       COALESCE(n.target_name, t.name, h.name, '')::text AS target_name,
       n.event, n.status, n.attempts, n.last_error, n.created_at, n.sent_at
  FROM notifications n
  JOIN notif_channels c ON c.id = n.channel_id
  LEFT JOIN incidents i ON i.id = n.incident_id
  LEFT JOIN targets t ON t.id = i.target_id
  LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
 WHERE c.project_id = sqlc.arg(project_id)::uuid
   AND n.channel_id = sqlc.arg(channel_id)::uuid
   AND (sqlc.narg(status)::text IS NULL OR n.status = sqlc.narg(status)::text)
   AND (sqlc.narg(event)::text IS NULL OR n.event = sqlc.narg(event)::text)
   AND (
       sqlc.narg(before_created_at)::timestamptz IS NULL
       OR (n.created_at, n.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)::uuid)
   )
 ORDER BY n.created_at DESC, n.id DESC
 LIMIT sqlc.arg(max_rows)::int;
