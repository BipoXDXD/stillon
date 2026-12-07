# StillOn pós-v2 — Spec de Arrumação, Conformidade e E2E (2026-12-06)

**Base:** `origin/main` (`1ac2d74a`, após PRs `#511`–`#515` do StillOn v2)  
**Execução em paralelo:** 3 worktrees isolados (`pos-v2-f1`, `pos-v2-f2`, `pos-v2-f3`) + revisão independente antes do merge.

---

## 1. Contexto e Objetivo

Os PRs `#511`–`#515` entregaram o **StillOn v2** em produção: landing page `/`, onboarding guiado e resumo SLA (`24h`/`7d`/`30d`, `P50`/`P95`), janelas de manutenção programada e updates manuais na `/p/{slug}` sem JavaScript, webhook genérico assinado (HMAC-SHA256) com `tls_warn_days` (`7`/`14`/`30`), API Keys por projeto e badges SVG públicos.

Esta arrumação pós-v2 fecha cinco pendências técnicas identificadas na revisão final do v2:

1. **Cabeçalhos `Cross-Origin-Resource-Policy` (`cross-origin` apenas nos recursos incorporáveis):** permitir que `/badge/{slug}.svg` (200 OK) e `/og-stillon.png` (200 OK) sejam carregados por READMEs externos (GitHub) e crawlers Open Graph/Twitter sem relaxar o isolamento `same-origin` do restante da aplicação.
2. **Exportação LGPD completa (`GET /api/v1/me/export`):** incluir os recursos introduzidos no v2 (`maintenances`, `status_updates` e `api_keys`) no JSON versionado `"stillon-export"`, preservando a garantia estrita de nunca expor segredos (`key_hash`, `signing_secret_enc` / `whsec_...`) nem vazar projetos alheios.
3. **E2E real v2, acessibilidade e crítica de design:** cobrir as jornadas da v2 contra o binário Go + Postgres reais em `web/e2e/v2.spec.ts` (sem mocks e sem `skip`), auditar acessibilidade (`@axe-core/playwright`), CSP e layout mobile (`360px`) em ambos os temas e aplicar polimento pontual guiado por `/design-critique`.
4. **Atualização documental e rastreabilidade:** registrar a spec v2 no repositório, formalizar esta spec e o plano da arrumação, e atualizar `README.md` e `CLAUDE.md` refletindo fielmente o código entregue.
5. **Limpeza local pós-merge:** remover os worktrees temporários e as branches locais já integradas à `main`.

---

## 2. Arquitetura e Requisitos por Frente

### 2.1 Frente 1 — CORP e Exportação LGPD (`feat/pos-v2-corp-exportacao`)

#### Cabeçalhos `Cross-Origin-Resource-Policy` (CORP)
- `middleware.SecurityHeaders` ([`internal/httpapi/middleware/secheaders.go`](../../../internal/httpapi/middleware/secheaders.go)) aplica `Cross-Origin-Resource-Policy: same-origin` em todas as cadeias HTTP.
- **Exceções estritas (somente `200 OK`):**
  - `GET/HEAD /badge/{slug}.svg` em `BadgeHandlers.Badge` ([`internal/httpapi/badgehandlers.go`](../../../internal/httpapi/badgehandlers.go)): definir `Cross-Origin-Resource-Policy: cross-origin` no bloco de headers de sucesso (`http.StatusOK`). Respostas `404` (rascunho, ausente ou sem `.svg`) e `503` (erro de consulta) passam por `pagina()` e **devem permanecer `same-origin`**.
  - `GET/HEAD /og-stillon.png` em `Painel.servirArquivo` ([`internal/webui/webui.go`](../../../internal/webui/webui.go)): definir `Cross-Origin-Resource-Policy: cross-origin` exclusivamente quando `nome == "og-stillon.png"`. Todos os demais arquivos (`index.html`, `/assets/*`, `/favicon*.svg`, `/tema.js`, `/fonts/*`) e respostas de erro (`404`, `405`, `503`) **devem permanecer `same-origin`**.
- **Provas exigidas:** testes unitários e de integração garantindo `cross-origin` em `200 OK` de `/badge/{slug}.svg` (com e sem `?metric=uptime`) e `/og-stillon.png`, e `same-origin` em `404` do badge e em `/`, `/favicon.svg`, `/tema.js` e `/assets/index-abc123.js`.

#### Exportação LGPD completa (`internal/exportacao/exportacao.go`)
- **Sem nova migration:** as tabelas `maintenance_windows`, `maintenance_window_targets`, `status_updates` (`00061`) e `project_api_keys` (`00063`) já existem com `ENABLE` + `FORCE ROW LEVEL SECURITY` e políticas de projeto.
- **Queries SQL (`sqlc`, sem `SELECT *`):**
  - `internal/storage/queries/maintenances.sql`: adicionar `ListAllMaintenanceWindowsForExport :many` e `ListAllStatusUpdatesForExport :many` sem `LIMIT`, filtrando por `project_id` sob `InProjectTx` e ordenadas de forma determinística (`DESC, id DESC`).
  - `internal/storage/queries/apikeys.sql`: adicionar `ListTodasChavesProjeto :many` (mantendo o prefixo `ChaveProjeto` para evitar falso positivo de `gosec G101`), retornando chaves ativas **e revogadas** do projeto sem jamais selecionar `key_hash`.
- **Contrato JSON (`internal/exportacao/exportacao.go`):**
  - Em `projeto`, adicionar os campos:
    - `maintenances`: `id`, `title`, `message`, `starts_at`, `ends_at`, `scope`, `target_ids`, `created_at` (com `target_ids` carregados via `ListMaintenanceWindowTargets` somente quando `len(ids) > 0`).
    - `status_updates`: `id`, `incident_id`, `maintenance_id`, `status`, `body`, `created_at`.
    - `api_keys`: `id`, `name`, `prefix`, `scope`, `created_at`, `last_used_at`, `revoked_at`.
  - Todos os slices devem sair como `[]` quando vazios (nunca `null`).
  - **Segredos nunca exportados:** atualizar o comentário do pacote deixando explícito que `key_hash` de API Keys e `signing_secret_enc` (`whsec_...`) de webhooks nunca entram na exportação.
- **Provas exigidas (`internal/exportacao/exportacao_test.go`):** atualizar `TestExportacaoChavesDaVersao1`, semear manutenção (`scope='targets'`), `status_update`, canal `webhook` com segredo `whsec_` cifrado, API Keys (ativa e revogada com `key_hash` real) e projeto alheio, com prova negativa garantindo que nenhum segredo, `key_hash`, URL de webhook nem dados de projeto alheio apareçam nos bytes exportados.

---

### 2.2 Frente 2 — E2E Real v2, A11y e Design Critique (`test/pos-v2-e2e-v2`)

- **Suíte E2E real (`web/e2e/v2.spec.ts`):** seguir o padrão de `web/e2e/jornadas.spec.ts` (`RECARGA_DOS_BALDES_MS`, pilha `desfazer` no `afterEach`, helpers de rate limit, zero `skip`) contra o binário Go e Postgres reais:
  1. **Jornada 1 (Onboarding e SLA):** criar projeto temporário vazio pela API, verificar os 3 passos do guia `OnboardingDoProjeto` e dispensá-lo; validar a faixa `FaixaDeSLA` (`24h`/`7d`/`30d` e `P50`/`P95`).
  2. **Jornada 2 (Manutenções e Status Page zero-JS):** agendar janela de manutenção, publicar update manual, abrir `/p/{slug}` e confirmar renderização HTML pura sem JavaScript, CSP íntegra e textos visíveis, com limpeza garantida no `afterEach`.
  3. **Jornada 3 (Webhook HMAC e `tls_warn_days`):** validar recusa de URL privada/HTTP (`http://127.0.0.1/hook`) no cadastro de canal webhook sem criar o canal; alterar `tls_warn_days` (`7` → `30`) no formulário de alvo e comprovar persistência após reload.
  4. **Jornada 4 (API Keys e Badge SVG + CORP):** criar API Key `read` em Membros com exibição única de `stillon_pk_...`, confirmar `200` em `GET /api/v1/projects/{id}/targets`, `403` em `POST`, revogar e confirmar `401`; validar `/badge/{slug}.svg` (`200 image/svg+xml`, `<img>` com `naturalWidth > 0` na página de Status page publicada) e, após rebase com Frente 1, validar `Cross-Origin-Resource-Policy: cross-origin` em `/badge/{slug}.svg` e `/og-stillon.png`.
  5. **A11y & Mobile:** executar `@axe-core/playwright`, checagem de violações CSP e ausência de overflow horizontal em `360px` (temas claro e escuro) nas novas seções v2.
- **Crítica de design e polimento pontual:** revisão independente via `/design-critique` sobre os componentes v2 (`OnboardingDoProjeto.tsx`, `FaixaDeSLA.tsx`, `SecaoManutencoes.tsx`, `SecaoChavesAPI.tsx`, `PaginaCanais.tsx`, `PaginaStatusPage.tsx`, `CertificadoDoAlvo.tsx`, `FormularioAlvo.tsx`) respeitando estritamente `DESIGN.md` (Cohere Clean) e `web/src/sistema.test.ts`.

---

### 2.3 Frente 3 — Documentação, Specs e Plano (`docs/pos-v2-readme-claude`)

- Preservar `docs/superpowers/specs/2026-12-06-stillon-v2-design.md` no histórico versionado.
- Registrar esta spec (`docs/superpowers/specs/2026-12-06-pos-v2-arrumacao-design.md`) e o plano em formato `/writing-plans` (`docs/superpowers/plans/2026-12-06-pos-v2-arrumacao.md`).
- Atualizar `README.md` (mantendo a linha 1 intacta por exigência de `deploy/ci/checar-nome.sh`) para cobrir Webhook genérico assinado (HMAC-SHA256, `X-StillOn-Timestamp`, `X-StillOn-Signature`, `X-StillOn-Event`, segredo `whsec_` único, HTTPS em produção, anti-SSRF via `safedial`), Landing `/`, onboarding + SLA (`24h`/`7d`/`30d`, `P50`/`P95`), manutenções + updates na status page zero-JS, `tls_warn_days` (`7`/`14`/`30`), API Keys por projeto (`Bearer stillon_pk_...`, `read`/`write`, até 5 por projeto), badges SVG públicos (`/badge/{slug}.svg` e `?metric=uptime`, CORP `cross-origin`) e limpar de "O que ficou de fora, e por quê" os itens já entregues.
- Atualizar `CLAUDE.md` (migrations até `00063` com `00015` vaga e rotas sob `/api/v1/projects/{projectID}/...`, orientação atual com v2 + arrumação pós-v2 em produção e remoção de pendências antigas superadas).

---

### 2.4 Limpeza Local de Branches Mergeadas

- Após a integração das três frentes na `main`, remover os worktrees temporários (`StillOn-wt/pos-v2-f1`, `pos-v2-f2`, `pos-v2-f3`) e podar as branches locais já contidas em `origin/main` (`git branch --merged main`), preservando apenas `main` e eventuais backups/arquivos locais não rastreados explícitos.

---

## 3. Restrições Globais e Critérios de Aceite

- **Idioma e higiene de nomes:** tudo em `pt-BR` (termos técnicos em inglês preservados); `sh deploy/ci/checar-nome.sh` deve retornar `nome: tudo certo`.
- **Segurança e banco:** nenhuma nova migration; nenhuma seleção ou exposição de `key_hash` ou `signing_secret_enc`; `sqlc` sem `SELECT *`; zero `[skip ci]` nos commits/PRs das frentes.
- **Execução no Mac (16 GB RAM):** nunca rodar `Testcontainers` (Frente 1) e `Playwright` (Frente 2) ao mesmo tempo; usar `-p 1` nos testes Go com Postgres real.
- **Portas de aprovação:** cada frente passa por revisor independente (`@rev-seguranca` para Frentes 1 e 3; `@rev-design-e2e` para Frente 2) antes de seguir para PR e merge na `main`.
