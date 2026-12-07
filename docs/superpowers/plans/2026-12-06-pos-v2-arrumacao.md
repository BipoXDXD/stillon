# Plano de Implementação — Arrumação pós-v2 do StillOn

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fechar a arrumação pós-v2 do StillOn em três frentes paralelas e independentes após o merge dos PRs `#511`–`#515`: liberar `Cross-Origin-Resource-Policy: cross-origin` exclusivamente em `200 OK` de `/badge/{slug}.svg` e `/og-stillon.png`, completar a exportação LGPD com `maintenances`, `status_updates` e `api_keys` (sem segredos/hashes), cobrir toda a v2 com suíte E2E real + a11y + `/design-critique` em `web/e2e/v2.spec.ts`, atualizar specs/plano/`README.md`/`CLAUDE.md` e limpar as branches locais já mergeadas.

**Architecture:** As alterações são particionadas em três worktrees isolados com fronteiras de arquivos 100% disjuntas: a **Frente 1** atua somente no backend Go + queries `sqlc` (`internal/httpapi/badgehandlers.go`, `internal/webui/webui.go`, `internal/storage/queries/maintenances.sql`, `internal/storage/queries/apikeys.sql`, `internal/storage/db/*`, `internal/exportacao/exportacao.go` e seus testes); a **Frente 2** atua em `web/e2e/v2.spec.ts` e ajustes pontuais nos componentes v2 de `web/src/features/` guiados por `/design-critique` e `DESIGN.md`; a **Frente 3** atua exclusivamente na documentação (`docs/superpowers/specs/*`, `docs/superpowers/plans/*`, `README.md`, `CLAUDE.md`). Nenhuma frente cria migration nova.

**Tech Stack:** Go `1.26.x`, PostgreSQL `18` (Testcontainers), `sqlc`, React `19` + TypeScript + Tailwind CSS v4 + Vitest + Playwright + `@axe-core/playwright`, `golangci-lint`, `sh deploy/ci/checar-nome.sh`.

**Spec:** `docs/superpowers/specs/2026-12-06-pos-v2-arrumacao-design.md` (complementada por `docs/superpowers/specs/2026-12-06-stillon-v2-design.md`).

## Global Constraints

- Trabalhar exclusivamente nos worktrees designados (`StillOn-wt/pos-v2-f1`, `pos-v2-f2`, `pos-v2-f3`), nunca em `.gemini/antigravity/worktrees/` nem diretamente na cópia principal durante o paralelismo.
- Tudo em `pt-BR` (comentários, commits, PRs, documentação), preservando termos técnicos em inglês.
- Nunca usar `git add -A` ou `git add .` — sempre `git add <arquivo>`.
- Nunca usar `[skip ci]` no título de commits ou PRs das frentes.
- Nunca expor ou selecionar `key_hash` de API Keys nem `signing_secret_enc` (`whsec_...`) de webhooks em DTOs, logs ou exportação LGPD.
- Nunca rodar `Testcontainers` (Go) e `Playwright` (`npm run e2e`) simultaneamente no Mac (16 GB RAM); usar `-p 1` nos testes Go com banco real e coordenar janela limpa.
- Rodar `sh deploy/ci/checar-nome.sh` antes de entregar cada frente.

## Review Focus

1. **Escopo exato de `Cross-Origin-Resource-Policy: cross-origin`:** apenas `200 OK` de `GET/HEAD /badge/{slug}.svg` (`internal/httpapi/badgehandlers.go`) e `200 OK` de `GET/HEAD /og-stillon.png` (`internal/webui/webui.go`) recebem `cross-origin`; respostas `404`/`503` (via `pagina()`), SPA (`index.html`, `/assets/*`, `/favicon*.svg`, `/tema.js`, `/fonts/*`), `/p/{slug}` e `/api/*` mantêm `same-origin` aplicado por `middleware.SecurityHeaders` — provado na **Task 1** (`apikey_badge_test.go`, `apikey_badge_integration_test.go`, `webui_test.go`).
2. **Isolamento, `sqlc` e ausência de segredos na exportação LGPD:** `maintenances.sql` (`ListAllMaintenanceWindowsForExport`, `ListAllStatusUpdatesForExport`) sem `LIMIT` e sob `project_id`; `apikeys.sql` mantendo prefixo `ChaveProjeto` (`ListTodasChavesProjeto`) para não disparar `gosec G101`, retornando ativas e revogadas **sem `key_hash`**; `exportacao.go` emitindo `[]` nunca-nil e passando prova negativa contra vazamento de `key_hash`, `whsec_...`, URL de webhook e projetos alheios — provado na **Task 2** (`exportacao_test.go`).
3. **E2E real v2 sem mocks e sem `skip` (`web/e2e/v2.spec.ts`):** cobertura das 4 jornadas v2 + `@axe-core/playwright` + CSP + ausência de overflow horizontal em `360px` nos temas claro e escuro contra o binário Go + Postgres reais, respeitando `RECARGA_DOS_BALDES_MS` e limpeza via `desfazer` no `afterEach`, mais asserção de `cross-origin-resource-policy: cross-origin` após rebase com a Frente 1 — provado na **Task 3**.
4. **Fidelidade documental contra o código real (`README.md`, `CLAUDE.md`, specs e plano):** zero afirmação não implementada, migrations até `00063` (com `00015` vaga e rotas sob `/api/v1/projects/{projectID}/...`), links internos válidos e `sh deploy/ci/checar-nome.sh` verde — provado na **Task 4**.

---

## File Structure

- **Frente 1 (`feat/pos-v2-corp-exportacao`):**
  - Modify: `internal/httpapi/badgehandlers.go`, `internal/webui/webui.go`
  - Modify: `internal/storage/queries/maintenances.sql`, `internal/storage/queries/apikeys.sql`
  - Regenerate (`sqlc generate`): `internal/storage/db/maintenances.sql.go`, `internal/storage/db/apikeys.sql.go` (e `models.go` se aplicável)
  - Modify: `internal/exportacao/exportacao.go`
  - Modify: `internal/httpapi/apikey_badge_test.go`, `internal/httpapi/apikey_badge_integration_test.go`, `internal/webui/webui_test.go`, `internal/exportacao/exportacao_test.go`
- **Frente 2 (`test/pos-v2-e2e-v2`):**
  - Create: `web/e2e/v2.spec.ts`
  - Modify (conforme achados do `/design-critique`): componentes v2 em `web/src/features/` (`OnboardingDoProjeto.tsx`, `FaixaDeSLA.tsx`, `SecaoManutencoes.tsx`, `SecaoChavesAPI.tsx`, `PaginaCanais.tsx`, `PaginaStatusPage.tsx`, `CertificadoDoAlvo.tsx`, `FormularioAlvo.tsx`) e respectivos testes unitários, preservando `DESIGN.md` e `web/src/sistema.test.ts`
- **Frente 3 (`docs/pos-v2-readme-claude`):**
  - Create: `docs/superpowers/specs/2026-12-06-stillon-v2-design.md`, `docs/superpowers/specs/2026-12-06-pos-v2-arrumacao-design.md`, `docs/superpowers/plans/2026-12-06-pos-v2-arrumacao.md`
  - Modify: `README.md`, `CLAUDE.md`

---

### Task 1 (Frente 1): Cabeçalho `Cross-Origin-Resource-Policy: cross-origin` em `/badge/{slug}.svg` e `/og-stillon.png`

**Files:**
- Modify: `internal/httpapi/badgehandlers.go:76-86`
- Modify: `internal/webui/webui.go:236-258`
- Test: `internal/httpapi/apikey_badge_test.go`, `internal/httpapi/apikey_badge_integration_test.go`, `internal/webui/webui_test.go`

- [ ] **Step 1 (RED): Escrever asserções de CORP nos testes unitários e de integração**
  - Em `internal/httpapi/apikey_badge_test.go`: em `TestBadgeHandlerSVGSecurityMetricsAnd404`, validar `Cross-Origin-Resource-Policy: cross-origin` para `200 OK` (badge `status` e `?metric=uptime`) e `same-origin` para `404` (`/badge/rascunho.svg` e `/badge/sem-extensao`).
  - Em `internal/httpapi/apikey_badge_integration_test.go`: em `TestPublicBadgeSVGPublishedVsDraft_Integration`, validar `Cross-Origin-Resource-Policy: same-origin` no rascunho (`404`) e `cross-origin` na página publicada (`200`).
  - Em `internal/webui/webui_test.go`: adicionar `"og-stillon.png"` em `distDeTeste()` e adicionar teste envolvendo `webui.New(distDeTeste())` com `middleware.SecurityHeaders` provando que `GET /og-stillon.png` devolve `cross-origin`, enquanto `/`, `/favicon.svg`, `/tema.js` e `/assets/index-abc123.js` devolvem `same-origin`.
  - Run: `go test -count=1 ./internal/httpapi -run 'TestBadgeHandler|TestPublicBadge' && go test -count=1 ./internal/webui/...`
  - Expected: `FAIL` esperando `cross-origin`.

- [ ] **Step 2 (GREEN): Aplicar `Cross-Origin-Resource-Policy: cross-origin` apenas nos `200 OK` permitidos**
  - Em `internal/httpapi/badgehandlers.go` (`Badge`), no bloco `hd := w.Header()` logo antes de `w.WriteHeader(http.StatusOK)`, adicionar `hd.Set("Cross-Origin-Resource-Policy", "cross-origin")`. Manter `pagina()` para `404`/`503` inalterada (`same-origin`).
  - Em `internal/webui/webui.go` (`servirArquivo`), definir `h.Set("Cross-Origin-Resource-Policy", "cross-origin")` apenas quando `nome == "og-stillon.png"`.

- [ ] **Step 3: Verificar testes focados**
  - Run: `go test -race -count=1 -p 1 ./internal/webui/... ./internal/httpapi -run 'TestBadgeHandler|TestPublicBadge'`
  - Expected: `PASS`.

---

### Task 2 (Frente 1): Exportação LGPD completa (`maintenances`, `status_updates`, `api_keys`)

**Files:**
- Modify: `internal/storage/queries/maintenances.sql`
- Modify: `internal/storage/queries/apikeys.sql`
- Regenerate: `internal/storage/db/maintenances.sql.go`, `internal/storage/db/apikeys.sql.go`
- Modify: `internal/exportacao/exportacao.go`
- Test: `internal/exportacao/exportacao_test.go`

- [ ] **Step 1 (RED): Expandir `internal/exportacao/exportacao_test.go` antes da implementação**
  - Atualizar `esperadasProj` em `TestExportacaoChavesDaVersao1` adicionando `"api_keys"`, `"maintenances"` e `"status_updates"` em ordem alfabética.
  - Em `montar(t)` e `TestExportacaoNaoVazaSegredoNemProjetoAlheio`: semear manutenção (`scope='targets'` com `maintenance_window_targets`), `status_update`, canal `webhook` com `signing_secret_enc` cifrado (`whsec_...`), API Keys (ativa e revogada com `key_hash` real) e recursos análogos em projeto alheio (`c.alheio`).
  - Assegurar que a exportação lista `maintenances` (com `target_ids`), `status_updates` e `api_keys` (com `prefix`, `scope`, `revoked_at`, sem `key_hash`), e provar que nenhum segredo (`whsec_...`, `key_hash`, URL de webhook) nem projeto alheio aparecem no JSON.
  - Run: `go test -count=1 -p 1 ./internal/exportacao/...`
  - Expected: `FAIL` pelas chaves ausentes em `projects[0]`.

- [ ] **Step 2: Adicionar queries `sqlc` sem `SELECT *` e gerar código**
  - Em `internal/storage/queries/maintenances.sql`: adicionar `ListAllMaintenanceWindowsForExport :many` e `ListAllStatusUpdatesForExport :many` filtrando por `project_id = sqlc.arg(project_id)::uuid`, sem `LIMIT`, ordenadas por `DESC, id DESC`.
  - Em `internal/storage/queries/apikeys.sql`: adicionar `ListTodasChavesProjeto :many` (prefixo `ChaveProjeto` por causa do `gosec G101`), retornando `id, project_id, name, prefix, scope, created_by, last_used_at, revoked_at, created_at` de todas as chaves do projeto (ativas e revogadas), sem `key_hash`.
  - Run: `sqlc generate`
  - Expected: somente `internal/storage/db/maintenances.sql.go` e `internal/storage/db/apikeys.sql.go` (e `models.go`, se aplicável) atualizados.

- [ ] **Step 3 (GREEN): Atualizar `internal/exportacao/exportacao.go`**
  - Atualizar o comentário do pacote documentando que `key_hash` e segredos de webhook (`whsec_...` / `signing_secret_enc`) nunca entram.
  - Adicionar DTOs `manutencao`, `atualizacaoDeStatus` e `chaveAPI` e os campos `Maintenances`, `StatusUpdates` e `APIKeys` na struct `projeto`.
  - Em `lerRecursos`, popular os três slices (sempre `[]` quando vazios), carregando `TargetIDs` via `ListMaintenanceWindowTargets` apenas se `len(ids) > 0`.

- [ ] **Step 4: Gate completo da Frente 1 + revisão `@rev-seguranca`**
  - Run (sem Playwright em paralelo):
    - `go build ./... && go vet ./...`
    - `golangci-lint run ./...`
    - `go test -race -count=1 -p 1 ./internal/httpapi/... ./internal/webui/... ./internal/exportacao/... ./internal/storage/...`
    - `sh deploy/ci/checar-nome.sh`
  - Commit atômico em `feat/pos-v2-corp-exportacao` (sem `[skip ci]`) e handoff para `@rev-seguranca`.

---

### Task 3 (Frente 2): Suíte E2E real v2 (`web/e2e/v2.spec.ts`), A11y e `/design-critique`

**Files:**
- Create: `web/e2e/v2.spec.ts`
- Modify (se necessário após `/design-critique`): componentes v2 em `web/src/features/` e testes Vitest correspondentes

- [ ] **Step 1: Preparar ambiente Web e revisar componentes v2**
  - Run: `cd web && npm ci` e conferir Chromium do Playwright.
  - Ler `web/e2e/jornadas.spec.ts`, `web/e2e/a11y.spec.ts`, `web/e2e/pagina-publica.spec.ts` e componentes v2.

- [ ] **Step 2: Implementar `web/e2e/v2.spec.ts` contra Go + Postgres reais (zero `skip`)**
  - Seguir padrão `RECARGA_DOS_BALDES_MS` e pilha `desfazer` no `afterEach`:
    - Jornada 1: Onboarding guiado (3 passos e dispensa) em projeto temporário vazio + Faixa SLA (`24h`/`7d`/`30d`, `P50`/`P95`).
    - Jornada 2: Janela de manutenção programada + update manual + renderização HTML zero-JS em `/p/{slug}` (CSP íntegra, texto visível).
    - Jornada 3: Webhook genérico (recusa `http://127.0.0.1/hook` sem criar canal) + `tls_warn_days` (`7` → `30`) persistido após reload.
    - Jornada 4: API Keys (`read`, token `stillon_pk_...` único, `GET` `200`, `POST` `403`, revogação -> `401`) + `/badge/{slug}.svg` (`200 image/svg+xml`, `<img>` com `naturalWidth > 0`); após rebase com Frente 1, validar também `cross-origin-resource-policy: cross-origin` em `/badge/{slug}.svg` e `/og-stillon.png`.
    - A11y & Mobile: `@axe-core/playwright`, zero violações CSP e zero overflow horizontal a `360px` (claro e escuro).

- [ ] **Step 3: Aplicar melhorias pontuais de `/design-critique` (mantendo `DESIGN.md` e `sistema.test.ts`)**
  - Receber os achados de `@rev-design-e2e`, aplicar ajustes mantendo tokens Cohere Clean (`DESIGN.md`) e cobertura Vitest.

- [ ] **Step 4: Gate completo da Frente 2 + revisão `@rev-design-e2e`**
  - Run (em janela limpa, sem Testcontainers da Frente 1):
    - `cd web && npm test && npm run build && npx tsc --noEmit`
    - `cd web && npm run e2e -- e2e/v2.spec.ts`
    - `sh deploy/ci/checar-nome.sh`
  - Commit atômico em `test/pos-v2-e2e-v2` (sem `[skip ci]`) e handoff para `@rev-design-e2e`.

---

### Task 4 (Frente 3): Documentação, Specs, Plano, `README.md` e `CLAUDE.md`

**Files:**
- Create: `docs/superpowers/specs/2026-12-06-stillon-v2-design.md` (cópia fiel)
- Create: `docs/superpowers/specs/2026-12-06-pos-v2-arrumacao-design.md`
- Create: `docs/superpowers/plans/2026-12-06-pos-v2-arrumacao.md`
- Modify: `README.md`, `CLAUDE.md`

- [ ] **Step 1: Consolidar specs e plano pós-v2**
  - Copiar `2026-12-06-stillon-v2-design.md` e criar spec + plano em `docs/superpowers/`.

- [ ] **Step 2: Atualizar `README.md` e `CLAUDE.md`**
  - Em `README.md`: preservar linha 1 intacta; atualizar resumo inicial, seção **Verificar os canais de avisos** (Webhook HMAC-SHA256, headers `X-StillOn-Timestamp`, `X-StillOn-Signature`, `X-StillOn-Event`, segredo `whsec_` único, HTTPS em produção, `safedial`), seção **O que faz** (landing `/`, onboarding + SLA `24h`/`7d`/`30d` e `P50`/`P95`, manutenções programadas + updates na status page zero-JS, `tls_warn_days` `7`/`14`/`30`, API Keys `Bearer stillon_pk_...` com escopos `read`/`write` e até 5 por projeto, badges SVG públicos `/badge/{slug}.svg` e `?metric=uptime` com CORP `cross-origin`) e limpar de **O que ficou de fora, e por quê** apenas os itens já entregues.
  - Em `CLAUDE.md`: atualizar linha 65 para migrations até `00063` (mantendo `00015` vaga e rotas sob `/api/v1/projects/{projectID}/...`), registrar o estado atual v2 + arrumação pós-v2 em produção e remover pendências antigas superadas (redesign anterior, pendências de cadastro público já ligado).

- [ ] **Step 3: Verificar links, consistência contra o código e nome**
  - Run: `sh deploy/ci/checar-nome.sh`
  - Conferir todos os links markdown relativos em `README.md`, `CLAUDE.md` e specs/planos novos, revisar `git diff` contra fatos reais do código, commitar atomicamente em `docs/pos-v2-readme-claude` (sem `[skip ci]`) e enviar para `@rev-seguranca`.

---

### Task 5 (Pós-merge): Limpeza local de worktrees e branches mergeadas

**Files:**
- Operação local no repositório principal após os merges na `main`.

- [ ] **Step 1: Atualizar `main` e remover worktrees temporários**
  - Run: `git checkout main && git pull --ff-only origin main` e `git worktree remove` para `pos-v2-f1`, `pos-v2-f2` e `pos-v2-f3` (após fechamento dos respectivos PRs).
- [ ] **Step 2: Remover branches locais já mergeadas em `main`**
  - Run: `git branch --merged main` (inspecionar e remover apenas branches locais já integradas, preservando `main` e eventuais refs explícitas de arquivo/tag).
  - Expected: `git worktree list` exibindo apenas a árvore principal limpa em `main`.
