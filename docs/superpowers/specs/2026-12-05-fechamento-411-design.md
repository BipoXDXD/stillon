# StillOn — Desenho de Fechamento das Frentes Restantes da `#411`

**Data:** 2026-12-05  
**Base:** `e4c18a53` (`main` após PR `#506`)  
**Branch de trabalho:** `feat/fechamento-411`  
**Raiz exclusiva:** `/Users/01bipo/Documents/Projetos/Go/StillOn`  

---

## 1. Intenção e Porquê

Após o merge do PR `#506`, restam na issue `#411` quatro frentes técnicas independentes e bem delimitadas que ainda apresentam lacunas verificadas em [`reconciliacao.md`](../reports/2026-12-04-retomada-411/reconciliacao.md):

1. **Frente A — Backend (`statuspage` + `targets`):** `targets.Service.Update` e `targets.Service.Delete` não invalidam o `cachePublico` quente de `/p/{slug}` neste processo, deixando um alvo apagado ou pausado visível por até 30 s na página pública (`backend.md:63`).
2. **Frente B — Storage (`maintenance` + `incidents` + `ip_rate_limits`):** `incidents` não possui retenção (`maintenance.go:211-228`), `ip_rate_limits` sem tráfego novo não é varrida pelo job diário (`ratelimits.sql:14-27`), e `ApplyRetention` não serializa rodadas concorrentes por advisory lock como `ConsolidateRollups` (`maintenance.go:130`).
3. **Frente C — Web & E2E (`PaginaDetalhe.tsx` + `sessao.ts` + `api-imitada.ts`):** a tabela de checks em `PaginaDetalhe.tsx:90` usa `key={c.checked_at}` (colide com timestamps iguais), `sessao.ts:186` engole qualquer exceção inesperada no boot como `'offline'`, e `api-imitada.ts:37-40` + `capturas.spec.ts` ancoram datas no relógio real da carga do módulo.
4. **Frente D — CI & Ops (`send.sh` + `ci.yml` + `revalidar-backup.yml` + `web/package.json`):** `send.sh:43-45` chama `ssh` sem prazos explícitos de transporte, `ci.yml:380` grava `cache-to` também em PRs, `revalidar-backup.yml:45` instala `age` sem flags de resiliência, e `web/package.json:7` ainda aceita `node >=22.22` enquanto CI/Dockerfile fixam Node 24.

---

## 2. Abordagens Comparadas

| Opção | Escopo | Trade-off | Escolha |
|---|---|---|---|
| **Opção 1 — Zerar as 4 frentes técnicas da `#411` em paralelo (`Hydrogen High`)** | Frentes A, B, C e D com arquivos 100% disjuntos | Máximo paralelismo real entre 4 agentes, zero risco de manutenção `root` na VPS | **Aprovada pelo dono** |
| **Opção 2 — Infra pesada (D7 legado + digest PG18)** | Remover legado `stillon-entrada` e sincronizar digest Postgres 18 | Exige passagem `root` na VPS e tem pouco paralelismo | Adiada para janela operacional |
| **Opção 3 — Feature nova de produto** | Adiar fechamento técnico da `#411` | Mantém débito técnico e cache/retenção pendentes | Descartada |

---

## 3. Metas, Não-Metas e Anti-Metas

### Metas
- Invalidar imediatamente o cache em memória de `/p/{slug}` na instância atual quando um alvo é editado (especialmente estado `enabled` ou cadência) ou apagado em projeto com página publicada, mantendo proteção contra corrida em voo via `geracoes`/`putSe`.
- Adicionar retenção de `incidents` resolvidos há mais de 13 meses (`IncidentsRetentionMonths = 13`) sem jamais remover incidentes abertos ou com notificações `pending`, somando política RLS `incidents_prober_delete` e índice parcial `incidents_resolved_at_idx`.
- Varrer `ip_rate_limits` ociosas (`IPRateLimitsRetention = 24 * time.Hour`) em lotes com `FOR UPDATE SKIP LOCKED` via `InIPRateLimitTx` dentro de `ApplyRetention`.
- Serializar `applyRetention` entre réplicas com advisory lock de sessão `stillon.apply_retention`, pulando rodada quando ocupada e liberando/fechando a conexão com `context.WithoutCancel(ctx)`.
- Eliminar colisão de chaves na tabela de checks (`checked_at-index`), reportar falhas inesperadas no `estadoPeloCookie` sem expor tokens/corpos e fixar âncora determinística `AGORA_FIXO` na API imitada/capturas.
- Endurecer SSH no `send.sh`, limitar `cache-to` de `ci.yml` à `main`, adicionar retries no `age` e alinhar `web/package.json` para Node 24.

### Não-Metas
- Invalidação cross-instância (Redis/LISTEN-NOTIFY) entre réplicas separadas para `cachePublico` (janela residual entre réplicas fica fora do escopo e controlada por `max-age=30`).
- Aposentadoria D7 completa de `stillon-entrada` e atualização do digest de Postgres 18 nos 7 arquivos.

### Anti-Metas
- Introduzir dependências externas no Go ou npm.
- Quebrar `FORCE RLS` ou criar política `FOR DELETE` permissiva em `incidents` para incidentes abertos.
- Bloquear ou derrubar o pool de manutenção se o unlock da advisory lock falhar sob contexto cancelado.
- Deixar `key` composta que ignore mudança de check ou usar `git add -A`.

---

## 4. Fronteira Disjunta para Execução Paralela (`/dispatching-parallel-agents`)

| Agente | Arquivos exclusivos |
|---|---|
| `agente-cache-publico` (Frente A) | `internal/statuspage/public.go`, `internal/statuspage/public_test.go`, `internal/targets/service.go`, `internal/targets/service_test.go`, `cmd/stillon/main.go`, `internal/httpapi/auth_integration_test.go`, `internal/httpapi/publicpage_integration_test.go` |
| `agente-retencao-storage` (Frente B) | `internal/storage/migrations/00060_retencao_incidentes_rls.sql`, `internal/storage/queries/maintenance.sql`, `internal/storage/queries/ratelimits.sql`, `internal/storage/db/*`, `internal/storage/maintenance.go`, `internal/storage/maintenance_test.go`, `internal/storage/retencao_bordas_test.go`, `internal/storage/endurecimento_rls_test.go` |
| `agente-web-e2e` (Frente C) | `web/src/features/alvos/PaginaDetalhe.tsx`, `web/src/features/alvos/detalhe.test.tsx`, `web/src/lib/api/sessao.ts`, `web/src/lib/api/sessao.test.ts`, `web/e2e/api-imitada.ts`, `web/e2e/capturas.spec.ts` |
| `agente-ci-ops` (Frente D) | `.github/workflows/ci.yml`, `.github/workflows/revalidar-backup.yml`, `deploy/coolify/release/send.sh`, `deploy/coolify/release/test_send_sh.py`, `web/package.json` |
