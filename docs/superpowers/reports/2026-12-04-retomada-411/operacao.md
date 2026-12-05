# #411 — reconciliação operacional

Investigação estática em 2026-12-04, somente na raiz original. Branch
`codex/retomada-411-20261204`; HEAD e referência local `origin/main` em
`f3e7db580cbac9ffb928a9a7f5533d6799c71fae`. Os snapshots `issue-411.md` e
`comentarios-411.md` orientaram a busca; as linhas abaixo são do código atual.
Não houve teste, Docker, instalação, acesso à VPS, commit ou mutação externa.
As classificações não comprovam o estado dos executáveis instalados.

## Matriz das alegações

| Item / alegação | Classificação | Evidência atual e alcance |
| --- | --- | --- |
| (l) Release começa após a conferência de `pending.json` e corre junto do backup | **Resolvido para processos vivos; pendência estática no caminho de falha** | `stillon-backup-entrada.sh:3-6` confere só a pendência do projeto, antes de entrar. Porém `receiver.py:910-916` também toma `/opt/stillon/.entrada.trava`, e `stillon-entrada:697-702` toma a mesma trava antes de `backup()`. A concorrência normal é serializada. O cenário residual está detalhado abaixo. |
| (l) `ssh` e `crane` sem prazos explícitos em `send.sh` | **Pendente estático** | `send.sh:14,26,37,43-45`: sem orçamento explícito por chamada; SSH só recebe opções de autenticação/host key. Há teto externo de **40 min** no job (`coolify.yml:86-90`). Isso não prova espera infinita: defaults das ferramentas e da rede não foram medidos. O teste de argv atual exige exatamente as opções existentes (`test_send_sh.py:468-486`). |
| (l/z) Corte da porta de registry sem tag | **Hipótese fora das entradas atuais** | `${repository%:*}` em `send.sh:33-35` é inadequado para `registry:porta/repo@digest` sem tag. Contudo StillOn sempre gera `ghcr.io/...:<sha>`; os outros projetos aceitam só repositórios exatos de `PROJECTS` por digest (`send.py:25-40`). Não foi demonstrada entrada válida atual que acione o defeito. |
| (l) Credenciais exportadas a todos os filhos da entrada | **Pendente estático, parcialmente contido** | `stillon-entrada:601-606` exporta `POSTGRES_PASSWORD`, `PGPASSWORD` e `ORIGEM_URL` antes de outros comandos; `:643-645` as transfere ao contêiner. O `backup.sh:107-120` já remove o URI secreto e isola o ambiente da consulta de origem; os testes de `scripts_test.go` prendem essas fronteiras. Não foi demonstrado vazamento externo. |
| (l/z) Múltiplos IDs/redes do banco | **Hipótese condicionada à topologia** | `stillon-entrada:580-584` não exige exatamente um ID nem uma rede e os templates concatenam redes/IPs. IDs múltiplos chegam como um argumento citado contendo quebras de linha, portanto não são uma seleção inequívoca. O banco declarado tem só a rede `stillon` (`database.json:50-54`); não há reprodução com a topologia vigente. |
| (l) Log de erro do receptor sem rotação | **Pendente estático no artefato; estado do host desconhecido** | `receiver.py:959-967` abre em append `/var/log/coolify-release-errors.log`, modo 0600, sem teto. Não foi localizada política de rotação para esse arquivo nas fontes operacionais consultadas. Uma configuração administrativa externa continua possível. |
| (z) `versao` 0600, sem `versao-anterior`/`historico` legados | **Diferença demonstrada; impacto é hipótese de compatibilidade** | `atomic_text` usa 0600 (`receiver.py:718-725`), e grava `versao` em `:842-844`; a entrada antiga usa 0644 e atualiza os arquivos legados (`stillon-entrada:365-375`). O receptor **tem histórico próprio** em `state/history` (`receiver.py:845-855`); não concluir que releases ficam sem histórico. A necessidade de manter os dois formatos deve ser decidida pelos consumidores atuais. |
| (z) `VOLUME_BYTES` zero ou vazio invalida backup conferido | **Zero pendente; vazio já seguro** | O guard `backup.sh:177` ignora ausente/vazio. Zero não vazio chega à divisão em `:178`, depois de `backup conferido` em `:172`. `stillon-entrada:646-650` só aceita 0/4 e reporta os demais como ausência de backup, antes da cifra em `:671`. O caminho normal vem de `df` (`:605-606`); zero real não foi observado. |
| (z) Vigia confunde arquivo ausente com `HC_URL` vazio | **Resolvido no código** | `vigia.sh:23-33` agora lê por `awk` com redirecionamento e trata falha de leitura separadamente; vazio é outro ramo (`:34-36`). A antiga descrição de `sed | tail` não corresponde mais ao arquivo. |
| (z) Lint dos workflows depende do diretório atual | **Resolvido no código e coberto por teste existente** | `lint_workflows.py:26-35` resolve a raiz por `__file__` e passa `cwd=root`; `test_lint_workflows.py:12-13,33-45` lê por caminho absoluto e muda para um diretório temporário para testar o contrato. Teste lido, não executado nesta tarefa. |
| (g/z) Seed: `set -u`, log fixo, senha no argv/JSON sem escape | **Pendente estático de ambiente local** | `seed.sh:26,81-90,98-104` mantém essas escolhas. Há checagem explícita de cada saída relevante (`:71-78,107-109,115-117,136-138`), logo `set -u` isoladamente não prova falha. A senha é de demonstração pública; o seed é recusado fora do loopback declarado (`:66-69`), limite explicado no `README.md:31-52`. Valores customizados com aspas não são escapados no login. |
| (d) Runbook omite `PROBE_BLOCKED_CIDRS` e diz nove variáveis | **Resolvido na documentação** | `docs/deploy/vps.md:1455-1465` explica o IPv4 e a /64 IPv6, sem o número fixo antigo, e remete ao modelo. `compose.prod.yaml:99` e `app.json:23` exigem a variável. |
| (r) Falta de `PROBE_BLOCKED_CIDRS`/par de e-mail no resumo de execução direta | **Parcialmente documentado; consolidação pendente** | O resumo `README.md:316-318` continua incompleto para produção; a condição da lista está explícita em `:211,389-393`, e o par de e-mail em `:75-80`. Não tratar como ausência global de documentação. |
| (r/ab) `ROLE`, `HTTP_ADDR`, `LOG_LEVEL` e comparador docs/config | **Pendência documental; comparador não localizado no recorte** | A configuração lê/usa esses controles (`config.go:235,340-344,754-764`; os nomes `ROLE`, `HTTP_ADDR`, `LOG_LEVEL` não aparecem no README). Não há tabela consolidada. Nas suítes de configuração consultadas não foi localizado teste que compare todos os nomes com o README; não é prova de ausência em todo o repositório. |
| (r) `LogValue` omite contagens/limites | **Resolvido no código** | `config.go:910-914` registra `trusted_proxies`, `argon2_max_concurrent` e `content_rules_per_host`, coerente com o comentário de conclusão do #494. |
| (r) `CORS_ORIGIN` sem `${STILLON_DOMINIO:?}` | **Hipótese de defeito na configuração atual** | A interpolação sem `:?` persiste (`compose.prod.yaml:80`, `app.json:14`), mas o mesmo serviço exige o domínio em `PUBLIC_BASE_URL` (`:79` e `:24`, respectivamente). A ausência já impede gerar o manifesto completo; não foi demonstrado boot com domínio vazio por esse caminho. |
| (w) CI: Postgres 17 executa a suíte inteira | **Decisão atual de cobertura; otimização é hipótese** | A matriz contém 17 e 18 (`ci.yml:102-112`) e ambos executam `go test ... ./...` (`:145-158`); o README anuncia essa cobertura (`:262-263`). Reduzir o 17 a storage/migrations muda a garantia e exige decisão própria. |
| (w) E2E caro, sem cache dedicado de Chromium; linters reinstalados | **Hipótese de economia, parcialmente mitigada** | `ci.yml:477-499` mantém `playwright install --with-deps`, mas já tem retries e troca de espelho. Linters mantêm `go install` (`:71-94`), com cache de módulos/build do `setup-go` (`:61-69`). Não há medição atual que comprove os antigos 9,5 min ou recompilação integral. |
| (w) `cache-to` em PR, age apt sem versão/retry, memoria sem retry, crane duplicado | **Pendências estáticas de higiene/custo** | `ci.yml:370-380` exporta cache sem guarda de evento; `revalidar-backup.yml:44-45` instala age por apt sem versão/opções próprias de retry; `memoria.yml:123-125` chama Playwright diretamente; crane v0.22.1 está repetido em `deploy.yml:50` e `coolify.yml:111`. Impacto/custo atuais não medidos. |
| (w) `VPS_*` e workflow de deploy antigo | **Decisão operacional existente; preservar** | O README diz que `deploy.yml` está desativado, mas retido (`:405-408`); o estado remoto não foi consultado aqui. `backup.yml:60-76` continua usando `VPS_*` e `vps.sh`. `checar-workflows.sh:15-17,114-131` exige os dois workflows e seus contratos. Retirar arquivo ou segredos incidentalmente quebra consumidores atuais. |
| (ab) Lista de pontos de atualização do Go | **Pendente documental demonstrado** | `README.md:324-329` cita `go.mod`, Dockerfile, CI e `deploy.yml`, mas omite o `go-version` fixo de `coolify.yml:106-111`, hoje 1.26.11. |
| (ab) Leitura de `CF-Connecting-IP` atribuída ao middleware | **Precisão documental pendente** | A linha `README.md:223` reúne a cadeia sob o link do middleware. O arquivo do middleware não lê esse cabeçalho; a borda de teste o valida e o converte para `X-Forwarded-For` (`deploy/ci/vps/borda-cloudflare/sites/stillon.tech.caddy:6-17`), e o Caddy interno o remove (`Caddyfile:34-45`). Isso descreve as fontes de infraestrutura, não sua instalação atual. |
| (ab) Descrição dos testes em `make test` | **Pendente documental demonstrado** | `README.md:256` só menciona `docker-build.sh` e Go; `Makefile:8-12` também roda `test_ensaiar_piso_env.py` e `test_checar_compose_prontidao.py`. |
| (ab) Janela de IP real ainda diz “Nada aqui foi executado” | **Hipótese histórica a reconciliar** | O texto e as datas de 9–12/11 permanecem em `docs/deploy/janela-ip-real.md:3,14-22`. A passagem do prazo não prova execução. Nenhum estado de gateway/VPS foi consultado; preservar a alegação até achar registro proprietário da operação. |

## A janela residual do backup

Os testes existentes não devem ser substituídos por uma alegação de falta total de isolamento.
`test_review_regressions.py:54-67` já exerce a trava compartilhada. A suíte
`test_host_isolation.py:251-334` usa processos/flock reais e fronteiras Docker/Coolify sintéticas:
disputa entre projetos, morte no import/start, resposta perdida e reconciliação administrativa.
`test_backup_entrada.py:106-183` cobre o wrapper real, mas confere pendência já existente, sem
inserção entre a checagem e a aquisição da trava. As suítes foram lidas; não foram executadas.

Sequência permitida estaticamente: o wrapper lê “sem pendência”; um receptor ganha a trava
compartilhada; o backup espera até 600 s; o receptor falha ou morre após entregar trabalho ao
daemon/Coolify; sua trava é liberada, mas a operação externa pode continuar; o backup adquire
a trava e não reconfere pendências antes de `backup()`. Além disso, o wrapper não consulta o
intent comum criado antes do import (`receiver.py:927-932`), apenas o intent do projeto.
O hiato de admissão está no código; concorrência com uma tarefa órfã não foi reproduzida aqui.

**Lock/intents deve ficar em lote próprio.** O protocolo documenta a ordem host → projeto →
backup, travas não bloqueantes no receptor e reconciliação conservadora sem apagar intents
(`ISOLATION.md:29-43,119-134`); a entrada antiga espera até dez minutos. Simplesmente tomar
`release.lock` no wrapper e depois chamar a entrada não resolve, por si só, o intent comum nem
define a política após espera/falha. O desenho precisa estabelecer ordem, quais intents bloqueiam
o backup, recusa versus espera e compatibilidade com o comando forçado/entrada legada.
Se tocar `receiver.py`, haverá nova versão/hash e coordenação dos três projetos
(`ISOLATION.md:74-87`); a fonte não instala o artefato na VPS. Nenhuma alteração foi feita.

## Recomendação de lote pequeno

1. **Correção de `VOLUME_BYTES` em commit próprio:** manter ausente/vazio como opcional e
   validar um valor não vazio como tamanho decimal positivo **antes de iniciar o dump**.
   Zero/valor ilegível deve falhar cedo, evitando invalidar trabalho já conferido. Preservar os
   significados de 0/3/4, a cifra e o fluxo de upload. Acrescentar casos úteis às suítes existentes
   e observar falha por sabotagem antes de alegar cobertura. Essa proposta evita criar novo código
   de “backup bom com medição desconhecida”, que exigiria mudar chamadores.
2. **Commit documental separado:** acrescentar `coolify.yml` à lista da versão do Go e ajustar
   a descrição do `make test` aos comandos presentes. Sem mudança de workflow, imagem ou protocolo.
   Usar `[skip ci]` no título do commit e do PR caso o PR seja exclusivamente documental.

Prazos do sender continuam candidatos posteriores: separar conexão/liveness SSH de orçamento
total, escolher limites apoiados no tamanho permitido do OCI e manter a política de intents após
perda de conexão. Isso toca o transporte usado pelos três projetos e o contrato de argv testado;
não agrupar incidentalmente com a correção aritmética nem interpretar timeout como rollback.
`ISOLATION.md:41-43` proíbe apagar intent ou iniciar rollback com efeitos externos desconhecidos.

## Comandos existentes para a próxima etapa — não executados

Na raiz original, quando execução estiver autorizada e o preflight de recursos for cumprido:

```sh
python3 -m unittest discover -s deploy/coolify/release -v
go test -count=1 ./internal/config -run '^TestBackup(KeepsSourcePasswordOutOfArguments|ValidatesSnapshotManifestAndExit|RefusesCredentialInQueryBeforeCallingPG)$'
go test -count=1 ./internal/config -run '^TestBackupSnapshotConcurrentChangesAndRestore$'
bash deploy/ci/checar-vigia.sh
sh deploy/ci/checar-workflows.sh
python3 deploy/coolify/release/lint_workflows.py
sh deploy/ci/checar-nome.sh
go build ./... && go vet ./... && make test
```

O primeiro comando requer Python/Bash/ferramentas compatíveis já disponíveis. O teste de snapshot
e o gate completo exigem Docker/Postgres real. `deploy/ci/checar-vps.sh:1385-1406` também exercita
0/3/4 e preservação do dump cifrado com disco cheio; sua execução exige a fixture operacional
adequada. Os testes existentes não provam os casos novos de zero nem a corrida residual descrita;
esses casos devem ser acrescentados e sabotados numa etapa de implementação aprovada.

## Estado e encerramento

- **Concluído:** reconciliação estática das alegações e leitura das suítes existentes.
- **Não executado:** todos os testes/gates, CI remoto e conferência operacional em produção.
- **Pendente:** aprovação do desenho pelo usuário; nenhuma recomendação foi implementada.
- Única escrita deste subagente: este relatório. Nenhum bootstrap, dependência, cache, build ou
  recurso de teste foi criado; não houve alvo gerado exclusivo para limpar. Arquivos existentes,
  inclusive não rastreados, foram preservados sob responsabilidade do coordenador da retomada.
- Medição anterior à escrita: 2026-12-04T23:46:15Z, `/dev/disk3s1`, livre **182.535.118.848 bytes**
  (`df -k`: 178.256.952 blocos de 1024); swap usado nativo `2223.69M`. Nenhuma capacidade foi
  reservada para gates ou bootstrap.
- Conferência posterior: 2026-12-04T23:49:06Z, mesmo volume, livre **181.453.062.144 bytes**
  (`df -k`: 177.200.256 blocos de 1024); swap usado nativo `3004.31M`. As outras tarefas
  continuam ativas; não atribuir o delta de disco/swap a este relatório. `git diff --name-only`
  permaneceu vazio; relatórios e desenho não rastreados dos demais agentes foram preservados.
