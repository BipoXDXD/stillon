# Verificação do plano detalhado — 2026-12-04

Instante da validação mecânica: 2026-12-05 00:14:13 UTC, equivalente a 2026-12-04 21:14:13 BRT.

Plano: `docs/superpowers/plans/2026-12-04-retomada-411.md`. Desenho aprovado pelo dono nesta conversa em 2026-12-04. Estado de partida: `6009ae792738891ae790b532468747dcb30c4be5`, branch `codex/retomada-411-20261204`; main remota conferida em `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`.

## Autorrevisão writing-plans

| Check | Resultado e evidência |
| --- | --- |
| Cobertura do desenho | Resultado A na Task 1, B na Task 2, C na Task 3; prazos 60s/5s e códigos 0/3/4 preservados. |
| Passos verificáveis | Cada tarefa tem arquivos, interfaces, casos e comandos com resultados esperados; três tarefas, com 7/9/7 passos. |
| Consistência de interfaces | Dois autores em arquivos disjuntos; helper de lock no worker_test.go e helper de fronteira no pacote config. Nenhum consumidor exige nome/tipo diferente do produtor. |
| Foco da revisão | Os cinco riscos do plano têm provas de efeitos, limites e/ou sabotagens nas Tasks 1 e 2; o gate/guard de skips é definido na Task 3. |
| Proporção | O plano define contratos e exemplos curtos de asserção; corpos de funções/testes ficam para implementação. Um lote coordena duas entregas independentes conforme a escolha aprovada do dono. |

## Validação mecânica e de compatibilidade

- Extrator nativo `subagent-driven-development/scripts/task-brief`, com arquivo de saída explicitamente dentro da raiz: três chamadas, código 0.
- Cada brief contém apenas seu cabeçalho técnico de Task, interfaces consumidas/produzidas e passos numerados completos.
- Link local para o desenho existe. Os novos arquivos de código citados são criações futuras explícitas, sem implementação nesta fase.
- As cópias temporárias dos briefs eram gerados exclusivos reconstruíveis a partir do plano e extrator; foram removidas ao terminar a validação. Nenhum consumidor concorrente foi iniciado.

| Tarefa | Linhas extraídas | Passos | SHA-256 do brief de prova |
| --- | --- | --- | --- |
| 1 | 22 | 7 | `15023c2f9fd3693f945e57fad92335840b9e5fbea2b80d4983abde04db0eedac` |
| 2 | 26 | 9 | `906251bf74637b77a3621ccd4a6d793563dc50f792106b68b6aba102d4727900` |
| 3 | 23 | 7 | `2391a26550b5d5fcc69efc7ccf1bbb1dc41c4f739b4ee046a60ce7ba991a6753` |

## Recursos e preservação

Antes da validação leve: 181768777728 bytes livres por statvfs no volume do projeto. Limite conservador de pico adicional 100000000 bytes para texto/processos de shell e folga 1000000000 bytes; saldo 180668777728, acima de 140000000000. Essa estimativa não cobre bootstrap, imagens, Go nem banco e não autoriza iniciar os gates futuros.

Foram alterados apenas este relatório, o plano e os dois trechos de estado/aprovação no desenho. Fontes, lockfiles, Git anterior e os cinco itens locais não rastreados foram preservados. Não houve instalação, nova worktree, Docker, banco ou build nesta fase. SDKs e ferramentas existentes são dependências ambientais. O relatório e o plano são evidência única retida pelo coordenador; não há outros gerados exclusivos a limpar.

## Alcance das verificações

Extração, sequência dos passos e revisão documental foram verificadas. Build, vet, testes de produto, sabotagens, CI, push/PR/merge e produção não foram executados nesta fase de planejamento. A revisão de implementação ainda será feita por agentes diferentes dos autores, conforme o plano.

Medições nativas da fase: início com 181857816576 bytes livres (`df -k`, 177595524 KiB) e swap usado 2724,25 MiB; fechamento com 181761028096 bytes livres (177501004 KiB) e swap usado 2548,19 MiB. A variação não foi atribuída ao planejamento; nenhum dado foi removido para atingir margem.

Conferência de preservação: `git diff --exit-code 6009ae792738891ae790b532468747dcb30c4be5 -- '*.go' go.mod go.sum Makefile README.md deploy .github web` retornou 0, sem alterações nessas fontes/contratos. A conferência dos cinco itens não rastreados delimita nomes/estado, não uma auditoria byte a byte.

Revalidação em 2026-12-05 00:16:07 UTC (2026-12-04 21:16:07 BRT): Tasks 2 e 3 extraídas novamente após explicitar as asserções e o log JSON por tentativa. As linhas/hash da tabela acima refletem o conteúdo final. Task 1 não mudou. Verificações finais de texto: `git diff --cached --check` e `sh deploy/ci/checar-nome.sh`, sem alteração de fontes de produto.
