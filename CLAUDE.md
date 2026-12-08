# StillOn: instruções para o Claude

Monitor de uptime em Go (API, sondador, avisos) com painel React embutido. O README é a fonte de
verdade sobre o projeto; este arquivo diz como trabalhar nele e onde o trabalho parou.

## Como trabalhar

- **Tudo em português do Brasil**: respostas, perguntas, commits, PRs e documentação.
- Commits no formato do histórico: `tipo(escopo): descrição em português` (`fix(vps): …`,
  `docs: …`, `test: …`). Mudança na `main` só por PR.
- Antes de dizer que algo funciona, rode e mostre: `go build ./... && go vet ./... && make test`
  (o `make test` precisa do Docker, para o Postgres dos testes). Teste novo só vale depois de
  vê-lo falhar com o código sabotado: teste que passa sem testar nada já apareceu muitas vezes
  neste projeto.
- O CI completo gasta uns 30 min de Actions e o orçamento é curto: mudança só de documentação
  vai com `[skip ci]` no título do commit e do PR.
- O nome anterior do projeto não pode voltar ao repositório: `sh deploy/ci/checar-nome.sh`
  confere (o CI também).
- Nunca peça ao dono que cole senha, token ou chave privada no chat. Segredo vai para o
  gerenciador de senhas dele (Bitwarden, pasta "StillOn") e para a VPS, como o runbook manda.

## Hospedagem: guiada, um passo por vez

O dono nunca tinha usado VPS nem SSH. A hospedagem segue o runbook
[`docs/deploy/vps.md`](docs/deploy/vps.md) (num Mac, com [`docs/deploy/mac.md`](docs/deploy/mac.md)),
e o Claude **guia**: um passo numerado por vez, dizendo onde clicar ou o comando exato, o que deve
aparecer e o porquê em uma frase; espera ele confirmar e confere com o comando do **Confira**
antes do próximo. Antes de qualquer passo que gere um segredo, um passo próprio: "crie a entrada
no Bitwarden". Comandos com `sudo` ou passphrase vão num terminal separado (o `!` do chat do
Claude Code não tem TTY).

Lições da Hostinger: "invalid nameserver structure" = digitou na área **Nameservers** em vez de
**DNS records**; usuário Linux só em minúsculas.

Lições da execução guiada (2026-09-28):

- **Linhas curtas, um comando por bloco.** Heredoc, linha longa e um `.` solto no fim se
  perderam ou se partiram na colagem. No lugar do heredoc do runbook: `cd <pasta>` e vários
  `echo '…' | sudo tee -a <arquivo>`; destino no começo (`install -t .`).
- **Diga onde cada comando roda e o prompt esperado.** Uma sessão SSH caiu em silêncio e o
  comando seguinte rodou no Mac (que também tem `/etc/ssh/sshd_config.d`).
- **Senha e passphrase: colar do Bitwarden, nunca digitar.** A primeira chave SSH se perdeu com uma
  passphrase que não batia. Nada aparece ao colar, e as perguntas de confirmação pedem a colagem
  duas vezes. Copie a passphrase **antes** do `ssh`: o prazo de login do servidor é de 2 min.
- Configuração do Mac sem segredo (ex.: `~/.ssh/config`), o Claude escreve; o dono roda o que
  pede passphrase, `sudo` ou painel.

## Orientação atual (2026-12-07)

O dono trabalha no **Mac** (MacBook Air): a hospedagem e o desenvolvimento partem dele. A suíte Go
passa no macOS (PR #64).

**O StillOn está no ar** em <https://stillon.tech>, publicado em `a552515` (PR #144; run do
`Coolify release` verde e `readyz` 200 em 2026-11-05). **Todo merge na `main` publica sozinho** pelo workflow `Coolify release`
([`.github/workflows/coolify.yml`](.github/workflows/coolify.yml), descrição em
[`deploy/coolify/release/README.md`](deploy/coolify/release/README.md)): ele roda quando o `ci` de um
push na `main` termina com sucesso, confere o SHA exato e envia as imagens à VPS, que é
**compartilhada com outros projetos do dono** (GoblinShift, Duora). Por isso:

- **Merge é deploy.** Antes de dizer que algo está no ar, confira o run do `Coolify release` desse
  SHA (`gh run list --workflow coolify.yml`); nunca anuncie deploy sem conferência.
- **`[skip ci]` não publica.** Commit sem o `ci` da `main` não é publicado. Serve para
  documentação (entra com `gh pr merge --admin`); um PR com código nunca leva `[skip ci]`.
- O environment `production` do GitHub guarda as chaves do release (`COOLIFY_RELEASE_*`).
- A `main` tem ruleset (PR obrigatório e checks). Migrations vão até a 00068 (`00060` retenção de incidentes, `00061` manutenções e status updates, `00062` webhook genérico e `tls_warn_days`, `00063` API keys por projeto, `00064` roteamento seletivo de canais e índice de entregas, `00065` status pages com grupos e assinantes por e-mail, `00066` sondas TCP/DNS e breakdown de latência, `00067` escopo de projeto e RLS em `audit_log`, `00068` suporte a canal Slack em `notif_channels_kind_check`); a 00015 segue vaga para sempre porque `storage.Migrate` recusa número menor que o aplicado. Rotas de recursos vivem só sob `/api/v1/projects/{projectID}/...` (sem rotas legadas nem `ProjetoPadrao`).

**StillOn v4 e Discord D.4 em produção (2026-12-07).** Quatro frentes integradas na `main` sobre a v3 ([spec](docs/superpowers/specs/2026-12-07-stillon-v4-design.md) e [plano](docs/superpowers/plans/2026-12-07-stillon-v4.md)): (1) **Discord D.4** em `deploy/coolify/app.json` ([PR #523](https://github.com/BipoXDXD/stillon/pull/523)), **ativo em produção** após o Passo 7 ([PR #527](https://github.com/BipoXDXD/stillon/pull/527), `infra-fixada` em `95f9f236`, prova real de vínculo/cargo/remoção e prova PKCE S256 documentadas em [relatório](docs/superpowers/reports/2026-12-07-ativacao-discord.md) + emendas `R1`–`R9` na [spec](docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md)); (2) **Canal Slack (Incoming Webhook)** (`00068_canal_slack.sql`, `internal/notify/slack.go` com host literal `https://hooks.slack.com/services/...`, `safedial` sem redirecionamento, escape mrkdwn para `<!channel>`/`<!here>`/`<!everyone>`, `hint` `slack …` sem token, exportação LGPD sem segredos e UI em `PaginaCanais.tsx`); (3) **Clonar Alvo + Polimento 400px + Tailwind v4** (`POST /api/v1/projects/{projectID}/targets/{id}/clone` re-selando headers cifrados com novo AAD e auditando `target.cloned`, botão **Duplicar** no detalhe, seletor de janela `3×2` sem item órfão em `400px` e novos detectores em `web/src/sistema.test.ts`); (4) **Fechamento v4** com `api/openapi.yaml` (`4.0.0`), suíte real `web/e2e/v4.spec.ts` (`axe-core` WCAG 2.2 AA + CSP + `360px`/`390x844`), capturas atualizadas e `README.md`/`CLAUDE.md`.

**StillOn v3 (2026-12-07).** Quatro frentes integradas na `main` sobre a v2 ([spec](docs/superpowers/specs/2026-12-07-stillon-v3-design.md) e [plano](docs/superpowers/plans/2026-12-07-stillon-v3.md)): (1) roteamento seletivo de alertas (`PATCH /channels/{id}/routing`) e histórico paginado de entregas (`GET /channels/{id}/deliveries`); (2) grupos visuais (`group_name`), feeds públicos (`/p/{slug}.atom` e `/p/{slug}/summary.json` com `CORP: cross-origin` no `200 OK`) e assinatura por e-mail sem JS (double opt-in + `List-Unsubscribe: One-Click`); (3) sondas TCP (`tcp://host:port`) e DNS (`dns://hostname` `A`/`AAAA`/`CNAME`/`TXT`/`MX` com `dns_mismatch`) via `safedial` + breakdown `dns_ms`/`tcp_ms`/`tls_ms`/`ttfb_ms` em checks HTTP/TCP/DNS; (4) OpenAPI 3.1 embutida (`GET /api/openapi.yaml` e HTML estático Cohere Clean `GET /api/docs`), API keys ampliadas (`sla-summary`, `maintenances*`, `updates` e `channels/{id}/deliveries`) e trilha de auditoria por projeto (`GET /api/v1/projects/{projectID}/audit-logs` para `owner`/`manager` + seção **Auditoria** em Membros + `audit_logs` na exportação LGPD sem `ip_hash`).

**StillOn v2 e arrumação pós-v2 (2026-12-06).** A v2 foi entregue na `main` e publicada em produção (PRs `#511`–`#515`, visual Cohere Clean em [`DESIGN.md`](DESIGN.md)): landing page `/`, onboarding guiado + resumo SLA (`GET /api/v1/projects/{projectID}/sla-summary`), janelas de manutenção programada + timeline de updates manuais na `/p/{slug}` sem JS, webhook genérico assinado (HMAC-SHA256) + `tls_warn_days` (`7`/`14`/`30`), API Keys por projeto (`Bearer stillon_pk_...`, escopos `read`/`write`, até 5 por projeto) e badges SVG públicos (`/badge/{slug}.svg` e `?metric=uptime`). A arrumação pós-v2 ([spec](docs/superpowers/specs/2026-12-06-pos-v2-arrumacao-design.md) e [plano](docs/superpowers/plans/2026-12-06-pos-v2-arrumacao.md)) fecha `Cross-Origin-Resource-Policy: cross-origin` exclusivamente em `200 OK` de `/badge/{slug}.svg` e `/og-stillon.png`, exportação LGPD completa (`maintenances`, `status_updates` e `api_keys` sem segredos), E2E real v2 + a11y + crítica de design, atualização documental e limpeza local de branches mergeadas.

**Cadastro público ativado em produção (2026-12-05).** O fluxo `/signup` foi ligado em produção após o Passo 7 no commit de infraestrutura `8743e97c`, usando remetente `StillOn <avisos@stillon.tech>` no domínio raiz `stillon.tech` (caixa no Zoho e envio pelo Resend), Cloudflare Turnstile em modo Managed e textos legais na versão `2026-12-05` com operador `Return to Monkey Corporation` (`contact@stillon.tech`).

**VPS (conferido na API da Hostinger em 2026-11-05).** A produção tem Coolify, está paga até
2027-10-17 e sem renovação automática. A anterior foi cancelada de propósito e venceu em 2026-10-25:
não perguntar sobre a renovação dela.

O `checar-vps.sh` não roda nativo no Mac (o `stillon-entrada` fixa um `PATH` de Ubuntu e o tar do
deploy é `amd64`): localmente, ele roda num Ubuntu descartável com o socket do Docker e
`DOCKER_DEFAULT_PLATFORM=linux/amd64`; o bloco 9 (backup) só fecha no job `vps` do CI.

O histórico (execução guiada na VPS, Task 6, deploys de 2026-10-14, revisões e redesign até o PR 3)
fica em [2026-10-14](docs/superpowers/reports/2026-10-14-continuacao.md) e
[2026-11-05](docs/superpowers/reports/2026-11-05-continuacao.md).

## Registro histórico (2026-09-28)

- `main` = PRs #1–#24 integrados (Planos 1–11 e a renomeação); imagem publicada em
  `ghcr.io/bipoxdxd/stillon`. PR #25 (spec sem o Fly, `.DS_Store`) aberto.
- **Runbook: blocos 0, 1 e 2 feitos.** Blocos 0 e 1 no Linux; o 2 no Mac (MacBook Air), depois da
  seção "Trocando de computador" do `mac.md`. Já existem: VPS Hostinger KVM 2 com Ubuntu 24.04
  (o IP está no `~/.stillon-vps` do Mac); domínio `stillon.tech` com o registro `A`; Resend com
  `avisos.stillon.tech` verificado (remetente `StillOn <alertas@avisos.stillon.tech>`); check
  "StillOn" no healthchecks.io; todos os segredos no Bitwarden.
- **A chave `stillon-admin` foi refeita no Mac** (a passphrase guardada não abria a antiga): chave,
  passphrase e a pública nova no Bitwarden e no painel. Usuário da VPS: o `EU` do `~/.stillon-vps`, com `sudo`.
  No Mac: `~/.stillon-vps` e `Host stillon` no `~/.ssh/config` (com `ServerAliveInterval 30`).
- Bloco 2 conferido: SSH só por chave e sem root (provado de fora), `fail2ban`, `ufw` e firewall
  do painel (só 22, 80 e 443; o `ping` não responde), atualizações automáticas com reinício às
  04:30. O terminal do navegador pede login depois do 2.7, e **root com a senha de root** entra.
- **Próximo: bloco 3** (Docker, `/opt/stillon`, segredos, chave do backup). Antes do 3.5, no Mac:
  `brew install age nmap`.
