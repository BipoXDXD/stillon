-- Toda query de posse daqui filtra por project_id E roda sob a RLS de
-- InProjectTx. As duas barreiras são independentes de propósito (spec §5.5):
-- um WHERE esquecido é pego pela política, e uma política desligada é pega
-- pelo WHERE. As exceções são as cotas no fim do arquivo, que contam pelo
-- titular do projeto, somando os projetos dele (funções cota_* da 00045).

-- user_id é quem criou o alvo; project_id, o projeto em que ele vive,
-- obrigatório: todo chamador grava no escopo de projeto. A coluna user_id é
-- anulável desde a 00055 (fica NULL quando o criador exclui a conta), mas a
-- aplicação nunca grava NULL: o ::uuid mantém o parâmetro uuid.UUID.
-- name: InsertTarget :exec
INSERT INTO targets (id, user_id, name, url, method, interval_sec, timeout_ms,
                     expected_status, headers_enc, degraded_threshold_ms, enabled,
                     next_run_at, created_at, tls_warn, tls_warn_days, content_mode, content_value,
                     content_json_pointer, project_id, kind, dns_record_type, dns_expected)
VALUES (sqlc.arg(id), NULLIF(sqlc.arg(user_id)::uuid, '00000000-0000-0000-0000-000000000000'::uuid), sqlc.arg(name), sqlc.arg(url), sqlc.arg(method),
        sqlc.arg(interval_sec), sqlc.arg(timeout_ms), sqlc.arg(expected_status),
        sqlc.arg(headers_enc), sqlc.arg(degraded_threshold_ms), sqlc.arg(enabled),
        sqlc.arg(next_run_at), sqlc.arg(created_at), sqlc.arg(tls_warn),
        COALESCE(NULLIF(sqlc.arg(tls_warn_days)::smallint, 0), 14), sqlc.arg(content_mode),
        sqlc.arg(content_value), sqlc.arg(content_json_pointer), sqlc.arg(project_id)::uuid,
        COALESCE(NULLIF(sqlc.arg(kind)::text, ''), 'http'), sqlc.arg(dns_record_type), sqlc.arg(dns_expected));

-- name: GetTarget :one
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id, tls_warn_days, kind, dns_record_type, dns_expected
  FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- FOR UPDATE, e não FOR NO KEY UPDATE: a gravação do sondador
-- (LockTargetProbeSpec, FOR KEY SHARE) precisa esperar o PATCH inteiro para
-- ver a URL nova.
-- name: GetTargetForUpdate :one
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id, tls_warn_days, kind, dns_record_type, dns_expected
  FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id) FOR UPDATE;

-- Paginação por cursor (spec §9.1): o id é UUIDv7, ordenável por tempo, e o
-- cursor é o último id da página anterior.
-- name: ListTargets :many
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id, tls_warn_days, kind, dns_record_type, dns_expected
  FROM targets
 WHERE project_id = sqlc.arg(project_id)::uuid
   AND (sqlc.narg(before)::uuid IS NULL OR id < sqlc.narg(before)::uuid)
 ORDER BY id DESC
 LIMIT sqlc.arg(max_rows)::int;

-- name: UpdateTarget :exec
UPDATE targets
   SET name = sqlc.arg(name), url = sqlc.arg(url), method = sqlc.arg(method),
       interval_sec = sqlc.arg(interval_sec), timeout_ms = sqlc.arg(timeout_ms),
       expected_status = sqlc.arg(expected_status), headers_enc = sqlc.arg(headers_enc),
       degraded_threshold_ms = sqlc.arg(degraded_threshold_ms), enabled = sqlc.arg(enabled),
       next_run_at = sqlc.arg(next_run_at), tls_warn = sqlc.arg(tls_warn),
       tls_warn_days = COALESCE(NULLIF(sqlc.arg(tls_warn_days)::smallint, 0), tls_warn_days),
       content_mode = sqlc.arg(content_mode), content_value = sqlc.arg(content_value),
       content_json_pointer = sqlc.arg(content_json_pointer),
       kind = COALESCE(NULLIF(sqlc.arg(kind)::text, ''), kind),
       dns_record_type = sqlc.arg(dns_record_type),
       dns_expected = sqlc.arg(dns_expected)
 WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- Trocar a URL, o método ou a regra de conteúdo zera a
-- histerese (a linha volta a "sem dados"). last_checked_at fica: é a guarda
-- de check fora de ordem do detector. O EXISTS filtra pelo projeto, como o resto
-- deste arquivo, além da RLS de target_health.
-- name: ResetTargetHealth :exec
UPDATE target_health
   SET consecutive_failures = 0, consecutive_successes = 0, streak_since = NULL
 WHERE target_id = sqlc.arg(target_id)
   AND EXISTS (SELECT 1 FROM targets t
                WHERE t.id = target_health.target_id AND t.project_id = sqlc.arg(project_id)::uuid);

-- A validade do certificado (spec §7.2), lida e apagada pelo projeto. Como em
-- ResetTargetHealth, o EXISTS filtra pelo projeto além da RLS de target_tls. Só o
-- sondador grava a linha (prober.sql).
-- name: GetTargetTLSOfProject :one
SELECT tt.not_after, tt.observed_at
  FROM target_tls tt
 WHERE tt.target_id = sqlc.arg(target_id)
   AND EXISTS (SELECT 1 FROM targets t
                WHERE t.id = tt.target_id AND t.project_id = sqlc.arg(project_id)::uuid);

-- As validades de todos os alvos do projeto numa consulta só: a lista não lê
-- uma por alvo.
-- name: ListTargetTLSOfProject :many
SELECT tt.target_id, tt.not_after, tt.observed_at
  FROM target_tls tt
 WHERE EXISTS (SELECT 1 FROM targets t
                WHERE t.id = tt.target_id AND t.project_id = sqlc.arg(project_id)::uuid);

-- Outro host é outro certificado: a leitura do anterior não vale para ele.
-- name: DeleteTargetTLSOfProject :exec
DELETE FROM target_tls tt
 WHERE tt.target_id = sqlc.arg(target_id)
   AND EXISTS (SELECT 1 FROM targets t
                WHERE t.id = tt.target_id AND t.project_id = sqlc.arg(project_id)::uuid);

-- name: DeleteTarget :execrows
DELETE FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- name: ListChecks :many
SELECT c.checked_at, c.status, c.latency_ms, c.status_code, c.error_kind,
       c.dns_ms, c.tcp_ms, c.tls_ms, c.ttfb_ms
  FROM checks c
  JOIN targets t ON t.id = c.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
   AND c.target_id = sqlc.arg(target_id)
   AND c.checked_at >= sqlc.arg(from_at)
   AND c.checked_at < sqlc.arg(to_at)
 ORDER BY c.checked_at;

-- GET /targets/summary. Todas rodam sob InProjectTx E filtram por
-- project_id, como as de cima.

-- Os alvos do projeto na ordem de GET /targets, com o último check e o incidente
-- aberto (o índice único parcial garante no máximo um). Alvo sem check volta
-- com last_status '' e last_checked_at na época Unix, como ListPublicItems: o
-- sqlc não enxerga a nulidade de um LEFT JOIN LATERAL.
-- name: ListTargetSummaries :many
SELECT t.id, t.name, t.enabled, t.interval_sec, t.kind,
       coalesce(lc.status, '')::text AS last_status,
       coalesce(lc.checked_at, 'epoch'::timestamptz)::timestamptz AS last_checked_at,
       coalesce(lc.latency_ms, 0)::int AS last_latency_ms,
       x.id AS open_incident_id
  FROM targets t
  LEFT JOIN LATERAL (
       SELECT c.status, c.checked_at, c.latency_ms FROM checks c
        WHERE c.target_id = t.id
        ORDER BY c.checked_at DESC LIMIT 1) lc ON true
  LEFT JOIN incidents x ON x.target_id = t.id AND x.resolved_at IS NULL
 WHERE t.project_id = sqlc.arg(project_id)::uuid
 ORDER BY t.id DESC;

-- A marca d'água DO PROJETO: a hora mais recente já consolidada entre os
-- alvos dele. max(bucket) da tabela inteira não serve: sob a RLS, um projeto sem
-- rollups recentes faria o Postgres varrer o índice de bucket da instância
-- inteira, testando a política linha a linha. Só conta rollup ANTES de before
-- (a hora corrente): um gravado no futuro por relógio adiantado esconderia as
-- horas ainda não consolidadas (a mesma guarda de
-- LatestRollupBucketBefore). Sem rollup, a época Unix.
-- name: LatestProjectRollupBucket :one
SELECT coalesce(max(r.bucket), 'epoch'::timestamptz)::timestamptz
  FROM targets t
  CROSS JOIN LATERAL (
       SELECT bucket FROM check_rollup_1h
        WHERE target_id = t.id AND bucket < sqlc.arg(before)::timestamptz
        ORDER BY bucket DESC LIMIT 1) r
 WHERE t.project_id = sqlc.arg(project_id)::uuid;

-- name: ListSummaryRollups :many
SELECT r.target_id, r.bucket, r.total, r.ok, r.p50
  FROM check_rollup_1h r
  JOIN targets t ON t.id = r.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
   AND r.bucket >= sqlc.arg(from_at)::timestamptz
   AND r.bucket < sqlc.arg(to_at)::timestamptz;

-- As horas cheias ainda não consolidadas, com a MESMA fórmula de
-- ConsolidateRollups. Serve o resumo (todos os alvos do projeto, target_id nulo)
-- e a série longa de um alvo (GET /targets/{id}/checks acima de 48 h). As
-- latências saem 0 numa hora sem sucesso (o sqlc não enxerga a nulidade do
-- percentil); quem lê usa ok = 0 para saber que não há latência, a mesma
-- regra do CHECK de check_rollup_1h.
-- name: ListRawHours :many
SELECT c.target_id,
       to_timestamp(floor(extract(epoch FROM c.checked_at) / 3600) * 3600)::timestamptz AS bucket,
       count(*)::int AS total,
       (count(*) FILTER (WHERE c.status <> 'down'))::int AS ok,
       coalesce(percentile_disc(0.50) WITHIN GROUP (ORDER BY c.latency_ms)
                FILTER (WHERE c.status <> 'down'), 0)::int AS p50,
       coalesce(percentile_disc(0.95) WITHIN GROUP (ORDER BY c.latency_ms)
                FILTER (WHERE c.status <> 'down'), 0)::int AS p95,
       coalesce(percentile_disc(0.99) WITHIN GROUP (ORDER BY c.latency_ms)
                FILTER (WHERE c.status <> 'down'), 0)::int AS p99,
       coalesce(max(c.latency_ms) FILTER (WHERE c.status <> 'down'), 0)::int AS max
  FROM checks c
  JOIN targets t ON t.id = c.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
   AND (sqlc.narg(target_id)::uuid IS NULL OR c.target_id = sqlc.narg(target_id)::uuid)
   AND c.checked_at >= sqlc.arg(from_at)::timestamptz
   AND c.checked_at < sqlc.arg(to_at)::timestamptz
 GROUP BY 1, 2
 ORDER BY c.target_id, bucket;

-- A hora corrente entra só no uptime, não no spark: só contagens, sem
-- percentil.
-- name: ListSummaryCurrentHour :many
SELECT c.target_id, count(*)::int AS total, (count(*) FILTER (WHERE c.status <> 'down'))::int AS ok
  FROM checks c
  JOIN targets t ON t.id = c.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
   AND c.checked_at >= sqlc.arg(from_at)::timestamptz
   AND c.checked_at < sqlc.arg(to_at)::timestamptz
 GROUP BY 1;

-- Tags (spec do painel denso). As duas leituras saem ordenadas pela tag, e a
-- do projeto serve a lista e o resumo sem uma consulta por alvo.
-- name: ListTargetTags :many
SELECT tt.tag
  FROM target_tags tt
  JOIN targets t ON t.id = tt.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid AND tt.target_id = sqlc.arg(target_id)
 ORDER BY tt.tag;

-- name: ListProjectTargetTags :many
SELECT tt.target_id, tt.tag
  FROM target_tags tt
  JOIN targets t ON t.id = tt.target_id
 WHERE t.project_id = sqlc.arg(project_id)::uuid
 ORDER BY tt.target_id, tt.tag;

-- name: DeleteTargetTags :exec
DELETE FROM target_tags tt
 USING targets t
 WHERE t.id = tt.target_id AND t.project_id = sqlc.arg(project_id)::uuid AND tt.target_id = sqlc.arg(target_id);

-- name: InsertTargetTags :exec
INSERT INTO target_tags (target_id, tag)
SELECT t.id, unnest(sqlc.arg(tags)::text[])
  FROM targets t
 WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.id = sqlc.arg(target_id);

-- O teto de alvos é do titular, somando os projetos dele: contar e inserir
-- sob esta trava. Sem ela, dois POST simultâneos (de membros diferentes, ou
-- em projetos diferentes do mesmo titular) passariam os dois pela contagem.
-- Mesma chave textual de LockUserTargets: o binário anterior (titular = único
-- membro) trava igual.
-- name: LockTitularTargets :exec
SELECT pg_advisory_xact_lock(hashtextextended('stillon.targets:' || sqlc.arg(titular_id)::uuid::text, 0));

-- Conta no escopo de quem chama: projeto que ele não enxerga é 42501.
-- name: CountTitularTargets :one
SELECT cota_alvos_do_titular(sqlc.arg(project_id)::uuid)::bigint;

-- O teto de regras por host: as URLs dos alvos com regra do titular, em
-- todos os projetos dele, lidas sob LockTitularTargets. A chave do host sai
-- em Go (IDNA). Os casts e os AS são para o sqlc, que não enxerga as colunas
-- do RETURNS TABLE de uma função plpgsql.
-- name: ListTitularContentRuleTargetURLs :many
SELECT r.id::uuid AS id, r.url::text AS url
  FROM cota_urls_com_regra_do_titular(sqlc.arg(project_id)::uuid) AS r;

-- O aceite da transferência sobe ao mínimo do receptor os alvos do projeto
-- (a mesma regra da 00056). Roda no InProjectTx do receptor, sob a trava de
-- alvos dele.
-- name: RaiseTargetIntervalsToMinimum :execrows
UPDATE targets SET interval_sec = sqlc.arg(minimo)::int
 WHERE project_id = sqlc.arg(project_id)::uuid AND interval_sec < sqlc.arg(minimo)::int;

-- Resumo de SLA do projeto (GET /projects/{projectID}/sla-summary). Roda sob
-- InProjectTx E filtra por project_id, como ListTargetSummaries.
-- Calcula sobre os alvos ativos (enabled = true): contagem total e no ar,
-- incidentes abertos do projeto, uptime ponderado em 24h / 7d / 30d (rollups
-- até cut + checks brutos de cut em diante) e P50 / P95 nas últimas 24h para
-- checks não down. Sem leituras, uptime e latência saem NULL.
-- name: ProjectSLASummary :one
WITH ativos AS (
    SELECT t.id, t.interval_sec
      FROM targets t
     WHERE t.project_id = sqlc.arg(project_id)::uuid
       AND t.enabled
), estados AS (
    SELECT count(*)::int AS targets_total,
           count(*) FILTER (
               WHERE lc.status = 'up'
                 AND sqlc.arg(now_at)::timestamptz - lc.checked_at <= make_interval(secs => a.interval_sec * 3)
           )::int AS targets_up
      FROM ativos a
      LEFT JOIN LATERAL (
           SELECT c.status, c.checked_at
             FROM checks c
            WHERE c.target_id = a.id
            ORDER BY c.checked_at DESC
            LIMIT 1
      ) lc ON true
), incidentes AS (
    SELECT count(*)::int AS open_incidents
      FROM incidents i
      LEFT JOIN targets t ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.resolved_at IS NULL
       AND coalesce(t.project_id, h.project_id) = sqlc.arg(project_id)::uuid
), horas_rollup AS (
    SELECT r.bucket AS at,
           r.total::bigint AS total,
           r.ok::bigint AS ok,
           r.p50,
           r.p95
      FROM check_rollup_1h r
      JOIN ativos a ON a.id = r.target_id
     WHERE r.bucket >= sqlc.arg(since_30d)::timestamptz
       AND r.bucket < sqlc.arg(cut)::timestamptz
), horas_brutas AS (
    SELECT c.target_id,
           to_timestamp(floor(extract(epoch FROM c.checked_at) / 3600) * 3600)::timestamptz AS at,
           count(*)::bigint AS total,
           (count(*) FILTER (WHERE c.status <> 'down'))::bigint AS ok,
           percentile_disc(0.50) WITHIN GROUP (ORDER BY c.latency_ms)
               FILTER (WHERE c.status <> 'down') AS p50,
           percentile_disc(0.95) WITHIN GROUP (ORDER BY c.latency_ms)
               FILTER (WHERE c.status <> 'down') AS p95
      FROM checks c
      JOIN ativos a ON a.id = c.target_id
     WHERE c.checked_at >= greatest(sqlc.arg(cut)::timestamptz, sqlc.arg(since_30d)::timestamptz)
       AND c.checked_at < sqlc.arg(until)::timestamptz
     GROUP BY c.target_id, 2
), uniao AS (
    SELECT at, total, ok, p50, p95 FROM horas_rollup
    UNION ALL
    SELECT at, total, ok, p50, p95 FROM horas_brutas
), metricas AS (
    SELECT ((sum(ok) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz))::float8 /
            nullif(sum(total) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz), 0)::float8)::float8 AS uptime_24h,
           ((sum(ok) FILTER (WHERE at >= sqlc.arg(since_7d)::timestamptz))::float8 /
            nullif(sum(total) FILTER (WHERE at >= sqlc.arg(since_7d)::timestamptz), 0)::float8)::float8 AS uptime_7d,
           (sum(ok)::float8 / nullif(sum(total), 0)::float8)::float8 AS uptime_30d,
           round(sum(p50::float8 * ok) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz AND ok > 0) /
                 nullif(sum(ok) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz AND ok > 0), 0))::int AS p50_24h_ms,
           round(sum(p95::float8 * ok) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz AND ok > 0) /
                 nullif(sum(ok) FILTER (WHERE at >= sqlc.arg(since_24h)::timestamptz AND ok > 0), 0))::int AS p95_24h_ms
      FROM uniao
    HAVING count(*) > 0
)
SELECT e.targets_total,
       e.targets_up,
       i.open_incidents,
       m.uptime_24h,
       m.uptime_7d,
       m.uptime_30d,
       m.p50_24h_ms,
       m.p95_24h_ms
  FROM estados e
  CROSS JOIN incidentes i
  LEFT JOIN metricas m ON true;
