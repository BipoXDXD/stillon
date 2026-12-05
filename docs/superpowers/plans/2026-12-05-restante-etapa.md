# Plano de Implementação — Restante da Etapa StillOn

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Concluir as cinco frentes restantes da etapa atual do StillOn (Dependabot `#496`–`#500`, aposentadoria cirúrgica de `.github/workflows/deploy.yml`, pendências seguras da `#411` em `PR 3A` + `PR 3B`, ativação do cadastro público via `D2` + `6.6a` + `Passo 7` + `6.6b`, e ativação da vinculação Discord `D.4`).

**Architecture:** As frentes com código permanecem isoladas em PRs pequenos e reversíveis com gates independentes: `deploy.yml` sai de cena sem tocar na VPS agora (Opção A, preservando `backup.yml`, `stillon-entrada` e `checar-vps.sh`); o painel ganha prazo de 20 s apenas em mutações autenticadas sem `AbortSignal` explícito e testes determinísticos sem `setTimeout` de relógio real; mudanças puramente documentais e o comentário SQL vão em PR próprio com `[skip ci]`; e as ativações em produção (`6.6a/6.6b` e Discord `D.4`) respeitam o fluxo expand/contract do `infra-fixada` e passos externos guiados com o dono.

**Tech Stack:** Go `1.26.x`, PostgreSQL `17`/`18` (fixados por digest), React `19` + TypeScript `7` + Vitest + Testing Library + MSW, GitHub Actions + `coolify.yml` (`gate.py`/`receiver.py`).

**Spec:** `docs/superpowers/specs/2026-12-05-restante-etapa-design.md`

## Global Constraints

- Trabalhar exclusivamente em `/Users/01bipo/Documents/Projetos/Go/StillOn` (nunca usar ou editar `.gemini/antigravity/worktrees`).
- Linguagem do projeto e comunicações: sempre `pt-BR`; identificadores técnicos preservados.
- Versões fixadas: Go `1.26.x` (apenas patches e digest; sem bumps de minor sem decisão explícita do dono) e PostgreSQL `17`/`18` sempre por digest (`TestPostgres18DigestIsTheSameEverywhere`).
- Prazo padrão de mutações comuns autenticadas no painel: `PRAZO_DA_MUTACAO_MS = 20_000` (20 s — acima do deadline de 15 s do servidor documentado em `README.md:227`).
- Decisão D6 fechada para remetente de conta: `StillOn <avisos@stillon.tech>` no domínio raiz `stillon.tech`, caixa no Zoho e envio pelo Resend.
- Execução pesada: cumprir o preflight de `~/.codex/docs/TASK_CLEANUP.md` mantendo saldo livre acima de `140 GB` e rodar apenas 1 comando pesado por vez (`make test`, builds Docker, E2E).
- Nome do projeto: rodar `sh deploy/ci/checar-nome.sh` antes de concluir qualquer PR; o nome anterior não pode voltar ao repositório.
- Higiene Git: `git add <arquivo>` por arquivo (nunca `git add -A` ou `.`); nunca colar segredos no chat; nunca reescrever ou apagar os arquivos locais não rastreados (`.codex/`, `.mcp.json`, `CONTINUACAO.md`, `CONTINUAR-NO-CLAUDE.md`, `SINCRONIZACAO-ORIGEM.md`, `docs/HANDOFF/retomada-stillon.md` e `docs/superpowers/reports/2026-12-04-retomada-411/execucao/`).
- Política de `[skip ci]`: usar `[skip ci]` **somente** em PR 100% de documentação/comentários sem impacto em código, testes ou `infra-fixada` (`PR 3B`); nunca usar em PRs com código, workflows ou `deploy/coolify/infra-fixada` (`PR 3A`, `D2`, `6.6a`, `6.6b`, `D.4`).

## Review Focus

1. **Aborto por prazo da mutação (`PRAZO_DA_MUTACAO_MS`) derrubando `sessao.renovar()` compartilhado ou sobrescrevendo prazos maiores (30 s de `excluir`/TOTP confirm e 10 min de `exportarDados`):** quando `pedir()` vence por `PRAZO_DA_MUTACAO_MS`, apenas a espera do chamador é abortada com `erroDeRede()` e `sessao.renovar()` continua íntegro para chamadas concorrentes; quem passa `p.sinal` explícito (`excluir`, `exportarDados`, `totpConfirmar`, `totpTrocar`, `totpConfirmarTroca`, `get`) preserva seu próprio prazo — provado na **Task 3** (`web/src/lib/api/cliente.test.ts`).
2. **Remoção de `.github/workflows/deploy.yml` quebrando validações de `backup.yml`, `vps.sh`, `StrictHostKeyChecking` ou pinning por SHA em `deploy/ci/checar-workflows.sh`:** apagar apenas os blocos de `$DEPLOY` não pode relaxar nenhuma guarda de `$BACKUP`, SSH ou `coolify.yml`/`revalidar-backup.yml` — provado na **Task 2** (`sh deploy/ci/checar-workflows.sh` + sabotagens em `backup.yml` e `vps.sh`).
3. **Mudança de documentação/comentário SQL (`PR 3B`) alterando comportamento SQL/sqlc ou introduzindo o nome antigo do projeto:** o ajuste em `internal/storage/queries/ratelimits.sql` deve ser estritamente de comentário (`--`) sem mudar AST nem código gerado — provado na **Task 5** (`git diff -- internal/storage/queries/ratelimits.sql`, `sqlc diff`, `go vet ./...` e `sh deploy/ci/checar-nome.sh`).
4. **Atualização de textos legais (`D2`) esquecendo de sincronizar `versao.json` e `internal/legal/versao.go` ou deixando `[operador]`/`[contato do operador]` residuais:** versão de aceite precisa coincidir entre Go e painel e nenhum marcador pode permanecer visível — provado na **Task 6** (`web/src/features/legal/legal.test.tsx` e `go test -count=1 ./internal/legal/...`).
5. **Bumps de digest do Postgres 18 (`#496`–`#498`) aplicados isoladamente quebrando `TestPostgres18DigestIsTheSameEverywhere`:** fechar os 3 PRs isolados e registrar que atualizações futuras exigem PR único nas 7 fontes — provado na **Task 1** (`go test -count=1 ./internal/config -run '^TestPostgres18DigestIsTheSameEverywhere$'`).

---

## File Structure

- **Frente 1 (Dependabot `#496`–`#500`):** sem arquivos alterados no repo; operação via `gh` em `BipoXDXD/stillon` (merge `#499`, merge `#500`, fechamento com explicação em `#496`–`#498`).
- **Frente 2 (Aposentadoria cirúrgica de `deploy.yml` — Opção A):**
  - Delete: `.github/workflows/deploy.yml`
  - Modify: `deploy/ci/checar-workflows.sh`, `.github/workflows/ci.yml`, `.github/dependabot.yml`, `README.md`, `CLAUDE.md`, `docs/deploy/vps.md`
  - Preserve intactos: `.github/workflows/backup.yml`, `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada`, `deploy/ci/checar-vps.sh`, `deploy/ci/testar-vps.sh`, `deploy/ci/testar-ssh-real.sh`, `deploy/ci/test_checar_workflows.py`
- **Frente 3 — PR 3A (código e testes do painel):**
  - Modify: `web/src/lib/api/cliente.ts`, `web/src/lib/api/cliente.test.ts`, `web/src/test/ambiente.ts`, `web/src/features/heartbeats/cadastro.test.tsx`, `web/src/features/canais/canais.test.tsx`
- **Frente 3 — PR 3B (documentação e comentário SQL, `[skip ci]`):**
  - Modify: `README.md`, `internal/httpapi/publicpage.go`, `internal/storage/queries/ratelimits.sql`
- **Frente 4 (Cadastro público — D2 + `6.6a` + Passo 7 + `6.6b`):**
  - PR D2: `web/src/features/legal/PaginaTermos.tsx`, `web/src/features/legal/PaginaPrivacidade.tsx`, `web/src/features/legal/versao.json`, `internal/legal/versao.go`, `web/src/features/legal/legal.test.tsx`
  - PR `6.6a` (já preparado em `feat/cadastro-6-6a`): `deploy/coolify/app.json`, `internal/config/manifestos_coolify_test.go`, `internal/config/infra_fixada_test.go`, `docs/deploy/vps.md`
  - PR `6.6b` (após Passo 7): `deploy/coolify/infra-fixada`, `CLAUDE.md`
- **Frente 5 (Discord `D.4`):**
  - Segue Task 10 de `docs/superpowers/plans/2026-10-05-vinculacao-discord.md`: `deploy/coolify/app.json`, `internal/config/manifestos_coolify_test.go`, `internal/config/infra_fixada_test.go`, `README.md`, `docs/deploy/vps.md`, `deploy/coolify/infra-fixada`, `docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md`, `docs/superpowers/reports/<data>-ativacao-discord.md`, `CLAUDE.md`.

---

### Task 1: Triagem e resolução dos PRs do Dependabot (`#496`–`#500`)

**Files:**
- Operação no GitHub (`BipoXDXD/stillon`): PRs `#499`, `#500`, `#496`, `#497`, `#498`
- Referência de teste local: `internal/config/compose_test.go:47-88` (`TestPostgres18DigestIsTheSameEverywhere`)

- [ ] **Step 1: Conferir checks de `#499` e fazer merge primeiro**

Run: `gh pr checks 499 --repo BipoXDXD/stillon`
Expected: `9/9` checks PASS (`publish` e `CodeQL` skipped); bump `github.com/pressly/goose/v3` `3.30.1` → `3.30.2`.

Run: `gh pr merge 499 --repo BipoXDXD/stillon --squash --delete-branch`
Expected: merge concluído na `main`.

- [ ] **Step 2: Aguardar CI na `main` e `Coolify release` de `#499` saudáveis**

Run: `gh run list --repo BipoXDXD/stillon --workflow coolify.yml --limit 3`
Expected: run do SHA de merge de `#499` concluído com `success`, e `curl -s -o /dev/null -w '%{http_code}' https://stillon.tech/readyz` retornando `200`.

- [ ] **Step 3: Conferir checks de `#500` e fazer merge em seguida**

Run: `gh pr checks 500 --repo BipoXDXD/stillon`
Expected: `9/9` checks PASS (`web/package*.json`, grupo `painel`, 12 updates patch/minor sem major).

Run: `gh pr merge 500 --repo BipoXDXD/stillon --squash --delete-branch`
Expected: merge concluído na `main`.

- [ ] **Step 4: Aguardar CI na `main` e `Coolify release` de `#500` saudáveis**

Run: `gh run list --repo BipoXDXD/stillon --workflow coolify.yml --limit 3`
Expected: run do SHA de merge de `#500` concluído com `success`, e `curl -s -o /dev/null -w '%{http_code}' https://stillon.tech/readyz` retornando `200`.

- [ ] **Step 5: Fechar `#496`, `#497` e `#498` sem merge com justificativa técnica**

Para cada PR (`496`, `497`, `498`), fechar explicando que o bump isolado de digest do `postgres:18-alpine` falha em `TestPostgres18DigestIsTheSameEverywhere` (`internal/config/compose_test.go:47-88`) porque as 7 fontes (`deploy/vps/db/Dockerfile`, `deploy/vps/compose.prod.yaml`, `compose.yaml`, `.github/workflows/ci.yml`, `internal/storage/testdb/testdb.go`, `deploy/coolify/database.json` e `deploy/backup/revalidar_restauro.py`) precisam ser atualizadas juntas num PR único seguindo `deploy/coolify/README.md`.

Run:
```bash
for pr in 496 497 498; do
  gh pr close "$pr" --repo BipoXDXD/stillon --comment "Fechado sem merge: bumps isolados do digest de \`postgres:18-alpine\` quebram \`TestPostgres18DigestIsTheSameEverywhere\` (\`internal/config/compose_test.go\`). A atualização de digest do PG 18 deve sincronizar as 7 fontes juntas num PR único conforme \`deploy/coolify/README.md\`."
done
```
Expected: PRs `#496`, `#497` e `#498` com estado `CLOSED`.

- [ ] **Step 6: Confirmar regra do PG 18 localmente (Review Focus #5)**

Run: `cd /Users/01bipo/Documents/Projetos/Go/StillOn && go test -v -count=1 ./internal/config -run '^TestPostgres18DigestIsTheSameEverywhere$'`
Expected: `PASS`.

---

### Task 2: Aposentadoria cirúrgica de `.github/workflows/deploy.yml` (Opção A)

**Files:**
- Delete: `.github/workflows/deploy.yml`
- Modify: `deploy/ci/checar-workflows.sh:15,114-238`
- Modify: `.github/workflows/ci.yml:47-48,736`
- Modify: `.github/dependabot.yml:10`
- Modify: `README.md:233,326,408-409`
- Modify: `CLAUDE.md:65`
- Modify: `docs/deploy/vps.md:2058,2067,4461,4625`
- Preserve intactos: `.github/workflows/backup.yml`, `deploy/ci/vps.sh`, `deploy/vps/stillon-entrada`, `deploy/ci/checar-vps.sh`, `deploy/ci/testar-vps.sh`, `deploy/ci/testar-ssh-real.sh`, `deploy/ci/test_checar_workflows.py`

- [ ] **Step 1: Criar branch a partir de `origin/main` atualizada e remover `.github/workflows/deploy.yml`**

Run:
```bash
git -C /Users/01bipo/Documents/Projetos/Go/StillOn fetch origin main
git -C /Users/01bipo/Documents/Projetos/Go/StillOn checkout -b chore/aposentar-deploy-yml origin/main
git -C /Users/01bipo/Documents/Projetos/Go/StillOn rm .github/workflows/deploy.yml
```
Expected: `.github/workflows/deploy.yml` marcado como `D` no index.

- [ ] **Step 2: Atualizar `deploy/ci/checar-workflows.sh` removendo apenas as validações de `$DEPLOY`**

Remover `DEPLOY=$WF/deploy.yml` (`L15`), os blocos exclusivos de `$DEPLOY` (`L114-116` gatilhos/sha, `L125-126` permissions de `$DEPLOY`, `L130` `vps.sh deploy`, `L169-175` `conferir o SHA` de `$DEPLOY`, `L177-214` `programa_jq`/`prog_limpa` de `$DEPLOY`) e retirar `"$DEPLOY"` dos laços `for f in "$DEPLOY" "$BACKUP"` em `L117`, `L160` e `L229` (mantendo `"$BACKUP"` e removendo a exceção de `secrets.GITHUB_TOKEN` para `$DEPLOY` em `L233`). Preservar integralmente as seções 1 (`StrictHostKeyChecking`, `ssh-keyscan`, `vps.sh`), 2 (SHA pinning em `"$WF"/*.yml`), 3 restante (`$BACKUP`), 4 (`$BACKUP`), 5 (`$BACKUP`), 6 (Fly), 7 (`revalidar-backup.yml` + `paths`) e 8 (`coolify.yml` + `ci.yml`).

- [ ] **Step 3: Limpar referências a `deploy.yml` em CI, Dependabot e docs**

- `.github/workflows/ci.yml`: em `L47-48`, remover menção ao `ORIGEM do deploy.yml` mantendo o aviso de sincronia de `IMAGEM` com os dois `image` do `compose.yaml`; em `L736`, substituir a linha `Deploy: Actions → deploy → Run workflow...` por referência ao disparo automático do `Coolify release` (`coolify.yml`) na `main`.
- `.github/dependabot.yml`: em `L10`, remover `e o crane do deploy.yml`.
- `README.md`: atualizar `L233` (marcar `deploy.yml` como aposentado/removido mantendo `stillon-entrada`/`checar-vps.sh`), `L326` (remover `deploy.yml` da lista de `go-version`) e `L408-409` (registrar que `deploy.yml` foi aposentado e `Coolify release` é o caminho de deploy, mantendo `stillon-entrada` para o `backup.yml`).
- `CLAUDE.md`: em `L65`, remover `; o deploy.yml manual antigo ainda existe e usa segredos do repositório`.
- `docs/deploy/vps.md`: em `L2058`, `L2067`, `L4461` e `L4625`, marcar o caminho antigo via `deploy.yml` como aposentado (apontando para `Coolify release`), sem alterar os blocos de backup nem o runbook de `stillon-entrada` usado pelo backup.

- [ ] **Step 4: Rodar verificações de workflows e provas por sabotagem (Review Focus #2)**

Run:
```bash
cd /Users/01bipo/Documents/Projetos/Go/StillOn
sh deploy/ci/checar-workflows.sh
python3 -m unittest discover -s deploy/ci -p test_checar_workflows.py -v
python3 deploy/coolify/release/lint_workflows.py
sh deploy/ci/checar-nome.sh
go test -count=1 ./internal/config/...
```
Expected: `workflows: tudo certo`, `test_checar_workflows.py` OK, `lint_workflows.py` exit `0`, `nome: tudo certo` e `internal/config` PASS.

Sabotagens obrigatórias (testar uma por vez e restaurar em seguida com `git checkout -- .github/workflows/backup.yml deploy/ci/vps.sh`):
1. Remover temporariamente a linha `-o StrictHostKeyChecking=yes` de `deploy/ci/vps.sh` → rodar `sh deploy/ci/checar-workflows.sh` → Expected: FAIL acusando `StrictHostKeyChecking` em `deploy/ci/vps.sh`. Restaurar.
2. Remover temporariamente `if: vars.BACKUP_ENABLED == '1'` (ou alterar o passo `só da main`) em `.github/workflows/backup.yml` → rodar `sh deploy/ci/checar-workflows.sh` → Expected: FAIL acusando a guarda quebrada em `backup.yml`. Restaurar e confirmar `workflows: tudo certo`.

- [ ] **Step 5: Commit e PR (sem `[skip ci]`)**

```bash
git add .github/workflows/deploy.yml deploy/ci/checar-workflows.sh .github/workflows/ci.yml .github/dependabot.yml README.md CLAUDE.md docs/deploy/vps.md
git commit -m "chore(ci): aposentar deploy.yml mantendo backup e vps.sh"
```

---

### Task 3: PR 3A (parte 1) — Prazo de 20 s (`PRAZO_DA_MUTACAO_MS`) nas mutações autenticadas comuns

**Files:**
- Modify: `web/src/lib/api/cliente.ts:243-294`
- Modify: `web/src/lib/api/cliente.test.ts` (seção de prazos após `prazo das consultas`)
- Modify: `web/src/test/ambiente.ts:17-24` (expor `prazoDaMutacaoMs?: number` em `novaSessao` se usado nos testes)

**Interfaces:**
- Produces em `web/src/lib/api/cliente.ts`:
  - `export const PRAZO_DA_MUTACAO_MS = 20_000`
  - `export type OpcoesDaApi = { prazoDoConfirmMs?: number; prazoDaMutacaoMs?: number }`
  - Comportamento em `pedir(p, esquema)` quando `p.sinal === undefined`: envolve `pedirResposta` + `lerCorpo` com `AbortController` + `AbortSignal.timeout(o.prazoDaMutacaoMs ?? PRAZO_DA_MUTACAO_MS)` via `Promise.race`, rejeitando com `erroDeRede()` e limpando o listener no `finally`.

- [ ] **Step 1: Escrever os testes que falham em `web/src/lib/api/cliente.test.ts`**

Adicionar bloco `describe('prazo das mutações comuns', ...)` cobrindo:
1. `'mutação comum sem resposta vence em 20 s com erroDeRede e aborta o fetch'` — verifica `AbortSignal.timeout` chamado com `20_000` (usando `PRAZO_DA_MUTACAO_MS`), avanço até `19_999` ms sem rejeitar e em `+1` ms rejeitando com `{ code: 'network', status: 0 }` e `signal.aborted === true`, com limpeza do listener no `finally`.
2. `'mutação que passa p.sinal (confirm 30 s e exportar 10 min) não é cortada por prazoDaMutacaoMs'` — com `prazoDaMutacaoMs: 50` e `prazoDoConfirmMs: 500`, `totpConfirmar`, `totpTrocar`, `totpConfirmarTroca`, `excluirConta`, `excluirProjeto` e `exportarDados` (10 min) continuam aceitando resposta que demora `100` ms (> `50` ms) sem usar `PRAZO_DA_MUTACAO_MS` (Review Focus #1).
3. `'mutação comum que estoura prazo durante refresh compartilhado não aborta o POST /auth/refresh nem derruba consulta paralela'` — reproduz o padrão de `cliente.test.ts:162-200`: mutação comum (`criarProjeto`) recebe 401 `unauthorized`, dispara `sessao.renovar`, estoura `prazoDaMutacaoMs` enquanto `/auth/refresh` ainda está pendente, rejeita apenas a mutação com `erroDeRede()`, mantém `refreshes[0]?.[1].signal?.aborted === false`, e quando `/auth/refresh` responde `'novo'`, uma chamada paralela (`heartbeats()`) conclui normalmente (Review Focus #1).

- [ ] **Step 2: Rodar os testes novos para confirmar que falham antes da implementação**

Run: `cd /Users/01bipo/Documents/Projetos/Go/StillOn/web && npx vitest run src/lib/api/cliente.test.ts -t "prazo das mutações comuns"`
Expected: FAIL (`PRAZO_DA_MUTACAO_MS` indefinido / mutação não expira em 20 s).

- [ ] **Step 3: Implementar `PRAZO_DA_MUTACAO_MS`, `OpcoesDaApi` e o envoltório em `pedir()` em `web/src/lib/api/cliente.ts`**

- Exportar `export const PRAZO_DA_MUTACAO_MS = 20_000`.
- Atualizar `export type OpcoesDaApi = { prazoDoConfirmMs?: number; prazoDaMutacaoMs?: number }` (e repassar `prazoDaMutacaoMs` em `web/src/test/ambiente.ts:18-22`).
- Em `pedir(p, esquema)` (`web/src/lib/api/cliente.ts:285-293`):
  - Se `p.sinal !== undefined`: manter o caminho direto (`pedirResposta(p)` → `lerCorpo`).
  - Se `p.sinal === undefined`: criar `controlador = new AbortController()`, `prazo = AbortSignal.timeout(o.prazoDaMutacaoMs ?? PRAZO_DA_MUTACAO_MS)`, listener `abortarPorPrazo` que rejeita a promessa de corrida com `erroDeRede()` e chama `controlador.abort()`, correr `Promise.race([executarPedido({ ...p, sinal: controlador.signal }), expirada])`, e remover o listener no `finally`.

- [ ] **Step 4: Rodar os testes de `cliente.test.ts` e `configuracoes.test.tsx` e executar sabotagem**

Run: `cd /Users/01bipo/Documents/Projetos/Go/StillOn/web && npx vitest run src/lib/api/cliente.test.ts src/features/configuracoes/configuracoes.test.tsx`
Expected: PASS.

Sabotagem: remover temporariamente a guarda `if (p.sinal !== undefined)` (ou remover o `AbortController`/`Promise.race` em `pedir`) e rodar `npx vitest run src/lib/api/cliente.test.ts -t "prazo das mutações comuns"` → Expected: FAIL. Restaurar e confirmar PASS.

---

### Task 4: PR 3A (parte 2) — Determinismo nos testes do painel e fechamento do PR 3A

**Files:**
- Modify: `web/src/features/heartbeats/cadastro.test.tsx:207-212`
- Modify: `web/src/features/canais/canais.test.tsx:280-282,486-488`

- [ ] **Step 1: Tornar determinístico `'sem expressão, nada de prévia nem de consulta'` em `web/src/features/heartbeats/cadastro.test.tsx:207-212`**

Substituir `await new Promise((resolver) => setTimeout(resolver, ESPERA_DA_PREVIA_MS + 50))` usando o padrão de `web/src/app/aviso-de-confirmacao.test.tsx:58-84`:
- Executar `const r = await renderizarPainel('/heartbeats/new')` **antes** de `vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })` (porque `renderizarPainel` cria `userEvent.setup()` sem `advanceTimers`).
- Em `try { ... } finally { vi.useRealTimers() }`:
  - Enquanto o relógio falso estiver ativo, usar `fireEvent.click(screen.getByRole('radio', { name: 'Expressão cron' }))` e `fireEvent.change` nos inputs (nunca `r.usuario.click`/`type` nem `findByText` com timer congelado).
  - **Perna negativa:** com `Expressão` vazia, avançar `await vi.advanceTimersByTimeAsync(ESPERA_DA_PREVIA_MS)` e confirmar `expect(r.falsa.estado.previasPedidas).toEqual([])` e `expect(screen.queryByText(/Próximos disparos/)).not.toBeInTheDocument()`.
  - **Perna positiva:** preencher `Expressão` com `'0 3 * * *'` via `fireEvent.change`, avançar `ESPERA_DA_PREVIA_MS - 1` ms confirmando que ainda não pediu, avançar `+1` ms (`vi.advanceTimersByTime(1)`), restaurar `vi.useRealTimers()` e só então aguardar `expect(await screen.findByText(/Próximos disparos/)).toBeInTheDocument()` e consulta registrada em `r.falsa.estado.previasPedidas`.
- Sabotagem verificável: remover temporariamente a guarda `if (exprAdiada === '' || fusoAdiado === '') return null` em `web/src/features/heartbeats/PreviaDoCron.tsx:42` → perna negativa falha; restaurar e confirmar PASS.

- [ ] **Step 2: Tornar determinístico `reenviar` em `web/src/features/canais/canais.test.tsx:280-282`**

Substituir `await new Promise((res) => setTimeout(res, 50))` usando spy em `r.api.reenviarVerificacao`:
- Antes dos cliques, criar `const reenviarApi = vi.spyOn(r.api, 'reenviarVerificacao')`.
- Após `await r.usuario.click(primeiro)`, `await r.usuario.click(segundo)` e `act(() => onClickDoReact(primeiro)())`, afirmar `expect(reenviarApi).toHaveBeenCalledTimes(2)` imediatamente (como `reenviar` chama `api.reenviarVerificacao` de forma síncrona antes do `await`, a sabotagem falha 100% deterministicamente sem depender de microtasks do `fetch`/MSW).
- Resolver `soltar()`, aguardar `await waitFor(() => expect(primeiro).toBeEnabled())` e confirmar `expect(chegou).toBe(2)`.
- **Perna positiva:** após o botão reabilitar, clicar em `primeiro` novamente e confirmar `await waitFor(() => expect(chegou).toBe(3))` e `expect(reenviarApi).toHaveBeenCalledTimes(3)`.
- Sabotagem verificável: comentar temporariamente `if (reenvioEmVoo.current.has(c.id)) return` em `web/src/features/canais/PaginaCanais.tsx:222` → `reenviarApi` passa a ser chamado 3 vezes imediatamente após `onClickDoReact(primeiro)()`, falhando o teste; restaurar e confirmar PASS.

- [ ] **Step 3: Tornar determinístico `'o Retomar em voo de um canal não fecha o Confirmar de pausa de outro'` em `web/src/features/canais/canais.test.tsx:486-488`**

Substituir `await new Promise((res) => setTimeout(res, 50))` por espera observável de conclusão do bloco `finally` de `alternar()` (`PaginaCanais.tsx:256-260`):
- Após `soltar()` e `findAllByText('Canal discord.com/…/abcd retomado.')`, aguardar o botão do canal voltar para `Pausar` sem `aria-disabled`:
  `await waitFor(() => expect(screen.getByRole('button', { name: 'Pausar o canal discord.com/…/abcd' })).not.toHaveAttribute('aria-disabled'))`
- Só então afirmar `expect(screen.getByRole('alertdialog')).toBe(confirmar)` (seguido da perna positiva existente nas linhas 490–494 que clica em `'Pausar canal'` e conclui o `PATCH`).
- Sabotagem verificável: trocar temporariamente `setPausar((p) => (p?.id === c.id ? null : p))` por `setPausar(null)` em `PaginaCanais.tsx:260` → `screen.getByRole('alertdialog')` falha; restaurar e confirmar PASS.

- [ ] **Step 4: Rodar verificação completa do painel e commit do PR 3A (sem `[skip ci]`)**

Run:
```bash
cd /Users/01bipo/Documents/Projetos/Go/StillOn/web
npm run typecheck && npm run lint && npm test && npm run build
cd /Users/01bipo/Documents/Projetos/Go/StillOn && sh deploy/ci/checar-nome.sh
```
Expected: typecheck, lint (sem warnings), todos os testes Vitest, build Vite e `checar-nome.sh` exit `0`.

```bash
git add web/src/lib/api/cliente.ts web/src/lib/api/cliente.test.ts web/src/test/ambiente.ts web/src/features/heartbeats/cadastro.test.tsx web/src/features/canais/canais.test.tsx
git commit -m "fix(painel): prazo de 20s nas mutações e testes determinísticos"
```

---

### Task 5: PR 3B — Documentação (`README.md`) e comentários (`publicpage.go` e `ratelimits.sql`) (`[skip ci]`)

**Files:**
- Modify: `README.md:223,256,316-323`
- Modify: `internal/httpapi/publicpage.go:49-52`
- Modify: `internal/storage/queries/ratelimits.sql:14-17`

- [ ] **Step 1: Atualizar `README.md` nos três pontos da `#411`**

- `L316-318` (seção `Desenvolvimento`): documentar `ROLE`, `HTTP_ADDR` e `LOG_LEVEL` (padrões, valores válidos e precedência da flag `--role` sobre `ROLE`) e remeter explicitamente às variáveis condicionais descritas anteriormente (`EMAIL_FROM`, `RESEND_API_KEY`, `ACCOUNT_EMAIL_FROM`, `TURNSTILE_*`, `PROBE_BLOCKED_CIDRS`).
- `L256` (seção `Testes`): atualizar a descrição de `make test` incluindo `test_ensaiar_piso_env.py` e `test_checar_compose_prontidao.py` junto com `test_docker_build.py` e Go com `-race`.
- `L223` (tabela `Decisões de segurança`): esclarecer a distinção entre o `CF-Connecting-IP` tratado pela borda/Caddy (`stillon.caddy`/Caddy) e a resolução de IP no aplicativo em `internal/httpapi/middleware/clientip.go`.

- [ ] **Step 2: Atualizar comentário em `internal/httpapi/publicpage.go:49-52`**

Trocar `"atrás do proxy do Fly"` (`L50`) por descrição genérica de proxy reverso confiável (ex.: `"atrás de um proxy reverso"`), preservando o restante da explicação de `TRUSTED_PROXIES` e as constantes `publicPorMinuto`/`publicBurst`.

- [ ] **Step 3: Esclarecer comentário da CTE `idle` em `internal/storage/queries/ratelimits.sql:14-17`**

Sem alterar nenhuma linha SQL da consulta `SpendIPRateLimitQuota` (`L18-40`), acrescentar comentário `--` explicitando que a CTE `idle` não é referenciada pelo `INSERT` (funciona como limpeza oportunista com `FOR UPDATE SKIP LOCKED` no mesmo statement) e que alterar essa estrutura exige rever a ordem de locks e concorrência.

- [ ] **Step 4: Verificar integridade SQL/sqlc, lint Go e ausência do nome antigo (Review Focus #3)**

Run:
```bash
cd /Users/01bipo/Documents/Projetos/Go/StillOn
git diff -- internal/storage/queries/ratelimits.sql
sqlc diff
go vet ./...
sh deploy/ci/checar-nome.sh
```
Expected:
- `git diff -- internal/storage/queries/ratelimits.sql` contém **apenas** linhas começando com `+--` (nenhuma linha SQL alterada);
- `sqlc diff` sai com `0` (nenhum arquivo `.sql.go` alterado);
- `go vet ./...` e `sh deploy/ci/checar-nome.sh` saem com `0`.

- [ ] **Step 5: Commit e PR `PR 3B` com `[skip ci]`**

```bash
git add README.md internal/httpapi/publicpage.go internal/storage/queries/ratelimits.sql
git commit -m "docs: atualizar variáveis, testes, proxy e comentário SQL [skip ci]"
```

---

### Task 6: PR D2 — Substituição dos marcadores `[operador]` e `[contato do operador]` nos textos legais

> **Pré-requisito bloqueante do dono:** texto exato aprovado para `[operador]` (nome/razão social/CPF ou CNPJ se aplicável) e `[contato do operador]` (e-mail ou canal de atendimento oficial).

**Files:**
- Modify: `web/src/features/legal/PaginaTermos.tsx:4-115`
- Modify: `web/src/features/legal/PaginaPrivacidade.tsx:4-160`
- Modify: `web/src/features/legal/versao.json:1`
- Modify: `internal/legal/versao.go:8`
- Modify: `web/src/features/legal/legal.test.tsx:27,31-39,108-112`

- [ ] **Step 1: Atualizar `web/src/features/legal/legal.test.tsx` (TDD — inverter asserção e atualizar versão esperada)**

- Em `L36-37`, trocar `expect(texto).toContain('[operador]')` e `expect(texto).toContain('[contato do operador]')` por:
  - `expect(texto).not.toContain('[operador]')`
  - `expect(texto).not.toContain('[contato do operador]')`
  - Manter a conferência do texto aprovado pelo dono (ou ausência de marcadores `[...]`).
- Atualizar a data esperada em `L27` (`'Versão YYYY-MM-DD'`) e `HASH_DOS_TEXTOS.versao` (`L109`) para a data vigente da publicação de D2.

Run: `cd /Users/01bipo/Documents/Projetos/Go/StillOn/web && npx vitest run src/features/legal/legal.test.tsx`
Expected: FAIL porque `[operador]`, `[contato do operador]` e a versão antiga ainda estão nos componentes e em `versao.json`.

- [ ] **Step 2: Substituir marcadores em `PaginaTermos.tsx` e `PaginaPrivacidade.tsx` e sincronizar `versao.json` + `internal/legal/versao.go`**

- Substituir todas as ocorrências de `[operador]` e `[contato do operador]` em `PaginaTermos.tsx` (`L10,40-41,76,85,113`) e `PaginaPrivacidade.tsx` (`L19,20-21,130-131,156,158`), além dos comentários de cabeçalho (`L4-7`) indicando que o operador foi aprovado.
- Atualizar `web/src/features/legal/versao.json` (`{"versao":"YYYY-MM-DD"}`) e `internal/legal/versao.go` (`const VersaoAtual = "YYYY-MM-DD"`) para a **mesma** data.
- Calcular e atualizar `HASH_DOS_TEXTOS.termos` e `HASH_DOS_TEXTOS.privacidade` em `web/src/features/legal/legal.test.tsx:110-111` com o SHA-256 do `<main>` renderizado final (usando o mesmo hash reportado pela falha do teste `o texto de $rota é o da versão vigente` após revisar o texto exato).

- [ ] **Step 3: Verificar painel, Go e sincronismo de versão legal (Review Focus #4)**

Run:
```bash
cd /Users/01bipo/Documents/Projetos/Go/StillOn/web && npx vitest run src/features/legal/legal.test.tsx && npm run typecheck && npm run lint && npm run build
cd /Users/01bipo/Documents/Projetos/Go/StillOn && go test -v -count=1 ./internal/legal/... ./internal/httpapi/... && sh deploy/ci/checar-nome.sh
```
Expected: `TestVersaoDosTermosIgualAoPainel` PASS, todos os casos de `legal.test.tsx` PASS, `typecheck`/`lint`/`build` e `checar-nome.sh` exit `0`.

- [ ] **Step 4: Commit e PR D2 (sem `[skip ci]`)**

```bash
git add web/src/features/legal/PaginaTermos.tsx web/src/features/legal/PaginaPrivacidade.tsx web/src/features/legal/versao.json internal/legal/versao.go web/src/features/legal/legal.test.tsx
git commit -m "feat(legal): definir operador e atualizar versão dos termos"
```

---

### Task 7: PR `6.6a` — Preparação externa guiada + Preflight/suíte completa + Merge

**Files (já preparados na branch `feat/cadastro-6-6a`):**
- Modified: `deploy/coolify/app.json`, `internal/config/manifestos_coolify_test.go`, `internal/config/infra_fixada_test.go`, `docs/deploy/vps.md`

- [ ] **Step 1: Executar os passos externos 1 a 4 do runbook com o dono (1 passo por vez, cada um com Confira)**

Seguir `docs/deploy/vps.md` (seção `### Cadastro público: Turnstile e remetente de conta`):
1. Passo 1 — Bitwarden: entrada `"StillOn / Turnstile"` na pasta `"StillOn"`.
2. Passo 2 — Cloudflare: widget `StillOn` (`stillon.tech`, modo Managed); chaves copiadas direto para o Bitwarden (nunca no chat).
3. Passo 3 — Zoho + Resend (`D6` fechado: `StillOn <avisos@stillon.tech>` no domínio raiz `stillon.tech`, caixa no Zoho, domínio verificado no Resend via DNS records da Hostinger e `RESEND_API_KEY` com **Sending access** cobrindo `stillon.tech`; não apagar eventual chave antiga antes do Passo 8).
4. Passo 4 — Coolify: cadastrar `ACCOUNT_EMAIL_FROM` (`StillOn <avisos@stillon.tech>`), `TURNSTILE_SITE_KEY` e `TURNSTILE_SECRET_KEY` (como segredo) e atualizar `RESEND_API_KEY` se necessário — **sem** clicar em Redeploy ainda.

- [ ] **Step 2: Preflight `TASK_CLEANUP.md` e gates completos de `feat/cadastro-6-6a`**

Executar o preflight de disco de `~/.codex/docs/TASK_CLEANUP.md` (confirmar saldo livre `> 140 GB` após a previsão) e rodar em série:
```bash
cd /Users/01bipo/Documents/Projetos/Go/StillOn
git rebase origin/main   # se main avançou com PRs anteriores
go build ./... && go vet ./... && sh deploy/ci/checar-nome.sh
make test
```
Expected: todos os checks Python e Go com `-race` PASS (1 comando pesado por vez).

- [ ] **Step 3: Commit por arquivo dos 4 alterados de `6.6a`, abrir PR (sem `[skip ci]`) e fazer merge**

```bash
git add deploy/coolify/app.json internal/config/manifestos_coolify_test.go internal/config/infra_fixada_test.go docs/deploy/vps.md
git commit -m "feat(deploy): expor variáveis do cadastro público no app.json"
```
Expected: CI completo verde, merge concluído na `main`, run de `Coolify release` verde e `curl -s https://stillon.tech/api/v1/auth/signup-config` ainda respondendo `"enabled":false`.

---

### Task 8: Passo 7 + PR `6.6b` + Prova real de cadastro

**Files:**
- Modify (no PR `6.6b`): `deploy/coolify/infra-fixada`, `CLAUDE.md`

- [ ] **Step 1: Passo 7 — atualizar o commit de infraestrutura no recurso do Coolify**

1. Confirmar na VPS ausência de `pending.json` na fila e nenhuma execução em andamento (`gh run list --repo BipoXDXD/stillon --workflow coolify.yml --limit 5`).
2. Revisar `git diff 0de8f31d5fb5d6b6cb50d6f4b0ca5861633be0f8..<SHA-merge-6.6a> -- deploy/coolify/`.
3. Atualizar o commit de infraestrutura no recurso do app no Coolify para `<SHA-merge-6.6a>` e publicar o recurso.
4. Confirmar: deploy `finished`, `curl -s -o /dev/null -w '%{http_code}' https://stillon.tech/readyz` == `200`, e `curl -s https://stillon.tech/api/v1/auth/signup-config` retornando `"enabled":true` e `terms_version` vigente.

- [ ] **Step 2: Abrir e mergear PR `6.6b` (`deploy/coolify/infra-fixada` + `CLAUDE.md`)**

Atualizar `deploy/coolify/infra-fixada` para `<SHA-merge-6.6a>` (40 hex) e registrar em `CLAUDE.md` que o cadastro público está ligado em produção com remetente `StillOn <avisos@stillon.tech>` (Zoho + Resend).
Rodar `go test -count=1 ./internal/config/...` e `sh deploy/ci/checar-nome.sh`, commitar por arquivo (sem `[skip ci]`, pois `infra-fixada` é validado pelo CI), abrir PR e fazer merge após CI verde.

- [ ] **Step 3: Prova real em janela anônima (com o dono)**

Com um e-mail secundário real do dono:
1. Acessar `/signup`, aceitar os termos, abrir `/termos` e `/privacidade` conferindo o texto final de D2.
2. Confirmar recebimento do e-mail de confirmação vindo de `StillOn <avisos@stillon.tech>` (conferir também spam) e ativar a conta.
3. Excluir a conta pelo painel (`Configurações`), confirmar recebimento do aviso de exclusão e provar que o mesmo e-mail pode se cadastrar novamente.
4. Só então apagar eventual `RESEND_API_KEY` antiga substituída na Task 7.

---

### Task 9: Frente 5 — Ativação da vinculação Discord (`D.4`)

**Files:**
- Referência canônica: `docs/superpowers/plans/2026-10-05-vinculacao-discord.md` (Task 10, linhas 499–511)

- [ ] **Step 1: Preparação externa guiada (1 passo por vez, nunca colar segredos no chat)**

Criar entrada no Bitwarden (`StillOn / Discord`), configurar aplicativo/bot/cargo no Discord, cadastrar as 6 variáveis (`DISCORD_OAUTH_CLIENT_ID`, `DISCORD_OAUTH_CLIENT_SECRET`, `DISCORD_BOT_TOKEN`, `DISCORD_GUILD_ID`, `DISCORD_VERIFIED_ROLE_ID`, `DISCORD_INVITE_URL`) no recurso do Coolify sem Redeploy.

- [ ] **Step 2: Sub-PR D.4 de manifesto e gates**

Seguir os Passos 1 e 2 da Task 10 de `2026-10-05-vinculacao-discord.md`: adicionar as 6 variáveis em `deploy/coolify/app.json`, remover `motivoDiscord` e as 6 entradas de `manifestos_coolify_test.go`, preencher valores sintéticos em `infra_fixada_test.go`, rodar sabotagem em `TestOAppDesteCommitSobeComOManifestoDaArvore`, executar preflight `TASK_CLEANUP.md` + `go build ./... && go vet ./... && go vet -tags e2e ./internal/discordapi/... && make test`, abrir PR sem `[skip ci]` e mergear.

- [ ] **Step 3: Passo 7 + PR de `deploy/coolify/infra-fixada` + Prova real + Prova externa PKCE**

Seguir os Passos 3–5 da Task 10: publicar infraestrutura via Passo 7 (`readyz` 200 e `GET /api/v1/me/discord` com `"enabled":true`), atualizar `infra-fixada`, validar vínculo/cargo/desvínculo com conta de teste do dono e executar o script descartável externo (fora do repo/imagem) de PKCE com redirect loopback (removendo o redirect ao final).

- [ ] **Step 4: Emendas R1–R9, relatório e `CLAUDE.md`**

Seguir o Passo 6 da Task 10: atualizar `docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md` com emendas R1–R9, criar `docs/superpowers/reports/<data>-ativacao-discord.md` sem segredos, atualizar `CLAUDE.md`, validar `sh deploy/ci/checar-nome.sh` e commitar `docs(discord): ativação e emendas da spec` (`[skip ci]`).

---

## Self-Review

- **Cobertura da spec/escopo:** todas as 5 frentes (`Dependabot`, aposentadoria cirúrgica de `deploy.yml`, `PR 3A` + `PR 3B`, `D2` + `6.6a` + `Passo 7` + `6.6b` + prova real, e Discord `D.4`) possuem tasks dedicadas com preflight e verificação.
- **Scan de passos:** cada passo especifica arquivos, linhas reais verificadas, assinaturas, asserções e comandos de validação; não há passos vagos nem transcrições longas de código.
- **Consistência de nomes e tipos:** `PRAZO_DA_MUTACAO_MS = 20_000`, `prazoDaMutacaoMs?: number`, `OpcoesDaApi`, `PRAZO_DO_CONFIRM`, `TestPostgres18DigestIsTheSameEverywhere`, `TestVersaoDosTermosIgualAoPainel` e `TestOAppDesteCommitSobeComOManifestoDaArvore` conferidos diretamente nos arquivos do repositório.
- **Review Focus:** todas as 5 classes de falha estão mapeadas e ligadas a testes e sabotagens explícitas nas Tasks 1, 2, 3, 5 e 6.
