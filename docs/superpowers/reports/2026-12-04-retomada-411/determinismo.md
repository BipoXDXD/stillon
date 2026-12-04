# #411 — determinismo do worker e reconciliação do frontend

Data: 2026-12-04. Investigação estática, sem implementação, sem commits e sem executar Go, Docker, npm ou Playwright. Base local conferida por `git rev-parse HEAD origin/main`: ambos em `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`; branch `codex/retomada-411-20261204`. O estado anterior tinha somente arquivos locais não rastreados e o diretório de relatórios; nenhum deles foi alterado por esta investigação, exceto a criação deste relatório.

Fontes: `AGENTS.md`, `README.md`, `docs/HANDOFF/retomada-stillon.md`, fotografias `issue-411.md` e `comentarios-411.md` deste diretório e código indicado abaixo. Os comentários históricos sobre CI/produção não equivalem a execução nesta etapa. O coordenador informou Docker Desktop parado; não tentei iniciá-lo nem reproduzir dinamicamente.

## Verificação: `TestPrazoDaRodadaSoltaALock`

### Fatos atuais

- `internal/discordlink/worker.go:23-27`: o prazo real padrão da rodada é **60 s**, e o desbloqueio tem orçamento próprio de **5 s**. Nenhuma alteração desses contratos é necessária para investigar o teste.
- `worker.go:84-102`: `RunOnce` cria o contexto de prazo **antes** de adquirir conexão e a advisory lock. O mesmo prazo cobre aquisição, consultas e conciliação. A lock é de sessão e usa uma conexão dedicada, enquanto o lote e as gravações usam outras conexões (`:81-83`).
- `worker.go:106-122`: o desbloqueio deriva de `context.WithoutCancel(ctx)`, recebe seu próprio prazo e devolve a conexão ao pool apenas após unlock confirmado. Se falhar, retira a conexão do pool e a fecha.
- `worker.go:127-150`: a primeira rodada também limpa tentativas, consulta o lote e só então entra nos membros. `worker.go:168-176` confirma no banco o primeiro membro antes de prosseguir; `worker.go:227-230` encerra sem contabilizar falha quando o contexto já venceu.
- `internal/discordlink/worker_test.go:549-574`: o teste prepara três vínculos e injeta lentidão somente no segundo `Member`. O teste usa **200 ms** para toda a rodada. O clock fake de `novoWorker` (`:145-149`) governa datas do domínio, não o timer de `context.WithTimeout`.
- `worker_test.go:577-583`: a primeira chamada é aguardada com watchdog de 10 s, mas seu erro é descartado por `case <-fim`. O teste não afirma diretamente que chegou ao segundo membro, nem que terminou por `DeadlineExceeded`. Os estados posteriores oferecem parte dessa prova, mas um vencimento precoce pode falhar antes do cenário pretendido.
- `worker_test.go:584-593`: confere primeiro vínculo `present`, demais intactos e zero advisory locks no banco. `locksDoWorker` (`:241-246`) conta todas as advisory locks desse banco; não apenas a chave do worker.
- `worker_test.go:595-601`: desativa a lentidão e chama `rodada(t, w)` **sem restaurar o prazo de 200 ms**. `rodada` (`:151-156`) usa `context.Background()` e falha em qualquer erro de `RunOnce`. A segunda passagem precisa consultar o lote e confirmar os dois vínculos restantes em PostgreSQL real.
- `worker_test.go:277-324`: já existe teste separado de concorrência e fallback de fechamento quando o SQL de unlock falha. Nenhuma evidência estática de vazamento da lock foi encontrada nesta inspeção.

### Diagnóstico e limites

**Hipótese H1 — prazo curto reutilizado na retomada:** é plausível que os 200 ms da segunda rodada expirem em aquisição/SQL/gravação sob carga e produzam um falso negativo do teste de liberação. A instrução `rodada(t, w)` está hoje na linha 596, a mesma apontada pelo handoff. Isso torna H1 compatível com o registro, mas não comprova a causa histórica: não há nesta etapa log de erro completo, medidas por fase ou reprodução.

**Hipótese H2 — primeira rodada expira antes do segundo membro:** também é plausível. O orçamento começa antes do pool e inclui lock, limpeza, lote e confirmação do primeiro membro. Sob demora suficiente, pode vencer antes de chegar ao ponto lento. Restaurar o prazo apenas na segunda rodada elimina H1 daquela passagem, mas deixa H2 e não torna o teste integralmente determinístico.

**Hipótese H3 — bug real de liberação:** permanece sem evidência. A contagem atual já procura locks remanescentes e a implementação tem desbloqueio fora do contexto cancelado e fallback de fechamento. Não atribuir a falha isolada ao worker de produção sem reprodução.

### Menor ajuste e desenho mais forte são entregas diferentes

1. **Ajuste mínimo, só no teste:** restaurar `w.prazoDaRodada = prazoPadraoDaRodada` antes da segunda rodada e preservar asserções de estado. Capturar o retorno da primeira rodada e um sinal explícito de entrada no segundo membro melhora a explicação da falha. Essa mudança reduz a fragilidade da retomada; **não resolve sozinha H2**. Reproduzir antes de descrevê-la como correção da causa histórica.
2. **Prova de liberação por resultado:** depois que a primeira `RunOnce` terminar, abrir uma sessão PostgreSQL realmente distinta do pool do worker, tentar **a mesma chave** com `pg_try_advisory_lock(hashtextextended('stillon.discord_worker', 0))`, exigir `true` e soltá-la na mesma sessão. Fechar a sessão em cleanup. Em seguida rodar o worker com o prazo normal e exigir os vínculos restantes em `present`. Uma sessão independente é essencial: advisory locks são reentrantes para a própria sessão; repetir pelo pool do worker pode reutilizar o mesmo backend e mascarar vazamento.
3. **Redesenho opcional para determinismo completo:** separar (a) cancelamento/liberação/retomada, com barreira na entrada do membro lento e cancelamento controlado pelo teste, de (b) aplicação e expiração do prazo próprio. O teste (a) não depende de completar SQL em 200 ms e prova o efeito relevante da lock. O teste (b) precisa continuar falhando se `RunOnce` deixar de criar seu prazo; substituir todo o cenário apenas por cancelamento do pai perderia essa cobertura. Uma pequena dependência privada para criar/acionar o contexto da rodada é alternativa de desenho, a aprovar e avaliar contra seu custo; aumentar um número sem controlar a barreira apenas muda a margem de carga. Não alterar os 60 s/5 s da produção.

Controles mínimos recomendados para o desenho: evento de entrada no membro bloqueado; observação de `ctx.Err()`/`context.Cause` nesse ponto; recebimento do retorno de `RunOnce` **após** os defers, com erro conferido; aquisição da chave por sessão independente; e estados persistidos depois da retomada. Eles distinguem preparação lenta, cancelamento esperado, falha de SQL e vazamento real. Não é necessário escrever o teste antes da aprovação do desenho.

### Isolamento e comandos para a janela futura

- `internal/storage/testdb/testdb.go:1-6,59-72,81-99`: um contêiner por processo/pacote; cada `New` devolve pool do papel da aplicação e restaura o snapshot no cleanup. A sessão Testcontainers recebe identidade exclusiva por processo.
- `testdb.go:118-143`: restaurar termina conexões e apaga/recria o banco de teste. Não usar `t.Parallel` nesses testes nem executar consumidores concorrentes que compartilhem esse banco. Não encontrei `t.Parallel` ou `TestMain` em `internal/discordlink`.
- `testdb.go:336-400`: `-short` pula o teste; a imagem padrão é PG18 por digest, sobreponível por `TEST_POSTGRES_IMAGE`, e os dados usam tmpfs. Uma aprovação com `-short` não prova este contrato.
- `Makefile:8-12`: o gate real inclui três suítes Python e `go test -race -count=1 -timeout 30m ./...`. Agendar uma suíte pesada por vez após o preflight, conforme `TASK_CLEANUP.md`.

Comandos propostos, **não executados**, a partir da raiz original:

```sh
go test -race -count=1 -timeout 5m ./internal/discordlink -run '^TestPrazoDaRodadaSoltaALock$' -v
go test -race -count=20 -timeout 15m ./internal/discordlink -run '^TestPrazoDaRodadaSoltaALock$' -v
go test -race -count=1 -timeout 10m ./internal/discordlink -v
go build ./... && go vet ./... && make test
sh deploy/ci/checar-nome.sh
```

Não criar carga sintética concorrente antes de obter baseline e combinar a janela. Para discriminar H1/H2, guardar o erro completo da rodada e registrar entrada/saída do segundo membro com canais; não registrar DSNs.

Sabotagens futuras, temporárias e uma por vez, com restauração e nova execução verde:

- **Liberação:** devolver a conexão ao pool sem unlock e sem fechamento. A sessão independente deve responder `false`; a prova não deve depender apenas de uma nova chamada que possa reutilizar o mesmo backend.
- **Prazo:** retirar a criação do prazo de `RunOnce`. A prova específica de expiração deve falhar por não receber o cancelamento no membro lento; um watchdog de infraestrutura impede travar o runner, sem ser a asserção de duração do produto.
- **Retomada:** fazer a nova rodada pular as linhas pendentes. As asserções `Observed == present` devem falhar.
- **Diagnóstico controlado de H1:** no fake, atrasar uma chamada da segunda rodada além de 200 ms e confirmar que a falha é prazo, com lock já liberada. Isso prova a sensibilidade do teste ao orçamento, não que foi a causa da falha passada.

## Verificação: fronteira HTTP e interface do painel

Estados abaixo significam presença/ausência da implementação por inspeção, sem alegar aprovação dos testes nesta etapa.

| Item da #411 | Estado atual | Evidência e implicação |
| --- | --- | --- |
| (a), Pausar/Retomar do alvo em duplicidade | Resolvido no código | `web/src/features/alvos/PaginaDetalhe.tsx:128-130,177-191,230`: guarda síncrona `alternanciaEmVoo.current` e estado visual. Teste dedicado em `features/alvos/detalhe.test.tsx:237`. |
| (b), timestamps sem validação | Resolvido no código | `web/src/lib/api/schemas.ts:17-18`: `z.iso.datetime({ offset: true })`. A conclusão histórica do #427 é compatível. |
| (f), chave por `checked_at` nos checks | Pendência plausível, sem reprodução | `PaginaDetalhe.tsx:76-90` mantém `key={c.checked_at}`; `schemas.ts:221-227` não fornece ID. Dois checks com mesmo timestamp colidem; reproduzir com resposta contendo duas linhas distintas no mesmo instante antes de escolher contrato ou chave. |
| (f), chave por frase nos avisos de canais | Alegação refutada para o gerador atual | `PaginaPainel.tsx:300-309` ainda usa a frase, mas `features/painel/avisos-dos-canais.ts:9-34` produz no máximo uma frase de cada categoria, com textos distintos. A forma da chave sozinha não prova colisão. |
| (h)/(t), consultas sem signal e sem prazo | Resolvido para GET | `cliente.ts:135,348-385`: GET tem 10 s, cancelamento do chamador, aborto do fetch/corpo e interrupção da espera pelo refresh. `consultas.ts:84-348` repassa `signal` nas queries normais e infinitas. `cliente.test.ts:34-200` contém provas de prazo/corpo/cancelamento/refresh; não executadas agora. |
| (t), login e verificação TOTP sem prazo | Resolvido no código | `sessao.ts:70,211-230`: ambos recebem `AbortSignal.timeout(prazoMs)`, padrão 10 s. |
| (h)/(t), mutações autenticadas comuns | Resíduo presente | `cliente.ts:250-292` não injeta prazo geral em `pedirResposta/pedir`; mutações de alvo/heartbeat/canal (`:163-209`), `iniciarDiscord/verificarDiscord/desvincularDiscord` (`:395-397`), `criarProjeto` (`:415`), troca de senha e enroll/disable (`:423-433`) chamam sem sinal próprio. A afirmação antiga precisa ser reduzida a esse resíduo. Um fetch que nunca termina pode manter a ação ocupada; não foi reproduzido agora. |
| Exceções à afirmação "só confirm tem prazo" | Afirmação obsoleta | `cliente.ts:315-324,341-343,427-457`: exclusões, exportação, mutações públicas e confirms/rotação de TOTP já têm prazos específicos. Não aplicar um prazo genérico que encurte exportação de 10 min ou substitua essas regras por acidente. |
| (o), heartbeat trava apenas por estado | Resolvido no código | `PaginaHeartbeat.tsx:52-53,87-103`: `acaoEmVoo` protege reentrada síncrona. Testes de Sinalizar/Duplicar estão em `features/heartbeats/detalhe.test.tsx:491,646`. |
| (o), confirmarApagar dos canais ignora ref | Resolvido no código | `PaginaCanais.tsx:193,264-279`: lê e atualiza `exclusaoEmVoo.current`, inclusive no finally. |
| (o), `public_url` aceita qualquer texto | Resolvido no código | `schemas.ts:21-34,396` valida autoridade HTTP/HTTPS e rejeita controles/credenciais. HTTP local é contrato existente; exigir só HTTPS seria mudança incorreta do escopo. |
| (o), erro de Carregar mais refaz tudo | Resolvido no código | `heartbeats/ListaPaginadaDoHeartbeat.tsx:22-42` usa `isFetchNextPageError` e tenta somente `fetchNextPage`; 404 segue terminal. `heartbeats/detalhe.test.tsx:162-217` confere cursores `[null, cursor, cursor]`, itens preservados e foco. |
| (o), ativar 2FA não informa encerramento das outras sessões | Resolvido no código | `configuracoes/useDialogosDoTotp.tsx:142` informa explicitamente; troca também em `:180`. |
| (j), catch genérico vira offline | Ainda presente; política a decidir | `sessao.ts:183-188` captura qualquer erro e retorna `offline`. Não há classificação/log no catch. Separar erro de rede de bug requer definir comportamento e telemetria, sem registrar dados sensíveis. |
| (i), CI sem auditoria npm | Ainda presente | `ci.yml:302-315` instala com `--no-audit`, roda typecheck/lint/Vitest; não localizei `npm audit` no workflow. Isso não prova vulnerabilidade atual. `web/package.json:6-7,46` ainda aceita Node 22 e usa `@types/node` 26, enquanto Dockerfile:14 e ci.yml:298 usam Node 24. |

## Verificação: testes de frontend e E2E (s)/(aa)

| Alegação | Estado atual | Evidência / limite |
| --- | --- | --- |
| "futuro" de `api-falsa.test.ts` virou passado em setembro | **Refutada** | `web/src/test/api-falsa.ts:62` fixa o relógio da falsa em `2026-09-24T12:00:00Z`; `api-falsa.test.ts:96-100` compara com essa mesma âncora. A passagem do calendário real não invalida essa asserção. |
| Esperas fixas de 21 s para recarga | Ainda presentes em três specs | `web/e2e/fluxo.spec.ts:101-105`, `jornadas.spec.ts:21-26`, `troca.spec.ts:27-33`. São margens fixas, não evidência de flaky observado. Substituição precisa observar o 429/login, manter teto e não mascarar falha de autenticação. |
| Espera fixa na página pública | Resolvida / descrição desatualizada | `web/e2e/pagina-publica.spec.ts:22-24,51-61` tenta de novo somente após 429, com recuos limitados de 2/4/8/16 s e exige 200. Não há `RECARGA_DOS_BALDES_MS` nesse arquivo. |
| Seletores privados `.recharts-*` | Ainda presentes | `a11y.spec.ts:58,739-748`, `fluxo.spec.ts:186`, `capturas.spec.ts:353`. Alguns testes medem tick/posição de SVG; trocar tudo por papel ARIA sem preservar a medida perderia a prova. |
| Relógio real nas respostas E2E imitadas | Ainda presente | `api-imitada.ts:37-40` exporta `agora/hora` na carga do módulo; `capturas.spec.ts:57` também usa `Date.now()`. Congelar só o relógio da página não congela o processo Node que cria esses dados: usar âncora comum ao cenário e à página. |
| `abas.spec.ts` deveria sempre exigir duas respostas pausadas | Ação original precisa ser corrigida | `abas.spec.ts:5-14,31-38`: com Web Lock funcionando, a segunda aba só envia depois da primeira terminar; é **esperado** o timer liberar a primeira resposta. Exigir duas pausadas no baseline quebraria o cenário correto. O risco é a sabotagem sem Web Lock não conseguir forçar a corrida em 1,5 s; desenhar prova explícita da interferência no cenário sabotado, sem impor a condição incompatível à execução protegida. |
| assert de auditoria desaparece quando null | Presente, mas intencional por capacidade | `abas.spec.ts:69-76` verifica auditoria somente quando disponível; as duas abas ainda precisam ficar no Painel. `pilha.ts:196-207` retorna null sem pilha própria. Portanto não é "teste inteiro sem assert". O CI com Compose/`E2E_BASE_URL` não tem a mesma cobertura de auditoria da pilha própria; qualquer fortalecimento deve declarar/exigir essa capacidade no cenário que promete a prova. |
| Espera real no cadastro de heartbeat | Ainda presente | `features/heartbeats/cadastro.test.tsx:207-211`: espera `ESPERA_DA_PREVIA_MS + 50` para afirmar ausência de consulta. Preferir timer controlado com avanço do debounce e controle positivo para expressão válida. |
| Esperas reais em canais para afirmar ausência | Ainda presentes | `features/canais/canais.test.tsx:281,487` usa 50 ms. O segundo caso já tem perna positiva (`:489-494`), mas a espera do finally é de relógio real. Preferir conclusão observável da operação/flush controlado, preservando contagem de requisições e diálogo correto. |

Itens backend/cmd do (x) e demais de (aa) ficaram com os outros investigadores; este relatório não os declara resolvidos. O comentário do #495 registra mudanças em `portao_checks_test.go`, mas o texto histórico não substitui a revisão atual desse outro escopo.

## Candidatas menores para o desenho

1. **Worker: teste de liberação/retomada com sessão independente e orçamento normal na retomada.** É a entrega mais estreita ligada ao incidente registrado. Documentar expressamente o que permanece dependente dos 200 ms na primeira rodada; adotar o redesenho em duas provas se o objetivo aprovado for determinismo integral.
2. **Testes unitários de canais/cadastro: remover três esperas de ausência por relógio real.** Escopo só de teste, em arquivos separados do worker; usar barreira de operação ou avanço controlado do timer, com controle positivo e sabotagem. Pode compor lote de testes, em commit próprio.
3. **Prazo das mutações autenticadas: escopo separado e condicionado ao desenho.** O resíduo está identificado, mas introduzir prazo envolve resposta perdida após gravação, atualização do botão, refresh e contratos dos confirms/exportação. Começar por caso representativo de criação/ação não idempotente; não registrar como correção trivial já provada e não repetir o trabalho dos GETs já concluído.

Fortalecer `abas.spec.ts`, trocar seletores de gráfico e centralizar recarga de login são opções posteriores; exigem janela E2E real e contratos específicos, menos adequados a um primeiro lote pequeno.

## Validação futura do frontend

Comandos abaixo **não executados**; pressupõem preflight e dependências compatíveis restauradas pelo coordenador, sem atualizar lockfile incidentalmente:

```sh
cd /Users/01bipo/Documents/Projetos/Go/StillOn/web
npm test -- src/lib/api/cliente.test.ts src/features/heartbeats/cadastro.test.tsx src/features/canais/canais.test.tsx
npm run typecheck
npm run lint
npm test
```

Para E2E na pilha descartável própria, após combinar build/banco/portas e preflight:

```sh
cd /Users/01bipo/Documents/Projetos/Go/StillOn/web
npx playwright test e2e/abas.spec.ts --repeat-each=10
npx playwright test e2e/fluxo.spec.ts e2e/jornadas.spec.ts e2e/troca.spec.ts e2e/pagina-publica.spec.ts
```

Não executar `make e2e` por rotina: `Makefile:47-55` executa `docker compose down -v` e apaga o banco desse Compose. O coordenador precisa primeiro comprovar que é a pilha descartável da tarefa.

Sabotagens futuras: retirar a guarda de reentrada deve duplicar requisições; retirar `enabled` da prévia vazia deve produzir consulta após avanço do debounce; fechar indevidamente o diálogo no finally de outro canal deve falhar após conclusão observável; retirar o timeout de uma mutação coberta deve impedir a conclusão do caso preso; retirar Web Lock deve fazer a prova de duas abas detectar a corrida forçada. Fazer cada sabotagem isolada, exigir vermelho, restaurar e exigir verde. Uma falha por outro motivo não conta como prova da asserção.

## Estado final e limpeza

- Aprovado: leituras e inspeção estática, conferência de base/branch e gravação deste relatório.
- Não executado: reprodução do timeout, builds, vet, testes, typecheck, lint, npm audit, E2E e sabotagens. Nenhuma afirmação de funcionamento novo ou correção implementada.
- Sem bootstrap, instalação, contêiner ou artefato reconstruível criado por este subagente. Nenhum cache/dependência/volume removido; gerados preexistentes não foram alvos de limpeza. Preservar o relatório como evidência, sob responsabilidade do coordenador.
- Conferência final: `git diff --name-only` não listou fontes rastreadas alteradas. Outros relatórios e o desenho do coordenador aparecem entre os não rastreados; não foram editados por este subagente.
- Medição leve de encerramento: `df -k` registrou `178254384` KiB disponíveis no volume `/System/Volumes/Data`; `sysctl vm.swapusage` registrou `2546.69M` de swap em uso. São uma fotografia, não reserva de capacidade para executar os comandos acima nem prova de causa do timeout.
