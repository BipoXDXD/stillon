# StillOn — Desenho do Restante da Etapa (Frentes 1 a 5)

**Data:** 2026-12-05  
**Status:** Especificação de coordenação pronta para planejamento detalhado (`writing-plans`)  
**Raiz exclusiva:** `/Users/01bipo/Documents/Projetos/Go/StillOn`  
**Referência de infra fixada vigente:** `0de8f31d5fb5d6b6cb50d6f4b0ca5861633be0f8` (`deploy/coolify/infra-fixada`)

---

## 1. Intenção e Porquê

Com o sub-PR `6.6a` já preparado e revisado na branch local `feat/cadastro-6-6a`, restam cinco frentes distintas até fechar a etapa atual do StillOn sem misturar riscos nem desperdiçar execuções de CI/deploy automático:

1. **Higiene de dependências (Frente 1 — Dependabot `#496`–`#500`)**: absorver atualizações seguras e verdes (`#499`, `#500`) e encerrar PRs estruturalmente incompatíveis com a política de digest único do Postgres 18 (`#496`–`#498`).
2. **Aposentadoria da trilha manual legada (Frente 2 — `.github/workflows/deploy.yml`)**: remover o workflow obsoleto e desativado no GitHub sem quebrar `backup.yml` nem o contrato do job `workflows`/`vps` no CI.
3. **Resolução do restante seguro da issue `#411` (Frente 3 — PR 3A + PR 3B)**: eliminar travamento indefinido de mutações autenticadas comuns e flakiness de relógio real no painel (PR 3A), e alinhar documentação/comentários sem alterar comportamento de produção (PR 3B).
4. **Publicação do cadastro público (Frente 4 — D2 + `6.6a` + Passo 7 + `6.6b`)**: remover os marcadores `[operador]`/`[contato do operador]`, subir o manifesto já preparado e validar o fluxo real em produção.
5. **Ativação da vinculação Discord (Frente 5 — `D.4`)**: executar a Task 10 do plano do Discord em lote próprio depois do cadastro estabilizado.

Como **todo merge na `main` sem `[skip ci]` dispara publicação automática em produção** via `Coolify release` (`.github/workflows/coolify.yml`), a separação por frentes e o sequenciamento explícito impedem que correções de código, documentação, manifestos e dependências colidam no mesmo corte.

> **Nota de autoria das decisões:** Todas as escolhas de arquitetura, corte de escopo, ordem de execução e contratos descritos neste documento são **decisões da coordenação (Orquestrador Neon High)** — nunca atribuídas ao dono do repositório. Ao dono cabem exclusivamente as decisões de texto legal (`D2`) e as ações/confirmações externas em contas e painéis (Bitwarden, Cloudflare, Resend/Zoho, Coolify, Discord e testes reais).

---

## 2. Metas, Não-Metas e Anti-Metas

### Metas
- Manter a `main` continuamente publicável e com `Coolify release` verde após cada merge de código.
- Retirar `.github/workflows/deploy.yml` com zero impacto sobre `backup.yml`, `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada` e os testes de produção no job `vps`.
- Garantir prazo finito (`PRAZO_DA_MUTACAO_MS = 20_000`) para mutações autenticadas comuns do painel sem derrubar o refresh compartilhado nem encurtar prazos longos existentes.
- Tornar determinísticos os 3 testes do painel que ainda usam `setTimeout` de relógio real.
- Preparar com clareza a sequência completa de ativação do cadastro público (`D2` → `6.6a` → Passo 7 → `6.6b`) e do Discord (`D.4`).

### Não-Metas (adiadas explicitamente)
- **Opção B de aposentadoria do `deploy.yml` (D7 completo)**: extrair `backup` do `stillon-entrada`, remover `deploy()`/`compose.prod.yaml` legados e aplicar atualização root na VPS fica adiada para janela operacional própria após cadastro e Discord no ar.
- **Consolidar um novo PR sincronizando o digest `0115267` do Postgres 18** nos 7 arquivos do repositório não faz parte obrigatória da triagem de encerramento de `#496`–`#498` (pode ser aberto em lote próprio quando oportuno, seguindo `deploy/coolify/README.md:19-38`).
- **Pendências adiadas da `#411`**:
  - invalidação do `cachePublico` quente de `/p/{slug}` (janela atual de 30 s + `max-age=30`);
  - política de retenção de `incidents` e `ip_rate_limits`;
  - janela residual de `intents`/lock em `deploy/coolify/release/receiver.py` e timeouts de `deploy/coolify/release/send.sh`;
  - diagnóstico isolado local de TOTP.

### Anti-Metas (o que torna a entrega uma falha mesmo se compilar)
- Mergear `#496`, `#497` ou `#498` isoladamente ou quebrar `TestPostgres18DigestIsTheSameEverywhere`.
- Apagar `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada`, `backup.yml` ou enfraquecer checagens de `StrictHostKeyChecking`, pinning por SHA ou `só da main` em `deploy/ci/checar-workflows.sh`.
- Usar `[skip ci]` em PR que altera código Go, TypeScript, SQL, manifestos ou workflows executáveis.
- Deixar `PRAZO_DA_MUTACAO_MS` abortar `sessao.renovar()` compartilhado ou sobrescrever prazos de 30 s (`excluir`/TOTP confirm/rotate) e 10 min (`exportarDados`).
- Alterar SQL gerado (`sqlc`) ou ordem de locks ao comentar `internal/storage/queries/ratelimits.sql`.
- Alterar os 4 arquivos já preparados de `6.6a` ou os 5 arquivos locais não rastreados durante a execução de outras frentes.

---

## 3. Restrições Globais de Execução

- **Workspace único:** trabalhar exclusivamente em `/Users/01bipo/Documents/Projetos/Go/StillOn`; nunca usar nem tocar em `.gemini/antigravity/worktrees`.
- **Preservação local:** preservar intactos os 5 arquivos locais não rastreados (`.codex/`, `.mcp.json`, `CONTINUACAO.md`, `CONTINUAR-NO-CLAUDE.md`, `SINCRONIZACAO-ORIGEM.md`) e, até o momento do PR `6.6a`, preservar intactos os 4 arquivos já modificados na branch `feat/cadastro-6-6a` (`deploy/coolify/app.json`, `docs/deploy/vps.md`, `internal/config/infra_fixada_test.go`, `internal/config/manifestos_coolify_test.go`).
- **Higiene Git:** sempre fazer `git add <caminho>` arquivo por arquivo (nunca `git add -A` nem `git add .`). Mudança na `main` somente por PR.
- **Carga de máquina e limpeza:** executar no máximo **1 comando pesado por vez** (`make test`, suítes com testcontainers, Docker builds) e rodar o preflight de disco/memória conforme `~/.codex/docs/TASK_CLEANUP.md` antes de suítes pesadas, mantendo folga acima de **140 GB livres**.
- **Idioma e nome do projeto:** tudo em **pt-BR**; rodar `sh deploy/ci/checar-nome.sh` para garantir que o nome anterior do projeto não retorne.
- **Segredos:** nunca exibir, colar no chat nem versionar segredos, senhas, API keys ou tokens.
- **CI vs Docs:** PRs 100% documentais/comentário sem mudança executável levam `[skip ci]` no título do commit e do PR (como PR 3B e docs finais de `D.4` conforme plano); PRs de código/config/workflow/infraestrutura (incluindo `6.6b`, por alterar `deploy/coolify/infra-fixada` validado por `TestOAppDesteCommitSobeNaInfraestruturaFixada`) **não** levam `[skip ci]`.

---

## 4. Abordagens Comparadas

### 4.1 Aposentadoria de `.github/workflows/deploy.yml` (Frente 2)
- **Opção A — Aposentadoria cirúrgica no repositório (escolhida pela coordenação Neon High):** remover `.github/workflows/deploy.yml`, remover de `deploy/ci/checar-workflows.sh` apenas as asserções exclusivas de `$DEPLOY` e limpar referências em workflows, `.github/dependabot.yml` e docs; manter intactos `backup.yml`, `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada`, `deploy/ci/checar-vps.sh`, `deploy/ci/testar-vps.sh` e `deploy/ci/testar-ssh-real.sh`.
  - *Trade-off:* zero risco operacional na VPS e zero necessidade de passagem root em `/usr/local/sbin/stillon-entrada` agora; mantém os ~5–6 min atuais do job `vps` exercitando o protocolo completo de `stillon-entrada` até a próxima janela de operação.
- **Opção B — Corte completo D7 (adiada pela coordenação Neon High):** extrair `backup()` para entrada própria na VPS (unificando com `deploy/coolify/release/stillon-backup-entrada.sh`), remover o verbo `deploy` de `stillon-entrada`/`vps.sh`/`checar-vps.sh`/`testar-vps.sh`/`testar-ssh-real.sh` e substituir a fixture de `compose.prod.yaml`.
  - *Trade-off:* elimina todo código morto do caminho antigo e reduz o tempo do job `vps`, mas exige revisão operacional dedicada, cópia atômica como `root` na VPS e validação de backup em produção (`docs/deploy/vps.md:3925-3931`).

### 4.2 Escopo e Fatiamento da `#411` (Frente 3)
- **Lote dividido em PR 3A (código/testes) + PR 3B (docs/comentário SQL) (escolhida pela coordenação Neon High):** separa alterações que precisam de CI completo (`web`, `e2e`, `test`, `Coolify release`) de atualizações puramente textuais (`[skip ci]`), evitando reexecutar 30+ min de CI por ajustes de documentação e mantendo rollback limpo.
- **Alternativa única (PR único misturando código + docs):** descartada porque acopla revisão de UX/rede do painel a texto de `README.md` e comentário SQL.

### 4.3 Ordem de Integração Entre Frentes
- **Frente 1 (`#499`, `#500` e fechamento `#496`–`#498`) → Frente 2 (`deploy.yml`) e Frente 3 (`PR 3A`, `PR 3B`) em paralelo lógico/sequencial de PRs → Frente 4 (`D2` + `6.6a` + Passo 7 + `6.6b`) → Frente 5 (`D.4`):** cada PR de código na `main` tem seu `Coolify release` verificado antes do próximo lote de produção, mantendo `feat/cadastro-6-6a` desacoplada até a conclusão das etapas externas do dono.

---

## 5. Arquitetura das 5 Frentes (Contratos e Fronteiras)

### Frente 1 — Triagem do Dependabot (`#496`–`#500`)

**Decisão da coordenação (Orquestrador Neon High):**
1. **Mergear `#499` primeiro** (`chore(deps): bump github.com/pressly/goose/v3 from 3.30.1 to 3.30.2 in the go group`):
   - Escopo: `go.mod` e `go.sum` (`goose/v3` `3.30.1 → 3.30.2`, removendo `github.com/sethvargo/go-retry` indireto).
   - Conformidade: Go permanece em `1.26.11` (`.github/dependabot.yml:28-30`), `cooldown: default-days: 7` atendido (`v3.30.2` de `2026-11-25`, PR aberto em `2026-12-04`), 9/9 checks obrigatórios verdes (`ci/publish` e `CodeQL` skipped em PR).
   - Pós-merge: aguardar `ci` na `main` e confirmar `Coolify release` (`gh run list --workflow coolify.yml`) `success` / `healthy` antes do próximo merge.
2. **Mergear `#500` segundo** (`chore(deps): bump the painel group in /web with 12 updates`):
   - Escopo: `web/package.json` e `web/package-lock.json` (12 atualizações patch/minor: `@hookform/resolvers` `7.0.9`, `@tanstack/react-query` `5.108.4`, `lucide-react` `1.81.0`, `react-router` `8.5.3`, `recharts` `3.11.1`, `@axe-core/playwright` `4.14.1`, `@types/node` `26.6.11`, `@types/react` `19.3.3`, `msw` `3.0.8`, `oxlint` `1.95.0`, `vite` `8.4.0`, `vitest` `5.1.2`).
   - Conformidade: `cooldown: default-days: 7` atendido (`oxlint 1.95.0` de `2026-11-23`), sem bumps major, 9/9 checks obrigatórios verdes.
   - Pós-merge: aguardar `ci` na `main` e confirmar `Coolify release` `success` / `healthy`.
3. **Fechar `#496`, `#497` e `#498` sem merge** (`compose.yaml`, `deploy/vps/compose.prod.yaml`, `deploy/vps/db/Dockerfile` — cada um alterando isoladamente `postgres:18-alpine@sha256:123b179...` → `sha256:0115267...`):
   - Motivo técnico: os três falham em `ci/test (postgres:17-alpine)` e `ci/test (postgres:18-alpine)` em `TestPostgres18DigestIsTheSameEverywhere` (`internal/config/compose_test.go:47-88`), que exige o mesmo digest sincronizado nos 7 pontos (`deploy/vps/db/Dockerfile:8`, `deploy/vps/compose.prod.yaml:152`, `compose.yaml:53`, `.github/workflows/ci.yml:112`, `internal/storage/testdb/testdb.go:351`, `deploy/coolify/database.json:37`, `deploy/backup/revalidar_restauro.py:28`), além de `#497` falhar em `TestManifestoNoArBateComOComposeProvado/db` (`internal/config/manifestos_coolify_test.go:162`).
   - Ação: fechar os três PRs com comentário explicando que a atualização do digest do Postgres 18 exige um PR único sincronizando os 7 arquivos juntos conforme `deploy/coolify/README.md:19-38` (observando também o procedimento de restauração prévia da imagem no host antes de qualquer recriação de `db`).

---

### Frente 2 — Aposentadoria Cirúrgica de `.github/workflows/deploy.yml` (Opção A)

**Decisão da coordenação (Orquestrador Neon High):** aplicar a **Opção A** agora, mantendo a camada compartilhada de backup intacta.

**Arquivos removidos/alterados:**
- **Remover:** `.github/workflows/deploy.yml` (`L1-179`).
- **Atualizar `deploy/ci/checar-workflows.sh`:**
  - Remover `DEPLOY=$WF/deploy.yml` (`L15`) e o bloco exclusivo de gatilho/input `sha` de `$DEPLOY` (`L114-116`).
  - Nos laços `for f in "$DEPLOY" "$BACKUP"` (`L117-124`, `L160-165`, `L229-238`), manter a execução sobre `"$BACKUP"` (e remover o branch especial `secrets.GITHUB_TOKEN` de `$DEPLOY` em `L233`).
  - Remover `perms` e linha `vps.sh deploy` de `$DEPLOY` (`L125-126`, `L130`), preservando as checagens equivalentes de `$BACKUP` (`L127-128`, `L131`).
  - Remover os blocos de validação exclusivos de `deploy.yml`: passo `conferir o SHA` (`L166-175`) e paridade do programa `jq` de `index.json` entre `deploy.yml` e `stillon-entrada` (`L177-214`).
  - **Preservar 100% intactos:** busca de `StrictHostKeyChecking`/`ssh-keyscan` e checagem de flags SSH em `deploy/ci/vps.sh` (`L29-85`), pinning por SHA completo de todas as actions (`L87-102`), seção 4 de `backup.yml` (`L216-224`), seção 6 sem referências ao Fly (`L240-256`), seção 7 de `revalidar-backup.yml` e `CODEOWNERS` (`L258-311`), filtro `paths` (`L313-325`) e seção 8 de `coolify.yml` + concorrência de `ci.yml` (`L327-396`).
- **Limpar referências diretas ao workflow aposentado:**
  - `.github/workflows/ci.yml:47-48` (atualizar comentário que cita `ORIGEM do deploy.yml`) e `L736` (remover instrução `"Deploy: Actions → deploy → Run workflow..."` do resumo do `publish`, deixando o resumo focado na imagem/digest publicada e release automático pelo Coolify).
  - `.github/dependabot.yml:10` (remover `"e o crane do deploy.yml"` do comentário de dependências manuais).
  - `README.md:233,326,408` (registrar que a publicação manual antiga via `deploy.yml` foi aposentada e removida do repositório; em `L326`, substituir a citação de `deploy.yml` deixando `coolify.yml` na lista do Go `1.26.x`).
  - `CLAUDE.md:65` (remover a menção de que o `deploy.yml` manual antigo ainda existe, mantendo a nota sobre `environment production` e `COOLIFY_RELEASE_*`).
  - `docs/deploy/vps.md` (marcar as menções a `deploy.yml` em `L2058`, `L2067`, `L4461` e `L4625` — ou posições equivalentes após 6.6a — como trilha manual aposentada/histórica sem alterar o runbook de `backup` nem o `stillon-entrada`).
- **Arquivos explicitamente preservados sem alteração de contrato:** `.github/workflows/backup.yml`, `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada`, `deploy/ci/checar-vps.sh`, `deploy/ci/testar-vps.sh`, `deploy/ci/testar-ssh-real.sh` e `deploy/ci/test_checar_workflows.py` (conferir se `test_checar_workflows.py` segue passando sem alteração; ele referencia apenas `coolify.yml` e `ci.yml`).

**Verificação:** `sh deploy/ci/checar-workflows.sh`, `python3 -m unittest discover -s deploy/ci -p test_checar_workflows.py -v`, `python3 deploy/coolify/release/lint_workflows.py`, `sh deploy/ci/checar-nome.sh`, mais prova de sabotagem confirmando que corromper `backup.yml` (ex.: `só da main` ou `permissions`) ou `vps.sh` segue reprovando em `checar-workflows.sh`. Sem `[skip ci]`, pois altera `.github/workflows/ci.yml` e `deploy/ci/checar-workflows.sh`.

---

### Frente 3 — Restante Seguro da `#411` (PR 3A + PR 3B)

#### PR 3A — Código e Testes do Painel (CI completo, sem `[skip ci]`)

1. **Prazo nas mutações autenticadas comuns (`web/src/lib/api/cliente.ts` + `web/src/lib/api/cliente.test.ts`):**
   - **Motivação:** hoje `get()` aplica `PRAZO_DA_CONSULTA_MS` (`10_000` ms, `cliente.ts:135,360`), `publico()` aplica `p.sinal ?? AbortSignal.timeout(PRAZO_DA_CONSULTA_MS)` (`:343`), `excluir()` e os passos críticos de TOTP usam `PRAZO_DO_CONFIRM` (`30_000` ms, `:243,317,429,447,457`) e `exportarDados()` usa `10 * 60_000` ms (`:324`). Porém, todas as demais mutações autenticadas que chamam `pedir(p, esquema)` sem `p.sinal` (`criarAlvo`, `alterarAlvo`, `apagarAlvo`, `reconhecer`, `criarHeartbeat`, `alterarHeartbeat`, `apagarHeartbeat`, `rotacionarHeartbeat`, `duplicarHeartbeat`, `limparEventosDoHeartbeat`, `sinalizarAgora`, `reconhecerDoHeartbeat`, `criarCanal`, `apagarCanal`, `reenviarVerificacao`, `pausarCanal`, `criarPagina`, `alterarPagina`, `mudarPapel`, `removerMembro`, `renomear`, `convidar`, `revogarConvite`, `proporTransferencia`, `aceitarTransferencia`, `cancelarTransferencia`, `iniciarDiscord`, `verificarDiscord`, `desvincularDiscord`, `reenviarConfirmacao`, `criarProjeto`, `aceitarConvite`, `encerrarSessao`, `trocarSenha`, `totpCadastrar`, `totpDesativar`) ficam sem prazo se a rede travar.
   - **Contrato escolhido (Orquestrador Neon High):**
     - Exportar `export const PRAZO_DA_MUTACAO_MS = 20_000` em `web/src/lib/api/cliente.ts` (20 s — acima do deadline de 15 s do servidor documentado em `README.md:227`, permitindo receber `503 unavailable` com `trace_id`, mas destravando rede presa em 20 s).
     - Estender `export type OpcoesDaApi = { prazoDoConfirmMs?: number; prazoDaMutacaoMs?: number }` (`cliente.ts:245`).
     - Em `pedir(p, esquema)` (`cliente.ts:285-293`), quando `p.sinal === undefined`:
       - criar `const controlador = new AbortController()` e `const prazo = AbortSignal.timeout(o.prazoDaMutacaoMs ?? PRAZO_DA_MUTACAO_MS)`;
       - combinar `pedirResposta({ ...p, sinal: controlador.signal })` + `lerCorpo(r, esquema)` com uma promessa de cancelamento via `Promise.race` (mesma fronteira usada em `get()` para não esperar indefinidamente nem antes dos cabeçalhos, nem durante `lerCorpo`, nem em tentativa após refresh);
       - quando `prazo` disparar `abort`, rejeitar com `erroDeRede()` e chamar `controlador.abort(...)`;
       - remover o listener de `prazo` no bloco `finally`;
       - **garantia crítica de fronteira:** o timeout da mutação **não** passa `controlador.signal` para dentro de `sessao.renovar(usado)` (`cliente.ts:262`), evitando que uma mutação lenta aborte o refresh compartilhado entre requisições paralelas; após `sessao.renovar` resolver, `sinalDoPedido?.throwIfAborted()` (`:263`) interrompe apenas aquela mutação se ela já venceu.
     - Quando `p.sinal !== undefined` (`get` 10 s, `excluir` 30 s, `totpConfirmar`/`totpTrocar`/`totpConfirmarTroca` 30 s, `exportarDados` 10 min, ou sinal explícito), `pedir` preserva exatamente o comportamento e o prazo do chamador sem impor `PRAZO_DA_MUTACAO_MS`.
   - **Testes em `cliente.test.ts`:** prazo padrão de mutação (`20_000`), disparo após `prazoDaMutacaoMs` rejeitando com `ApiError` `'network'` (`status: 0`) tanto antes dos cabeçalhos quanto durante `lerCorpo`, limpeza do listener no `finally`, preservação de `sessao.renovar()` compartilhado quando uma mutação vence durante o refresh, e preservação de prazos maiores (`30_000` / `10 * 60_000`) quando `p.sinal` já vem preenchido.

2. **Determinismo de 3 testes unitários do painel:**
   - `web/src/features/heartbeats/cadastro.test.tsx:207-212` (`'sem expressão, nada de prévia nem de consulta'`): substituir `await new Promise((resolver) => setTimeout(resolver, ESPERA_DA_PREVIA_MS + 50))` por relógio falso (`vi.useFakeTimers` / avanço controlado além de `ESPERA_DA_PREVIA_MS` com `vi.useRealTimers()` em `finally` ou `afterEach`), acompanhado de perna positiva (digitando expressão cron válida e avançando o mesmo tempo, a consulta acontece) e verificação por sabotagem.
   - `web/src/features/canais/canais.test.tsx:280-282` (após `act(() => onClickDoReact(primeiro)())`): substituir `await new Promise((res) => setTimeout(res, 50))` por flush determinístico de microtasks/estado e confirmação da perna positiva após `soltar()`, mantendo a prova por sabotagem da ref de guarda descrita no comentário `:249-251`.
   - `web/src/features/canais/canais.test.tsx:486-488` (após `await screen.findAllByText('Canal discord.com/…/abcd retomado.')`): substituir `await new Promise((res) => setTimeout(res, 50))` por sincronização observável/flush determinístico garantindo que o `finally` de `alternar()` já rodou antes de afirmar que `screen.getByRole('alertdialog')` segue sendo `confirmar`, preservando a perna positiva das linhas `:490-494` e a sabotagem de `:462-464`.

#### PR 3B — Somente Docs e Comentário SQL (`[skip ci]`)

- `README.md`:
  - Em `L316-318` (resumo de boot fora do compose), documentar `ROLE` (padrão `all`, precedido pela flag `--role`), `HTTP_ADDR` (padrão `:8080`) e `LOG_LEVEL` (padrão `info`), e remeter explicitamente às exigências condicionais já explicadas na configuração (`PROBE_BLOCKED_CIDRS` em produção/sem loopback e o par `RESEND_API_KEY`/`EMAIL_FROM`).
  - Em `L256` (bloco de comandos de `make test`), citar também `test_ensaiar_piso_env.py` e `test_checar_compose_prontidao.py` além de `test_docker_build.py`.
  - Em `L223` (ou na linha correspondente após eventual edição da Frente 2), esclarecer que `CF-Connecting-IP` é tratado na borda (Caddy/proxy confiável) e não lido diretamente por `internal/httpapi/middleware/clientip.go`.
- `internal/httpapi/publicpage.go:49-52`: substituir a menção histórica `"atrás do proxy do Fly"` no comentário de `publicPorMinuto` por descrição genérica de proxy reverso confiável (`TRUSTED_PROXIES`).
- `internal/storage/queries/ratelimits.sql:14-17`: explicitar no comentário que a CTE `idle` (`L18-28`) é executada como limpeza oportuna na mesma instrução e **não é referenciada** pelo `INSERT` (`L29-40`), e que qualquer alteração nessa estrutura exige rever a ordem de locks e concorrência; **zero alteração no SQL nem em arquivos gerados pelo `sqlc`**.

---

### Frente 4 — Cadastro Público (`D2` + `6.6a` + Ativação Guiada + `6.6b`)

1. **PR `D2` (bloqueado apenas pelo texto do dono para `[operador]` e `[contato do operador]`):**
   - **Arquivos:** `web/src/features/legal/PaginaTermos.tsx` (`L10,40-41,76,85,113`), `web/src/features/legal/PaginaPrivacidade.tsx` (`L19-21,131,156,158`), `web/src/features/legal/versao.json`, `internal/legal/versao.go:8` e `web/src/features/legal/legal.test.tsx:27,32-39,108-112`.
   - **Contrato:** substituir todos os marcadores `[operador]` e `[contato do operador]` pelos valores fornecidos pelo dono; sincronizar a nova data de versão em `versao.json` e `internal/legal/versao.go` (`VersaoAtual`); em `legal.test.tsx`, atualizar a data esperada em `:27` e `HASH_DOS_TEXTOS` em `:108-112`, e inverter a asserção de `:36-37` para `expect(texto).not.toContain('[operador]')` e `expect(texto).not.toContain('[contato do operador]')` (mantendo `not.toMatch(CNPJ)` salvo instrução expressa).
   - **Gates:** `cd web && npm run typecheck && npm run lint && npm test && npm run build`, `go test -count=1 ./internal/legal/... ./internal/httpapi/...`, `sh deploy/ci/checar-nome.sh`. Sem `[skip ci]`.

2. **PR `6.6a` (já preparado e revisado na branch `feat/cadastro-6-6a`):**
   - **Arquivos modificados:** `deploy/coolify/app.json`, `internal/config/manifestos_coolify_test.go`, `internal/config/infra_fixada_test.go`, `docs/deploy/vps.md` (com D6 já fechado: `StillOn <avisos@stillon.tech>` no domínio raiz, caixa no Zoho, envio pelo Resend).
   - **Pré-requisitos antes do merge:**
     1. Preflight de disco (`~/.codex/docs/TASK_CLEANUP.md`, >140 GB livres) + `go build ./... && go vet ./... && make test` + `sh deploy/ci/checar-nome.sh` na branch `feat/cadastro-6-6a`.
     2. Commit por arquivo dos 4 modificados (preservando os 5 não rastreados locais), push da branch e abertura do PR **sem `[skip ci]`**.
     3. Execução guiada pelo dono dos **Passos 1–4 externos** (`docs/deploy/vps.md:4512-4547`): criar entrada no Bitwarden → criar widget Turnstile `stillon.tech` (Managed) na Cloudflare → conferir domínio raiz `stillon.tech` no Resend e envio/recebimento Zoho para `StillOn <avisos@stillon.tech>` → cadastrar `TURNSTILE_SITE_KEY`, `TURNSTILE_SECRET_KEY` e `ACCOUNT_EMAIL_FROM` no recurso do app no Coolify (**sem clicar em Redeploy**).
     4. Merge do PR `6.6a` e confirmação de `ci` + `Coolify release` verdes para o SHA de merge.

3. **Passo 7 + PR `6.6b` + Prova real:**
   - Conferir ausência de `pending.json` / fila na VPS e `Coolify release` verde; revisar `git diff 0de8f31d5fb5d6b6cb50d6f4b0ca5861633be0f8..<SHA-6.6a> -- deploy/coolify/`.
   - Dono atualiza o commit de infraestrutura no recurso do app no Coolify para o SHA de merge de `6.6a` e publica o recurso.
   - Conferir `GET https://stillon.tech/readyz` (`200`) e `GET https://stillon.tech/api/v1/auth/signup-config` (`"enabled":true`).
   - Abrir e mergear PR **`6.6b`** (**sem `[skip ci]`**) atualizando `deploy/coolify/infra-fixada` para o SHA de merge de `6.6a` e registrando no `CLAUDE.md` que o cadastro público está ativo com `StillOn <avisos@stillon.tech>`.
   - Dono realiza prova real: criar conta de teste, confirmar e-mail recebido e excluir a conta pelo painel (verificando o ciclo completo em produção).

---

### Frente 5 — Discord `D.4` (Lote Separado Após Cadastro Estabilizado)

Seguirá integralmente a **Task 10** de `docs/superpowers/plans/2026-10-05-vinculacao-discord.md:497-511`, após o cadastro público estar estabilizado em produção:
1. Preparação externa guiada pelo dono, **um passo por vez** (Bitwarden primeiro, depois variáveis `DISCORD_*` no recurso do app no Coolify, **sem Redeploy**).
2. PR de ativação do manifesto (`deploy/coolify/app.json` com as 6 variáveis `DISCORD_*` em ordem alfabética `${NOME:-}`, remoção de `motivoDiscord` e das 6 entradas em `internal/config/manifestos_coolify_test.go`, adição de valores sintéticos válidos em `internal/config/infra_fixada_test.go`, atualização do `README.md` e `docs/deploy/vps.md`), com gates completos (`go build ./... && go vet ./... && go vet -tags e2e ./internal/discordapi/... && make test`, PG17 e `web`), sem `[skip ci]`.
3. Merge, `Coolify release` verde (`GET /api/v1/me/discord` ainda `"enabled":false`), seguido de **Passo 7** no Coolify → conferir `/readyz` 200 e `"enabled":true` → PR de atualização de `deploy/coolify/infra-fixada`.
4. Prova real do dono (vincular conta de teste, entrar no servidor, verificar cargo no Discord, desvincular e confirmar remoção do cargo).
5. Prova descartável externa do **PKCE real** fora do produto e do repositório (redirect de loopback, secret só via env do terminal do dono a partir do Bitwarden, remoção do redirect ao final; rollback de commit de infra + escalonamento para D1 se o Discord aceitar verifier errado).
6. PR documental final (`[skip ci]` se 100% docs) com emendas `R1`–`R9` em `docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md`, relatório em `docs/superpowers/reports/<data>-ativacao-discord.md` (sem segredos) e atualização do `CLAUDE.md`.

---

## 6. Divisão de Responsabilidades (Dono vs Executores Hydrogen High)

| O que depende exclusivamente do dono | O que fica com executores Hydrogen High (sob coordenação) |
|---|---|
| Definir os textos reais de `[operador]` e `[contato do operador]` para o PR `D2`. | Triagem remota via `gh`: merge de `#499` e `#500` (conferindo `Coolify release`), fechamento fundamentado de `#496`–`#498`. |
| Executar ações em contas/painéis externos (Bitwarden, Cloudflare Turnstile, Resend/Zoho, Coolify env vars, Discord Developer Portal) um passo por vez. | Implementar Frente 2 (remoção de `deploy.yml` e limpeza de `checar-workflows.sh`/refs), Frente 3 (`PR 3A` painel + `PR 3B` docs/SQL) e Frente 4 (`D2`, fechamento de `6.6a`, `6.6b`). |
| Executar Passo 7 no Coolify e aprovar/realizar provas reais de cadastro, exclusão, vínculo Discord e script descartável PKCE com segredo no terminal local. | Rodar todos os gates locais (`preflight >140 GB`, `go build`, `go vet`, `make test`, `npm test`, `checar-workflows.sh`, `checar-nome.sh`), provas por sabotagem e revisões independentes antes de cada merge. |

**Chamadas deixadas ao implementador (no plano detalhado):**
- Escolha da estrutura interna de helper/race em `pedir()` de `web/src/lib/api/cliente.ts`, desde que preserve integralmente a fronteira de `sessao.renovar()` e os prazos explícitos existentes (`get`, `publico`, `excluir`, `totp*`, `exportarDados`).
- Forma exata de avanço/flush determinístico nos 3 testes de `cadastro.test.tsx` e `canais.test.tsx`, desde que zero `setTimeout` de relógio real permaneça e as pernas positivas + sabotagens passem.
- Redação final dos avisos de trilha aposentada em `README.md`, `CLAUDE.md` e `docs/deploy/vps.md` preservando a precisão histórica e o contrato vigente do `backup`.
