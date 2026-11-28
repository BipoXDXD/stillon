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
                     next_run_at, created_at, tls_warn, content_mode, content_value,
                     content_json_pointer, project_id)
VALUES (sqlc.arg(id), sqlc.arg(user_id)::uuid, sqlc.arg(name), sqlc.arg(url), sqlc.arg(method),
        sqlc.arg(interval_sec), sqlc.arg(timeout_ms), sqlc.arg(expected_status),
        sqlc.arg(headers_enc), sqlc.arg(degraded_threshold_ms), sqlc.arg(enabled),
        sqlc.arg(next_run_at), sqlc.arg(created_at), sqlc.arg(tls_warn), sqlc.arg(content_mode),
        sqlc.arg(content_value), sqlc.arg(content_json_pointer), sqlc.arg(project_id)::uuid);

-- name: GetTarget :one
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id
  FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id);

-- FOR UPDATE, e não FOR NO KEY UPDATE: a gravação do sondador
-- (LockTargetProbeSpec, FOR KEY SHARE) precisa esperar o PATCH inteiro para
-- ver a URL nova.
-- name: GetTargetForUpdate :one
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id
  FROM targets WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id) FOR UPDATE;

-- Paginação por cursor (spec §9.1): o id é UUIDv7, ordenável por tempo, e o
-- cursor é o último id da página anterior.
-- name: ListTargets :many
SELECT id, user_id, name, url, method, interval_sec, timeout_ms,
       expected_status, headers_enc, degraded_threshold_ms, enabled, next_run_at,
       created_at, tls_warn, content_mode, content_value, content_json_pointer,
       project_id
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
       content_mode = sqlc.arg(content_mode), content_value = sqlc.arg(content_value),
       content_json_pointer = sqlc.arg(content_json_pointer)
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
SELECT c.checked_at, c.status, c.latency_ms, c.status_code, c.error_kind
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
SELECT t.id, t.name, t.enabled, t.interval_sec,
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
