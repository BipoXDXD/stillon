# StillOn v4 — Spec de Produto e Arquitetura (2026-12-07)

## 1. Objetivo
Consolidar o **StillOn** (<https://stillon.tech>) na v4 fechando quatro frentes práticas de produto, operação e ergonomia sobre a base v3, sem abrir mão do DNA do projeto: binário Go único (`//go:embed`), PostgreSQL 18 com RLS `ENABLE` + `FORCE` por projeto, painel React **Cohere Clean** (WCAG 2.2 AA, claro/escuro), status pages públicas **100% sem JavaScript** e cotas anti-abuso em `internal/tenancy/limites.go`.

## 2. Escopo da v4 e Decisões Fechadas

### 2.1 Abordagens escolhidas e alternativas descartadas

1. **Higiene local e coordenação no Mac 16 GB RAM (pré-requisito operacional):**
   - *Escolha:* trabalhar com worktrees dedicadas sob `StillOn-wt/` (`v4-f1-discord-d4`, `v4-f2-canal-slack`, `v4-f3-ergonomia-polimento`, `v4-f4-fechamento-docs-e2e`), sem uso de `git stash` compartilhado, com `git add <caminho>` explícito por arquivo e turno coordenado para qualquer carga pesada (Testcontainers, `make e2e` ou `capturas.config.ts`), rodando no máximo um comando pesado por vez com `-p 1`.
   - *Descartado:* rodar Testcontainers/Playwright em paralelo entre frentes (causa saturação de CPU/RAM em 16 GB e falsos timeouts em `httpapi` e Argon2id).

2. **Discord D.4 — Exposição opcional das variáveis de vinculação no Coolify (Frente 1, PR `#523`):**
   - *Escolha:* rebasear a entrega `feat/discord-d4` sobre a `main` v3 preservando integralmente v2/v3, expondo as 6 variáveis (`DISCORD_BOT_TOKEN`, `DISCORD_GUILD_ID`, `DISCORD_INVITE_URL`, `DISCORD_OAUTH_CLIENT_ID`, `DISCORD_OAUTH_CLIENT_SECRET`, `DISCORD_VERIFIED_ROLE_ID`) em `deploy/coolify/app.json` com expansão opcional de default vazio (`${VAR:-}`) e coerência verificada em `internal/config/infra_fixada_test.go` e `internal/config/manifestos_coolify_test.go`.
   - *Benefício:* o deploy contínuo (`Coolify release`) continua saudável com a vinculação Discord desligada até a ativação guiada com os segredos do Bitwarden e MFA.
   - *Descartado:* exigir `${VAR:?}` obrigatória no manifesto antes da ativação em produção (quebraria o boot do container em `stillon.tech`).

3. **Canal de notificação Slack via Incoming Webhook (Frente 2, PR `#524`):**
   - *Escolha:* adicionar `KindSlack = "slack"` na tabela `notif_channels` (`00068_canal_slack.sql`, ampliando `notif_channels_kind_check`), reutilizando a mesma fila transacional no Postgres (`notifications`), políticas de cadência do Discord (`30 min` curto / `6 h` longo) e o fluxo de roteamento seletivo e entregas paginadas da v3.
   - *Segurança específica do Slack (`internal/notify/slack.go`):*
     - URL validada com corte `maxSlackURL = 512`, `https` obrigatório, sem credenciais (`u.User == nil`), sem porta explícita, sem `?`/`#`/`Opaque`, caminho estrito `^/services/[A-Za-z0-9]{1,32}/[A-Za-z0-9]{1,32}/[A-Za-z0-9]{16,128}$` e reconstrução literal da origem `"https://hooks.slack.com"`.
     - Cliente HTTP via `safedial.NewClient(0)` com `semSeguirRedirect`, `User-Agent` próprio e drenagem controlada do corpo; URL/token nunca aparecem em erro, log, resposta de API (`hint` exibe apenas `"slack …" + últimos 4 chars` do penúltimo segmento `B...`, nunca o token final) ou exportação LGPD (`DestinoExportavel`).
     - Escape explícito de mrkdwn (`escaparTextoSlack`: `&` → `&amp;`, `<` → `&lt;`, `>` → `&gt;`) e `unfurl_links: false` / `unfurl_media: false` no payload JSON, neutralizando `<!channel>`, `<!here>`, `<!everyone>`, `<!subteam^...>` e `<url|label>`.
   - *Descartado:* OAuth Slack App completo com tokens de bot e refresh (exigiria gestão de scopes/instalações fora do modelo simples de webhook por canal e aumentaria a superfície de segredos).
   - *CI (`e2e`):* elevado `timeout-minutes: 30` no job `e2e` de `.github/workflows/ci.yml` para comportar a execução serial das suítes E2E acumuladas até a v4 sem estourar o teto do runner.

4. **Clonar Alvo (`POST /api/v1/projects/{projectID}/targets/{id}/clone`) + Polimento 400px e `sistema.test.ts` (Frente 3, PR `#525`):**
   - *Escolha (Backend):* seguir fielmente o padrão de `heartbeat.Service.Clone`:
     - Em `internal/targets/service.go`, `Clone` exige `tenancy.PermEditMonitors` dentro de `storage.InProjectScopeTx`, carrega o alvo e suas tags, re-sela `HeadersEnc` com o **novo `target_id` como AAD** (`OpenHeaders` + `SealHeaders`, garantindo isolamento criptográfico por linha), trunca o nome para respeitar `maxNameRunes` + `CloneSuffix` (`" (cópia)"`), aplica as mesmas guardas de cota do titular, `CONTENT_RULES_PER_HOST` e intervalo mínimo do plano (`recusarAlvoAcimaDosTetos`), insere o alvo limpo (sem checks, incidentes ou leitura TLS prévia, `next_run_at = now`) e registra `target.cloned` no `audit_log` do projeto.
     - Rota `POST /api/v1/projects/{projectID}/targets/{id}/clone` atrás de `noProjetoRecurso(criacao(...))` (aceita sessão humana e API Key `write`; `read` recebe `403`, `viewer` recebe `403`, cross-project recebe `404`), retornando `201 Created` com `targetResponse` sem valores de headers.
   - *Escolha (Frontend & Sistema Visual):*
     - Botão secundário **"Duplicar"** em `PaginaDetalhe.tsx` (visível com `edit_monitors`), navegando para `/targets/{novoID}` com feedback `"Alvo duplicado."` e tratamento de `409`/erros via `ErroDoFormulario`.
     - No seletor de janela (`OPCOES_DE_JANELA` em `PaginaDetalhe.tsx` + `ControleSegmentado`), aplicar grade `3×2` em larguras estreitas (`grid w-full grid-cols-3 sm:inline-flex sm:w-auto`), eliminando o botão `"90 dias"` órfão em `360px`/`400px` sem perder `min-h-11` (`>= 44 px`).
     - Endurecer `web/src/sistema.test.ts` contra escapes específicos do Tailwind v4 (`p-(--x)`, `rounded-(--x)`, `text-(--cor)`, `bg-(--cor)`, `shadow-(--s)`, `border-(--x)`, `ring-(--x)`, `m-(--x)`, `gap-(--x)`, `font-[500]`, `drop-shadow-*` e `leading-[1.1]`) e corrigir eventuais ocorrências em `web/src/`.
   - *Descartado:* clonar via formulário pré-preenchido apenas no frontend (não re-selaria headers cifrados cujos valores o cliente nunca recebe de volta e não auditaria `target.cloned`).

5. **Fechamento v4 — OpenAPI 3.1, Suíte E2E v4, Capturas e Documentação (Frente 4):**
   - *Escolha:* atualizar `api/openapi.yaml` (esquemas `Channel` / `ChannelCreateRequest` com `'slack'`, rota `POST /api/v1/projects/{projectID}/targets/{id}/clone`, descrição de ações de auditoria incluindo `target.cloned` e versão `4.0.0`), criar `web/e2e/v4.spec.ts` cobrindo Slack (recusa SSRF/domínio inválido em `role="alert"`), Duplicar alvo (UI + API Key `read` `403` vs `write` `201`) e auditoria `@axe-core/playwright` + CSP + `360px`/`390x844` claro/escuro, além de atualizar `README.md` (preservando a linha 1 de `checar-nome.sh` e movendo Slack, TCP e DNS de "fora do escopo" para entregas reais), `CLAUDE.md` e capturas visuais em `docs/design/painel-depois/`.

## 3. Metas, Não-metas e Anti-metas
- **Metas:**
  - Zero regressões de multi-tenancy/RLS, OpenAPI anti-drift (`TestOpenAPICobreTodasAsRotasV1`) e contratos de rotas (`projetos_integration_test.go`, `recursos_sessao_viva_integration_test.go`, `dto_estrito_internal_test.go`, `papeis_rotas_integration_test.go`, `rotas_negar_por_padrao_integration_test.go`, `TestContaNaoConfirmadaNaoCriaPorNenhumaRota`).
  - Paridade de segurança do canal Slack com Discord/Webhook (`safedial`, host fixo, sem redirecionamento, sem vazamento de URL/token e escape de menções).
  - Suíte E2E v4 verde sem `test.skip` contra o binário Go + PostgreSQL 18 real e zero violações WCAG 2.2 AA / CSP / overflow horizontal.
- **Não-metas:**
  - OAuth Slack App multi-workspace ou canais privados via bot token.
  - Clonagem de histórico de checks, incidentes ou leitura TLS junto com o alvo.
  - Telegram, sondas ICMP, sondas multi-região, SSE/WebSocket no painel, domínio customizado na status page, réplica/PITR de banco ou métricas raspadas em produção.
- **Anti-metas:**
  - Expor segredos/URLs de Slack em respostas JSON, logs `slog`, erros ou exportação LGPD.
  - Quebrar produção com variáveis Discord obrigatórias antes da ativação guiada.
  - Enfraquecer `sistema.test.ts` ou introduzir classes fora dos tokens/escala para acomodar a grade `3×2` em `400px`.

## 4. Restrições Globais de Engenharia e Operação
- **Migrations (`00068_canal_slack.sql`):** `SET LOCAL lock_timeout = '5s';`, `00015` vaga para sempre, `Down` reversível; nenhuma policy de `projects` pode citar `app.scope` ou `app.public_slug`.
- **Linters e Segurança:** `go build ./...`, `go vet ./...`, `make lint` (`staticcheck`), `make sec` (`gosec`, `govulncheck`), `sh deploy/ci/checar-nome.sh`, `npm --prefix web run typecheck`, `npm --prefix web run lint` (`oxlint --deny-warnings`) e `npm --prefix web run test` verdes sem `skip`.
- **UI (`DESIGN.md` — Cohere Clean):** verde floresta OKLCH `hue 156` (zero azul/índigo), `Fraunces` + `Source Sans 3`, `tabular-nums`, alvos de toque `>= 44 px`, `ErroDoFormulario` (`role="alert"`), estados `loading`/`empty`/`error`.
- **Merge e Deploy:** desenvolvimento em 4 worktrees sob `StillOn-wt/` com integração ordenada **`F1 → F2 → F3 → F4`** na `main`. Merge na `main` dispara `ci` + `Coolify release` para `stillon.tech`.
