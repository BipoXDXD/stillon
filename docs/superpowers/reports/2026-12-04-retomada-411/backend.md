# Reconciliação da #411 — backend

Data: 2026-12-04. Branch observada: `codex/retomada-411-20261204`. HEAD observado: `f3e7db580cbac9ffb928a9a7f5533d6799c71fae`.

Fontes da demanda: [fotografia da issue](issue-411.md), [comentários de conclusão](comentarios-411.md) e código do HEAD acima. As referências `arquivo:linha` abaixo são linhas de base 1 do código atual. Cobertura existente foi **lida**, sem executar testes ou sabotar código; “resolvido” aqui significa implementação presente, não nova prova operacional.

Legenda: **R** = resolvido no código; **D** = decisão intencional documentada; **P** = pendência demonstrada estaticamente; **H** = hipótese cujo impacto exige reprodução/medição. Escopo: auth/config/cmd/httpapi/storage/notify/prober/statuspage. Web/E2E do painel, discordlink/worker, scripts operacionais, CI e produção ficam com as outras frentes.

## Auth, HTTP e limitadores — itens de cobertura, (u) e (v)

| Alegação da #411 | Estado | Evidência atual e consequência |
| --- | --- | --- |
| X-Forwarded-For nas rotas autenticadas de 2FA | **D / obsoleto** | `docs/adr/0002-limite-por-conta-nas-rotas-autenticadas-do-2fa.md`; testes por conta em `internal/httpapi/totp_limite_conta_integration_test.go:246,684`. Trocar IP não troca o balde da conta; não restaurar limite por IP nessas rotas. |
| Teste de confusão de algoritmo sem `sid`, sem controle e sem caso challenge | **R** | `internal/auth/token_test.go:120–166` tem claims completos, HS256 aceito, HS384/HS512 recusados com `errors.Is(ErrInvalidToken)`, também para challenge. |
| 404 de sessão alheia sem comparar inexistente | **R** | `internal/httpapi/sessions_integration_test.go:287–304` compara status, envelope e corpo sem trace. |
| Ausência de contrato dos campos do `http.Server` | **R** | `internal/httpapi/server_test.go:19–29` afirma os quatro prazos e `MaxHeaderBytes`. |
| Falha silenciosa no rehash do login | **R** | `internal/httpapi/authhandlers.go:185–199` chama `logarFalhaRehash` ao calcular/regravar; reconcilia com #493. |
| Argon2 reservado antes do orçamento no banco | **D** | `internal/auth/user.go:199–225` mantém expressamente a ordem. A decisão vigente do #493 e `docs/superpowers/specs/2026-12-02-auth-ratelimit-411-design.md` não deve ser reaberta por esta triagem. |
| Enroll/Confirm prendem transação e pedem outra conexão ao pool | **R / premissa obsoleta** | `internal/auth/totp.go:87–121`: Enroll faz um `pool.Exec`, sem transação aberta, e consulta `IsEnabled` somente depois da conclusão do comando. `:190–207`: Confirm classifica pela própria `tx`. |
| `context.Canceled` como erro no log | **R quanto ao log** | `internal/httpapi/erros.go:21–29` usa Info quando o próprio pedido foi cancelado. O envelope interno continua sendo escrito; não confundir essa implementação com promessa de um novo status HTTP. |
| Relógio real na varredura dos limitadores | **R** | `internal/httpapi/middleware/ratelimit_internal_test.go:84,100,117,130,135`: `clock.NewFake` e `Advance`. |
| Balde em memória ignora mudança da regra | **R** | `internal/httpapi/middleware/ratelimit_compartilhado.go:178–193` valida intervalo/rajada e dá panic se o mesmo nome muda de regra. |
| Taxa extrema gera intervalo zero e limite infinito | **R** | `internal/httpapi/middleware/ratelimit_compartilhado.go:55–60` recusa `aCada == 0`. |
| `/readyz` público, ping por pedido e WARN por falha — (k) | **P na descrição factual; H no risco** | `internal/httpapi/routes.go:465–491,572–585`: público, ping com teto de 2 s e WARN por falha. Porém usa a cadeia da API e o limitador compartilhado de **120/min, rajada 30** (`:474–475`); não é ausência de limite. Restringir exposição ou reduzir logs exige contrato/medição e pode afetar prontidão. |
| `/ping` aceita qualquer string no balde e despeja LRU — (k) | **P na descrição factual; H no efeito** | `internal/httpapi/pinghandlers.go:105–131`: hash do token antes do handler, com limite por IP externo à camada por token. `internal/httpapi/middleware/ratelimit.go:232–244`: despejo LRU. Não reproduzida inundação capaz de devolver a rajada de um token; não há prova de exploração corrente. |

## Boot, endereços e configuração — (c), (e), (m), (r)

| Alegação | Estado | Evidência atual |
| --- | --- | --- |
| `CORS_ORIGIN` aceita `null`, path/query/fragmento/porta inválida | **R** | `internal/config/config.go:447–490`: URL HTTP(S), host válido, sem credenciais, path, query ou fragmento; porta estrita. Corresponde ao #494. |
| Healthcheck fixa 127.0.0.1 mesmo com host específico | **R** | `cmd/stillon/ops.go:72–90` preserva host concreto e converte somente endereços não especificados para loopback v4/v6. |
| Subcomando digitado errado inicia servidor/migrações | **R** | `cmd/stillon/main.go:74–77,117–132`: `lerRole` recusa `fs.NArg() > 0` antes de carregar config e chamar `run`. |
| Shutdown excedido vira erro, sem fechar conexões — (m)/(x) | **R** | `cmd/stillon/main.go:419–444` trata DeadlineExceeded, avisa e chama `srv.Close()`. |
| `HTTP_ADDR`/`METRICS_ADDR` aceitam porta aleatória ou inválida | **R** | `internal/config/config.go:405–443`: host/porta, faixa 1..65535, métricas em loopback/off. Não usar porta 0 como correção dos testes que passam por Load. |
| `PUBLIC_BASE_URL` aceita query/fragmento | **R** | `internal/config/config.go:533–547`: recusa a ocorrência de `?` ou `#`. |
| Argon2 usa NumCPU em vez de GOMAXPROCS | **R** | `internal/config/config.go:577–588`: `min(runtime.GOMAXPROCS(0), 4)`; caso explícito em `internal/config/argon2_test.go:49`. |
| LogValue omite contagens operacionais | **R** | `internal/config/config.go:903–916`: `trusted_proxies`, `argon2_max_concurrent`, `content_rules_per_host`; teste em `internal/config/fronteiras_test.go:190`. |
| README não documenta ROLE/HTTP_ADDR/LOG_LEVEL nem confere completude | **P** | Leituras em `internal/config/config.go:235,340` e método `nivelDeLog`; busca desses nomes no README não encontrou documentação das variáveis. Não localizei teste que compare o conjunto de variáveis lidas com o README; testes existentes de config/manifestos têm outros contratos. |
| Lista de boot omite condicionais de hospedagem/e-mail | **P localizada** | `README.md:316–318` resume apenas obrigatórias incondicionais. As regras existem em `README.md:75–80,211,389–392`. Melhor remeter a elas no resumo, sem exigir e-mail em todo boot. |

## Notificações — bloco “Canal apagado durante o envio”

| Subitem | Estado | Evidência atual |
| --- | --- | --- |
| Canal apagado gera erro de FK na saúde | **R** | `internal/notify/dispatcher.go:529–565`: atualiza notificação cercada antes da saúde; zero linhas vira `errLeasePerdido` (`:509–516`) e WARN (`:497–503`). Caso em `dispatcher_canal_apagado_test.go:12–52`. |
| Resend 409 ilegível vira rejeição permanente | **R** | `internal/notify/resend.go:132–147`: ilegível/desconhecido é transitório; somente `invalid_idempotent_request` é permanente. Casos em `senders_test.go:446–458`. |
| Redirect único troca POST por GET e vira envio falso | **R** | `internal/notify/notify.go:97–101`, `discord.go:131–139`, `resend.go:113–124`: cliente sem redirects, 3xx recusado. Testes `redirect_test.go:38,50`. O suposto vazamento por Referer já era refutado na própria issue; não promover a achado. |
| Mark/Retry/Close não conferem lease | **R** | `internal/storage/queries/notifications.sql:53–74` cerca por `status='pending'` e `xmin::text = lease_token`, não somente attempts. Teste `internal/notify/dispatcher_lease_test.go:14`. |
| Backoff sem jitter, inclusive avisos adiados | **R** | `internal/notify/dispatcher.go:317–324,459–460,519–524`: ±20% usado nos dois caminhos. Teste `dispatcher_jitter_test.go:16`. |
| Valor inteiro de panic vai ao log | **R** | `internal/notify/dispatcher.go:296–301` usa `observability.DescreverPanic`; teste `dispatcher_panic_test.go:16`. Stack permanece sem o valor arbitrário. |
| Drenagem sem teste do limite | **R** | `internal/notify/notify.go:152–154`, teste `drenar_test.go:42–65` usa corpo contado de 1 MiB e teto 64 KiB nos dois senders. |
| Timeout/5xx após POST Discord pode duplicar | **D** | `README.md:120–124` e `internal/notify/dispatcher.go:54–59`: entrega pelo menos uma vez; prioriza não perder alerta, Resend deduplica e Discord pode repetir. Não remover retry como ajuste incidental. |

## Sondador, certificado e páginas públicas — (n), (p)

| Alegação | Estado | Evidência atual |
| --- | --- | --- |
| Check atrasado regrava validade antiga do certificado | **R** | `internal/prober/scheduler.go:500–516` só guarda validade se `emOrdem`; regressão em `internal/prober/certificado_atrasado_test.go:11`. |
| Sondas sobrepostas não têm teste | **R quanto à lacuna** | `internal/prober/sondas_sobrepostas_test.go:23–70` força duas gravações concorrentes/fora de ordem e afirma incidente único, histerese e last_checked_at. `internal/targets/validate.go:188–198` recusa timeout **igual ou acima** de 90%, enquanto SQL usa jitter mínimo 0,9 (`internal/storage/queries/prober.sql:50–52`). A reprodução de uma sobreposição da rede por folga de execução continua distinta do teste da persistência. |
| observed_at futuro atrasa troca do certificado renovado | **R** | `internal/prober/certificado.go:161–183` normaliza a observação futura sem descartar o pior certificado; corresponde ao #495. |
| Exclusão entre OwnTargetIDs e INSERT vira 500 | **R** | `internal/storage/queries/statuspages.sql:42–51`: FOR KEY SHARE. Serviço usa a consulta em `internal/statuspage/service.go:219–245`; casos em `alvo_apagado_test.go:16,99`. |
| Apagar/pausar alvo não invalida cache público já quente | **P, contrato a decidir** | `internal/targets/service.go:262–273,590–604` não invalida cache; `internal/statuspage/public.go:43–46,89–119` guarda 30 s e HTTP usa `max-age=30` em `internal/httpapi/publicpage.go:46–48`. O teste de exclusão em `public_test.go:333–351` não aquece o cache antes de excluir. Não prometer remoção imediata em todas as réplicas sem desenho. |
| 404 de slug válido/rascunho não entra no cache | **D** | `internal/statuspage/public.go:104–107` só guarda sucesso. `public_test.go:355–358` explicita a intenção de publicação aparecer na hora. Cache negativo mudaria esse contrato; medir necessidade primeiro. |
| TestConcurrentPatches espera qualquer lock | **R** | `internal/statuspage/service_test.go:427–441` verifica `pg_blocking_pids(pid)` da transação específica. Polling com prazo continua presente, sem afirmar ordem por Sleep. |
| Comentário ainda cita proxy Fly | **P documental** | `internal/httpapi/publicpage.go:49–52`. Trocar por descrição genérica da cadeia de proxies confiáveis, conferindo o contrato atual, sem mudar comportamento. |
| Backup troca causa original pelo descarte e perde stderr | **R** | `internal/backup/backup.go:321–330` usa `errors.Join`; captura limitada/SQLSTATE/sanitização em `:529–569,574–639`; casos `backup_test.go:643,663,729`. Scripts de backup não foram auditados nesta frente. |

## Storage, retenção e desempenho — primeiro bloco, (q), (x)

| Alegação | Estado | Evidência atual |
| --- | --- | --- |
| Ordem do CTE idle pode causar deadlock | **H; comentário ainda P** | `internal/storage/queries/ratelimits.sql:14–40`: CTE continua não referenciado, SKIP LOCKED e limpeza oportunista. A issue registra refutação histórica, não nova reprodução. Falta explicitar o acoplamento de ordem; não reescrever a consulta nem declarar deadlock confirmado. |
| Retenção numa transação única sem lotes; contadores incluem rollback | **R** | `internal/storage/maintenance.go:198–254`: transação por lote, erros agregados entre tabelas, total só depois do commit. `internal/storage/queries/maintenance.sql:52–106` aplica LIMIT nos cinco DELETEs. |
| heartbeat_events(at) sem índice | **R** | `internal/storage/migrations/00037_heartbeat_events_at_idx.sql:9` cria o índice; consulta atual em `queries/maintenance.sql:86–91`. |
| incidents não têm retenção | **P factual; política pendente** | `internal/storage/maintenance.go:211–228` não inclui incidents. Isso não autoriza apagar histórico: decidir prazo, proteção de abertos e relação com rollups/notificações antes de implementar. |
| ip_rate_limits parado sem tráfego não é varrido pelo job | **P factual; efeito H** | Tabelas de retenção acima não o incluem; `queries/ratelimits.sql:14–27` só limpa no gasto do mesmo balde. Volume/crescimento e regra segura de expiração ainda precisam medição; há escopo/transação próprios do limitador. |
| Retenção sem advisory lock entre instâncias | **H quanto ao defeito** | `maintenance.go:234–245` não chama lock; consolidação tem `TryLockRollups` em `queries/maintenance.sql:33–37`. Ausência da trava é estática; custo/deadlock de duas retenções concorrentes não foi reproduzido aqui. |
| TrimHeartbeatEvents faz OFFSET 1000 a cada ping | **H de desempenho** | `queries/heartbeats.sql:54–63` permanece com OFFSET e índice `(heartbeat_id, id DESC)`. Medir antes de alterar. |
| OR de ClaimHeartbeatsToOpen atrapalha índice | **D** | `queries/heartbeats.sql:95–96` documenta medição em que UNION piorou; preservar a escolha até evidência nova. |
| Incidentes leem tudo antes do filtro/LIMIT | **H de plano físico** | `queries/incidents.sql:86–95` e `queries/statuspages.sql:144–151` têm WHERE/LIMIT; a forma SQL não comprova leitura de todas as linhas. Índices por alvo em `migrations/00005_incidents_notifications.sql:39`; executar EXPLAIN com volume representativo antes de propor índice/reescrita. |
| ConsolidateRollups sem índice iniciado em checked_at | **H de desempenho** | `queries/maintenance.sql:6–22` filtra tempo; índice declarado de checks começa por target_id (`migrations/00004_targets_checks.sql:73`). A tabela é particionada e a leitura é agregada: falta EXPLAIN/medição; não concluir que um índice extra melhora a carga. |

## Testes backend e dependências — blocos iniciais, (y), (aa), (x)

| Alegação | Estado | Evidência atual |
| --- | --- | --- |
| x/crypto aguardando v0.59.0 | **R quanto ao bump** | `go.mod:19` já fixa v0.59.0. Não executei govulncheck nem fiz nova avaliação de vulnerabilidades atuais. |
| cron/v3 sem release recente | **H / avaliação de dependência** | `go.mod:15` fixa v3.0.1; uso em `internal/heartbeat/schedule.go:7`. Data da última release e risco atual não foram verificados externamente; não trocar biblioteca incidentalmente. |
| Heartbeat E2E prova ausência por Sleep de 6 s | **R** | `cmd/stillon/heartbeat_e2e_test.go:141–155` confere métricas do papel API e ausência do avaliador antes da asserção de zero incidentes. Restam polls limitados para prontidão, não a antiga espera negativa. |
| Backup compara closed-stdout/remaining-session ao relógio | **R** | `internal/backup/backup_test.go:255–270` afirma causas, `errEncerramentoExcedido`, ExitError e sinal em vez dos antigos limites de tempo. |
| Asserções restante > 0 com prazo 50 ms | **H de fragilidade** | Permanecem em `internal/httpapi/prazo_requisicao_test.go:206–220` e `publicpage_prazo_test.go:18–35`. A própria issue registrava medição favorável; falha não foi reproduzida nesta tarefa. Não aumentar prazo sem diagnóstico. |
| probe_test / handshake polling preso ao relógio | **R** | `internal/prober/probe_test.go:107–125` usa synctest (Sleep é virtual). `handshake_preso_test.go:91–121,155–203` coordena fechamento e usa synctest para progresso das goroutines. |
| Confirm TOTP só confere /me, sem códigos/revogações; lock genérico | **R** | `internal/httpapi/totp_confirm_sessoes_integration_test.go:75–105,171–175`: dez recovery_codes, contagens/revoked_at por família, bloqueador específico por PID. |
| portaLivre fecha porta antes de usar | **D / preservar #495** | Mantido conscientemente porque Load recusa porta 0. Não converter a `127.0.0.1:0` incidentalmente. |
| Sessões usam Sleep/relógios de origens diferentes | **R** | `internal/httpapi/sessions_integration_test.go:210–254`: avanço do clock do Manager e janela no próprio Postgres para created_at/last_used_at. |
| Saturação exige exatamente 10 conexões | **R** | `internal/httpapi/deadline_integration_test.go:107` espera `blocked() < 10`, aceitando dez ou mais. |
| Reminder E2E margem de 1 min em relógio real | **H de fragilidade** | `cmd/stillon/reminder_e2e_test.go:31–32` ainda semeia `agora - 31min`; não há falha reproduzida nesta tarefa. Se investigado, semear bem antes do limite ou derivar do relógio de teste preservando fiação real do boot. |
| portao_checks mede latência por Sleep | **R na sincronização / D na medição real** | `internal/storage/portao_checks_test.go:245–278` usa ticker e sinais de gravações, sem os Sleeps antigos; `:271–273,295–302` mede latência real por finalidade explícita do ensaio (`:5–12`). Está fora do make test/CI por build tag portao. |

## Correções pequenas que ainda fazem sentido propor

Não encontrei 2–3 defeitos de execução pequenos e comprovados que justifiquem ignorar a etapa de desenho. Os três candidatos abaixo são locais, compatíveis entre si e predominantemente documentais; podem ter commits separados sem mudar decisões de produto:

1. **Configuração documentada de forma completa — (r).** Acrescentar referência clara a ROLE, HTTP_ADDR e LOG_LEVEL, respectivos padrões e precedência de `--role`; ligar o resumo de boot às exigências condicionais já existentes. Contrato: texto compatível com `Load` e sem promover variáveis opcionais a obrigatórias. Se aprovado teste de completude, extrair nomes do Go de forma estrutural e conferir a documentação; sabotar a remoção de uma entrada documentada para demonstrar detecção. Para simples ajuste de texto, não criar teste artificial.
2. **Explicar a dependência delicada do CTE — primeiro bloco.** Registrar que a CTE idle não participa do INSERT e que mudar essa dependência exige rever a ordem de locks/concorrência. Contrato: consulta e sqlc gerado idênticos em comportamento. Não transformar uma advertência em alegação de deadlock comprovado. Testes novos desnecessários se só comentário; gates locais continuam obrigatórios na implementação futura.
3. **Atualizar atribuições de proxy na documentação backend — (n)/(ab).** Remover o exemplo Fly em `publicpage.go:50` e esclarecer no `README.md:223` que a borda trata CF-Connecting-IP, enquanto `clientip.go` recebe o cabeçalho configurado/X-Forwarded-For. Contrato: não alterar cabeçalhos confiáveis nem controles de proxy; confrontar texto com a implementação e o Caddy atual em coordenação com a frente operacional. Sem teste que apenas repita a frase.

Para uma rodada com mudança de comportamento, o candidato mais delimitável é o cache público quente após apagar/pausar alvo; exige escolher explicitamente entre aceitar a janela atual ou invalidar, considerando réplicas e cache HTTP. Reprodução futura: aquecer `/p/{slug}`, mutar o alvo pela API, reler antes/depois de 30 s com clock controlado e distinguir cache do processo/HTTP. Essa reprodução e o desenho **não foram executados/aprovados aqui**.

## Verificação e preservação

- **Executado:** leitura de AGENTS/roteamento/limpeza, status/HEAD, buscas `rg`, leitura simbólica Serena e trechos numerados do código. Nenhum acesso à VPS, banco, segredo real ou alteração de produto.
- **Não executado:** build, vet, make test, Docker, sabotage, EXPLAIN, benchmarks, govulncheck, CI e validação em produção. Os resultados históricos dos comentários permanecem atribuídos aos PRs anteriores.
- **Artefato exclusivo:** este relatório. Não houve bootstrap, instalação, cache ou cópia de trabalho nova. Nada reconstruível foi criado para remoção. Relatório retido como evidência pelo coordenador; arquivos locais pré-existentes preservados. A preservação final deve ser conferida pelo coordenador junto ao estado integrado das demais frentes.
