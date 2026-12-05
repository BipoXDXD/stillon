# StillOn — desenho do próximo lote da #411

Data: 2026-12-04. Estado: aprovado pelo dono nesta conversa em 2026-12-04; plano detalhado solicitado com writing-plans.
Raiz exclusiva: /Users/01bipo/Documents/Projetos/Go/StillOn.
Base conferida na árvore local e na main remota: `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`.
Branch local: `codex/retomada-411-20261204`.

## Intenção e decisões aceitas

O dono aceitou em 2026-12-04: reconciliar a #411 com o código atual antes de escolher correções; incluir o diagnóstico de `TestPrazoDaRodadaSoltaALock`; agrupar correções pequenas compatíveis, com commits separados para economizar CI.

A entrega visa reduzir pendências reais e falsos negativos de teste, preservando os contratos atuais de backup e do worker Discord. A reconciliação é registrada localmente; não envolve publicar comentários ou alterar a issue remota nesta fase.

## Abordagens

1. **Lote pequeno com evidência por correção — escolhida.** Dois autores trabalham em áreas distintas; integração e gates ficam com o coordenador. Um conjunto final passa pelo CI, com commits revisáveis separados.
2. Um PR por apontamento: facilita separação, mas multiplicaria execuções completas de Actions.
3. Um lote com toda a issue: exigiria misturar decisões operacionais, produto, desempenho e hipóteses não reproduzidas.

A escolha 1 corresponde à terceira sugestão aceita pelo dono. A seleção concreta das duas correções abaixo foi proposta pelo coordenador, apoiada pela reconciliação, e aprovada pelo dono junto a este desenho.

## Evidências e limites atuais

- Os três comentários da #411 e a árvore mostram resoluções que o corpo da issue ainda mistura com pendências. Ordem de Argon2, serialização entre abas e cache negativo da statuspage têm decisões explícitas; não são defeitos automáticos.
- `worker_test.go` mantém `prazoDaRodada = 200ms` nas duas rodadas. A segunda deveria provar retomada e persistência, mas herda o orçamento curto destinado ao cenário de expiração. Sob carga, pode expirar em SQL, aquisição de lock ou gravação.
- A primeira rodada também depende de alcançar o membro esperado dentro dos 200ms; a investigação deve cobrir essa condição. O timeout do handoff não foi reproduzido nesta fase.
- `backup.sh:177–178` evita o cálculo quando `VOLUME_BYTES` é vazio; o zero não vazio alcança uma divisão por zero depois de o dump ter sido restaurado e conferido. Uma microprova da expressão confirmou a falha aritmética, sem executar o backup integral.
- O receptor e a entrada de backup já compartilham `.entrada.trava`. A concorrência simples descrita na issue está parcialmente superada. A janela restante envolve intents persistentes, espera e receptor compartilhado; demanda desenho operacional próprio.
- O Docker local está parado (socket ausente). Não há resultado atual de teste Go/Postgres nem prova de funcionamento desta proposta.

Fontes e classificações detalhadas: relatórios em `docs/superpowers/reports/2026-12-04-retomada-411/`.

## Resultado A — teste de prazo e retomada do Discord

**Área proprietária:** `internal/discordlink/worker_test.go`, com leitura de `worker.go` e helpers de `internal/storage/testdb`.

O teste deve continuar demonstrando os três efeitos: a rodada interrompida termina; a advisory lock é liberada; uma nova rodada retoma e persiste os vínculos restantes.

A prova de retomada recebe um orçamento apropriado à conclusão, separado do orçamento artificialmente curto usado para provocar a interrupção. O teste não deve exigir que trabalho arbitrário de banco termine em 200ms apenas para preparar ou concluir a demonstração.

O prazo padrão do worker em produção (60s), seu desbloqueio independente do contexto cancelado e suas regras de persistência permanecem como contratos. A alteração planejada é no teste; qualquer evidência de defeito no worker exige registro e revisão do escopo antes de alterar produção.

A implementação começa pela reprodução focada e por um cenário determinístico que exponha a dependência indevida do prazo curto. O caso da primeira rodada deve ser resolvido por controle de eventos/estado quando possível. Aumentar todos os timeouts indiscriminadamente não satisfaz o resultado.

**Aceitação:** Postgres real; nenhum skip; resultado de lock e linhas persistidas verificado; prova de sensibilidade quebrando intencionalmente a liberação de lock e vendo o teste falhar; restauração integral da sabotagem. Repetição focada após a correção é evidência complementar, sem substituir a prova causal.

## Resultado B — configuração inválida do aviso de disco falha antes do backup

**Área proprietária:** `deploy/backup/backup.sh` e testes relacionados em `internal/config/backup_snapshot_test.go` e/ou fixture de shell existente adequada.

- `VOLUME_BYTES` ausente ou vazio mantém o aviso de percentual desligado.
- Quando fornecido, o tamanho deve ser um inteiro decimal de 1 a 9223372036854775807 (inteiro com sinal de 64 bits do runtime de produção), sem sinal nem espaços; zeros à esquerda são normalizados em base decimal antes do cálculo. São escolhas do coordenador para explicitar a interpretação de bytes e evitar aritmética octal ou estouro ao ler o operando.
- Zero, negativo, formato não numérico ou valor que o runtime não consegue representar são recusados com código 1 e mensagem clara, antes de conectar à origem, iniciar o dump, restaurar ou escrever/apagar o arquivo de saída.
- Valores positivos válidos preservam o cálculo e os limiares existentes: aviso a partir de 70%; código 4 a partir de 85%, após dump restaurado e conferido.
- Códigos 0 (conferido), 3 (checagem da cópia falhou) e 4 (cópia boa com alerta de disco) preservam seus significados.

**Chamadas deixadas ao implementador:** estratégia POSIX de validação e normalização, com testes explícitos; reutilização da fixture existente que melhor verifica os efeitos, sem duplicar um pipeline falso de banco. Os casos positivos devem conservar o sentido decimal documentado.

**Aceitação:** o caso zero fica vermelho antes da correção pelo momento/efeito errado da falha; após a correção, nenhum comando externo nem mutação da saída ocorre com configuração inválida. O controle positivo e os casos 0/3/4 continuam cobertos no fluxo com Postgres real. Remover intencionalmente a validação deve tornar a regressão vermelha.

## Resultado C — reconciliação e documentação adjacente

A matriz local distingue resolvido, decisão intencional, pendente demonstrado e hipótese. Cada classificação aponta à árvore de `f3e7db58`; o corpo da issue e comentários não substituem essa verificação.

A documentação do backup explica a validação antecipada. A lista de arquivos que fixam a versão do Go inclui `.github/workflows/coolify.yml` quando a inspeção confirmar a omissão. Estas atualizações entram com a correção a que pertencem, sem PR documental separado apenas por organização.

A #411 permanece aberta enquanto houver itens pendentes; esta proposta não afirma encerramento integral do backlog.

## Restrições de execução

- Tudo em pt-BR; stack, lockfiles, assets, dados e configurações existentes preservados.
- Trabalho exclusivamente na raiz original. Sem cópias ou worktrees adicionais.
- Dois implementadores GPT 6.1 Sol/xhigh: um para Resultado A, outro para Resultado B. Coordenador integra e cuida da matriz/documentação; revisor independente entra em uma vaga liberada.
- Paralelismo de escrita apenas em arquivos de proprietários distintos. Autores não mudam branch, índice, commits ou arquivos alheios; o coordenador serializa essas operações Git.
- Uma suíte pesada por vez, com preflight de disco/swap e banco de teste exclusivo do processo/pacote. Não reutilizar o banco de outro consumidor.
- Segredos não são lidos nem exibidos. Sem alterações em VPS/Coolify, ativação de cadastro/Discord ou aposentadoria de `deploy.yml` neste lote local.
- O desenho e o plano precisam ser aprovados conforme as skills explicitamente solicitadas antes da implementação.

## Verificação e integração

A execução deve registrar SHA da base, commit testado, comandos, códigos de retorno e evidências da sabotagem/restauração. A verificação final obrigatória é:

```sh
go build ./... && go vet ./... && make test
sh deploy/ci/checar-nome.sh
```

Somam-se os testes específicos das áreas alteradas e os checks exigidos pelos workflows aplicáveis, com zero testes ignorados. Para o backup, teste puramente textual não substitui efeitos e fluxo com Postgres real.

Revisão independente avalia comportamento, erros, regressões e correspondência entre evidências e código final. Toda correção de revisão invalida a evidência que depender do trecho alterado e é revalidada.

O merge segue a autorização permanente e todas as condições locais de revisão, base/head atuais, gates e proteções. O plano deve tratar explicitamente o fato de que merge de código na main aciona publicação automática; esta preparação não executa nenhuma dessas ações.

## Riscos e conclusão

O maior risco no Resultado A é substituir uma prova de prazo por um teste apenas mais tolerante; a sabotagem e os efeitos de banco/lock são obrigatórios. No Resultado B, validar tarde ou mudar os códigos pode fazer um dump bom deixar de ser guardado; o teste deve observar ordem e efeitos.

Esta fase termina com desenho revisado, matriz local e evidências preservadas. A implementação termina somente após os dois resultados aceitos, revisão e gates completos. Artefatos reconstruíveis exclusivos são limpos seletivamente depois dos gates; relatórios, fontes, Git e trabalho local permanecem preservados.
