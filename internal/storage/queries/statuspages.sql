-- Status page (spec §10): as do dono rodam sob InProjectTx e filtram por
-- project_id; as públicas, sob InPublicTx (somente leitura, escopo do slug);
-- inscrições e confirmações rodam sob InPublicSubscribeTx / InSubscriberTokenTx.

-- name: GetStatusPage :one
SELECT id, user_id, slug, title, published, allow_subscriptions, created_at, project_id FROM status_pages
 WHERE project_id = sqlc.arg(project_id)::uuid;

-- A trava do PATCH: sem ela, dois PATCH simultâneos leem a mesma versão, e
-- o segundo regrava os campos que o primeiro mudou.
-- name: LockStatusPage :one
SELECT id FROM status_pages WHERE project_id = sqlc.arg(project_id)::uuid FOR UPDATE;

-- user_id é quem criou a página; project_id é NOT NULL e obrigatório no
-- escopo de projeto (a RLS também recusa outro projeto).
-- name: InsertStatusPage :exec
INSERT INTO status_pages (id, user_id, slug, title, published, allow_subscriptions, created_at, project_id)
VALUES (sqlc.arg(id), NULLIF(sqlc.arg(user_id)::uuid, '00000000-0000-0000-0000-000000000000'::uuid),
        sqlc.arg(slug), sqlc.arg(title), sqlc.arg(published), sqlc.arg(allow_subscriptions),
        sqlc.arg(created_at), sqlc.arg(project_id)::uuid);

-- name: UpdateStatusPage :execrows
UPDATE status_pages
   SET slug = sqlc.arg(slug),
       title = sqlc.arg(title),
       published = sqlc.arg(published),
       allow_subscriptions = sqlc.arg(allow_subscriptions)
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- Os itens são trocados inteiros a cada escrita: apagar e reinserir, na
-- mesma transação.
-- name: DeleteStatusPageItems :exec
DELETE FROM status_page_items i
 USING status_pages p
 WHERE p.id = i.status_page_id AND p.project_id = sqlc.arg(project_id)::uuid AND p.id = sqlc.arg(page_id);

-- name: InsertStatusPageItem :exec
INSERT INTO status_page_items (status_page_id, target_id, display_name, group_name, position)
VALUES ($1, $2, $3, $4, $5);

-- name: ListStatusPageItems :many
SELECT i.target_id, i.display_name, i.group_name, i.position
  FROM status_page_items i
  JOIN status_pages p ON p.id = i.status_page_id
 WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.id = sqlc.arg(page_id)
 ORDER BY i.position;

-- name: CountActiveStatusPageSubscribersByProject :one
SELECT count(*)
  FROM status_page_subscribers s
  JOIN status_pages p ON p.id = s.status_page_id
 WHERE p.project_id = sqlc.arg(project_id)::uuid
   AND p.id = sqlc.arg(page_id)
   AND s.confirmed_at IS NOT NULL;

-- Os alvos do projeto entre os ids pedidos: a validação dos itens diz qual id
-- não é dele (de outro projeto, mesmo do mesmo usuário, também não é).
-- name: OwnTargetIDs :many
-- FOR KEY SHARE segura os alvos até o fim da transação que grava os itens:
-- sem ela, um alvo apagado entre esta conferência e o INSERT do item faz a FK
-- recusar (23503), e o pedido vira 500 em vez de erro do item. Uma remoção que
-- começa depois espera esta transação; uma já em curso termina antes da
-- conferência, e o alvo sai do resultado.
SELECT id FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = ANY(sqlc.arg(ids)::uuid[])
FOR KEY SHARE;

-- Públicas. Nenhuma devolve URL, headers, user_id nem status code: a
-- projeção só tem o que a spec §5.6 permite expor.

-- As leituras públicas abaixo recebem o id da página e conferem, cada uma, que
-- ela está publicada. A RLS de InPublicTx já limita o escopo à página
-- publicada do slug; o JOIN com status_pages repete a regra no SQL, para que
-- ela não dependa só da política (defesa em profundidade).
-- name: GetPublicPage :one
SELECT id, title, allow_subscriptions FROM status_pages
 WHERE slug = sqlc.arg(slug) AND published AND NOT projeto_suspenso(project_id);

-- O estado atual é o do check mais recente. interval_sec e enabled servem só
-- para decidir se esse check ainda é recente; não saem na página. Alvo sem
-- check nenhum volta com last_status '' e last_checked_at na época Unix.
-- name: ListPublicItems :many
SELECT i.target_id, i.display_name, i.group_name, t.enabled, t.interval_sec,
       coalesce(lc.status, '')::text AS last_status,
       coalesce(lc.checked_at, 'epoch'::timestamptz)::timestamptz AS last_checked_at
  FROM status_page_items i
  JOIN status_pages p ON p.id = i.status_page_id AND p.published
  JOIN targets t ON t.id = i.target_id
  LEFT JOIN LATERAL (
       SELECT c.status, c.checked_at FROM checks c
        WHERE c.target_id = i.target_id
        ORDER BY c.checked_at DESC LIMIT 1) lc ON true
 WHERE i.status_page_id = sqlc.arg(page_id)
 ORDER BY i.position;

-- A marca d'água da página: a hora mais recente já consolidada entre os alvos
-- dela, ANTES de before (a hora corrente), como LatestUserRollupBucket. Sem
-- rollup, a época Unix.
-- name: LatestPageRollupBucket :one
SELECT coalesce(max(r.bucket), 'epoch'::timestamptz)::timestamptz
  FROM status_page_items i
  JOIN status_pages p ON p.id = i.status_page_id AND p.published
  CROSS JOIN LATERAL (
       SELECT bucket FROM check_rollup_1h
        WHERE target_id = i.target_id AND bucket < sqlc.arg(before)::timestamptz
        ORDER BY bucket DESC LIMIT 1) r
 WHERE i.status_page_id = sqlc.arg(page_id);

-- Uptime diário (UTC) dos alvos da página: os rollups de [since, cut) mais
-- os checks brutos de [cut, until), no corte do pacote rollupcut (o mesmo do
-- dashboard). Sem os brutos, a página ficava até ~1h15 atrasada e cega à
-- queda em curso.
-- name: ListPublicDailyUptime :many
SELECT u.target_id,
       to_timestamp(floor(extract(epoch FROM u.at) / 86400) * 86400)::timestamptz AS day,
       sum(u.total)::bigint AS total, sum(u.ok)::bigint AS ok
  FROM (SELECT r.target_id, r.bucket AS at, r.total, r.ok
          FROM check_rollup_1h r
          JOIN status_page_items i ON i.target_id = r.target_id AND i.status_page_id = sqlc.arg(page_id)
          JOIN status_pages p ON p.id = i.status_page_id AND p.published
         WHERE r.bucket >= sqlc.arg(since)::timestamptz AND r.bucket < sqlc.arg(cut)::timestamptz
        UNION ALL
        SELECT c.target_id, c.checked_at, 1, (c.status <> 'down')::int
          FROM checks c
          JOIN status_page_items i ON i.target_id = c.target_id AND i.status_page_id = sqlc.arg(page_id)
          JOIN status_pages p ON p.id = i.status_page_id AND p.published
         WHERE c.checked_at >= sqlc.arg(cut)::timestamptz AND c.checked_at < sqlc.arg(until)::timestamptz) u
 GROUP BY 1, 2
 ORDER BY u.target_id, day;

-- Latência mediana aproximada: média das medianas horárias, ponderada pelos
-- sucessos de cada hora. As horas de [cut, until) saem dos checks brutos, com
-- a mediana de ConsolidateRollups; as anteriores, dos rollups.
-- name: ListPublicLatency :many
SELECT h.target_id, (sum(h.p50::bigint * h.ok) / nullif(sum(h.ok), 0))::int AS p50
  FROM (SELECT r.target_id, r.p50, r.ok
          FROM check_rollup_1h r
          JOIN status_page_items i ON i.target_id = r.target_id AND i.status_page_id = sqlc.arg(page_id)
          JOIN status_pages p ON p.id = i.status_page_id AND p.published
         WHERE r.bucket >= sqlc.arg(since)::timestamptz AND r.bucket < sqlc.arg(cut)::timestamptz
        UNION ALL
        SELECT c.target_id,
               percentile_disc(0.50) WITHIN GROUP (ORDER BY c.latency_ms) FILTER (WHERE c.status <> 'down'),
               (count(*) FILTER (WHERE c.status <> 'down'))::int
          FROM checks c
          JOIN status_page_items i ON i.target_id = c.target_id AND i.status_page_id = sqlc.arg(page_id)
          JOIN status_pages p ON p.id = i.status_page_id AND p.published
         WHERE c.checked_at >= greatest(sqlc.arg(cut)::timestamptz, sqlc.arg(since)::timestamptz)
           AND c.checked_at < sqlc.arg(until)::timestamptz
         GROUP BY c.target_id, floor(extract(epoch FROM c.checked_at) / 3600)) h
 WHERE h.ok > 0
 GROUP BY 1;

-- Incidentes resolvidos dos alvos da página que tocam a janela [since,
-- agora): resolvidos depois de since, mesmo que tenham começado antes. Filtrar
-- pelo início deixava sem explicação o dia vermelho da queda que atravessa o
-- começo da barra. Só o nome de exibição, o início e o fim; a causa não
-- sai (spec §5.6).
-- name: ListPublicIncidents :many
SELECT i.display_name, x.started_at, x.resolved_at::timestamptz AS resolved_at
  FROM incidents x
  JOIN status_page_items i ON i.target_id = x.target_id AND i.status_page_id = sqlc.arg(page_id)
  JOIN status_pages p ON p.id = i.status_page_id AND p.published
 WHERE x.resolved_at IS NOT NULL AND x.resolved_at >= sqlc.arg(since)::timestamptz
 ORDER BY x.started_at DESC, x.id DESC
 LIMIT sqlc.arg(max_rows)::int;

-- Assinaturas públicas (InPublicSubscribeTx, InSubscriberTokenTx, InSubscriberConfirmTx).

-- name: GetPublicSubscriptionTarget :one
SELECT p.id, p.title, p.allow_subscriptions, u.is_operator
  FROM status_pages p
  JOIN projects pr ON pr.id = p.project_id
  JOIN users u ON u.id = pr.titular_id
 WHERE p.slug = sqlc.arg(slug)
   AND p.published
   AND NOT projeto_suspenso(p.project_id);

-- name: ReserveSubscriberDailyEmail :one
WITH velhos AS (
    DELETE FROM status_page_subscriber_daily
     WHERE status_page_id = sqlc.arg(status_page_id)
       AND day < sqlc.arg(day)::date - 7
)
INSERT INTO status_page_subscriber_daily AS d (status_page_id, day, sent)
VALUES (sqlc.arg(status_page_id), sqlc.arg(day)::date, 1)
ON CONFLICT (status_page_id, day) DO UPDATE
   SET sent = d.sent + 1
 WHERE d.sent < sqlc.arg(teto)::int
RETURNING d.sent;

-- name: ReleaseSubscriberDailyEmail :exec
UPDATE status_page_subscriber_daily
   SET sent = GREATEST(sent - 1, 0)
 WHERE status_page_id = sqlc.arg(status_page_id)
   AND day = sqlc.arg(day)::date;

-- name: DeleteUnconfirmedSubscriberByConfirmHash :exec
DELETE FROM status_page_subscribers
 WHERE status_page_id = sqlc.arg(status_page_id)
   AND confirm_token_hash = sqlc.arg(token_hash)
   AND confirmed_at IS NULL;

-- name: GetSubscriberByEmailHash :one
SELECT id, confirmed_at
  FROM status_page_subscribers
 WHERE status_page_id = sqlc.arg(status_page_id)
   AND email_hash = sqlc.arg(email_hash);

-- name: CountActiveStatusPageSubscribers :one
SELECT count(*)
  FROM status_page_subscribers
 WHERE status_page_id = sqlc.arg(status_page_id)
   AND confirmed_at IS NOT NULL;

-- name: UpsertPendingSubscriber :exec
INSERT INTO status_page_subscribers (
    id, status_page_id, email_enc, email_hash,
    confirm_token_hash, confirm_expires_at,
    unsub_token_hash, unsub_token_enc, created_at
) VALUES (
    sqlc.arg(id), sqlc.arg(status_page_id), sqlc.arg(email_enc), sqlc.arg(email_hash),
    sqlc.arg(confirm_token_hash), sqlc.arg(confirm_expires_at)::timestamptz,
    sqlc.arg(unsub_token_hash), sqlc.arg(unsub_token_enc), sqlc.arg(created_at)::timestamptz
)
ON CONFLICT (status_page_id, email_hash) DO UPDATE
   SET email_enc = EXCLUDED.email_enc,
       confirm_token_hash = EXCLUDED.confirm_token_hash,
       confirm_expires_at = EXCLUDED.confirm_expires_at,
       unsub_token_hash = EXCLUDED.unsub_token_hash,
       unsub_token_enc = EXCLUDED.unsub_token_enc
 WHERE status_page_subscribers.confirmed_at IS NULL;

-- (Os nomes abaixo dizem "Hash", não "Token": o gosec lê as constantes
-- geradas como credencial embutida, G101.)
-- name: FindSubscriberByConfirmHash :one
SELECT s.id, s.status_page_id, s.confirmed_at, s.confirm_expires_at,
       p.title AS page_title, p.allow_subscriptions, u.is_operator
  FROM status_page_subscribers s
  JOIN status_pages p ON p.id = s.status_page_id
  JOIN projects pr ON pr.id = p.project_id
  JOIN users u ON u.id = pr.titular_id
 WHERE s.confirm_token_hash = sqlc.arg(token_hash)
   AND p.slug = sqlc.arg(slug)
   AND p.published;

-- name: ConfirmSubscriberByHash :execrows
UPDATE status_page_subscribers
   SET confirmed_at = COALESCE(confirmed_at, sqlc.arg(now)::timestamptz)
 WHERE confirm_token_hash = sqlc.arg(token_hash)
   AND (confirmed_at IS NOT NULL OR confirm_expires_at > sqlc.arg(now)::timestamptz);

-- name: DeleteSubscriberByUnsubHash :execrows
DELETE FROM status_page_subscribers s
 USING status_pages p
 WHERE p.id = s.status_page_id
   AND p.slug = sqlc.arg(slug)
   AND p.published
   AND s.unsub_token_hash = sqlc.arg(token_hash);

-- Outbox de deliveries para assinantes: enfileiramento por incidente (InProberTx)
-- ou por status_update manual (InProjectTx) e consumo pelo dispatcher (InProberTx).

-- name: EnqueueSubscriberIncidentDeliveries :exec
INSERT INTO status_page_subscriber_deliveries (
    id, status_page_id, subscriber_id, incident_id, event_kind,
    subject, body, next_attempt_at, created_at
)
SELECT gen_random_uuid(), p.id, s.id, x.id, sqlc.arg(event_kind),
       left(sqlc.arg(subject_prefix)::text || p.title || sqlc.arg(subject_mid)::text || i.display_name, 200),
       left(sqlc.arg(body_prefix)::text || i.display_name || sqlc.arg(body_suffix)::text, 4000),
       sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
  FROM incidents x
  JOIN status_page_items i ON i.target_id = x.target_id
  JOIN status_pages p ON p.id = i.status_page_id
  JOIN status_page_subscribers s ON s.status_page_id = p.id
 WHERE x.id = sqlc.arg(incident_id)
   AND p.published
   AND p.allow_subscriptions
   AND NOT projeto_suspenso(p.project_id)
   AND s.confirmed_at IS NOT NULL
ON CONFLICT (subscriber_id, incident_id, event_kind) WHERE incident_id IS NOT NULL DO NOTHING;

-- name: EnqueueSubscriberIncidentUpdateDeliveries :exec
INSERT INTO status_page_subscriber_deliveries (
    id, status_page_id, subscriber_id, status_update_id, event_kind,
    subject, body, next_attempt_at, created_at
)
SELECT gen_random_uuid(), p.id, s.id, su.id, 'status_update',
       left('[' || p.title || '] Atualização: ' || i.display_name, 200),
       left('Serviço: ' || i.display_name || E'\nEstado: ' || sqlc.arg(status_label)::text || E'\n\n' || su.body, 4000),
       sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
  FROM status_updates su
  JOIN incidents x ON x.id = su.incident_id
  JOIN status_page_items i ON i.target_id = x.target_id
  JOIN status_pages p ON p.id = i.status_page_id
  JOIN status_page_subscribers s ON s.status_page_id = p.id
 WHERE su.id = sqlc.arg(status_update_id)
   AND p.project_id = sqlc.arg(project_id)::uuid
   AND p.published
   AND p.allow_subscriptions
   AND NOT projeto_suspenso(p.project_id)
   AND s.confirmed_at IS NOT NULL
ON CONFLICT (subscriber_id, status_update_id) WHERE status_update_id IS NOT NULL DO NOTHING;

-- name: EnqueueSubscriberMaintenanceUpdateDeliveries :exec
INSERT INTO status_page_subscriber_deliveries (
    id, status_page_id, subscriber_id, status_update_id, event_kind,
    subject, body, next_attempt_at, created_at
)
SELECT gen_random_uuid(), p.id, s.id, su.id, 'status_update',
       left('[' || p.title || '] Manutenção: ' || mw.title, 200),
       left('Manutenção: ' || mw.title || E'\nEstado: ' || sqlc.arg(status_label)::text || E'\n\n' || su.body, 4000),
       sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
  FROM status_updates su
  JOIN maintenance_windows mw ON mw.id = su.maintenance_id
  JOIN status_pages p ON p.project_id = mw.project_id
  JOIN status_page_subscribers s ON s.status_page_id = p.id
 WHERE su.id = sqlc.arg(status_update_id)
   AND p.project_id = sqlc.arg(project_id)::uuid
   AND p.published
   AND p.allow_subscriptions
   AND NOT projeto_suspenso(p.project_id)
   AND s.confirmed_at IS NOT NULL
   AND (
       mw.scope = 'all'
       OR EXISTS (
           SELECT 1 FROM maintenance_window_targets mwt
             JOIN status_page_items i ON i.target_id = mwt.target_id
            WHERE mwt.maintenance_id = mw.id
              AND i.status_page_id = p.id
       )
   )
ON CONFLICT (subscriber_id, status_update_id) WHERE status_update_id IS NOT NULL DO NOTHING;

-- name: ClaimDueSubscriberDeliveries :many
WITH lote AS MATERIALIZED (
    SELECT d.id
      FROM status_page_subscriber_deliveries d
      JOIN status_pages p ON p.id = d.status_page_id
      JOIN status_page_subscribers s ON s.id = d.subscriber_id
     WHERE d.status = 'pending'
       AND d.next_attempt_at <= sqlc.arg(now)::timestamptz
       AND p.published
       AND p.allow_subscriptions
       AND s.confirmed_at IS NOT NULL
       AND NOT projeto_suspenso(p.project_id)
     ORDER BY d.next_attempt_at
     LIMIT sqlc.arg(max_rows)::int
       FOR UPDATE OF d SKIP LOCKED
), claimed AS (
    UPDATE status_page_subscriber_deliveries d
       SET next_attempt_at = sqlc.arg(lease_until)::timestamptz,
           attempts = d.attempts + 1
     WHERE d.id IN (SELECT id FROM lote)
    RETURNING d.id, d.status_page_id, d.subscriber_id, d.event_kind, d.subject, d.body,
              d.attempts, d.created_at, d.xmin::text AS lease_token
)
SELECT cl.id, cl.status_page_id, cl.subscriber_id, cl.event_kind, cl.subject, cl.body,
       cl.attempts, cl.created_at, cl.lease_token::text AS lease_token,
       p.slug, s.email_enc, s.unsub_token_enc
  FROM claimed cl
  JOIN status_pages p ON p.id = cl.status_page_id
  JOIN status_page_subscribers s ON s.id = cl.subscriber_id;

-- name: MarkSubscriberDeliverySent :execrows
UPDATE status_page_subscriber_deliveries
   SET status = 'sent', sent_at = sqlc.arg(now)::timestamptz, last_error = NULL
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;

-- name: RetrySubscriberDelivery :execrows
UPDATE status_page_subscriber_deliveries
   SET next_attempt_at = sqlc.arg(next_attempt_at),
       last_error = sqlc.narg(last_error),
       attempts = attempts - CASE WHEN sqlc.arg(refund)::bool THEN 1 ELSE 0 END
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;

-- name: CloseSubscriberDelivery :execrows
UPDATE status_page_subscriber_deliveries
   SET status = sqlc.arg(status), last_error = sqlc.narg(last_error)
 WHERE id = sqlc.arg(id) AND status = 'pending' AND xmin::text = sqlc.arg(lease_token)::text;
