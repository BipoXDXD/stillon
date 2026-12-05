# #411 — comentários de conclusão

Consulta pelo conector GitHub em 2026-12-04. Evidência histórica; execução de CI e produção citada pertence aos PRs anteriores.

## https://github.com/BipoXDXD/stillon/issues/411#issuecomment-7358569962

Atualização após o merge do [PR #493](https://github.com/BipoXDXD/stillon/pull/493) (`2f3a3b1a`):

- **Item (u) Auth/HTTP:**
  - `Confirm` (`internal/auth/totp.go`) já consulta `totp_confirmed_at IS NOT NULL` via `tx` e `erroInterno` (`internal/httpapi/erros.go`) já trata `context.Canceled` como `slog.Info`.
  - Falhas no rehash de senha no login (`internal/httpapi/authhandlers.go`, `tentarRehash` / `tentarRehashCom`) agora são registradas com `user_id` e `trace_id` (sem expor senha/hash), rebaixando desistência do cliente para `slog.Info`.
  - **Decisão em `internal/auth/user.go` (`reservarEVerificar`):** mantida intencionalmente a ordem `ReserveArgon2` antes de `t.Reserve`, preservando a proteção contra bloqueio de conta sob confirmações simultâneas com senha correta (conforme documentado na função e em `docs/superpowers/specs/2026-12-02-auth-ratelimit-411-design.md`).
- **Item (v) Middleware:**
  - `orcamentosEmMemoria` (`internal/httpapi/middleware/ratelimit_compartilhado.go`) agora valida intervalo/rajada positivos e dispara `panic` se o mesmo nome de balde for reutilizado com regra divergente; `logarErroLimite` rebaixa desistência do cliente para `slog.Info`.
  - `ratelimit_internal_test.go` já usa `clock.NewFake` e `Advance`, e `RateLimitIPCompartilhado` já recusa `aCada == 0`.

## https://github.com/BipoXDXD/stillon/issues/411#issuecomment-7362103871

Atualização após o merge do [PR #494](https://github.com/BipoXDXD/stillon/pull/494) (`d6e07bab`):

- **Item (c) `CORS_ORIGIN`:** validada no `Load` (`internal/config/config.go`, `corsOrigin`) exigindo esquema `http`/`https`, host válido (`hostValido`), ausência de credenciais, path, query e fragmento, além de porta válida (`1..65535`), sem repetir o valor configurado nos erros.
- **Item (m) `HTTP_ADDR` e `METRICS_ADDR`:** `httpAddr` passa a validar host opcional e porta estrita (`1..65535`, sem zero à esquerda), e `metricsAddr` exige também porta válida além do loopback (`localhost` case-insensitive, `127.0.0.0/8` ou `::1`) ou `off`.
- **Item (r) `LogValue`:** `Config.LogValue()` passa a registrar `trusted_proxies`, `argon2_max_concurrent` e `content_rules_per_host` sem expor IPs nem segredos.

## https://github.com/BipoXDXD/stillon/issues/411#issuecomment-7365108100

PR #495 integrado na `main` em `f3e7db580cbac9ffb928a9a7f5533d6799c71fae` (Lotes 1 e 2 da #411).

- **Runs na `main`:** `ci` (`47013464167`), `CodeQL` (`47013462325`) e `Coolify release` (`47016013974`) concluídos com `success`.
- **Produção:** `/opt/stillon/versao` em `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`, `stillon-app-1` (`release-f3e7db580cbac9ffb928a9a7f5533d6799c71fae`) `healthy` e HTTP `200` em `/readyz`, `/`, `/favicon-stillon.svg` e `/fonts/source-sans-3-latin.woff2`.
- **Alterações publicadas:**
  - `internal/backup`: captura limitada de `stderr` com `SQLSTATE` e sanitização de credenciais, URIs e cabeçalhos `Authorization`/`Proxy-Authorization` (`reHeaderAuth`), além de determinismo em `backup_test.go`.
  - `internal/prober`: tratamento de `observed_at` no futuro em `certificado.go`, `synctest` em `probe_test.go` e eliminação de corrida no `sync.WaitGroup` de `mudo` em `handshake_preso_test.go`.
  - `internal/httpapi`, `internal/statuspage`, `internal/storage`: remoção de `time.Sleep` e travas genéricas (lock via `pg_blocking_pids(pid)` e asserções completas de 2FA/revogação). `cmd/stillon/incident_e2e_test.go` preservou `portaLivre` porque `config.Load` recusa porta `0` em `HTTP_ADDR`/`METRICS_ADDR`.
