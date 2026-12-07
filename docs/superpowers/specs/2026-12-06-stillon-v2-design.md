# StillOn v2 — Spec de Produto e Arquitetura (2026-12-06)

## Decisões fechadas (`/grill-me`)
1. **Escopo em 4 frentes paralelas e independentes (PRs separados):**
   - **Frente 4 (`feat/v2-onboarding-sla`, sem migration):** Onboarding guiado em 3 passos (dispensável) para projetos vazios + faixa de resumo SLA (24h/7d/30d) e latência P50/P95 agregada de `check_rollup_1h` + `checks`.
   - **Frente 1 (`feat/v2-manutencao-status`, migration `00061`):** Janelas de manutenção programada (projeto inteiro ou alvos selecionados; sondas continuam coletando métricas e suprimem incidentes/avisos durante a janela) + timeline manual de updates em incidentes/manutenções na `/p/{slug}` em HTML puro sem JS + cota de 10 janelas futuras ativas.
   - **Frente 2 (`feat/v2-webhook-tls`, migration `00062`):** Canal `webhook` genérico com HTTPS obrigatório em produção, `safedial`, assinatura HMAC-SHA256 (`X-StillOn-Timestamp`, `X-StillOn-Signature`, `X-StillOn-Event`), segredo cifrado (`crypto.Box`) exibido 1 vez no cadastro e ping de verificação + `tls_warn_days` (`7 | 14 | 30`) configurável por alvo.
   - **Frente 3 (`feat/v2-apikeys-badges`, migration `00063`):** API Keys por projeto (`read`/`write`, `stillon_pk_...`, SHA-256 no Postgres, até 5 por projeto, `Authorization: Bearer`) + badges SVG públicos (`GET /badge/{slug}.svg`, `?metric=status|uptime`, cache 60s) exclusivamente para status pages publicadas.
2. **Gratuito sem billing:** apenas cotas anti-abuso em `internal/tenancy/limites.go`.
3. **Sistema visual:** Cohere Clean (`DESIGN.md` + `web/src/sistema.test.ts` + `impeccable detect`), usando Mobbin (Stripe, Braintrust, Mintlify) como referência estrutural e de estados.
4. **Postgres 18 & Segurança:** migrations aditivas com `lock_timeout = '5s'`, RLS (`ENABLE` + `FORCE`), `ON DELETE CASCADE`, `sqlc` sem `SELECT *`, DTOs estritos, negação por padrão, sem segredos em log e zero JS na status page.
