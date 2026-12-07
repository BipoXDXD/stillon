# StillOn v3 — Spec de Produto e Arquitetura (2026-12-07)

## 1. Objetivo
Elevar o **StillOn** (<https://stillon.tech>) a um monitor de disponibilidade completo mantendo o DNA do projeto: binário Go único (`//go:embed`), PostgreSQL 18 com RLS estrito por projeto, painel React Cohere Clean (WCAG 2.2 AA), páginas de status públicas **100% sem JavaScript** e plano gratuito com cotas anti-abuso em `internal/tenancy/limites.go`.

## 2. Decisões fechadas (`/grill-me`)

### 2.1 Abordagens escolhidas e alternativas descartadas
1. **Histórico de entregas e roteamento de alertas (Frente 1):**
   - *Escolha:* reaproveitar a tabela `notifications` (que já registra `status`, `attempts`, `last_error`, `created_at` e `sent_at`) com novo índice `(channel_id, created_at DESC, id DESC)`, adicionando `route_scope` (`'all' | 'filtered'`) e `route_events` em `notif_channels` + tabelas de vínculo `notif_channel_tags`, `notif_channel_targets` e `notif_channel_heartbeats` (lógica OR entre tags/alvos/heartbeats selecionados).
   - *Descartado:* criar tabela duplicada `notification_deliveries` (aumentaria escrita transacional e risco de dessincronização).
2. **Status Page v3 sem JavaScript (Frente 2):**
   - *Escolha:* manter `/p/{slug}` e `/p/{slug}/*` **100% sem JS** (sem Turnstile externo), protegendo o formulário de assinatura por e-mail com: (a) `allow_subscriptions bool NOT NULL DEFAULT false` (opt-in explícito do dono), (b) rate limit por IP em `ip_rate_limits`, (c) teto diário de confirmações em `status_page_subscriber_daily`, (d) double opt-in em dois passos (`GET` exibe botão de confirmação; apenas `POST` efetiva, imune a prefetchers), (e) cota de `50` assinantes ativos no plano gratuito (`500` para operador) e (f) resposta neutra anti-enumeração + descadastro em 1 clique (`List-Unsubscribe`).
   - *Complementos:* `group_name` opcional em `status_page_items`, feed Atom `GET /p/{slug}.atom` e projeção JSON `GET /p/{slug}/summary.json`.
   - *Descartado:* incluir JS do Cloudflare Turnstile em `/p/{slug}` (viola o princípio zero-JS de `PRODUCT.md` e `AGENTS.md`).
3. **Sondas TCP e DNS + breakdown de latência (Frente 3):**
   - *Escolha:* estender `targets` com `kind` (`'http' | 'tcp' | 'dns'`, default `'http'`), `dns_record_type` (`'A' | 'AAAA' | 'CNAME' | 'TXT' | 'MX'`) e `dns_expected`, mais colunas nullable em `checks` (`dns_ms`, `tcp_ms`, `tls_ms`, `ttfb_ms`, metadata-only no Postgres 18) e `error_kind = 'dns_mismatch'`.
   - *Benefício:* TCP e DNS herdam automaticamente `checks`, `check_rollup_1h`, SLA, incidentes, tags, janelas de manutenção, status page, roteamento de alertas e API Keys.
   - *Descartado:* tabelas separadas `tcp_targets`/`dns_targets` (duplicaria pipeline de avaliação, incidentes e rollup).
4. **OpenAPI 3.1, API Keys ampliadas e Audit Log por projeto (Frente 4):**
   - *Escolha:* arquivo canônico `api/openapi.yaml` embutido via `//go:embed`, servido em `GET /api/openapi.yaml` e `GET /api/docs` (HTML estático limpo Cohere Clean sem CDN externa, compatível com CSP estrita) + teste Go anti-drift `TestOpenAPICobreTodasAsRotasV1`. API Keys passam a cobrir `sla-summary` (`read`), `maintenances*` (`read`/`write`), `incidents/{id}/updates` e `maintenances/{id}/updates` (`write`), e `channels/{id}/deliveries` (`read`), mantendo bloqueio em `/me`, sessões, 2FA, membros, convites, CRUD de API Keys e `/audit-logs`. `audit_log` ganha `project_id`, `api_key_id` e RLS para leitura por `owner` e `manager` via `GET /api/v1/projects/{projectID}/audit-logs`.
5. **Exportação LGPD (`internal/exportacao`):**
   - Cada frente atualiza `internal/exportacao` no próprio PR. Assinantes públicos da status page são terceiros externos e entram **apenas como contagem agregada** (`allow_subscriptions`, `active_subscriber_count`), nunca com e-mail ou PII de terceiros.

## 3. Restrições Globais de Engenharia e Segurança
- **Migrations (`00064`–`00067`):** aditivas com `SET lock_timeout = '5s'`, RLS `ENABLE` + `FORCE` + `NULLIF(current_setting(...), '')`, `ON DELETE CASCADE`, provas obrigatórias em `internal/storage/rls_projeto_test.go`; `00015` segue vaga para sempre; policies de `projects` não citam `app.scope` nem `app.public_slug`.
- **Rotas e Contratos:** todo recurso de projeto vive exclusivamente em `/api/v1/projects/{projectID}/...` e deve estar coberto em `projetos_integration_test.go`, `recursos_sessao_viva_integration_test.go`, `dto_estrito_internal_test.go`, `papeis_rotas_integration_test.go`, `rotas_negar_por_padrao_integration_test.go` e `TestContaNaoConfirmadaNaoCriaPorNenhumaRota`.
- **Segurança & Linters:** `sqlc` sem `SELECT *`, zero alertas `gosec` (`G101`/`G115`) e `CodeQL`, sem segredos em logs (`LogValue`), `safedial` anti-SSRF/anti-DNS-rebinding em toda conexão externa (HTTP, webhook, TCP e DNS), CORP `cross-origin` **somente** em `200 OK` de ativos públicos incorporáveis/feeds (`/badge/{slug}.svg`, `/og-stillon.png`, `/p/{slug}.atom`, `/p/{slug}/summary.json`), mantendo `same-origin` em `404`/`503`, SPA e `/api/*`.
- **UI (`DESIGN.md` — Cohere Clean):** verde floresta OKLCH hue 156 (zero azul/índigo), `Fraunces` + `Source Sans 3`, `tabular-nums`, alvos de toque `>= 44 px`, estados `loading`/`empty`/`error`, `role="alert"`, claro/escuro em `360px` e `390x844`, `axe-core` WCAG 2.2 AA.

## 4. Sequência de Frentes e Ordem de Merge
Desenvolvimento paralelo em 4 worktrees temporárias sob `StillOn-wt/` com merge sequencial **`F1 → F2 → F3 → F4`** na `main`:
1. **Frente 1 (`feat/v3-roteamento-entregas`, `00064`):** roteamento de alertas + histórico de entregas.
2. **Frente 2 (`feat/v3-statuspage-assinantes`, `00065`):** grupos na status page + `.atom` + `summary.json` + assinatura por e-mail sem JS.
3. **Frente 3 (`feat/v3-sondas-tcp-dns-timing`, `00066`):** sondas TCP/DNS com `safedial` + breakdown DNS/TCP/TLS/TTFB.
4. **Frente 4 (`feat/v3-openapi-apikeys-auditoria`, `00067`):** OpenAPI 3.1 + `/api/docs` + API Keys ampliadas + Audit Log no painel + E2E v3 + atualização de `README.md`/`CLAUDE.md`.
