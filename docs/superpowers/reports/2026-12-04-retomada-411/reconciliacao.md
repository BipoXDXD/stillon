# Reconciliação da #411 — síntese da retomada

Data: 2026-12-04. Base de código inspecionada: `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`.
A base local e a main remota coincidiam na consulta. Nenhuma fonte de produto foi alterada nesta fase.

## Reconciliação da #411

Foram comparados o corpo da issue, seus três comentários e as áreas de código correspondentes. Os relatórios usam quatro classes: implementação resolvida presente; decisão intencional documentada; pendência demonstrada por inspeção; hipótese que requer reprodução ou medição. Isso não transforma testes lidos em testes executados.

| Frente | Conclusão relevante | Evidência |
| --- | --- | --- |
| Backend | CLI, shutdown, config, retenção em lotes, índice de eventos, fencing de lease, jitter e bloqueio de redirects já existem. Ordem Argon2, repetição possível no Discord e ausência de cache negativo têm decisões documentadas. | [Matriz backend](backend.md) |
| Painel e E2E | GETs já têm prazo/signal; o resíduo de prazo está nas mutações autenticadas comuns. Guardas de reentrada, paginação de erro e validações da fronteira já foram fortalecidas. Vários apontamentos de testes misturam risco real com relógio fixo ou contratos de Web Locks. | [Matriz de determinismo e frontend](determinismo.md) |
| Operação | Há trava compartilhada para release/backup. A janela residual de falha/intents e os prazos do sender exigem desenho operacional próprio. Vigia, lint por diretório e runbook CIDR já foram corrigidos. Zero em VOLUME_BYTES permanece uma falha aritmética tardia; vazio é seguro. | [Matriz operacional](operacao.md) |

O backlog continua aberto. Mutações do painel, retenção de novos dados, desempenho SQL, cache quente, economia de CI e protocolo de intents não receberam autorização de implementação automática por esta classificação.

## Diagnóstico do timeout Discord

O teste reaproveita 200ms para a retomada e também depende desse orçamento curto na primeira preparação. H1/H2 são compatíveis com o handoff; a causa histórica não foi comprovada. Nenhuma evidência estática de falha real de unlock foi encontrada.

A proposta exige separar prova do prazo próprio e prova de liberação/retomada, com resultados de banco e sessão independente para a mesma advisory key. Uma mudança que apenas aumente uma margem sem observar os eventos não conclui o diagnóstico.

## Desenho proposto para o primeiro lote

1. Fortalecer a prova de prazo e retomada do worker, começando por diagnóstico focado e evidência causal; preservar prazos e comportamento de produção.
2. Validar VOLUME_BYTES antes de qualquer trabalho de backup, mantendo ausência/vazio opcionais e códigos 0/3/4.
3. Integrar documentação adjacente e a matriz local; dois implementadores em áreas distintas e revisão independente, gates pesados serializados.

O [desenho](../../specs/2026-12-04-retomada-411-design.md) é a proposta concreta. O plano detalhado de implementação será escrito com writing-plans após aprovação desse desenho, conforme a sequência explícita de brainstorming solicitada pelo dono.

## Verificações

- **Aprovado:** conferência Git/base/remoto e checagem do nome. Presença de implementações e testes existentes inspecionada estaticamente por três investigadores independentes em áreas distintas.
- **Falha observada e esperada:** microprova isolada da expressão de porcentagem com divisor zero; isso não executa o backup integral.
- **Não executado:** reprodução Go/Postgres, sabotagem, build/vet/make test, frontend/E2E, CI e produção. Docker Desktop estava parado.
- Estado e recursos medidos em [ambiente.md](ambiente.md); fonte da issue em [issue-411.md](issue-411.md) e [comentarios-411.md](comentarios-411.md).

## Preservação e encerramento desta fase

Todos os artefatos são texto único do trabalho e permanecem nesta raiz. Não houve bootstrap, nova worktree, dependência instalada, contêiner, banco ou cache criado. Nenhum gerado preexistente foi removido. Coordenador retém estas evidências para a implementação futura; liberação de espaço em gates futuros exige preflight e seleção próprios.

Os cinco itens locais anteriores foram mantidos: `.codex/`, `.mcp.json`, `CONTINUACAO.md`, `CONTINUAR-NO-CLAUDE.md` e `SINCRONIZACAO-ORIGEM.md`. O estado Git comprova nomes/estado observado; não é verificação byte a byte do conteúdo não rastreado.
