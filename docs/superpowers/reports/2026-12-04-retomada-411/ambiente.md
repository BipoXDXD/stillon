# Ambiente e verificações da preparação — 2026-12-04

Base inspecionada: `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`; branch de trabalho na raiz original: `codex/retomada-411-20261204`.

## Preflight de recursos

- Instante de referência: 2026-12-04 23:44:59 UTC (20:44:59 BRT).
- Volume `/System/Volumes/Data`, projeto em `/Users/01bipo/Documents/Projetos/Go/StillOn`.
- `df -k`: primeira leitura 179318928 KiB livres (183622582272 bytes); leitura seguinte 178261436 KiB (182539710464 bytes).
- `sysctl vm.swapusage`: uso de 1338,31 MiB na primeira leitura e 2255,69 MiB na seguinte. A variação não foi atribuída a processo específico.
- Esta fase cria somente relatórios/desenho. Para os checks leves de texto, limite conservador de pico adicional de 100000000 bytes e folga de 1000000000 bytes; livre - pico - folga = 181439710464 bytes, acima de 140000000000. A estimativa cobre texto e processos de shell, sem imagens, dependências ou banco.
- Bootstrap, builds e suítes pesadas precisam de novo preflight com estimativa própria; a estimativa desta fase não os cobre.

## Reconciliação da #411

- Conector GitHub consultou issue e três comentários em 2026-12-04; fotografias locais em `issue-411.md` e `comentarios-411.md`.
- `git ls-remote origin refs/heads/main`: `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`, igual ao HEAD local inicial.
- Árvore rastreada inicial sem alterações. Preservados os cinco itens locais não rastreados: `.codex/`, `.mcp.json`, `CONTINUACAO.md`, `CONTINUAR-NO-CLAUDE.md`, `SINCRONIZACAO-ORIGEM.md`. Conteúdo de configuração/segredos não foi lido.

## Diagnóstico do timeout Discord

- `docker context show`: `desktop-linux`.
- `docker info --format '{{.ServerVersion}}'`: falhou, código 1, socket local `/Users/01bipo/.docker/run/docker.sock` ausente.
- Nenhum teste Go/Postgres foi executado nesta preparação. O timeout histórico não foi reproduzido. Diagnóstico estático separado de confirmação dinâmica.
- Não foi iniciado Docker nem criado banco/contêiner nesta fase.

## Microprova do cálculo de disco

- Execução isolada da expressão existente, com valores sintéticos `VOLUME_BYTES=0` e `ocupado=1`: sh: ocupado * 100 / VOLUME_BYTES: division by 0 (error token is "S"), saída 127. Isso comprova a divisão por zero da expressão; não é execução integral do backup.
- Com `VOLUME_BYTES` vazio, o guarda opcional não executa o cálculo; saída 0. A parte da alegação que trata vazio como divisão por zero é obsoleta no código atual.

## Checks de texto

- `sh deploy/ci/checar-nome.sh`: aprovado (`nome: tudo certo`).
- `git diff --check`: aprovado para alterações rastreadas no primeiro instante; os documentos novos foram depois adicionados explicitamente ao índice e `git diff --cached --check` aprovou o conjunto documental.
- `go build ./... && go vet ./... && make test`: não executado nesta fase documental de descoberta; permanece obrigatório antes de afirmar funcionamento da implementação.

## Preservação e limpeza

Nenhuma cópia de trabalho, cache, dependência instalada, imagem, contêiner ou banco foi criado por esta fase. Relatórios são evidência única, retida pelo coordenador nesta pasta até a conclusão do lote. Não há gerados exclusivos liberáveis. Fontes e configurações existentes não foram alteradas; a conferência de Git delimita nomes/estado, não é uma auditoria byte a byte dos itens não rastreados.

Medição de fechamento documental em 2026-12-04 23:51:40 UTC (20:51:40 BRT): 177196916 KiB livres, ou 181449641984 bytes, no mesmo volume; swap usado 2900,31 MiB. A variação desde a primeira leitura não foi atribuída a esta tarefa; não houve remoção de dados nem manipulação de swap.

Revisão independente do desenho por `/root/revisar_desenho`, GPT 6.1 Sol/xhigh: “nada importante em aberto”, registrada em `revisao-desenho.md`. A revisão é de completude do desenho para planejar; não é revisão de implementação nem execução de testes.
