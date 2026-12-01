# PR 7 — Contract do multi-inquilino: plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: superpowers:subagent-driven-development (recomendada) ou superpowers:executing-plans, tarefa a tarefa. Os passos usam checkbox (`- [ ]`).

> **Revisado em 28/11 contra b3765b99** (7.1, Tasks 1–2) e contra os planos revisados do 5.2 (`07b36468`), do 6.2 (`f9378323`) e do 5.7 (`d880fc4e`) (7.2 e 7.3, Tasks 3–7). Decisões do dono D1–D4 tomadas em 28/11. Pré-voo com os rulings: `.superpowers/sdd/2026-11-28-pr7-contract/preflight-pr7.md` (git-ignored).

**Objetivo:** fechar o expand → migrate → contract da Etapa 1:
- `project_id NOT NULL` nas quatro tabelas de recurso;
- o fim do preenchimento automático e dos fallbacks por `user_id`;
- o fim das rotas sem `/projects/{projectID}`;
- o fim do Projeto padrão protegido.

**Arquitetura:**
- **Banco:** duas migrations (C e C+1), separadas para que o `VALIDATE` não rode sob o lock exclusivo do `ADD CONSTRAINT`.
  - A C confere que não há linha sem projeto, tira o gatilho de preenchimento e põe um `CHECK … NOT VALID`.
  - A C+1 valida, faz o `SET NOT NULL` (sem varrer a tabela, por causa do CHECK validado), simplifica a guarda das notificações (a do 6.2) para só comparar projetos e apaga a função e a política de cota de canais que o 5.2 deixou sem uso.
- **Go:** os tipos do sqlc perdem o ponteiro, os fallbacks somem, o `LockUser` sai, e as rotas antigas saem com o middleware `ProjetoPadrao` e o `DefaultScope`.
- **Ordem:** os chamadores (testes, e2e, scripts) migram antes, num sub-PR só de testes. A remoção das rotas vira só remoção.

**Stack:** Go 1.26.11, PostgreSQL 17/18, pgx v5 + sqlc, goose, testcontainers; React 19, Vitest + MSW, Playwright.

**Spec:** [`docs/superpowers/specs/2026-11-22-multiinquilino-cadastro-design.md`](../specs/2026-11-22-multiinquilino-cadastro-design.md), seções "Dados e migração" (item 3, Contract), "Isolamento (RLS)", "API e painel" e "Fica com o builder". Roteiro: linha "7" de [`2026-11-22-etapa1-multiinquilino.md`](2026-11-22-etapa1-multiinquilino.md). Portão herdado: "PR 7 (contract)" em § "Portões para PRs futuros" de [`2026-11-22-pr2b-pertenca-projetos.md`](2026-11-22-pr2b-pertenca-projetos.md). Pendências deixadas para cá: risco 7 e "Fica para depois" do 5.2 em [`2026-11-27-pr5-cotas-abuso.md`](2026-11-27-pr5-cotas-abuso.md); B8 e "Fica para depois" da Task 3 de [`2026-11-28-pr6-exportar-excluir-legais.md`](2026-11-28-pr6-exportar-excluir-legais.md).

## O que já está feito (não refazer)

Conferido na `main` em `b3765b99`:

| Item do contract na spec | Onde já está |
|---|---|
| Índices `(project_id, id DESC)` em `targets`, `heartbeats`, `notif_channels` | 00040 |
| `status_pages (project_id)` único (`status_pages_project_key`) | 00040 |
| Remoção de `status_pages_user_id_key` | 00046 |
| Políticas de recurso por `app.project_id` (`<t>_do_projeto`) e as de posse indireta pelo `project_id` do pai | 00044 |
| Gatilho de imutabilidade estrito (`guard_project_id_imutavel` sem o ramo `OLD.project_id IS NOT NULL`) | 00044 |
| Backfill encerrado (`backfill_projetos_padrao` apagada) | 00044 |
| Painel chamando só `/projects/{id}/…` (`criarApiDoProjeto`, `web/src/lib/api/cliente.ts`) | 2b.4 |

Feito pelas frentes irmãs (o 7.2 só começa com elas **publicadas**):

| Item | Quem faz |
|---|---|
| Canais contam por projeto (`CountProjectChannels`); `CountTitularChannels` sai do sqlc; `cabeNa` mantém `LockUser` + `LockTitularChannels` só para o binário anterior | 5.2, Task 6 |
| `user_id` anulável com `ON DELETE SET NULL`; a guarda `guardar_notificacao_no_projeto` troca `recurso_dono IS NULL` por `recurso_id IS NULL` (o R1 antigo deste plano); `TestNotificacaoComCriadorApagadoPassa` | 6.2, Task 3 (00055) |
| `DELETE /api/v1/projects/{projectID}`, com o padrão recusado em 409 `default_project_protected` | 6.2, Task 4 |

Desde a 00044, o escopo de usuário não grava recurso (`TestOlderBinaryInsertsAreRefusedInUserScope`). Então nenhuma linha nova sem projeto pode ter nascido depois dela; a pré-checagem da C confirma isso.

## O que falta (o escopo deste plano)

1. `project_id NOT NULL` em `targets`, `heartbeats`, `notif_channels`, `status_pages`.
2. Gatilhos `<t>_project_id_padrao` e a função `preencher_project_id_padrao` (00040).
3. Fallback por `user_id`:
   - em `ListDeliverableChannelsForIncident` (`queries/incidents.sql:43-60`);
   - no ramo legado da guarda `guardar_notificacao_no_projeto` (o corpo do 6.2, 00055).
4. `LockUser`: em `notify.ChannelService.cabeNa` e em `pgstore.travarCotasDoReceptor` (`internal/tenancy/pgstore/transfer.go:160`); a chave advisory `LockTitularChannels` basta.
5. `cota_canais_do_titular` e a política `notif_channels_cota_select` (00045), sem uso depois do 5.2.
6. `constraintUser` em `internal/statuspage/service.go:22,278`.
7. Rotas antigas (30 em `routes.go`), `middleware.ProjetoPadrao`, `ResolvedorDeProjeto.DefaultScope`, `tenancy.Service.DefaultScope`, `ProjectRepository.EnsureDefault` e `pgstore.Store.EnsureDefault`/`criarPadrao`.
8. Projeto padrão protegido: `ErrDefaultProjectProtected` / `default_project_protected` do 6.2 (D4 = A).
9. Destino de `user_id`: decidido em B1.

## Restrições globais

**Processo**
- Tudo em pt-BR: código novo, nomes de teste, comentários, commits (`tipo(escopo): descrição`) e PRs.
- Busca com `git grep` / `git ls-files`, nunca `grep -r` da raiz: `.claude/` guarda outras worktrees.
- Nada é declarado pronto sem `go build ./... && go vet ./... && make test`. Durante a tarefa, `go test -race -count=1 -p 1 <pacotes afetados>`. Painel: `cd web && npm test && npm run typecheck && npm run lint`.
- Um teste só conta depois de visto falhando com o código sabotado. Cada teste deste plano traz a sua sabotagem. Quando o teste só prova remoção de código morto, o plano diz isso e não inventa sabotagem.
- Um comando pesado por vez (Docker, Playwright); remova os contêineres que criar.

**Migrations**
- Números **provisórios**: C = `00057`, C+1 = `00058` (5.2 = 00054, 6.2 = 00055, 5.7 = 00056). A numeração é refeita antes do merge, contígua com o que estiver na `main`, e o nome do arquivo segue o número. Os testes acham a versão pelo sufixo (`versaoDaMigration(t, "contract_…")`), então renumerar não mexe neles.
- `storage.Migrate` recusa número menor que o aplicado. A 00015 fica vaga.
- Toda migration começa com `SET LOCAL lock_timeout = '5s'`, em Up e em Down, e tem Down que devolve o catálogo exato da anterior. Só expand dentro de um release: o binário anterior roda junto enquanto as migrations rodam.
- Este plano **não cria índice**: os de projeto já existem (00040). Por isso nenhuma migration é `NO TRANSACTION`.
  - Se um dia precisar de índice, siga a 00037: `-- +goose NO TRANSACTION`, `SET lock_timeout` (sem `LOCAL`), `DROP INDEX CONCURRENTLY IF EXISTS` antes do `CREATE INDEX CONCURRENTLY` e `RESET lock_timeout`.
- Este plano não toca `checks`, `check_rollup_1h` nem `internal/storage/maintenance.go`.

**Release**
- Merge é deploy. Todo sub-PR sobe com o binário anterior servindo enquanto as migrations rodam.
- Depois do merge, confira o run do `Coolify release` do SHA (`gh run list --workflow coolify.yml`) e o `readyz`.
- Merge fora de 00:00–01:00 e 03:10–03:45 BRT.

**Contratos fechados do repositório**
- Toda mutação relê o estado sob a trava (TOCTOU).
- `set_config` e escopos de RLS só em `internal/storage/scope.go`; arquivo novo que liga escopo entra nas listas de `guarda_escopo_test.go`. Migration que cria função de cota (mesmo só no Down) entra em `migrationsDaCota` (`guarda_escopo_test.go:265`).
- Código de erro novo ou removido: `internal/apierr/errors.go` **e** `ERROS_DO_SERVIDOR` em `web/src/test/api-falsa.ts`. Handler que decodifica JSON em `corposEstritos()`; rota autenticada nova em `TestProtectedRoutesRequireAuthentication`. Este plano não cria rota nem código de erro; só remove.

**Modelo**
- Implementadores e revisores: Opus, esforço medium. Nunca Haiku.

## Foco da revisão

1. **Release recusado por lock.** O sondador segura linhas de `targets` o tempo todo. Se a C ou a C+1 não pegam o lock em 5 s:
   - esperado: a migration desiste sem efeito parcial, o boot do binário novo cai, o anterior segue servindo, e rodar de novo resolve;
   - teste: `TestContractDesistePorLockSemEfeitoParcial` (Task 4).
2. **Aviso perdido quando o criador do recurso excluiu a conta.** O 6.2 já corrigiu a guarda; a C+1 a simplifica.
   - esperado: o aviso continua entrando no canal do mesmo projeto, e o recurso escondido pela RLS continua descartado sem abortar;
   - testes: `TestNotificacaoComCriadorApagadoPassa` (do 6.2, segue verde) e `TestNotificacaoDeRecursoInvisivelEDescartada` (Task 4).
3. **Linha sem projeto na produção.**
   - esperado: a C aborta com mensagem que nomeia tabela e contagem, e não apaga nada (D3 = A);
   - teste: `TestContractRecusaLinhaSemProjeto` (Task 3).
4. **Cliente antigo nas rotas sem projeto.**
   - esperado: 404 `not_found` no envelope comum (D2 = A), sem criar Projeto padrão, mesmo para quem não tem nenhum;
   - testes: `TestLegacyResourceRoutesAreGone` e `TestLegacyRouteDoesNotCreateDefaultProject` (Task 6).
5. **Quem exclui o Projeto padrão fica sem rumo.**
   - esperado: o painel abre outro projeto, ou o estado vazio que cria um; `GET /projects` não recria o padrão; a cota de projetos libera;
   - testes: `TestExcluirProjetoPadraoPermitido`, `TestSemProjetoPadraoNadaORecria` (Task 7) e `escolher-projeto.test.ts` (existe).

---

## Decisões do dono

**Tomadas em 28/11. Todas na opção A.**

- **D1 = A — Desligar as rotas antigas no 7.3 assim que o 7.1 estiver na `main`, sem janela.** Por quê: o painel embutido só chama `/projects/{id}/…` desde o 2b.4 e não existe chave de API, então só um script pessoal com cookie de refresh usaria as antigas. A telemetria (antigo 7.0, Task 0) saiu do plano.
- **D2 = A — Rota antiga desligada responde 404 `not_found` comum.** Por quê: é o que o fallback da API já devolve para qualquer rota inexistente; nenhum código novo e nada revelado.
- **D3 = A — A C aborta com tabela e contagem se achar linha sem projeto.** Por quê: nada se perde sem alguém ver; o release falha com o binário anterior servindo, e o dono e o Claude olham caso a caso.
- **D4 = A — O Projeto padrão pode ser excluído como qualquer outro**, por owner, com o nome digitado (as regras do `DELETE` do 6.2). `is_default` continua só como marcador do projeto inicial: o painel ainda o prefere ao abrir a raiz e nos links antigos. Por quê: regra uniforme, e a cota de 3 projetos não fica presa num projeto que não sai.
- **D5 — Telas:** nenhuma tela nova. A única mudança visível (o botão "Excluir projeto" aparece também no padrão) segue o diálogo que o dono escolher no D1 do PR 6 (ver B15).

## Decisões que eu tomei

- **B1. `user_id` fica nas tabelas de recurso, com o mesmo nome, como "quem criou".** Ganha `COMMENT ON COLUMN` dizendo isso.
  - Por que fica: o 6.2 o torna `ON DELETE SET NULL`; `DisableEmailChannelsCreatedBy` (PR 4), a auditoria `notification.failed` e o D4 do PR 6 dependem dele.
  - Por que não renomear para `created_by`: custaria um expand/contract próprio, porque o binário anterior lê `user_id`.
- **B2. Os índices `*_user_idx (user_id, id DESC)` ficam.** Servem à ação `SET NULL` da FK e ao `DisableEmailChannelsCreatedBy`.
- **B3. `NOT NULL` em duas migrations: CHECK `NOT VALID` na C; `VALIDATE` + `SET NOT NULL` + `DROP CONSTRAINT` na C+1.**
  - O goose roda cada arquivo na sua transação. Assim a varredura do `VALIDATE` roda sob `SHARE UPDATE EXCLUSIVE`, sem bloquear o sondador.
  - O `SET NOT NULL` só pega o `ACCESS EXCLUSIVE` por um instante: o Postgres 12+ usa o CHECK validado e não varre.
- **B4. A pré-checagem é um bloco `DO` no começo da C,** que dá `RAISE EXCEPTION` com tabela e contagem (D3 = A).
  - O problema: as migrations rodam como `stillon_app`, dono das tabelas, `NOSUPERUSER NOBYPASSRLS` (`testdb.go:38-43`, igual à produção). Com `FORCE ROW LEVEL SECURITY`, o dono não vê linha com `project_id` NULL (nenhuma política a alcança), e `SET row_security = off` faz o SELECT falhar em vez de ver tudo. Um `count(*)` ingênuo daria zero e a C passaria por cima da linha.
  - A solução: para cada tabela, `NO FORCE ROW LEVEL SECURITY` → contar → `FORCE ROW LEVEL SECURITY`, na mesma transação. O `ALTER` é transacional; o lock (`ACCESS EXCLUSIVE`) é o mesmo que o `ADD CONSTRAINT` da C já pede; o FORCE volta antes do commit, e as guardas de catálogo (`rls_cobertura_test.go`, `migrate_test.go`) seguem valendo.
  - Prova: `TestContractRecusaLinhaSemProjeto`, com a sabotagem "tirar o `NO FORCE`".
- **B5. A guarda das notificações passa a comparar só projetos.** "Recurso escondido pela RLS" passa a ser `recurso_projeto IS NULL`, que com o `NOT NULL` só acontece quando nenhum alvo/heartbeat visível casou (o mesmo que o `recurso_id IS NULL` do 6.2). O ramo legado e as leituras de `user_id` saem.
- **B6. As restritivas `<t>_so_projeto_do_escopo` (00042) ficam,** como segunda barreira caso um escopo de serviço um dia ligue `app.project_id`.
- **B7. Os fallbacks por `user_id` saem sem teste novo.** Com o `NOT NULL`, o ramo é inalcançável. Os testes de fan-out por projeto que já existem continuam passando.
- **B8. `LockUser` sai do Go no 7.2 (das duas chamadas), e a query sai de `channels.sql` se nenhum outro chamador tiver aparecido; a função SQL e a política de cota de canais saem na C+1 do mesmo sub-PR.** Condição: o 5.2 publicado, pois o binário que roda durante o release do 7.2 já conta por projeto e toma também a chave advisory. As duas versões usam a mesma chave, então contam em fila.
- **B9. Rotas antigas saem por inteiro**, com `ProjetoPadrao`, `DefaultScope` (interface e serviço) e `EnsureDefault`/`criarPadrao`. Ficam:
  - `EnsureDefaultProject` e `GetDefaultProjectID`, que o cadastro e o CLI usam por `storage.CriarProjetoPadraoNaTx`: conta nova continua nascendo com o "Projeto padrão";
  - o redirecionamento de links antigos do painel (`web/src/app/RedirecionarAoProjeto.tsx`): é só front e cobre favoritos.
- **B10. Os chamadores migram num sub-PR próprio, antes da remoção.** Uma guarda estática (`TestNenhumChamadorUsaRotaLegada`) impede que um PR em paralelo (5.2, 6.2, 6.3, 5.7, 4.4) traga chamada nova a rota antiga. Em `.go` ela só casa caminho logo depois de aspas (`"/api/v1/targets…`), o que pega chamada e deixa de fora padrão de rota (`"GET /api/v1/targets"`), inclusive o `routes.go`. As linhas que testam a rota antiga de propósito até o 7.3 levam o comentário `// rota antiga até o 7.3` na mesma linha; o 7.3 apaga essas linhas e o suporte ao comentário.
- **B11. O ensaio do piso (`deploy/ci/ensaiar-piso.sh`) passa a usar as rotas de projeto.** O piso tem de ser uma imagem com o 2b.2 ou mais nova. Não existem tags de release: o piso é o SHA da imagem publicada (o último run verde de `gh run list --workflow coolify.yml`). O cabeçalho do script diz isso. O piso do SP1 PR 1 deixa de servir.
- **B12. `constraintUser` sai de `statuspage.traduzir`.** O UNIQUE por usuário não existe desde a 00046, e o Down da 00046 está fora de alcance depois da C+1.
- **B13. A coluna `n_canais` de `cota_do_receptor` (00051) fica.** O 5.2 a deixou sem uso no Go, mas a query `CotaDoReceptor` do binário anterior a seleciona: tirá-la custaria um expand/contract próprio por uma contagem a mais por aceite de transferência.
- **B14. A CHECK `projects_padrao_nao_transfere` (00051) fica.** D4 trata só da exclusão. Transferir o padrão esbarraria no índice único `projects_um_padrao_por_titular` de quem recebe. A Task 7 só corrige os comentários que diziam "pode ser revisto pela D4 do PR 7".
- **B15. O 7.3 não espera o 6.5.** O 6.5 depende do D1 do PR 6, que está pendente. Se o 6.5 já estiver na `main` quando a Task 7 rodar, ela troca a condição do botão; senão, o plano do 6.5 recebe a instrução "o botão aparece também no padrão" e a Task 7 fica só no servidor.

## Sub-PRs

| Sub-PR | Tarefas | Migration | Depende de | Binário anterior durante o release |
|---|---|---|---|---|
| 7.1 Chamadores nas rotas de projeto | Task 1, Task 2 | — | nada | código de produção intacto |
| 7.2 Contract do schema | Task 3, Task 4, Task 5 | C (00057), C+1 (00058) | 5.2 e 6.2 **publicados**; pré-requisitos abaixo | Ver abaixo |
| 7.3 Fim das rotas antigas e do padrão protegido | Task 6, Task 7 | — | 7.1 e 6.2 na `main` | Serve as rotas antigas que o painel não chama |

**Pré-requisitos do 7.2 (não são passos do implementador):**
1. **O `Coolify release` voltou a publicar.** Desde 08:58 UTC de 28/11 ele recusa (estado root na VPS, com o dono). Nada depois de `accb2fb4` conta como publicado até um run verde.
2. **5.2 e 6.2 publicados:** run verde do `Coolify release` no SHA de cada um, ou num SHA posterior.
3. **Contagem de linhas sem projeto na produção, feita pelo dono** (ou pelo coordenador, quando o dono devolver o acesso à VPS), só leitura, no banco de produção do Coolify (srv2070196). O caminho é o da produção atual ([`deploy/coolify/README.md`](../../../deploy/coolify/README.md)): terminal do recurso do Postgres no painel do Coolify, `psql -U postgres -d stillon`. **Nunca `ssh stillon`** (aponta ao host antigo), e o runbook antigo `docs/deploy/vps.md` não vale para a produção de hoje. A consulta:
   ```sql
   SELECT 'targets', count(*) FROM targets WHERE project_id IS NULL
   UNION ALL SELECT 'heartbeats', count(*) FROM heartbeats WHERE project_id IS NULL
   UNION ALL SELECT 'notif_channels', count(*) FROM notif_channels WHERE project_id IS NULL
   UNION ALL SELECT 'status_pages', count(*) FROM status_pages WHERE project_id IS NULL;
   ```
   O resultado vai na descrição do PR do 7.2. Esperado: quatro zeros. Mais que zero: o PR não sobe, e o dono e o Claude olham cada linha (D3 = A). Se a contagem não puder rodar, a pré-checagem da C ainda protege (aborta e o release falha com o anterior servindo), mas o release recusado custaria mais uma rodada de publicação, que hoje é frágil.

**Ordem em relação ao 6.3.** Deixou de ser exigência que o 7.2 saia antes do 6.3: o R1 deste plano (guarda descartando aviso de recurso sem criador) foi resolvido pela 00055 do 6.2 com `recurso_id IS NULL`. O ramo legado que sobra só alcança linha com `project_id` NULL, que a pré-checagem prova não existir. O 7.2 pode sair antes ou depois do 6.3.

**Por que o 7.2 não quebra o binário anterior (o do 5.2/6.2):**
- Ele sempre grava `project_id` dentro de `InProjectTx`, porque a política `WITH CHECK` exige igualdade. O gatilho que sai nunca agia para ele, e o CHECK nunca o recusa.
- Os fallbacks dele por `user_id` ficam inalcançáveis, sem erro.
- Ele não chama `cota_canais_do_titular` (o 5.2 tirou `CountTitularChannels`).
- Ele toma `LockUser` + a chave advisory; o novo toma só a advisory. A chave é a mesma, então contam em fila.

**Por que o 7.3 não quebra:** painel e servidor saem juntos no binário, e o painel não chama rota antiga desde o 2b.4. Uma aba aberta com um bundle anterior ao 2b.4 receberia 404 e voltaria com um recarregamento. O binário anterior recusa a exclusão do padrão com 409 enquanto o release roda; o pedido seguinte já cai no novo.

**Ordem:** 7.1 primeiro (implementado logo depois deste plano); o 7.3 depois do 7.1 na `main`; o 7.2 quando os pré-requisitos fecharem. O 7.2 e o 7.3 não dependem um do outro.

## Estrutura de arquivos

**Criar**
- `internal/httpapi/rota_padrao_test.go`: helper `rotaNoPadrao` (Task 1).
- `internal/httpapi/sem_rota_legada_test.go`: guarda estática (Task 1).
- `internal/storage/migrations/00057_contract_preparar_projeto_obrigatorio.sql` (Task 3).
- `internal/storage/migrations/00058_contract_projeto_obrigatorio.sql` (Task 4).
- `internal/storage/contract_projeto_test.go`: testes das Tasks 3 e 4.
- `internal/httpapi/rotas_legadas_integration_test.go`: Task 6.

**Alterar**
- Task 1: os 37 arquivos de teste Go com chamada a rota antiga (lista na Task 1).
- Task 2: `web/e2e/{fluxo,jornadas,pagina-publica}.spec.ts`, `deploy/compose/seed.sh`, `deploy/ci/memoria/carga.py`, `deploy/ci/test_carga_memoria.py`, `deploy/ci/ensaiar-piso.sh`, `README.md`.
- Tasks 3–5: `internal/storage/queries/{incidents,channels}.sql` e `internal/storage/db/*` (regerados); `internal/notify/service.go`; `internal/tenancy/pgstore/transfer.go`; `internal/statuspage/service.go`; `internal/storage/{guarda_escopo,cota_titular,guarda_notificacao_projeto,project_id_recursos,ordem_estavel,filtro_dono_paginas,reivindicacao_justa}_test.go`; `internal/prober/fanout_projeto_test.go`; `internal/targets/cota_titular_test.go`; `internal/notify/service_test.go`; `internal/account/projeto_padrao_test.go`; `internal/backup/verificar_test.go`; `internal/httpapi/targets_integration_test.go`; `internal/statuspage/service_test.go` (comentário).
- Task 6: `internal/httpapi/routes.go`, `internal/httpapi/middleware/projeto.go` (+ `projeto_test.go`), `internal/tenancy/{service,ports}.go` (+ `service_test.go`), `internal/tenancy/pgstore/store.go` (+ `store_test.go`), `internal/httpapi/dono_e_id_internal_test.go`, `internal/httpapi/recursos_sessao_viva_integration_test.go`, `README.md`, `CLAUDE.md`.
- Task 7: `internal/tenancy/{project,ports,service,transfer}.go`, `internal/tenancy/pgstore/members.go` (o `Delete` do 6.2), `internal/storage/queries/projects.sql`, `internal/httpapi/projecthandlers.go`, `internal/apierr/errors.go`, `web/src/test/api-falsa.ts`, `internal/httpapi/projeto_exclusao_integration_test.go` (do 6.2), `internal/tenancy/pgstore/transfer_test.go` (comentário); painel do 6.5 só se ele já estiver na `main` (B15).

**Apagar**
- `internal/httpapi/projeto_padrao_integration_test.go` (`TestLegacyRouteEnsuresDefaultProject`, Task 6).
- `internal/httpapi/rotas_projeto_paridade_test.go`: vira `rotas_so_por_projeto_test.go` com `TestNoResourceRouteOutsideAProject` (Task 6).
- Testes que dependem de linha sem projeto ou do gatilho (lista na Task 3).

---

## Tarefas

> Revisado em 28/11 contra b3765b99.

### Sub-PR 7.1 — Chamadores nas rotas de projeto

#### Task 1: testes Go nas rotas de projeto, mais a guarda (esforço M, mecânico e largo)

**Arquivos.** Gere a lista com:
```bash
git grep -c -E '"/api/v1/(targets|incidents|heartbeats|channels|status-pages)' -- 'internal/**/*_test.go' 'cmd/**/*_test.go'
```
Em `b3765b99`: 37 arquivos, 427 ocorrências. Os maiores: `heartbeats_integration_test.go` (104), `targets_integration_test.go` (83), `recursos_sessao_viva_integration_test.go` (44), `channels_integration_test.go` (29), `tags_integration_test.go` (23). Refaça o comando depois do rebase: o 5.2, o 6.2 e o 5.7 mexem em vários desses arquivos.

Cada ocorrência cai num de seis casos:

| Caso | Arquivos (b3765b99) | O que fazer |
|---|---|---|
| a. Chamada ao servidor de teste | a maioria em `internal/httpapi/*_integration_test.go` | `rotaNoPadrao(t, userID, "/targets…")`. Teste com dois usuários usa o `userID` de cada um. Nenhuma asserção muda: a gêmea usa os mesmos handlers. |
| b. Chamada de e2e em `cmd/stillon` | `incident_e2e_test.go:249`, `teto_regras_e2e_test.go:57` | `"/api/v1/projects/" + testdb.ProjetoPadrao(t, dono).String() + "/…"` (o helper da Task 1 é do pacote `httpapi_test` e não se importa daqui) |
| c. Caminho só como string num teste de unidade de middleware | `middleware/ratelimit_internal_test.go:73,87`, `middleware/ratelimit_complementar_test.go:98`, `middleware/ratelimit_retryafter_test.go:56`, `escopo_internal_test.go:22`, `sessao_viva_wiring_internal_test.go:30` | trocar por `"/api/v1/projects/0190a0b0-0000-7000-8000-000000000001/targets"` (ou `/channels`), sem mudar a asserção. Se uma asserção depender do caminho exato, trocar o caminho esperado junto |
| d. Rota protegida sem token | `rotas_protegidas_test.go:26` | `"/api/v1/projects/" + uuid.NewString() + "/targets/summary"` (continua 401: `authn` vem antes do projeto) |
| e. Fallback da API | `api_fallback_integration_test.go:18,30` | o id inexistente e o método não registrado pela gêmea; o `Allow` esperado não muda (as gêmeas têm os mesmos métodos) |
| f. Prova da rota antiga, até o 7.3 | os 30 casos de rota antiga da matriz de `TestEveryResourceRouteRejectsRevokedFamily` (a matriz exige toda rota registrada); `projeto_padrao_integration_test.go:38`; `targets_projeto_integration_test.go:38-41,49,59` (antiga × gêmea) | ficam, com `// rota antiga até o 7.3` no fim da linha |

**Interfaces:**
- Produz `rotaNoPadrao(t *testing.T, userID uuid.UUID, sufixo string) string` em `internal/httpapi/rota_padrao_test.go` (pacote `httpapi_test`).
  - Devolve `"/api/v1/projects/" + testdb.ProjetoPadrao(t, userID).String() + sufixo`.
  - `sufixo` começa com `/targets`, `/heartbeats` etc. `testdb.ProjetoPadrao` cria o padrão se faltar, como o middleware antigo fazia: o comportamento é o mesmo.
- Produz a guarda `TestNenhumChamadorUsaRotaLegada` em `internal/httpapi/sem_rota_legada_test.go`.
  - Raiz: `filepath.Abs(filepath.Join("..", ".."))`. Percorre `internal/`, `cmd/`, `web/src/`, `web/e2e/`, `deploy/` e o arquivo `README.md` com `filepath.WalkDir`, pulando diretórios por `diretorioIgnorado` (copiado de `internal/storage/migrate_order_test.go:134`: ponto, `node_modules`, `vendor`, `testdata`).
  - Em `.go`: regex `"/api/v1/(targets|incidents|heartbeats|channels|status-pages)\b` (aspas logo antes; B10).
  - Em `.ts`, `.tsx`, `.sh`, `.py`, `.md`: regex `/api/v1/(targets|incidents|heartbeats|channels|status-pages)\b` em qualquer lugar.
  - Exceções: linha com `// rota antiga até o 7.3`; o arquivo `rotas_legadas_integration_test.go` (criado no 7.3: prova de que as rotas sumiram).
  - Mensagem: `arquivo:linha: texto`, todos os achados de uma vez.
  - Sanidade: falha se a varredura não visitou `internal/httpapi/routes.go` (caminho errado deixaria o teste verde sem olhar nada).

- [ ] **Passo 1:** escrever `TestNenhumChamadorUsaRotaLegada` e o helper.
- [ ] **Passo 2:** `go test ./internal/httpapi -run TestNenhumChamadorUsaRotaLegada`. Esperado: FAIL, listando os 37 arquivos Go e os da Task 2. (A sabotagem é o próprio estado atual.)
- [ ] **Passo 3:** trocar cada ocorrência conforme a tabela. Os achados que sobrarem devem ser só os não-Go (Task 2).
- [ ] **Passo 4:** sabotagens da guarda, uma de cada vez, vendo FAIL e desfazendo:
  - trazer de volta `chamar(t, a, http.MethodGet, "/api/v1/targets", token, nil)` num teste qualquer;
  - tirar o `// rota antiga até o 7.3` de uma linha da matriz;
  - trocar a raiz para `"."` (a sanidade do `routes.go` tem de falhar).
- [ ] **Passo 5:** `go build ./... && go vet ./... && make test`. Esperado: PASS, salvo a guarda (que ainda vê os arquivos da Task 2), com a mesma contagem de testes de antes (`go test -json ./... | jq -r 'select(.Action=="pass" and .Test) | .Test' | sort -u | wc -l` antes e depois).
- [ ] **Passo 6:** commit `test: chamadas de teste pelas rotas de projeto`.

#### Task 2: e2e, scripts e README (esforço M)

**Arquivos e o que muda:**
- `web/e2e/fluxo.spec.ts:523,539,556`: as três listas `['/api/v1/me', '/api/v1/sessions', '/api/v1/channels']` trocam `/api/v1/channels` por `/api/v1/projects` (também `protegida`: 401 depois do logout, como antes).
- `web/e2e/jornadas.spec.ts:77,83,104,110,115,230` e `web/e2e/pagina-publica.spec.ts:103,116,118,127,134,135,144`: resolvem o projeto uma vez com `GET /api/v1/projects` (`items.find(p => p.is_default && p.role === 'owner')`) e usam o prefixo `/api/v1/projects/${projeto}`. Sem padrão: `throw` com mensagem.
- `deploy/compose/seed.sh:119`: o script não tem `jq` (extrai o token com `sed`). O usuário de demonstração acabou de nascer e só tem o padrão: pegar o `id` do único item de `GET /api/v1/projects` com `sed -n 's/.*"id":"\([^"]*\)".*/\1/p'` e falhar com `seed: o usuário de demonstração está sem projeto` se vier vazio.
- `deploy/ci/memoria/carga.py:58,68`: função `projeto_padrao(token)` com `GET /api/v1/projects` e `json`; `raise SystemExit` sem padrão.
- `deploy/ci/test_carga_memoria.py:76`: o servidor falso passa a responder `GET /api/v1/projects` (um item `is_default: true`) e `/api/v1/projects/<id>/targets` e `/targets/summary`; o caminho antigo responde 404.
- `deploy/ci/ensaiar-piso.sh` (linhas 136–221): `projeto_padrao` com `api GET /api/v1/projects` e `jq -r '.items[] | select(.is_default) | .id'`; cada `/api/v1/heartbeats…` vira `/api/v1/projects/$PROJETO/heartbeats…`. Cabeçalho: B11.
- `README.md:138,141`: os dois caminhos de heartbeat na forma `/api/v1/projects/{projectID}/heartbeats/{id}/…`.

- [ ] **Passo 1:** `go test ./internal/httpapi -run TestNenhumChamadorUsaRotaLegada`. Esperado: FAIL só nestes arquivos.
- [ ] **Passo 2:** migrar cada arquivo.
- [ ] **Passo 3:** verificar:
  - a guarda passa;
  - `python3 -m unittest discover -s deploy/ci -p 'test_*.py'` passa (inclui `test_ensaiar_piso_env.py`, que roda o script numa cópia);
  - `cd web && npx playwright test e2e/fluxo.spec.ts e2e/jornadas.spec.ts e2e/pagina-publica.spec.ts` passa (pesado: sozinho);
  - `STILLON_TAG=<sha-do-branch> docker compose build` e `sh deploy/ci/ensaiar-piso.sh <sha publicado ≥ 2b.2> <sha-do-branch>` passam (pesado: sozinho; o script derruba os volumes no fim).
- [ ] **Passo 4:** commit `test(e2e): scripts e jornadas pelas rotas de projeto`. O título do PR **não** leva `[skip ci]`: tem script do CI e teste Go.

**Fica para depois:** nada. Quem rebasear depois do 7.1 com chamada nova a rota antiga vê a guarda falhar.

### Sub-PR 7.2 — Contract do schema

Só começa com os três pré-requisitos da seção "Sub-PRs" fechados.

#### Task 3: migration C (pré-checagem, fim do preenchimento, CHECK `NOT VALID`) (esforço M)

- [ ] **Passo 0 — inventário, antes de escrever código.** Anote os resultados no PR.
  - `ls internal/storage/migrations | tail -4`: define C e C+1 (provisório 00057/00058).
  - `gh run list --workflow coolify.yml --limit 20`: o SHA do 5.2 e o do 6.2 (ou posteriores) com run verde. Se não, pare.
  - `git grep -n "CountTitularChannels" -- '*.go' '*.sql' ':!internal/storage/db' ':!internal/storage/migrations'`: esperado nenhum (o 5.2 tirou). Se houver chamador, B8 espera.
  - `git grep -n "recurso_id" -- internal/storage/migrations`: esperado a migration do 6.2 (`*_exclusao_de_conta_expand.sql`). É o corpo vigente da guarda, que o Down da C+1 devolve.
  - `git grep -n 'LockUser(' -- '*.go'`: esperado só `notify/service.go` (`cabeNa`) e `tenancy/pgstore/transfer.go` (`travarCotasDoReceptor`). Outro chamador (o 6.3, por exemplo) mantém a query e entra na troca de B8 se for trava de cota de canais.
  - `git grep -n -E 'INSERT INTO (targets|heartbeats|notif_channels|status_pages)' -- '*.go' ':!internal/storage/db'` e separe os que não citam `project_id`: a lista de "testes que quebram" abaixo, mais o que tiver entrado depois de `b3765b99`.
  - A contagem da produção (pré-requisito 3) está na descrição do PR e deu quatro zeros.

**Arquivos:** criar `internal/storage/migrations/00057_contract_preparar_projeto_obrigatorio.sql` e `internal/storage/contract_projeto_test.go`.

**Esboço da C** (nomes fixos; os corpos do Down são cópia literal da 00040):
```sql
-- +goose Up
SET LOCAL lock_timeout = '5s';
-- D3 = A: aborta com tabela e contagem, sem apagar. Sob FORCE ROW LEVEL
-- SECURITY o dono não vê linha sem escopo: o bloco tira o FORCE só durante a
-- contagem, na mesma transação (B4).
-- +goose StatementBegin
DO $$
DECLARE tabela text; n bigint;
BEGIN
    FOREACH tabela IN ARRAY ARRAY['targets', 'heartbeats', 'notif_channels', 'status_pages'] LOOP
        EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', tabela);
        EXECUTE format('SELECT count(*) FROM %I WHERE project_id IS NULL', tabela) INTO n;
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tabela);
        IF n > 0 THEN
            RAISE EXCEPTION 'contract: % linha(s) de % sem project_id', n, tabela;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd
DROP TRIGGER targets_project_id_padrao ON targets;          -- e as outras três
DROP FUNCTION preencher_project_id_padrao();
ALTER TABLE targets ADD CONSTRAINT targets_project_id_presente
    CHECK (project_id IS NOT NULL) NOT VALID;                -- e as outras três
-- +goose Down
SET LOCAL lock_timeout = '5s';
ALTER TABLE … DROP CONSTRAINT <t>_project_id_presente;      -- ×4
CREATE FUNCTION preencher_project_id_padrao() …;            -- corpo da 00040
CREATE TRIGGER <t>_project_id_padrao BEFORE INSERT …;       -- ×4, como na 00040
```
Antes de escrever o bloco, confira no banco de teste que as quatro tabelas têm `relforcerowsecurity = true` (`SELECT relname, relforcerowsecurity FROM pg_class WHERE relname IN (…)`). Se alguma não tiver, o bloco não mexe nela (não pode ligar o FORCE de quem não tinha).

**Testes que quebram com a C** (o `CHECK … NOT VALID` recusa linha nova sem projeto, e o gatilho some) e entram neste commit:

| Teste ou trecho | Por que quebra | O que fazer |
|---|---|---|
| `TestNotificacaoLegadaSemProjetoPassaPeloCriador` (`storage/guarda_notificacao_projeto_test.go:161`) | grava alvo e canal com `project_id` NULL | apagar (o ramo que ele prova sai na C+1) |
| `TestNotificacaoLegadaSemProjetoESemCriadorDescarta` (do 6.2, mesmo arquivo) | idem | apagar |
| `TestFanoutDeRecursoSemProjetoCaiNoCriador` (`prober/fanout_projeto_test.go:179`) | idem, pelo `projetoOuNulo(uuid.Nil)` | apagar; o comentário "Fallback legado (sai no PR 7…)" vai junto |
| subteste "NULL para valor não passa" de `TestProjectIDIsImmutableOnceSet` (`storage/project_id_recursos_test.go:191`) | grava linhas legadas sem projeto | apagar o subteste (NULL deixa de existir) |
| `internal/backup/verificar_test.go:175` | `INSERT INTO targets` cru pelo admin, sem `project_id`, para um usuário sem padrão | gravar `project_id` (`testdb.ProjetoPadrao(t, dono)`) |
| `internal/httpapi/targets_integration_test.go:179` | `INSERT … SELECT` cru pelo admin, sem `project_id` (o gatilho preenchia) | idem |
| `internal/storage/ordem_estavel_test.go:33,176` | `INSERT INTO status_pages` cru sem `project_id` | idem |
| `TestFillTriggerSkipsProjectScope` (`storage/project_id_recursos_test.go:133`) | não quebra (42501 da RLS) | renomear para `TestInsertSemProjetoNoEscopoDeProjetoFalha` e tirar o gatilho do comentário: a propriedade (código que esquece o `project_id` falha alto) continua |
| comentário de `TestOlderBinaryInsertsAreRefusedInUserScope` e `statuspage/service_test.go:46` | citam o gatilho | corrigir o texto |

- [ ] **Passo 1 — testes que falham** (`versaoDaMigration(t, "contract_preparar_projeto_obrigatorio")`, `bancoNaVersao`, `storage.MigrateUpTo/DownTo`, como em `projeto_padrao_migration_test.go`):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestContractRecusaLinhaSemProjeto` | Na versão C−1, pela conexão de admin, um usuário sem Projeto padrão e um alvo dele com `project_id` NULL. `MigrateUpTo(C)` (pelo DSN do papel da aplicação, dono das tabelas) falha com mensagem que contém `targets` e `1 linha`; a versão continua C−1, o alvo continua lá e `relforcerowsecurity` de `targets` continua `true` | (1) trocar o bloco `DO` por `DELETE … WHERE project_id IS NULL`; (2) tirar o `NO FORCE` (a contagem vê zero e a C passa) |
| `TestPreenchimentoDoProjetoSumiu` | No banco **parado na versão C** (`bancoNaVersao(C)`; depois da Task 4 o código seria outro): nenhum gatilho `%_project_id_padrao` em `pg_trigger`, nenhuma função `preencher_project_id_padrao`; INSERT de alvo sem `project_id` pelo admin dá 23514 com `ConstraintName = "targets_project_id_presente"` | manter o gatilho de `targets` (o usuário tem padrão: o gatilho preenche e o INSERT passa) |
| `TestContractPreparoDesceESobe` | Com dados (`semearLegado` de dois usuários): C → C−1 → C mantém as contagens de recursos; no meio, o gatilho e a função voltam (`pg_trigger`, `pg_proc`) | Down sem recriar os gatilhos |

- [ ] **Passo 2:** `go test -race -count=1 -p 1 ./internal/storage -run 'TestContractRecusa|TestPreenchimento|TestContractPreparo'`. Esperado: FAIL (a versão não existe).
- [ ] **Passo 3:** escrever a C e ajustar a tabela "testes que quebram".
- [ ] **Passo 4:** os três testes passam; as sabotagens vistas. Depois, os pacotes inteiros: `go test -race -count=1 -p 1 ./internal/storage ./internal/prober ./internal/backup ./internal/httpapi ./internal/statuspage` (qualquer INSERT cru que ainda dependa do gatilho aparece aqui).
- [ ] **Passo 5:** commit `feat(storage): contract prepara project_id obrigatório`.

#### Task 4: migration C+1 (`NOT NULL`, guarda só por projeto, fim da cota de canais por titular) (esforço L)

**Arquivos:**
- Criar `internal/storage/migrations/00058_contract_projeto_obrigatorio.sql`.
- Testes em `contract_projeto_test.go` e `guarda_notificacao_projeto_test.go`.
- Contratos:
  - `internal/storage/guarda_escopo_test.go`: `migrationsDaCota` ganha `00058_contract_projeto_obrigatorio.sql` (o Down recria `cota_canais_do_titular`, que escreve em `app.project_id` e cita `app.cota_*`); o comentário de `migrationsDaCota` diz por quê.
  - `internal/storage/cota_titular_test.go`: em `TestQuotaPoliciesAndFunctionsAreContained`, saem `notif_channels_cota_select` das políticas e `cota_canais_do_titular` das funções; em `TestQuotaFunctionsCountEveryProjectOfTitular` (:71) e `TestQuotaFunctionsFilterTitularWithoutRLS` (:145), sai a coluna `canais` do `SELECT` e do mapa.
  - O 5.7 (Task 17, 00056) mexe nas mesmas duas listas; quem entrar depois rebaseia.

**Esboço da C+1:**
```sql
-- +goose Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE targets VALIDATE CONSTRAINT targets_project_id_presente;   -- ×4
ALTER TABLE targets ALTER COLUMN project_id SET NOT NULL;              -- ×4 (sem varredura: CHECK validado)
ALTER TABLE targets DROP CONSTRAINT targets_project_id_presente;       -- ×4
-- B5: só projetos. recurso_projeto NULL = recurso que a RLS escondeu.
CREATE OR REPLACE FUNCTION guardar_notificacao_no_projeto() … ;        -- corpo abaixo
DROP POLICY notif_channels_cota_select ON notif_channels;
DROP FUNCTION cota_canais_do_titular(uuid);
COMMENT ON COLUMN targets.user_id IS 'Quem criou. NULL depois da exclusão da conta. Não concede acesso.';  -- ×4
-- +goose Down
SET LOCAL lock_timeout = '5s';
-- O inverso exato: o catálogo volta ao da C.
COMMENT ON COLUMN … IS NULL;                                            -- ×4
CREATE FUNCTION cota_canais_do_titular(projeto uuid) …;                 -- corpo da 00045, com o REVOKE … FROM PUBLIC e o GRANT … TO CURRENT_USER
CREATE POLICY notif_channels_cota_select …;                             -- como na 00045
CREATE OR REPLACE FUNCTION guardar_notificacao_no_projeto() …;          -- o corpo do 6.2 (00055), tirado de pg_get_functiondef na versão C
ALTER TABLE … ADD CONSTRAINT <t>_project_id_presente CHECK (project_id IS NOT NULL) NOT VALID;  -- ×4
ALTER TABLE … ALTER COLUMN project_id DROP NOT NULL;                    -- ×4
```

Corpo novo da guarda (mesmo cabeçalho da 00043: `SECURITY INVOKER`, `SET search_path = public, pg_temp`; mesma mensagem e mesmo "descarta, não aborta"):
```sql
DECLARE recurso_projeto uuid; canal_projeto uuid;
BEGIN
    IF NEW.incident_id IS NULL THEN RETURN NEW; END IF;
    SELECT COALESCE(t.project_id, h.project_id) INTO recurso_projeto
      FROM incidents i
      LEFT JOIN targets t    ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.id = NEW.incident_id;
    -- project_id é NOT NULL: NULL aqui é o recurso que a RLS escondeu (ou o
    -- incidente que não existe).
    IF recurso_projeto IS NULL THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %', NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;
    SELECT c.project_id INTO canal_projeto FROM notif_channels c WHERE c.id = NEW.channel_id;
    -- Canal de outro projeto, ou invisível (canal_projeto NULL).
    IF recurso_projeto IS DISTINCT FROM canal_projeto THEN
        RAISE WARNING …; RETURN NULL;
    END IF;
    RETURN NEW;
END
```

- [ ] **Passo 1 — testes que falham:**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestContractCatalogo` (subtestes por item) | `attnotnull` de `project_id` nas quatro tabelas; nenhum CHECK `%_project_id_presente`; `status_pages_project_key` único; os quatro `%_project_id_imutavel` presentes; `cota_canais_do_titular` e `notif_channels_cota_select` ausentes; `col_description` de `user_id` não vazio nas quatro; `prosrc` da guarda sem `user_id` | omitir o `SET NOT NULL` de `status_pages` |
| `TestNotificacaoDeRecursoInvisivelEDescartada` (`guarda_notificacao_projeto_test.go`) | A com alvo (incidente aberto) e canal verificado no padrão dele; X com o próprio padrão. No escopo de projeto de X (`emEscopoDeProjeto`), `INSERT INTO notifications` com o incidente e o canal de A: sem erro, e o admin conta 0 linhas | tirar o `IF recurso_projeto IS NULL` (com os dois NULL, `IS DISTINCT FROM` é falso, a linha passa pela guarda e a RLS de `notifications` dá 42501: erro em vez de descarte) |
| `TestNotificacaoEmCanalDeOutroProjetoEDescartada` (existe) | continua passando com o corpo novo | trocar o `IS DISTINCT FROM` por `false` |
| `TestNotificacaoComCriadorApagadoPassa` (do 6.2) | continua passando | — (sabotagem vista no 6.2) |
| `TestContractDesistePorLockSemEfeitoParcial` | Banco na versão C. Uma transação de admin abre `LOCK targets IN ROW EXCLUSIVE MODE` e fica aberta (o `VALIDATE` passa, porque `SHARE UPDATE EXCLUSIVE` não conflita; o `SET NOT NULL` pede `ACCESS EXCLUSIVE` e espera). `MigrateUpTo(C+1)` falha com 55P03 em menos de 15 s; depois de soltar, `project_id` continua anulável, o CHECK continua `NOT VALID` (`convalidated = false`) e a versão é C. Molde: `TestContentRuleMigrationGivesUpOnLockTimeout` (`content_rule_migration_test.go:230-290`) | tirar o `SET LOCAL lock_timeout` (o teste estoura o prazo do contexto, não 55P03) |
| `TestContractDesceESobe` | Com dados legados semeados antes da 00039 e migrados até C+1: C+1 → C−1 → C+1 mantém contagens, hashes de token de ping, `verify_token_hash` dos canais, slugs e `project_id` de cada linha; no meio (versão C), a guarda tem de novo o corpo do 6.2 (`prosrc` contém `recurso_id`) e a função de cota existe | na C+1, `UPDATE heartbeats SET ping_token_hash = sha256(ping_token_hash)` |

- [ ] **Passo 2:** `go test -race -count=1 -p 1 ./internal/storage -run 'TestContract|TestNotificacao|TestQuota|TestOnlyQuotaFunctionsUseQuotaGUCs'`. Esperado: FAIL nos novos e nas duas guardas de contenção (até as listas mudarem).
- [ ] **Passo 3:** escrever a C+1. Os corpos do Down saem de `pg_get_functiondef` / `pg_get_expr` na versão C de um banco de teste, não de memória.
- [ ] **Passo 4:** os testes passam; `go test -race -count=1 -p 1 ./internal/storage`.
- [ ] **Passo 5:** commit `feat(storage): project_id obrigatório e guarda de avisos só por projeto`.

#### Task 5: o Go do contract (esforço M)

**Arquivos:**
- `internal/storage/queries/incidents.sql` (`ListDeliverableChannelsForIncident`): só `JOIN notif_channels c ON c.project_id = COALESCE(t.project_id, h.project_id)`; o comentário perde o "Fallback legado" e a nota do 6.2 sobre criador NULL.
- `internal/storage/queries/channels.sql`: sai `LockUser` (se o Passo 0 da Task 3 não achou outro chamador); o comentário do topo perde a exceção `LockUser` (e `CountTitularChannels`, se o 5.2 a esqueceu ali).
- `internal/notify/service.go` (`cabeNa`, como o 5.2 deixou): só `LockTitularChannels` do titular; o comentário perde "a que o binário anterior tomava".
- `internal/tenancy/pgstore/transfer.go` (`travarCotasDoReceptor`): sai `q.LockUser(ctx, receptor)`. Ordem que fica: projetos → alvos → heartbeats → canais (a "ordem global das travas" do plano do 6.2 perde o `LockUser`).
- `internal/statuspage/service.go`: sai `constraintUser` e o comentário de `traduzir` sobre o rollback (B12).
- `internal/storage/db/*`, por `make generate`: `ProjectID` vira `uuid.UUID` em `Target`, `Heartbeat`, `NotifChannel`, `StatusPage` e nas linhas de `prober.sql.go`, `heartbeats.sql.go`, `channels.sql.go`, `incidents.sql.go` (`ClaimDueTargetsRow` inclusive).
- Testes que comparam `ProjectID` como ponteiro: `internal/account/projeto_padrao_test.go:121`, `internal/storage/filtro_dono_paginas_test.go:39-40`, `internal/storage/project_id_recursos_test.go:263`, `internal/storage/reivindicacao_justa_test.go:293`, `internal/prober/fanout_projeto_test.go` (`projetoOuNulo` sai; `alvoNoProjeto`/`canalNoProjeto` passam o projeto direto).
- `internal/targets/cota_titular_test.go` (`TestTitularLockSharesKeyWithPreviousBinary`): sai o caso `canal_linha_de_users`. O binário anterior do 7.2 (o do 5.2) toma também a chave advisory, que o caso `canal_chave_nova` já cobre.
- `internal/notify/service_test.go:325`: o comentário de `TestConcurrentCreatesDoNotPassTheChannelLimit` troca `LockUser` pela chave advisory.
- `TestOlderBinaryInsertsAreRefusedInUserScope`: o código esperado continua 42501. O Postgres confere o `WITH CHECK` da RLS antes do `NOT NULL` no INSERT; se o teste mostrar 23502, investigue antes de mudar a expectativa.
- Comentários "PR 7" que sobram: `git grep -n "PR 7" -- internal web/src cmd ':!internal/storage/migrations'`. Os de `tenancy/transfer.go:24` e `pgstore/transfer_test.go:146` são da Task 7. Os de `web/src` sobre "aviso de certificado (PR 7)" são de outro PR 7 (SP antigo): não mexer. Migration aplicada nunca é editada.

- [ ] **Passo 1:** `make generate && go build ./... && go vet ./...`. Esperado: falha de compilação nos pontos acima. É a prova de que a troca de tipo chegou.
- [ ] **Passo 2:** corrigir os pontos; apagar e ajustar os testes listados.
- [ ] **Passo 3:** `go test -race -count=1 -p 1 ./internal/notify ./internal/statuspage ./internal/storage ./internal/prober ./internal/heartbeat ./internal/targets ./internal/tenancy/...`. Precisam continuar verdes, em especial:
  - `TestConcurrentCreatesDoNotPassTheChannelLimit` (a advisory sozinha segura a corrida). Sabotagem para vê-lo falhar uma vez: tirar também `LockTitularChannels`;
  - os testes de aceite de transferência com canais (`TestAcceptRefusedOverReceiverLimits`, `TestAcceptChannelsCountOnlyTheProject` do 5.2);
  - os testes de fan-out de `notify_rls_test.go` e `prober/fanout_projeto*_test.go` (B7: sem teste novo; remoção de ramo morto).
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `refactor(storage): tipos sem ponteiro e fim dos fallbacks por user_id`.
- [ ] **Passo 6 — depois do merge:** run do `Coolify release` verde e `readyz` 200. Se o release falhar com 55P03 (lock), rode o workflow de novo fora de pico: a migration não deixa efeito parcial (Foco 1).

**Fica para depois:** `n_canais` de `cota_do_receptor` (B13); a CHECK do padrão na transferência (B14).

### Sub-PR 7.3 — Fim das rotas antigas e do padrão protegido

Depende do 7.1 e do 6.2 na `main`. Task 6 antes da Task 7, no mesmo sub-PR: com as rotas antigas vivas, uma chamada antiga recriaria o padrão que a Task 7 deixa excluir.

#### Task 6: remover as rotas antigas (esforço M)

**Arquivos:**
- `internal/httpapi/routes.go`: saem as 30 linhas `recursoLegado(…)` / `comEnvioLegado(…)` (alvos 7, incidentes 2, heartbeats 13, canais 5, páginas 3), as variáveis `padrao`, `recursoLegado`, `comEnvioLegado` e o comentário "As antigas, sem {projectID} no caminho…". O comentário de `GET /api/v1/projects` ("não garante o Projeto padrão") e o de membros (`TestEveryLegacyResourceRouteHasAProjectTwin`) são atualizados.
- `internal/httpapi/middleware/projeto.go`: saem `ProjetoPadrao` e `DefaultScope` da interface `ResolvedorDeProjeto`.
- `internal/tenancy/service.go`: sai `DefaultScope`. `internal/tenancy/ports.go`: sai `EnsureDefault` de `ProjectRepository`.
- `internal/tenancy/pgstore/store.go`: saem `EnsureDefault` e `criarPadrao`; em `store_test.go`, os testes de `EnsureDefault` (a partir da linha 39).
- Falsos com `DefaultScope`/`EnsureDefault`: `internal/httpapi/middleware/projeto_test.go`, `internal/httpapi/dono_e_id_internal_test.go`, `internal/tenancy/service_test.go`.
- Apagar `projeto_padrao_integration_test.go` e as linhas antiga × gêmea de `targets_projeto_integration_test.go`.
- `recursos_sessao_viva_integration_test.go`: saem os 30 casos de rota antiga da matriz.
- `rotas_projeto_paridade_test.go` → `rotas_so_por_projeto_test.go`.
- `sem_rota_legada_test.go`: sai a exceção `// rota antiga até o 7.3`; fica só a do arquivo `rotas_legadas_integration_test.go`.
- `README.md` e `CLAUDE.md` ("Orientação atual": rotas só por projeto; a linha das migrations com a C+1, se o 7.2 já tiver entrado).
- D2 = A: nada a codificar. O fallback da API (`api_fallback_integration_test.go`) já responde 404 `not_found` a caminho não registrado.

**Interfaces:** `ResolvedorDeProjeto` fica só com `Scope(ctx, userID, projectID uuid.UUID) (tenancy.ProjectScope, error)`.

- [ ] **Passo 1 — testes que falham** (`rotas_legadas_integration_test.go`, `rotas_so_por_projeto_test.go`):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestLegacyResourceRoutesAreGone` | Para cada uma das 30 rotas antigas (tabela com método e caminho, `{id}` e `{incident_id}` trocados por um UUID qualquer, `cron-preview` com `?expr=0+3+*+*+*&timezone=UTC`), com sessão viva: 404 com `error.code = "not_found"` no envelope comum | deixar `GET /api/v1/heartbeats` registrada |
| `TestLegacyRouteDoesNotCreateDefaultProject` | Usuário sem projeto nenhum (criado pelo admin, sem padrão) chama `GET /api/v1/targets` com sessão viva: 404, e `projects` continua sem linha dele | manter o `ProjetoPadrao` só nessa rota |
| `TestNoResourceRouteOutsideAProject` | Em `rotasRegistradas(t)`, nenhum `METODO /api/v1/<recurso>…` com `<recurso>` em `recursosDeProjeto` fora de `/api/v1/projects/{projectID}/` | registrar de volta uma rota antiga |

- [ ] **Passo 2:** `go test -race -count=1 ./internal/httpapi -run 'TestLegacyResourceRoutesAreGone|TestLegacyRouteDoesNotCreate|TestNoResourceRouteOutsideAProject'`. Esperado: FAIL.
- [ ] **Passo 3:** remover as rotas e o resto da lista. `go build ./...` aponta os falsos e chamadores que faltarem.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`, com `TestProtectedRoutesRequireAuthentication`, `TestEveryRegisteredRouteDeniesByDefault`, `TestViewerGetsForbiddenOnEveryMutatingProjectRoute`, `TestEveryResourceRouteRejectsRevokedFamily` e `TestNenhumChamadorUsaRotaLegada` verdes.
- [ ] **Passo 5:** commit `feat(httpapi): fim das rotas de recurso sem projeto`.

#### Task 7: fim do Projeto padrão protegido (D4 = A) (esforço S)

**Arquivos** (nomes do plano do 6.2; se o código final do 6.2 escolheu outros, valem os do código):
- `internal/tenancy/project.go`: sai `ErrDefaultProjectProtected`.
- `internal/tenancy/pgstore/members.go` (`Store.Delete`): sai o passo 5 da ordem (`is_default` → `ErrDefaultProjectProtected`). A ordem que fica: `ActiveMembershipRole` → `travarEReler` → `Require(PermManageProject)` → `ProjectForDeletion` (`FOR UPDATE`) → nome → `DeleteProject` → auditoria.
- `internal/storage/queries/projects.sql`: `ProjectForDeletion` passa a `SELECT name …` (sai `is_default`); `make generate`.
- `internal/httpapi/projecthandlers.go` (`ProjectHandlers.Delete`): sai o caso do 409.
- `internal/apierr/errors.go` e `web/src/test/api-falsa.ts`: sai `default_project_protected`.
- `internal/tenancy/transfer.go:19-24`, `internal/tenancy/pgstore/transfer_test.go:144-146`: o comentário troca "as rotas antigas dependem do padrão de cada um … pode ser revisto pela D4 do PR 7" por "o padrão não se transfere: quem recebe já tem o dele (índice único). A D4 do PR 7 (28/11) liberou só a exclusão" (B14).
- Painel: só se o 6.5 já estiver na `main` (B15). Então o botão "Excluir projeto" deixa de esconder o padrão, e o teste `projeto padrão não oferece excluir` vira `projeto padrão oferece excluir para owner`.

- [ ] **Passo 1 — testes que falham** (`internal/httpapi/projeto_exclusao_integration_test.go`, do 6.2):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirProjetoPadraoPermitido` (substitui `TestExcluirProjetoPadraoRecusa409`) | A, titular do padrão `p0` e de `p1` (`testdb.NovoProjeto`), cada um com um alvo. `DELETE /api/v1/projects/{p0}` com `{"name":"Projeto padrão"}`: 204; o alvo de `p0` sumiu (admin), o de `p1` ficou; `audit_log` tem `project.deleted` com `entity_id = p0` | manter a checagem de `is_default` |
| `TestSemProjetoPadraoNadaORecria` | Depois de excluir o padrão: `GET /api/v1/projects` lista só `p1` e o admin conta 0 projetos `is_default` de A; com A no teto de projetos antes da exclusão, `POST /api/v1/projects` dá 201 depois (a vaga liberou). Subteste "único projeto": B só com o padrão exclui o padrão; `GET /api/v1/projects` dá `{"items":[]}` e não cria nada | chamar `storage.CriarProjetoPadraoNaTx` no `List` |
| painel (só com o 6.5 na `main`): `projeto padrão oferece excluir para owner` (Vitest) | o botão aparece no padrão para owner e não aparece para manager | manter o `!is_default` na condição |
| `escolher-projeto.test.ts` › `sem lembrado e sem padrão, o primeiro da lista` (existe) | continua verde | — |

- [ ] **Passo 2:** `go test -race -count=1 ./internal/httpapi ./internal/tenancy/... -run 'ExcluirProjeto|SemProjetoPadrao'` (e `cd web && npx vitest run <arquivo do 6.5>`, se houver). Esperado: FAIL.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`; `cd web && npm test && npm run typecheck && npm run lint` (a paridade de `ERROS_DO_SERVIDOR` inclusive).
- [ ] **Passo 5:** commit `feat(projetos): projeto padrão pode ser excluído como os outros`.
- [ ] **Passo 6 — depois do merge:** run do `Coolify release` verde e `readyz` 200. No PR, a linha "Etapa 1: contract concluído" quando o 7.2 também estiver no ar.

---

## Riscos

1. **R1 — resolvido pelo 6.2.** A guarda da 00043 descartaria avisos de recurso sem criador; a 00055 do 6.2 trocou a condição por `recurso_id IS NULL`. O Down da C+1 devolve esse corpo (correto), não o da 00043.
2. **Lock na C e na C+1.** O sondador segura `targets` continuamente. Se a migration desistir, o release falha e o binário anterior segue servindo (Foco 1). Rodar de novo fora de pico resolve. Nenhuma migration toca `checks`.
3. **Churn de rebase no 7.1.** São ~430 trocas mecânicas em 37 arquivos que o 5.2 (`channels`, `cotas_*`, `targets`, `heartbeats`), o 6.2 (`recursos_sessao_viva`, `rotas_protegidas`, `dto_estrito`) e o 5.7 (`statuspages`) também editam. A guarda torna o conflito visível: quem rebasear depois vê a falha e usa `rotaNoPadrao`. Prefira fazer o merge do 7.1 numa janela sem outro PR grande de `internal/httpapi` aberto; se o 5.2 ou o 6.2 entrarem antes, refaça o `git grep` da Task 1.
4. **Pré-checagem e `FORCE ROW LEVEL SECURITY`.** Sem o `NO FORCE` temporário, o dono contaria zero e a C passaria em cima de linha sem projeto; o `VALIDATE` da C+1 falharia depois, com mensagem pior. O teste `TestContractRecusaLinhaSemProjeto` cobre com a segunda sabotagem.
5. **Ensaio do piso.** Com B11, o piso do SP1 PR 1 deixa de ser ensaiável. O rollback real deste PR é para o binário do 5.2/6.2, que o ensaio passa a cobrir.
6. **Planos irmãos ainda abertos.** Nomes do 6.2 (`Delete`, `ProjectForDeletion`, `ErrDefaultProjectProtected`, `TestExcluirProjetoPadraoRecusa409`, `ApagarUsuario`), do 6.5 (botão) e do 5.2 (`CountProjectChannels`, `ProjectTitularPlan`) são os dos planos deles. Se o código final escolher outros, valem os do código, e as Tasks 5 e 7 se ajustam. O Passo 0 da Task 3 confere.
7. **Publicação travada.** O 7.2 depende de dois releases verdes (5.2 e 6.2) que ainda não aconteceram, e o `Coolify release` recusa desde 28/11 08:58 UTC. O 7.1 e o 7.3 não dependem disso para o merge, mas o 7.3 só faz sentido com o 6.2 na `main`.
