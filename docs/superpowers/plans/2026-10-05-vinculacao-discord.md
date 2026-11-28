# Vinculação Discord: plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: `superpowers:subagent-driven-development` (escolhida) ou `superpowers:executing-plans`, tarefa por tarefa. Os passos usam caixas (`- [ ]`) para registrar o que foi comprovado.

**Objetivo:** vincular uma conta Discord à conta autenticada do StillOn e gerenciar o cargo Verificado só como identificação, sem restringir canais.

**Arquitetura:** OAuth Authorization Code com PKCE S256 no backend. O verifier vive só num cookie de ponte, e a tentativa guarda os hashes. Uma linha por DiscordID em `discord_links` é ao mesmo tempo o vínculo e o estado desejado. Um worker no papel API reconcilia apenas o cargo configurado. O vínculo é da **conta**, fora do modelo de projeto: RLS por `app.user_id`, e os papéis de projeto não se aplicam.

**Stack:** Go 1.26.11 e net/http, pgx/sqlc/PostgreSQL 17 e 18, React/TypeScript/TanStack Query/Zod, Vitest e Playwright. Nenhuma dependência nova, nem SDK do Discord.

**Spec:** [`docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md`](../specs/2026-10-05-vinculacao-discord-design.md). Onde as rulings abaixo divergem dela, valem as rulings. A Task 10 emenda a spec.

**Estado:** reescrito em 2026-11-28 contra `origin/main` `e6833286` (projetos com membros e papéis, cotas do titular, RLS por pertença, migrations até a 00054, exportação 6.4). D1, D2 e D3 continuam valendo. Nada foi implementado. A versão de 2026-11-07 está no histórico do git.

## Global Constraints

- Tudo em português do Brasil. Commits `tipo(escopo): descrição` (`feat(discord): …`, `docs(discord): …`). Rodar `sh deploy/ci/checar-nome.sh` antes de cada commit. `main` só por PR. `[skip ci]` só em mudança apenas de documentação.
- Teste novo só vale depois de visto falhar com a sabotagem da sua linha, ser restaurado e passar (RED, GREEN). Gates sem segredo real.
- Verificação: `go build ./... && go vet ./... && make test` (Docker, PG18 por padrão). PG17: `TEST_POSTGRES_IMAGE=postgres:17-alpine@sha256:b0f9560a2de083e2cc7382e75f808c7381a32852a7ec49117deedb300e552b24`. Web: `npm run typecheck && npm run lint && npm run build && npx vitest run`.
- Migrations só de expand, com `SET LOCAL lock_timeout = '5s';` no Up e no Down. Número: **o próximo livre na `origin/main` na hora do PR (provisório)**. Os PRs 5.2, 6.2 (00055) e 6.3 entram antes. Ao renumerar, rodar `make generate`. Nunca editar `internal/storage/db/*` à mão.
- Merge é deploy, e o binário anterior roda junto durante o release. Toda mudança tem de funcionar com ele: tabela nova sem leitor antigo, rota nova só usada pelo painel depois de estar no ar.
- Nenhum segredo no repositório. Client secret e token do bot ficam no Bitwarden (pasta "StillOn") e nas variáveis privadas do recurso do Coolify.
- OAuth: escopo `identify`. `state` e `code_verifier` com 32 bytes de `crypto/rand` cada, verifier base64url sem padding (43 caracteres), validade de 5 min, consumo único, `code_challenge_method=S256` sempre. Tokens do Discord não são persistidos.
- Cookie de ponte: `stillon_discord_oauth`, HttpOnly, SameSite=Lax, `Path=/api/v1/oauth/discord/callback`, `Max-Age=300`, `Secure` derivado de `PUBLIC_BASE_URL`. O cookie de refresh não muda.
- Cliente Discord: origem fixa `https://discord.com` (API `/api/v10`), sem seguir redirects, corpo de resposta até 64 KiB, 5 s por chamada.
- Worker: rodada a cada 10 s, lote de 25, prazo de 60 s por rodada, backoff `min(15 min, 10 s × 2^(n−1))`, pausa em 10 falhas, Retry-After com teto de 24 h, limpeza das tentativas com `expires_at < now − 24 h`.
- Sem `SELECT *` nem `RETURNING *` (`TestSqlcQueriesHaveNoStar`). Query de `discord_links` tem nome com prefixo `DiscordLink`, e a de `discord_oauth_attempts`, `DiscordAttempt`.
- O cargo nunca autoriza nada no produto: só `internal/discordlink` lê o estado do cargo.

## Review Focus

1. **Segunda aba ou segundo início.** O novo início invalida a tentativa anterior da família. O callback da primeira aba tem de virar `last_result=expired`, nunca 500 nem vínculo. Teste `TestSegundoInicioInvalidaOCallbackDoPrimeiro` (Task 4).
2. **Saiu do servidor depois do cargo confirmado.** Em **Verificar participação**, o estado tem de passar a `awaiting_member`, sem continuar mostrando "Cargo confirmado". Teste `TestMembroQueSaiuVoltaAAguardarParticipacao` (Task 6).
3. **Conta do cadastro público sem e-mail confirmado** tenta vincular: 403 `email_not_verified`, sem tentativa gravada. Teste `TestContaNaoConfirmadaNaoIniciaVinculo` (Task 5).
4. **Exclusão de conta (6.3) com vínculo vivo ou remoção pendente.** Tem de dar 409 `discord_link_active` antes de gastar senha e 2FA, e nunca 500 por FK. Testes `TestExcluirContaComVinculoDiscordDa409` e `TestExcluirContaMapeiaFKDoVinculo` (Task 7).
5. **429 do Discord com `retry_after` fracionário no corpo e cabeçalho ausente ou menor.** O prazo gravado tem de ser o maior dos dois, arredondado para cima, e nunca 0. Teste `TestRetryAfterUsaOMaiorEArredondaParaCima` (Task 2).

## Decisões

D1, D2 e D3 (dono, 2026-11-07) continuam valendo:

| | Escolha | No plano |
|---|---|---|
| D1 | PKCE S256, verifier no cookie de ponte | Um valor só: amarra o navegador e prova a troca. `browser_hash` é o SHA-256 do verifier, e o banco nunca guarda o verifier |
| D2 | Reconciliação por estado desejado, uma linha por DiscordID, sem lease nem compensação | A linha nasce `present`, vira `absent` e é apagada. Início recusado com qualquer linha existente. Rodadas serializadas por advisory lock de sessão |
| D3 | Build tag `e2e` para a ida e volta do OAuth | Origem constante no binário comum. Só o binário `-tags e2e` aceita loopback, e a imagem é conferida |

As decisões abaixo surgiram com a `main` nova. O dono delegou e mandou seguir a recomendação. Cada uma fica registrada como `Ruling:`.

**R1. Escopo do vínculo.**

| Opção | Custo |
|---|---|
| A. Conta (usuário) | Tabelas fora do modelo de projeto, com `InUserTx` e mais uma entrada em `chamadoresDeInUserTx` (`guarda_escopo_test.go`) |
| B. Projeto | Não faz sentido: a guild e o cargo são únicos e globais, e a mesma pessoa teria N vínculos |
| C. Conta, só para owner ou titular de algum projeto | Liga identidade a papel, e o membro convidado fica sem o cargo |

Recomendação: A. Ruling: **A.** RLS por `app.user_id`, sem `project_id`. Os papéis de projeto não entram, e um viewer também vincula. Sem cota: o `UNIQUE (user_id)` já limita a um vínculo por conta. Exportação em R4, exclusão em R3, suspensão em R7.

**R2. E-mail confirmado para iniciar.** A: o `POST …/authorize` passa pelo `criacao` (403 `email_not_verified`), e o `check` entra em `postsQueNaoCriam`, porque só reconfere um vínculo que já existe. B: sem trava. Recomendação: A. Com o cadastro aberto, a trava impede que uma conta descartável ganhe o cargo. Custo: um 403 a mais na tela. Ruling: **A.**

**R3. Exclusão de conta (6.3, `InAccountDeletionTx`).** A FK de `discord_links.user_id` é RESTRICT (spec).

| Opção | Custo |
|---|---|
| A. Recusar com 409 `discord_link_active` | Quem tem vínculo faz duas etapas (desvincular, esperar a remoção). Mexe no `exclusaohandlers.go` e no `exclusao.go` do 6.3 |
| B. A exclusão grava `desired=absent` e recusa até a remoção | Um pedido recusado que muda estado. Mesma espera |
| C. CASCADE | O cargo fica concedido sem linha para retirá-lo |

Recomendação: A, em duas camadas. O handler pergunta `LinkService.HasLink` antes de reservar a prova da família, para não gastar senha nem código de recuperação. `ExcluirConta` traduz o 23503 da constraint `discord_links_user_id_fkey` para `account.ErrVinculoDiscordAtivo`, que cobre a corrida. Ruling: **A.** Pré-requisito: o 6.3 está na `main` antes do sub-PR D.2.

**R4. Exportação (6.4).** A: chave de topo `discord`, objeto ou `null`, com `version` mantida em 1, porque a adição é compatível. B: `version` 2. C: deixar de fora (lacuna de LGPD, porque DiscordID e nome são dado pessoal). Recomendação: A. Custo: a lista exata de chaves de `TestExportacaoChavesDaVersao1` muda. Ruling: **A.** Campos: `discord_id`, `display_name`, `linked_at`, `role_confirmed_at`, `removal_pending`. Nada de `guild_id`, `role_id`, falha nem contador.

**R5. Variáveis em produção.** O `TestManifestoNoArBateComOComposeProvado` compara `deploy/coolify/app.json` com `deploy/vps/compose.prod.yaml`, e `variaveisDoRecurso` exige que todo nome do `app.json` já esteja cadastrado no recurso.

| Opção | Custo |
|---|---|
| A. Precedente do cadastro: as seis vão já em `compose.prod.yaml` e `env.exemplo`, com `:-`. O `app.json` só as ganha na ativação (Task 10), e até lá ficam seis entradas em `diferencasAceitas` | Um sub-PR pequeno de ativação |
| B. Só no `app.json`, com `:-` (plano de 07/11) | Reprova os dois testes |
| C. Nos dois agora | Viola a regra de `variaveisDoRecurso` antes de o dono cadastrar |

Recomendação: A. Ruling: **A.** Ganho: com o `app.json` sem as variáveis, o dono cadastra as seis no Coolify quando quiser, sem risco de configuração parcial derrubar o boot.

**R6. Limites de taxa.** A: baldes compartilhados no banco: `baldeUsuario(BaldeUsuario{Nome: "discord", ACada: 10 * time.Second, Rajada: 3})` para authorize e check, e `RateLimitIPCompartilhado(…BaldeIP{Nome: "discord_callback", PorMinuto: 20, Rajada: 10}…)` no callback. B: em memória, como em 07/11. Recomendação: A, porque é o padrão atual das rotas que custam chamada externa, e as réplicas somam. Custo: uma escrita por pedido, em rotas de baixo volume. Ruling: **A.**

**R7. Suspensão (5.6).** A: a suspensão não mexe no vínculo, e o worker não lê `users`. B: o worker retira o cargo de contas suspensas. Recomendação: A, porque o cargo não autoriza nada e a suspensão já revoga as sessões. Custo: o suspenso mantém o cargo até um administrador do servidor retirá-lo. Ruling: **A.** Um callback depois da suspensão falha por família morta (teste na Task 4).

**R8. Caminhos da API.** A: `GET` e `DELETE /api/v1/me/discord`, `POST /api/v1/me/discord/authorize` e `POST /api/v1/me/discord/check`, como `/me` e `/me/export`. B: `/api/v1/account/discord`, da spec, sem nenhum `/account` na API. O callback continua `GET /api/v1/oauth/discord/callback`. Recomendação: A. Custo: emendar a spec. Ruling: **A.**

**R9. Escopo do callback.** Com a RLS de `sessions`, `FamilyIsLive` não enxerga nada num escopo só de hashes: o plano de 07/11 conferia a família onde ela é invisível. A: `storage.InDiscordCallbackTx` liga as GUCs dos dois hashes, acha o dono pela política `FOR SELECT` do callback e, na mesma transação, liga `app.user_id` desse dono (o `scope.go` já pode) antes de chamar `fn`. B: reserva no escopo dos hashes, com políticas de SELECT e UPDATE, e família só na segunda transação. Recomendação: A. Custo: depois da prova dupla, a transação vê os dados do próprio dono. Ganho: uma política a menos, e a ordem de travas da spec (sessões antes da tentativa) dentro de uma transação. Ruling: **A.**

**R10. Divisão.** A: quatro sub-PRs (tabela abaixo), cada um publicando com a função desligada. B: um PR só (07/11). Recomendação: A, porque são blocos revisáveis e cada merge é um deploy inofensivo. Custo: quatro rodadas de CI (~2 h de Actions) em vez de uma. Ruling: **A.**

## Sub-PRs e ordem

| Sub-PR | Tasks | Migration | Pré-requisito |
|---|---|---|---|
| D.1 Persistência, cliente e configuração | 1, 2, 3 | sim (número provisório) | — |
| D.2 Serviço, rotas, worker, exportação e exclusão | 4, 5, 6, 7 | — | D.1 e 6.3 na `main` |
| D.3 Painel e E2E | 8, 9 | — | D.2 **no ar** (o painel novo não pode chamar rota que o binário anterior não tem) |
| D.4 Ativação | 10 | — | D.3 no ar e pré-requisitos do dono |

Antes do merge de D.1: `ls internal/storage/migrations | tail -1` na `origin/main`; se o número já foi usado, renumerar, `make generate` e rodar a suíte de novo. Merge é deploy: conferir o run do `Coolify release` do SHA (`gh run list --workflow coolify.yml`) antes de dizer que algo está no ar.

O que o dono faz antes de D.4 (nenhuma task depende disto para ficar pronta):

| O quê | Onde |
|---|---|
| Aplicativo no portal do Discord com dois redirects exatos: `https://stillon.tech/api/v1/oauth/discord/callback` e `http://127.0.0.1:<porta fixa>/callback` (só para a prova do PKCE, removido depois). Conferir ao cadastrar que o portal aceita `http` em loopback | portal do Discord |
| Servidor, cargo Verificado e URL de convite | Discord |
| Bot convidado só com Gerenciar cargos, com cargo acima de Verificado e sem Administrador | Discord |
| Client secret e token do bot. A entrada no Bitwarden nasce **antes** de gerar | Bitwarden "StillOn", depois as variáveis do recurso no Coolify |
| Conta Discord de teste | Discord |

## Modelo de ameaças (STRIDE)

| Ameaça | Mitigação | Teste (Task) |
|---|---|---|
| Callback de outro navegador ou forçado na vítima | SHA-256 do cookie igual ao `browser_hash`; família viva | `TestCallbackOutroNavegadorRejeitado` (4) |
| Code interceptado | PKCE: o cliente sempre envia o verifier da tentativa | `TestTrocaEnviaOVerifierDaTentativa` (2); recusa real (10) |
| Provedor falso em produção (D3) | Origem em `//go:build !e2e`; `checar-imagem.sh` procura `STILLON_E2E_DISCORD_ORIGEM` no binário | `TestOrigemDoBinarioComumEFixa` (2) |
| `state` adulterado; replay; dois callbacks | Só vale pelo hash; `UPDATE` condicional de consumo único | `TestCallbackStateAdulterado`, `TestCallbacksConcorrentesTrocamUmCode` (4) |
| Desvínculo durante PUT em voo | Gravação condicional ao `desired` lido | `TestDesvinculoDuranteConcessaoTerminaSemCargo` (6) |
| Resposta hostil: Retry-After absurdo, nome com controle, HTML no nome | Teto de 24 h; normalização antes do `CHECK`; o painel renderiza como texto | `TestRetryAfterAbsurdoFicaNoTeto` (2), `TestNomeDeExibicaoHostilENormalizado` (2), `TestNomeDeExibicaoRenderizaComoTexto` (8) |
| Sem rastro | `InsertAuditEntry` na mesma transação; worker com IP nulo | `TestVinculoGravaAuditoriaNaMesmaTransacao` (4), `TestCargoConfirmadoGravaAuditoria` (6) |
| Vazamento de code, state, verifier ou de outra conta | 303 fixo sem query; nada de query ou cookie em log; `ErrIdentityInUse` vira `failed` | `TestCallbackNaoVazaCanario` (5), `TestIdentidadeEmUsoNaoRevelaOutraConta` (4) |
| Segredo em log ou erro de boot | `Config.LogValue` redige; o erro de configuração parcial só nomeia variáveis | `TestLogValueRedigeCadaCampoSensivel` (3), `TestConfigDiscordParcialSemValoresNoErro` (3) |
| Vínculo de outro usuário | FORCE RLS por `app.user_id`; rotas sem id no caminho | `TestRLSVinculoAlheioInvisivel` (1), `TestDiscordDeOutroUsuarioNaoEhVisivelNemAlteravel` (6) |
| Escopo de serviço trocando o dono ou a identidade | Gatilho de imutabilidade em `discord_links` | `TestVinculoNaoTrocaDonoNemIdentidade` (1) |
| Abuso de início, check e callback; 429 do Discord | Baldes de R6; backoff e Retry-After; o 429 encerra a rodada | `TestInicioECheckDividemOBalde` (5), callback em `rotasLimitadas` (5), `TestNextAttempt*` (6) |
| Cargo usado para autorizar; bot com poder demais | Só `discordlink` lê cargo (teste AST); bot só com Gerenciar cargos | `TestSoODiscordlinkLeOEstadoDoCargo` (6); conferência manual (10) |
| Worker lendo ou criando dado | Políticas próprias: lê, atualiza e apaga vínculos; lê e apaga tentativas; sem INSERT | `TestEscopoDoWorkerSoAlcancaDiscordLinks` (1) |

## Contratos compartilhados

Cada tipo tem uma task dona. Quem consome lê o bloco Interfaces da dona.

```go
// internal/discordapi/types.go (Task 2)
type Identity struct{ ID, DisplayName string }
type Member struct{ Exists, Pending bool; Roles []string }
type FailureKind string // rate_limited, unauthorized, forbidden, not_found (10007), config (10004, 10011), server, timeout, invalid_response
type Failure struct{ Kind FailureKind; RetryAfter time.Duration }
func (e *Failure) Error() string // "discord: " + Kind, e nada mais

// internal/discordlink/invite.go (Task 3)
type InviteURL struct{ raw string } // só nasce de ParseInviteURL
func (u InviteURL) String() string
func ParseInviteURL(raw string) (InviteURL, error)

// internal/discordlink/types.go (Task 4)
type API interface {
    IdentityFromCode(ctx context.Context, code, verifier, redirectURL string) (discordapi.Identity, error)
    Member(ctx context.Context, guildID, userID string) (discordapi.Member, error)
    AddRole(ctx context.Context, guildID, userID, roleID string) error
    RemoveRole(ctx context.Context, guildID, userID, roleID string) error
}
type Principal struct{ UserID, FamilyID uuid.UUID; Meta auth.Meta }
type State string     // unavailable, unlinked, awaiting_member, awaiting_screening, role_pending, confirmed, removal_pending, paused
type LastResult string // "", cancelled, expired, failed, linked
type Status struct {
    Enabled bool; State State; DisplayName string; LastResult LastResult
    ConfirmedAt, RetryAt *time.Time; InviteURL string
}
type Start struct{ AuthorizationURL, Verifier string; ExpiresAt time.Time }
type Callback struct{ State, Verifier, Code, ProviderError string; Meta auth.Meta }
type Options struct{ Enabled bool; ClientID, GuildID, RoleID, RedirectURL string; InviteURL InviteURL }
var ErrSessionGone, ErrInvalidAttempt, ErrIdentityInUse, ErrUnavailable, ErrAlreadyLinked error
```

`State` vem da linha, nesta ordem: sem linha, `unlinked`; `paused_at` preenchido, `paused`; `desired=absent`, `removal_pending`; senão `observed`, com `unknown` lido como `role_pending`. `LastResult` vem da tentativa mais recente da pessoa: `result` gravado; consumida sem `result`, `failed`; vencida sem consumo, `expired`. Com `Enabled=false`, `Get` devolve `{Enabled: false, State: unavailable}` sem ler o banco, e `Begin`, `Complete`, `Check` e `Unlink` devolvem `ErrUnavailable` antes de tocar no banco ou em `api`, que pode ser nil.

JSON (`snake_case`, chaves sempre presentes, datas RFC 3339 UTC; DTOs no handler, Task 5):

| DTO | Chaves |
|---|---|
| `discordStatusResponse` | `enabled` bool, `state`, `display_name` (`""`), `last_result` (`""`), `confirmed_at` (null), `retry_at` (null), `invite_url` (`""` desligada) |
| `discordStartResponse` | `authorization_url`, `expires_at`. O verifier sai só no cookie |

---

## Sub-PR D.1: persistência, cliente e configuração

### Task 1: Migration, queries e escopos

**Files:**
- Create: `internal/storage/migrations/NNNNN_vinculacao_discord.sql` (NNNNN provisório, ver Global Constraints).
- Create: `internal/storage/queries/discord_links.sql`; gerar `internal/storage/db/discord_links.sql.go` com `make generate`.
- Modify: `internal/storage/scope.go`.
- Modify: `internal/storage/guarda_escopo_test.go` (entrada `"internal/discordlink/store.go": "vínculo Discord da própria conta (conta, não projeto)"` em `chamadoresDeInUserTx`).
- Create: `internal/discordlink/store.go`, `internal/storage/discord_rls_test.go`, `internal/discordlink/store_test.go`.

**Interfaces:**
- Produces (storage):
  - `func InDiscordCallbackTx(ctx context.Context, b Beginner, stateHash, browserHash []byte, fn func(q *db.Queries, owner uuid.UUID) error) error`. `ErrNoToken` se algum hash não tiver 32 bytes. Liga `app.discord_state_hash` e `app.discord_browser_hash` (hex), roda `DiscordAttemptOwnerByHashes`, devolve `ErrNoAttempt` (novo, em `scope.go`) sem linha, liga `ScopeToUser(owner)` e chama `fn`.
  - `func InDiscordWorkerTx(ctx context.Context, b Beginner, fn func(*db.Queries) error) error`, com `app.scope = 'discord_worker'`.
- Produces (`discordlink`, sem exportar; todo uso de escopo do pacote fica neste arquivo):
  - `type store struct{ pool *pgxpool.Pool }`
  - `criarTentativa(ctx, p Principal, stateHash, browserHash []byte, expiresAt, now time.Time) error`: `InUserTx`; `LockUserSessions`, `FamilyIsLive` (`ErrSessionGone`), `DiscordLinkByUser` existente (`ErrAlreadyLinked`), cancela as abertas da família (`result='cancelled'`) e insere.
  - `reservarTentativa(ctx, stateHash, browserHash []byte, now time.Time) (tentativa, error)`: `InDiscordCallbackTx`; `LockUserSessions(owner)`, o `UPDATE` de reserva e `FamilyIsLive`. `ErrNoAttempt` ou zero linhas viram `ErrInvalidAttempt`, e família morta, `ErrSessionGone`.
  - `cancelarTentativa(ctx, stateHash, browserHash []byte, now time.Time) error`: mesma prova; consome com `result='cancelled'`.
  - `gravarVinculo(ctx, t tentativa, discordID, displayName, guildID, roleID string, ipHash []byte, now time.Time) error`: `InUserTx(t.UserID)`; `LockUserSessions`, `FamilyIsLive` (`ErrSessionGone`), `INSERT … ON CONFLICT DO NOTHING` (zero linhas: `ErrIdentityInUse`), `result='linked'` e `InsertAuditEntry` (`discord.linked`, entidade `discord_link`), tudo na mesma transação.
  - `linhaDoUsuario(ctx, userID uuid.UUID) (linha, bool, error)` e `ultimoResultado(ctx, userID uuid.UUID, now time.Time) (LastResult, error)`.
  - `tentativa{ID, UserID, FamilyID uuid.UUID; ExpiresAt time.Time}`; `linha` com os campos da tabela.

- [ ] **Passo 1: testes que falham** (PostgreSQL real, fixture `testdb`, sempre relendo o dado depois do commit ou rollback)

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestRLSVinculoAlheioInvisivel` | no escopo de B, `SELECT` e `UPDATE` da linha de A afetam 0 linhas, nas duas tabelas | política do dono sem filtro de `user_id` |
| `TestDonoNaoApagaVinculo` | `DELETE` do dono em `discord_links` afeta 0 linhas; o worker apaga | política do dono `FOR ALL` |
| `TestDiscordIDUnicoEntreDonos` | o segundo dono com o mesmo DiscordID recebe `ErrIdentityInUse`, e a linha de A fica intacta (o `DO NOTHING` vale com a linha alheia invisível) | tirar o `UNIQUE (discord_id)` |
| `TestUmVinculoPorConta` | segundo DiscordID para o mesmo dono: `ErrIdentityInUse` | tirar o `UNIQUE (user_id)` |
| `TestReservaConsomeUmaVez` | duas reservas da mesma prova: uma passa e a outra dá `ErrInvalidAttempt`; tentativa vencida também | tirar `consumed_at IS NULL` do `UPDATE` |
| `TestReservaComFamiliaMortaFalha` | família revogada: `ErrSessionGone` e tentativa intacta (rollback) | não chamar `FamilyIsLive` |
| `TestEscopoDoCallbackSoAchaPelaProvaDupla` | só o state certo, ou só o browser certo: `ErrInvalidAttempt` | política do callback só por `state_hash` |
| `TestEscopoDoWorkerSoAlcancaDiscordLinks` | o worker não faz INSERT em nenhuma das tabelas nem UPDATE de tentativa (42501 ou 0 linhas); o `DELETE` das vencidas devolve o número de linhas apagadas e preserva as vivas | tirar a política `FOR SELECT` do worker em tentativas (o `DELETE` passa a apagar 0 linhas) |
| `TestVinculoNaoTrocaDonoNemIdentidade` | `UPDATE` de `user_id`, `discord_id`, `guild_id` ou `role_id`, no escopo do dono e no do worker: 42501, linha igual | sem o gatilho |
| `TestScopeDiscordSobreviveAoReusoDaConexao` | numa `*pgxpool.Conn` reusada, as GUCs do callback e do worker não vazam para a transação seguinte | `set_config(…, false)` |
| `TestRollbackNaoDeixaVinculoNemAuditoria` | erro injetado depois do `INSERT`: nem linha nem `audit_log` | auditoria fora da transação |

- [ ] **Passo 2:** `go test ./internal/storage/ ./internal/discordlink/ -run 'RLSVinculo|DonoNaoApaga|DiscordID|UmVinculo|Reserva|EscopoDo|VinculoNaoTroca|ScopeDiscord|RollbackNaoDeixa' -count=1`. Esperado: FAIL (não compila).

- [ ] **Passo 3: migration.** Regras:
  - `discord_oauth_attempts`: `id uuid PK`; `user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE`, com índice; `family_id uuid NOT NULL`; `state_hash bytea NOT NULL UNIQUE CHECK (octet_length(state_hash) = 32)`; `browser_hash bytea NOT NULL CHECK (octet_length(browser_hash) = 32)`; `expires_at`, `created_at timestamptz NOT NULL`; `consumed_at timestamptz` (nulo até o consumo); `result text CHECK (result IN ('cancelled','linked'))`.
  - `discord_links`: `id uuid PK` (UUIDv7, o `entity_id` da auditoria); `discord_id text NOT NULL UNIQUE`; `user_id uuid NOT NULL UNIQUE`, com `CONSTRAINT discord_links_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT` (o nome é contrato da Task 7); `display_name text NOT NULL CHECK (char_length(display_name) <= 100 AND display_name !~ '[[:cntrl:]]')`; `guild_id`, `role_id text NOT NULL`; snowflakes (`discord_id`, `guild_id`, `role_id`) com `CHECK (… ~ '^[1-9][0-9]{16,19}$')`; `desired text NOT NULL CHECK (desired IN ('present','absent'))`; `observed text NOT NULL DEFAULT 'unknown' CHECK (observed IN ('unknown','awaiting_member','awaiting_screening','present'))`; `confirmed_at`, `next_attempt_at`, `last_failure text`, `paused_at` (anuláveis de propósito); `attempts int NOT NULL DEFAULT 0 CHECK (attempts >= 0)`; `created_at`, `updated_at timestamptz NOT NULL`. Sem índice de fila: só com query medida.
  - Gatilho `guard_discord_links_imutavel()`, no padrão de `guard_projects_imutavel` (00048): `BEFORE UPDATE`, 42501 se `user_id`, `discord_id`, `guild_id`, `role_id` ou `created_at` mudarem.
  - ENABLE e FORCE RLS nas duas tabelas. Políticas por comando (o padrão desde a 00034), com `NULLIF(current_setting(…, true), '')`:
    - dono (`user_id = app.user_id`): `discord_links` SELECT, INSERT e UPDATE; `discord_oauth_attempts` SELECT, INSERT e UPDATE. O dono não tem DELETE;
    - callback: `discord_oauth_attempts` só `FOR SELECT`, com `state_hash` e `browser_hash` iguais a `decode(NULLIF(current_setting('app.discord_state_hash', true), ''), 'hex')` e ao equivalente do browser;
    - worker (`app.scope = 'discord_worker'`): `discord_links` SELECT, UPDATE e DELETE; `discord_oauth_attempts` SELECT e DELETE. Com FORCE RLS, `UPDATE`, `DELETE … WHERE` e `RETURNING` leem pela política de SELECT, e sem ela apagam 0 linhas em silêncio.
  - Down: `DROP TABLE` das duas e da função do gatilho.

- [ ] **Passo 4: queries e escopos.** As queries: `DiscordAttemptInsert`, `DiscordAttemptCancelOpenForFamily`, `DiscordAttemptCancelOpenForUser`, `DiscordAttemptOwnerByHashes` (sem trava, como `SessionUserByHash`), `DiscordAttemptReserve`, `DiscordAttemptCancelByProof`, `DiscordAttemptMarkLinked`, `DiscordAttemptLatestForUser`, `DiscordLinkInsert` (`:execrows`, `ON CONFLICT DO NOTHING` sem alvo, porque `DO UPDATE` sob RLS vira erro de política com a linha alheia) e `DiscordLinkByUser`. A reserva:

```sql
-- name: DiscordAttemptReserve :one
UPDATE discord_oauth_attempts SET consumed_at = sqlc.arg(now)
 WHERE state_hash = sqlc.arg(state_hash) AND browser_hash = sqlc.arg(browser_hash)
   AND user_id = sqlc.arg(owner) AND consumed_at IS NULL AND expires_at > sqlc.arg(now)
RETURNING id, user_id, family_id, expires_at;
```

  Implementar os dois escopos e o `store`. Auditoria só por `InsertAuditEntry` (`users.sql`), sem query de auditoria nova.

- [ ] **Passo 5:** o comando do Passo 2 passa, e também `go test ./internal/storage/ -run 'Guarda|RLSCobertura|Sqlc' -count=1`. Aplicar cada sabotagem da tabela, ver o teste dela falhar e restaurar.

- [ ] **Passo 6:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): persistir vínculos e tentativas isoladas`.

### Task 2: Cliente Discord e gate da imagem

**Files:**
- Create: `internal/discordapi/types.go`, `client.go`, `client_test.go`, `origem_producao.go` (`//go:build !e2e`), `origem_e2e.go` (`//go:build e2e`).
- Modify: `deploy/ci/checar-imagem.sh` (passo 4, logo depois do `grep` que prova o painel no binário extraído).

**Interfaces:**
- Produces: os tipos de `discordapi` (Contratos) e `func NewClient(clientID string, clientSecret, botToken crypto.Secret) *HTTPClient`, que satisfaz `discordlink.API`. Construtor sem exportar, para os testes do pacote: `newClient(clientID string, clientSecret, botToken crypto.Secret, origem string, hc *http.Client) *HTTPClient`.

- [ ] **Passo 1: testes que falham.** O `httptest.Server` exige método, caminho, autenticação e corpo. Recusa bearer de usuário em operação de bot e segredo em query.

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestTrocaEnviaOVerifierDaTentativa` | `POST /api/v10/oauth2/token` form-urlencoded, Basic, com `grant_type=authorization_code`, `code`, `redirect_uri` e `code_verifier`; o S256 do verifier recebido bate com o challenge | omitir `code_verifier` |
| `TestIdentidadeDescartaTokens` | depois de `/users/@me`, devolve `Identity` com ID canônico; ID não canônico vira `FailureInvalidResponse` | aceitar ID numérico |
| `TestNomeDeExibicaoHostilENormalizado` | `global_name` com controle ou com mais de 100 caracteres vira texto sem controle e com até 100; vazio usa o `username` | não normalizar |
| `TestCargoUnicoSemSubstituirArray` | `AddRole`/`RemoveRole` fazem PUT/DELETE em `/guilds/{g}/members/{u}/roles/{r}`, com `Authorization: Bot …`; nunca PATCH do membro | PATCH com array |
| `Test404DistinguidoPeloCodigo` (por endpoint: membro, PUT, DELETE) | `10007`: `Member{Exists: false}` na leitura e `FailureNotFound` no PUT/DELETE; `10004`/`10011`: `FailureConfig`; outro código ou sem JSON: `FailureInvalidResponse` | tratar todo 404 como membro ausente |
| `TestFalhasCategorizadas` | 401, 403, 5xx, JSON inválido, corpo acima de 64 KiB, timeout depois do efeito e redirect, cada um na sua `FailureKind`; `Error()` sem corpo, token, code, verifier, URL nem header | incluir o corpo no erro |
| `TestRetryAfterUsaOMaiorEArredondaParaCima` | 429 com corpo `{"retry_after": 1.234}` e cabeçalho ausente dá 2 s; cabeçalho `5` com corpo `1.2` dá 5 s; os dois ausentes, 0 | ler só o cabeçalho |
| `TestRetryAfterAbsurdoFicaNoTeto` | `retry_after` de 10⁹ dá 24 h | sem teto |
| `TestOrigemDoBinarioComumEFixa` | `origemDiscord()` é `https://discord.com` | — (constante) |

- [ ] **Passo 2:** `go test ./internal/discordapi/ -count=1` e `go vet -tags e2e ./internal/discordapi/...`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. `origem_e2e.go` lê `STILLON_E2E_DISCORD_ORIGEM` e encerra o processo se ela não for `http://127.0.0.1:<porta>`. No `checar-imagem.sh`: `grep -aq STILLON_E2E_DISCORD_ORIGEM "$tmp/stillon" && falhar "o binário da imagem contém a origem do E2E (-tags e2e)"`. O `Dockerfile` não muda.
- [ ] **Passo 4:** os comandos do Passo 2 passam. Sabotar cada linha e, para o gate, compilar localmente com `-tags e2e` e rodar o `grep` do script sobre esse binário: ele tem de acusar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): cliente OAuth e de cargos com origem fixa`.

### Task 3: Configuração, convite e manifestos

**Files:**
- Modify: `internal/config/config.go` (campos, `Load`, `DiscordEnabled`, `LogValue`), `config_test.go`, `fronteiras_test.go`, `compose_test.go`, `manifestos_coolify_test.go`.
- Modify: `deploy/vps/compose.prod.yaml` e `deploy/vps/env.exemplo` (as seis, vazias), `compose.yaml` e `.env.example` na raiz (as seis e `DISCORD_ALLOW_INSECURE_LOOPBACK`).
- Create: `internal/discordlink/invite.go`, `invite_test.go`.

**Interfaces:**
- Produces: campos `DiscordOAuthClientID`, `DiscordOAuthClientSecret`, `DiscordBotToken`, `DiscordGuildID`, `DiscordVerifiedRoleID`, `DiscordInviteURL string` e `DiscordAllowInsecureLoopback bool`; `func (c *Config) DiscordEnabled() bool` (as seis definidas); `ParseInviteURL` e `InviteURL` (Contratos). `internal/config` continua importando só a biblioteca padrão.

- [ ] **Passo 1: testes que falham**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestConfigDiscordParcialSemValoresNoErro` | uma a cinco das seis: erro de boot que nomeia as variáveis e não contém nenhum valor (canário) | aceitar parcial |
| `TestConfigDiscordLoopbackRecusaHTTPSEHostRemoto` | com a flag: https, http remoto e IP remoto recusados; http em `localhost` e `127.0.0.1` aceitos | `hostLocal` → `true` |
| `TestConfigDiscordLigadoExigeHTTPSOuLoopbackExplicito` | ligada sem a flag: http remoto, http local e `PUBLIC_BASE_URL` vazia recusados; https aceito | remover a checagem |
| `TestLogValueRedigeCadaCampoSensivel` (estender) | canário no client secret e no token do bot não aparece; os dois saem `[REDACTED]` | registrar o campo |
| `TestComposeProdDiscordVaziaPorPadrao` | as seis em `compose.prod.yaml` como `${NOME:-}` e em `env.exemplo` vazias; nenhuma das duas tem a variável de loopback | tirar o `:-` |
| `TestManifestoNoArBateComOComposeProvado` (existente) | verde com seis entradas em `diferencasAceitas` (`provado: "${NOME:-}"`, `noAr: campoAusente`, `motivoDiscord`) | tirar uma entrada |
| `TestParseInviteURL` (tabela) | aceita `https://discord.gg/<código>` e `https://discord.com/invite/<código>` e normaliza o host para minúsculas; recusa os 12 negativos de 07/11 (sem TLS, host parecido, credencial, query, porta, fragmento, `discord.com` sem `/invite/`, sem código, `/invite/` sem código, host com ponto final, IDN e punycode) | remover cada validação, uma de cada vez |

- [ ] **Passo 2:** `go test ./internal/config/ ./internal/discordlink/ -run 'Discord|LogValue|Manifesto|ParseInvite' -count=1`. Esperado: FAIL.
- [ ] **Passo 3:** implementar no padrão do par `RESEND_API_KEY`/`EMAIL_FROM` e de `hostLocal`/`EhHTTPS`. Segredos como `string`, como `ResendAPIKey`: o `main` aplica `crypto.Secret(…)` ao montar o cliente (Task 5). `motivoDiscord = "a vinculação Discord fica desligada no ar até a ativação: o app.json só repassa as variáveis depois de cadastradas no recurso do Coolify (Task 10)"`.
- [ ] **Passo 4:** o comando do Passo 2 passa, e também `go test ./internal/config/ -count=1`. Sabotar e restaurar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): configuração desligada por padrão e convite validado`.

## Sub-PR D.2: serviço, rotas, worker, exportação e exclusão

### Task 4: LinkService

**Files:**
- Create: `internal/discordlink/types.go`, `service.go`, `service_test.go`.

**Interfaces:**
- Consumes: `store` (Task 1), `API` e `discordapi.Identity` (Task 2), `InviteURL` (Task 3).
- Produces: `func NewService(pool *pgxpool.Pool, opts Options, api API, clk clock.Clock, ipKey []byte) *LinkService`, que entra em panic com `ipKey` menor que 32 bytes, como `auth.NewManager`. Métodos de `*LinkService`:
  - `Get(ctx, Principal) (Status, error)`;
  - `Begin(ctx, Principal) (Start, error)`;
  - `Complete(ctx, Callback) error`;
  - `Check(ctx, Principal) (Status, error)`;
  - `Unlink(ctx, Principal) (Status, error)`;
  - `HasLink(ctx, userID uuid.UUID) (bool, error)`, que lê o banco mesmo com a função desligada (usado na Task 7).

  O IP da auditoria é `crypto.HashIP(ipKey, meta.IP)`.

- [ ] **Passo 1: testes que falham** (banco real e uma `API` falsa que conta chamadas e aceita barreira)

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestNewServiceRecusaChaveCurta` | panic com `nil` e com 31 bytes; 32 bytes aceita | tirar a checagem |
| `TestBeginMontaURLComPKCE` | `net/url` com `response_type=code`, `client_id`, `scope=identify`, `redirect_uri` fixo, `state`, `code_challenge` = base64url(SHA-256(verifier)) e `code_challenge_method=S256`; state e verifier de 43 caracteres e diferentes | reusar o state como verifier |
| `TestBeginComVinculoDa409` | linha em qualquer estado: `ErrAlreadyLinked` | não consultar a linha |
| `TestSegundoInicioInvalidaOCallbackDoPrimeiro` | `Complete` da primeira tentativa: `ErrInvalidAttempt`, nenhuma troca, e `Get` mostra `last_result=expired` ou `failed`, nunca `linked` | não cancelar as abertas da família |
| `TestCallbackOutroNavegadorRejeitado` | verifier de outra tentativa: `ErrInvalidAttempt`, zero trocas | comparar só o state |
| `TestCallbackStateAdulterado` | state alterado: `ErrInvalidAttempt`, a tentativa continua aberta | — |
| `TestCallbacksConcorrentesTrocamUmCode` | dois `Complete` simultâneos com a mesma prova: exatamente 1 troca e 1 vínculo | reserva sem `consumed_at IS NULL` |
| `TestRevogacaoDuranteATrocaNaoVincula` | barreira na troca, família revogada no banco e barreira solta: `ErrSessionGone`, sem vínculo. O refresh legítimo da mesma família passa | não reconferir a família na segunda transação |
| `TestCallbackDepoisDaSuspensaoNaoVincula` | `user suspend` entre o início e o callback: `ErrSessionGone`, sem troca | — (prova a R7) |
| `TestCancelamentoNoProvedor` | `ProviderError` com prova válida: consumida com `cancelled`, sem troca | trocar mesmo com erro |
| `TestIdentidadeEmUsoNaoRevelaOutraConta` | B com o DiscordID de A: `Complete` devolve `ErrIdentityInUse`, `Get` de B mostra `failed` sem dado de A, e a linha de A fica igual | `ON CONFLICT DO UPDATE` |
| `TestVinculoGravaAuditoriaNaMesmaTransacao` | `discord.linked` com `entity_id` igual ao id da linha e `ip_hash` igual a `HashIP` do IP da requisição, não nulo | `ip_hash` nulo |
| `TestDesligadoNaoTocaBancoNemApi` | `Enabled=false` e `api` nil: `Get` dá `unavailable` mesmo com linha gravada; os outros quatro métodos dão `ErrUnavailable`, sem panic; a tentativa criada antes com o serviço ligado continua intacta | tirar a guarda de `Complete` |

- [ ] **Passo 2:** `go test ./internal/discordlink/ -run 'NewService|Begin|Segundo|Callback|Revogacao|Cancelamento|Identidade|VinculoGrava|Desligado' -count=1`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. No `Complete`: reservar (transação curta), **fechar a transação**, chamar `IdentityFromCode` com o verifier do cookie, depois `gravarVinculo`. Nenhuma conexão fica presa durante HTTP. Uma falha depois de consumir exige nova autorização, sem repetir a troca. `Check` e `Unlink` ficam para a Task 6.
- [ ] **Passo 4:** o comando do Passo 2 passa. Sabotar e restaurar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): vincular identidade à sessão autenticada`.

### Task 5: Handlers, rotas e montagem

**Files:**
- Create: `internal/httpapi/discordhandlers.go`, `discord_integration_test.go`, `discord_contrato_internal_test.go`, `testdata/contrato-discord.json`.
- Modify: `internal/httpapi/routes.go` (campo `Discord *discordlink.LinkService` em `Deps`, com panic se nil, como `Exportacao`), `internal/apierr/errors.go`, `cmd/stillon/main.go`.
- Modify (allowlists): `rotas_negar_por_padrao_integration_test.go` (`rotasPublicas`), `email_confirmado_integration_test.go` (`postsQueNaoCriam`), `limites_por_ip_test.go` (`rotasLimitadas`), `chaves_de_resposta_internal_test.go`.

**Interfaces:**
- Consumes: os métodos de `*LinkService` (Task 4), `cfg.DiscordEnabled()` e os campos (Task 3), `discordapi.NewClient` (Task 2).
- Produces: `NewDiscordHandlers(svc *discordlink.LinkService, proxies middleware.Proxies, secureCookie bool) *DiscordHandlers`, com `Get`, `Authorize`, `Callback`, `Check` e `Unlink`; os códigos `CodeDiscordAlreadyLinked = "discord_already_linked"` (409) e `CodeDiscordLinkActive = "discord_link_active"` (409, usado na Task 7). Rotas (R8):

| Rota | Cadeia |
|---|---|
| `GET /api/v1/me/discord` | `protegida` |
| `POST /api/v1/me/discord/authorize` | `authn(porUsuario(porDiscord(viva(criacao(…)))))` |
| `POST /api/v1/me/discord/check` | `authn(porUsuario(porDiscord(viva(…))))` |
| `DELETE /api/v1/me/discord` | `protegida` |
| `GET /api/v1/oauth/discord/callback` | `RateLimitIPCompartilhado(…"discord_callback"…)`, público |

  `porDiscord` é uma instância só de `baldeUsuario(…"discord"…)` (R6). Constantes `discordACada = 10 * time.Second` e `discordBurst = 3` ao lado de `exportarACada`.

- [ ] **Passo 1: testes que falham**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestEveryRegisteredRouteDeniesByDefault` (existente) | o callback está em `rotasPublicas` com o porquê ("a credencial é a prova dupla de state e cookie"); as quatro outras pedem token | registrar o GET sem `protegida` |
| `TestContaNaoConfirmadaNaoIniciaVinculo` | 403 `email_not_verified` no authorize, sem tentativa gravada; o check está em `postsQueNaoCriam` | tirar `criacao` |
| `TestInicioECheckDividemOBalde` | 3 pedidos alternados passam e o 4º dá 429, somando os dois caminhos | duas instâncias do balde |
| callback em `rotasLimitadas` | burst 10, depois 429 (com a função desligada, dentro do limite dá 303) | sem o limitador |
| `TestAuthorizeGravaCookieEDevolveURL` | 200 com `discordStartResponse` de chaves exatas; `Set-Cookie` com nome, Path, HttpOnly, SameSite=Lax e Max-Age dos Global Constraints; o verifier não aparece no JSON | cookie sem Path |
| `TestRedirectURIIgnoraHostAdulterado` | `Host: evil.test` e o `redirect_uri` continua o derivado de `PUBLIC_BASE_URL` | derivar de `r.Host` |
| `TestCallbackRetornaSemQuery` | sucesso, falha validada e função desligada: 303 com `Location: /settings` exato e cookie apagado (Max-Age 0, mesmo Path) | redirecionar com `?error=` |
| `TestCallbackNaoVazaCanario` | (a) `CANARY-<uuid>` em code, state e cookie, sem tentativa; (b) tentativa válida de `Begin` com o canário no code, e o provedor falso devolvendo `{"error":"invalid_grant","error_description":"CANARY-…"}`. Nos dois casos, nem o canário nem o state e o verifier reais aparecem no log (`logCapturado`), no corpo, nos cabeçalhos ou no `Location`. O corpo de erro não contém `discord` nem `token` | logar `r.URL` |
| `TestAlreadyLinkedDa409` | 409 `discord_already_linked` | mapear para 500 |
| `TestDesligadoDa503SemOAuth` | authorize, check e DELETE dão 503 `unavailable`; GET dá `{"enabled":false,"state":"unavailable",…}` | — |
| `TestCorpoIgnoradoNaoMudaOPrincipal` | authorize e check com `{"user_id":"<B>"}` agem só sobre o principal | ler o corpo |
| `TestDiscordStatusKeepsThePanelContract` | regrava ou compara `testdata/contrato-discord.json` (variável `STILLON_REGRAVAR_CONTRATO`), com um caso por estado | — |

- [ ] **Passo 2:** `go test ./internal/httpapi/ -run 'Discord|Callback|Authorize|Redirect|AlreadyLinked|Desligado|CorpoIgnorado|EveryRegistered|ContaNaoConfirmada|Limited|DTOs' -count=1`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. O cookie sai com `#nosec G124 -- falso positivo: Secure é derivado de PUBLIC_BASE_URL (secureCookie, routes.go) para permitir desenvolvimento local sem TLS; em produção a URL é https e o cookie sai Secure, com HttpOnly e SameSite=Lax fixos.`, como em `authhandlers.go`. `Principal.Meta` e `Callback.Meta` são `auth.Meta{IP: middleware.ClientIP(r, proxies), UserAgent: r.UserAgent()}`. No `main`, dentro de `if cfg.Role.RunsAPI()`, o `LinkService` é montado sempre: ligado com `discordapi.NewClient(cfg.DiscordOAuthClientID, crypto.Secret(cfg.DiscordOAuthClientSecret), crypto.Secret(cfg.DiscordBotToken))` e `ParseInviteURL(cfg.DiscordInviteURL)`, cujo erro derruba o boot nomeando a variável sem repetir o valor. Desligado, com `api` nil.
- [ ] **Passo 4:** o comando do Passo 2 passa. Sabotar e restaurar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): rotas de vínculo e callback`.

### Task 6: Worker, Check e Unlink

**Files:**
- Create: `internal/discordlink/worker.go`, `worker_test.go`, `agenda.go`, `agenda_test.go`, `arquitetura_test.go`, `internal/httpapi/discord_dono_integration_test.go`.
- Modify: `internal/storage/queries/discord_links.sql` (queries do worker, do Check e do Unlink), `internal/discordlink/store.go`, `service.go`, `cmd/stillon/main.go`.

**Interfaces:**
- Consumes: `InDiscordWorkerTx` (Task 1), `API` (Task 2/4).
- Produces: `func NewWorker(pool *pgxpool.Pool, api API, clk clock.Clock) *Worker` (sem `Options`: age só com a guild e o cargo **da linha**); `Run(ctx context.Context) error`; `RunOnce(ctx context.Context) error`; campo `prazoDaRodada time.Duration` (60 s, que o teste encurta); `func nextAttempt(now time.Time, attempt int, providerWait time.Duration) time.Time`. No `main`: `g.Go(func() error { return worker.Run(gctx) })`, só dentro de `RunsAPI()` e com `cfg.DiscordEnabled()`. O `RunMaintenance` do sondador não muda.

- [ ] **Passo 1: testes que falham**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestNextAttemptTabela` | atrasos locais de 10 s, 20 s, 40 s, 1 min 20 s, 2 min 40 s, 5 min 20 s e 10 min 40 s para `attempt` de 1 a 7, e 15 min do 8 ao 12; `attempt < 1` vale como 1; `attempt` 100 dá 15 min sem estourar | sem teto |
| `TestNextAttemptPreservesProviderWait` | 20 min no `attempt` 1 dá 20 min; 5 s no `attempt` 8 continua 15 min | sem o `max` |
| `TestRodadasConcorrentesUmaSoChamaOCliente` | duas `RunOnce` simultâneas: só uma chama o cliente (`pg_try_advisory_lock(hashtextextended('stillon.discord_worker', 0))` em conexão dedicada, sem transação); a lock é solta, e a conexão fecha se o unlock falhar | sem a lock |
| `TestDecisoesDaRodada` (subtestes) | membro ausente dá `awaiting_member`; pending dá `awaiting_screening`, os dois com `next_attempt_at` nulo; cargo presente confirma sem PUT; sem cargo, PUT e releitura; remoção com membro ausente ou cargo fora apaga a linha; `FailureNotFound` no DELETE conta como cargo fora | PUT sem ler o membro |
| `TestConfirmacaoZeraAgenda` | duas rodadas seguidas: um só GET de membro; a confirmação zera `next_attempt_at`, `attempts` e `last_failure` e grava `confirmed_at` | não zerar `next_attempt_at` |
| `TestDesvinculoDuranteConcessaoTerminaSemCargo` | PUT preso em barreira, `Unlink` commita, PUT termina: a gravação afeta 0 linhas, e a rodada seguinte faz DELETE e apaga a linha | tirar `desired` do `WHERE` |
| `TestWorkerUsaGuildECargoDaLinha` | vínculo com A, serviço com `Options` B, desvínculo: DELETE com os ids de A e nenhuma chamada com os de B | worker com ids fixos |
| `TestPrazoDaRodadaSoltaALock` | cliente lento e prazo curto: só parte do lote é tocada, a lock é solta e a rodada seguinte termina o resto | tirar o `WithTimeout` |
| `TestFalhasPausam` | 429 grava o prazo e encerra a rodada; 10 falhas, 401, 403 e `FailureConfig` gravam `paused_at` e mantêm o prazo do provedor; o log só tem a categoria | não encerrar no 429 |
| `TestCheckCondicional` | sem trabalho, agenda agora; com trabalho ativo, nada muda; pausado, só retoma depois de `paused_at + 15 min` e de `next_attempt_at` e zera o contador; dez checks concorrentes não criam linha nem reduzem o prazo | `Check` reagenda trabalho ativo |
| `TestMembroQueSaiuVoltaAAguardarParticipacao` | confirmado, membro sai e `Check` roda: `awaiting_member`, `State` deixa de ser `confirmed`, `confirmed_at` fica com a última confirmação | confirmar sem ler |
| `TestUnlink` | grava `absent`, cancela as tentativas abertas, limpa pausa e contador, agenda `GREATEST(next_attempt_at, now)` e audita; repetir não muda nada; sem linha é sucesso | antecipar o prazo |
| `TestCargoConfirmadoGravaAuditoria` | `discord.role_confirmed` só na transição para `present`; `discord.unlinked_confirmed` na remoção apagada, as duas com IP nulo e na mesma transação | auditar toda rodada |
| `TestLimpezaDasTentativasNoWorker` | só o papel API: as vencidas há mais de 24 h somem, a vencida há menos fica | — |
| `TestDiscordDeOutroUsuarioNaoEhVisivelNemAlteravel` | A vinculado (nome canário), B sem: GET de B dá `unlinked` sem o canário; check e DELETE de B deixam a linha de A byte a byte (`desired`, `next_attempt_at`, `attempts`, `paused_at`, `updated_at`) | `Check` no escopo do worker |
| `TestSoODiscordlinkLeOEstadoDoCargo` | AST dos fontes não-teste: fora de `internal/discordlink`, `internal/storage/db`, `cmd/stillon` e `internal/exportacao` (R4), nenhum identificador começa com `DiscordLink`; arquivo que importa `internal/discordapi` não usa o seletor `.Roles` | arquivos descartáveis em `internal/httpapi` (`q.DiscordLinkByUser`) e em `internal/targets` (`member.Roles`) |

- [ ] **Passo 2:** `go test ./internal/discordlink/ ./internal/httpapi/ -run 'NextAttempt|Rodada|Decisoes|Confirmacao|Desvinculo|Worker|Prazo|Falhas|Check|Membro|Unlink|CargoConfirmado|Limpeza|OutroUsuario|SoODiscordlink' -count=1`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. O lote vem de `InDiscordWorkerTx`, em transação curta: até 25 linhas com `next_attempt_at <= now` e `paused_at IS NULL`, ordenadas por `next_attempt_at`. Para cada linha, fora de transação: ler o membro, no máximo um efeito, reler. O resultado é gravado em transação nova com `WHERE id = $1 AND desired = $2`. Zero linhas não é erro. Sem jitter: só uma rodada roda por vez. A limpeza das tentativas roda no próprio worker, a cada 60 rodadas.
- [ ] **Passo 4:** o comando do Passo 2 passa. Sabotar e restaurar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): reconciliar cargo e desvinculação`.

### Task 7: Exportação e exclusão de conta

**Files:**
- Modify: `internal/exportacao/exportacao.go` (chave `discord`, comentário do pacote), `exportacao_test.go`; `internal/storage/queries/discord_links.sql` (`DiscordLinkForExport`).
- Modify: `internal/account/exclusao.go` e `exclusao_test.go` (6.3); `internal/httpapi/exclusaohandlers.go` e `exclusao_integration_test.go` (6.3), que recebem `*discordlink.LinkService`.

**Interfaces:**
- Consumes: `LinkService.HasLink` (Task 4); `CodeDiscordLinkActive` (Task 5); a constraint `discord_links_user_id_fkey` (Task 1).
- Produces: `var ErrVinculoDiscordAtivo = errors.New("account: a conta tem vínculo Discord; desvincule e aguarde a remoção do cargo")` em `internal/account`; a chave de topo `discord` na exportação (R4).

- [ ] **Passo 1: testes que falham**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExportacaoChavesDaVersao1` (alterar) | topo = `account, audit, discord, format, generated_at, memberships, projects, sessions, version`; `discord` com chaves exatas `discord_id, display_name, linked_at, removal_pending, role_confirmed_at`, ou `null` sem vínculo | omitir a chave |
| `TestExportacaoNaoVazaSegredoNemProjetoAlheio` (estender) | `guild_id`, `role_id`, `last_failure` e o DiscordID de outra conta não aparecem nos bytes | exportar a linha inteira |
| `TestExcluirContaComVinculoDiscordDa409` | com linha `present` ou `absent`: 409 `discord_link_active` **antes** da prova: o contador da família não muda, o código de recuperação não é consumido, nada é apagado | checar depois da senha |
| `TestExcluirContaMapeiaFKDoVinculo` | `ExcluirConta` com linha criada depois da pré-checagem: `errors.Is(err, ErrVinculoDiscordAtivo)`, rollback total (projetos e conta intactos) | devolver o 23503 cru (vira 500) |
| `TestExcluirContaSemVinculoApagaTentativas` | tentativas da conta somem pelo CASCADE | — |

- [ ] **Passo 2:** `go test ./internal/exportacao/ ./internal/account/ ./internal/httpapi/ -run 'Exportacao|ExcluirConta' -count=1`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. Exportação: ler a linha em `lerPessoal` (mesma `InUserTx`) e escrever `,"discord":` entre `audit` e `memberships`. Exclusão: `errors.As` para `*pgconn.PgError` com `Code == "23503"` e `ConstraintName == "discord_links_user_id_fkey"`. O handler chama `HasLink` antes de `provas.reservar`.
- [ ] **Passo 4:** o comando do Passo 2 passa. Sabotar e restaurar. Gate do sub-PR D.2: `go build ./... && go vet ./... && make test`, e de novo com o PG17.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(discord): vínculo na exportação e na exclusão de conta`.

## Sub-PR D.3: painel e E2E

### Task 8: Seção Discord em Configurações

**Files:**
- Create: `web/src/features/configuracoes/SecaoDiscord.tsx`, `SecaoDiscord.test.tsx`.
- Modify: `web/src/lib/api/schemas.ts`, `consultas.ts` (`chaves.discord: ['me','discord']`), `cliente.ts`, `schemas-contrato.test.ts` (lê `internal/httpapi/testdata/contrato-discord.json`), `web/src/features/configuracoes/PaginaConfiguracoes.tsx`, `web/src/test/api-falsa.ts`, `web/src/test/fixtures.ts`, `web/e2e/api-imitada.ts`.

**Interfaces:**
- Consumes: o JSON da Task 5.
- Produces: `DiscordStatus` e `DiscordStart` (Zod `strictObject`); `useDiscordAccount()`; `iniciarDiscord()`, `verificarDiscord()` e `desvincularDiscord()` em `cliente.ts`; `<SecaoDiscord />`, uma `<section aria-labelledby="t-discord">` com `estiloDeCartao`, entre "Verificação em duas etapas" e "Sessões ativas", fora do `EstadoDaConsulta` de `/me`.

- [ ] **Passo 1: testes que falham**

| Teste | Afirma | Sabotagem |
|---|---|---|
| estados (tabela) | texto e ações dos oito estados e de `cancelled` e `expired`; "Cargo confirmado" só em `confirmed`; o CTA de alertas leva a Canais | mostrar confirmado em `role_pending` |
| `TestNomeDeExibicaoRenderizaComoTexto` | `<img src=x onerror=alert(1)>` aparece literal, e a seção não tem `img` | `dangerouslySetInnerHTML` |
| atualização | com relógio falso: `refetchInterval` de 4 s (`INTERVALO_PENDENTE_MS`) em `role_pending` e `removal_pending`, falso nos outros | intervalo fixo |
| duplo clique | `user.dblClick` em "Vincular Discord" com a resposta presa: `startCalls === 1`, contado pelo handler da API falsa | sem trava síncrona |
| URL de autorização | navega só com `protocol === 'https:'`, `host === 'discord.com'`, `pathname === '/oauth2/authorize'` e sem credenciais; recusa `https://discord.com.evil.test/…`, `https://discord.com@evil.test/…`, `http://`, porta e outro caminho | `startsWith('https://discord.com')` |
| respostas | 409 `discord_already_linked` orienta concluir a remoção; 403 `email_not_verified` orienta confirmar o e-mail; check e DELETE mostram o estado do 202; GET não muta | tratar 409 como erro genérico |
| contrato | cada caso de `contrato-discord.json` passa no `DiscordStatus` | schema frouxo |
| logout | `qc.clear()` do logout apaga `['me','discord']` | chave fora de `chaves` |

- [ ] **Passo 2:** `npx vitest run src/features/configuracoes src/lib/api`. Esperado: FAIL.
- [ ] **Passo 3:** implementar na direção C (`Botao` em pirâmide; **Desvincular** como terciário, vermelho só no diálogo de confirmação). Teclado, foco, anúncios, claro e escuro e 360 px.
- [ ] **Passo 4:** `npm run typecheck && npm run lint && npm run build && npx vitest run`. Sabotar e restaurar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `feat(painel): seção de vinculação Discord`.

### Task 9: Prova de navegador com o provedor falso (D3)

**Files:**
- Create: `web/e2e/discord.spec.ts`, `web/e2e/discord-falso.ts`, `web/playwright.discord.config.ts`.
- Modify: `web/playwright.config.ts` (`testIgnore: ['**/capturas.spec.ts', '**/discord.spec.ts']`), `web/e2e/pilha.ts` (com `E2E_DISCORD=1`: `go build -tags e2e`, as seis variáveis com valores de mentira, `DISCORD_ALLOW_INSECURE_LOOPBACK=true` e `STILLON_E2E_DISCORD_ORIGEM`), `web/e2e/global-setup.ts` e `global-teardown.ts` (sobem e derrubam o falso antes de `subir()` e publicam `E2E_DISCORD_FALSO_URL`), `web/src/test/pilha-e2e.test.ts`, `.github/workflows/ci.yml` (job `e2e`).

**Interfaces:**
- Consumes: o binário `-tags e2e` (Task 2) e a seção (Task 8).
- Produces: `playwright.discord.config.ts`, que estende o principal com `testMatch: '**/discord.spec.ts'` e `testIgnore: []` e liga `process.env.E2E_DISCORD = '1'`. O falso expõe um endpoint de controle para o spec registrar o `code_challenge` visto.

- [ ] **Passo 1: testes que falham.** `pilha-e2e.test.ts`: com `E2E_DISCORD=1`, o build recebe `-tags e2e` e o ambiente as oito variáveis; sem ela, nenhuma. `discord.spec.ts`: login real, iniciar, `page.route` em `https://discord.com/oauth2/authorize` com consentimento falso, callback de topo, `/settings` limpo, pendente e "Cargo confirmado" (`timeout: 30_000`); mais cancelamento, sessão revogada, F5, logout e cache, desvinculação até sumir. Falha se code ou state aparecerem em `next`, storage, log capturado ou URL final. O falso recusa o token sem o verifier certo.
- [ ] **Passo 2:** `npx vitest run src/test/pilha-e2e.test.ts` e `npm run build && npx playwright test -c playwright.discord.config.ts --trace off`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. No CI, um passo novo no job `e2e`, depois do Playwright do compose: `setup-go`, `npm run build`, o Playwright com `-c playwright.discord.config.ts --reporter=list,json` e `python3 ../deploy/ci/sem-pulados.py playwright …` (teste pulado reprova). Conferir que os 20 min de `timeout-minutes` bastam. A SPA não ganha exceção de origem, e a CSP da fixture segue valendo.
- [ ] **Passo 4:** os comandos do Passo 2 passam; o Playwright principal continua com zero pulados. Sabotar a limpeza da query e a trava de clique e ver o spec falhar.
- [ ] **Passo 5:** `sh deploy/ci/checar-nome.sh` e commit `test(e2e): ida e volta do OAuth Discord com provedor falso`.

## Sub-PR D.4: ativação

### Task 10: Manifesto, documentação e ativação real

**Files:**
- Modify: `deploy/coolify/app.json` (as seis, `${NOME:-}`, em ordem alfabética), `internal/config/manifestos_coolify_test.go` (tirar as seis entradas e `motivoDiscord`), `internal/config/infra_fixada_test.go` (`variaveisDoRecurso` com valores sintéticos válidos: snowflakes de 18 dígitos, convite `https://discord.gg/sintetico`, segredos `sintetico-…`), README (tabela de segurança e configuração), `docs/deploy/vps.md` (seção "Vinculação Discord"), `docs/superpowers/specs/2026-10-05-vinculacao-discord-design.md` (emendas de R1 a R9).
- Create: `docs/superpowers/reports/<data>-ativacao-discord.md`, sem segredos.

- [ ] **Passo 1:** `TestOAppDesteCommitSobeComOManifestoDaArvore` falha quando um dos seis nomes sai de `variaveisDoRecurso`. Restaurar: passa. `TestManifestoNoArBateComOComposeProvado` passa sem as entradas.
- [ ] **Passo 2:** gates: `go build ./... && go vet ./... && go vet -tags e2e ./internal/discordapi/... && make test`, o PG17 e o web. PR sem `[skip ci]`. Antes do merge, o dono já cadastrou as seis no recurso (um passo por vez, com um **Confira** em cada um, como no runbook do cadastro: Bitwarden primeiro, colar do Bitwarden para o Coolify, sem Redeploy).
- [ ] **Passo 3:** merge, `Coolify release` verde do SHA e `GET /api/v1/me/discord` ainda com `"enabled":false`. Depois o Passo 7 do runbook: fila vazia, revisar `git diff <infra-fixada>..<SHA> -- deploy/coolify/`, trocar o commit de infraestrutura e publicar. Confira: `readyz` 200 e `"enabled":true`. Em seguida, PR de `deploy/coolify/infra-fixada`.
- [ ] **Passo 4:** com a conta de teste do dono: vincular, entrar no servidor, verificar, ver o cargo no Discord, desvincular e ver a remoção. Só capturas sem segredo.
- [ ] **Passo 5:** prova do PKCE real, fora do produto. Um script descartável, fora do repositório e da imagem, com o redirect de loopback: o code trocado com verifier errado tem de ser recusado, e outro code com o verifier certo, aceito. O client secret vem de uma variável de ambiente do terminal do dono, preenchida do Bitwarden, e nunca do chat, de argumento nem de arquivo. Depois, o dono remove o redirect de loopback. Se o Discord aceitar o verifier errado: voltar o commit de infraestrutura e levar a D1 ao dono.
- [ ] **Passo 6:** relatório, emendas da spec e `CLAUDE.md` (orientação atual). Commit `docs(discord): ativação e emendas da spec`.

---

## Execução (SDD)

Uma task por subagente implementador (Opus, esforço medium), com revisão de task por outro subagente (Opus, medium) antes da seguinte, e revisão final da branch de cada sub-PR (Opus, medium). Cada sub-PR sai de `origin/main` atualizada, numa worktree própria. Tasks do mesmo sub-PR são sequenciais: 2 e 3 não dependem da 1 e podem ir em paralelo, se a sessão tiver folga.

## O que mudou desde 07/11

- Escopo explícito de conta (R1), com allowlist de `InUserTx`, sem papéis nem cota de projeto.
- Políticas por comando, sem DELETE do dono; o callback só com SELECT e o escopo do dono provado (R9), o que corrige o `FamilyIsLive` invisível sob RLS; gatilho de imutabilidade.
- Migration com número provisório, em vez de 00023.
- Variáveis: `compose.prod.yaml` e `env.exemplo` agora, `app.json` só na ativação (R5). O plano antigo reprovava `TestManifestoNoArBateComOComposeProvado`.
- Baldes compartilhados no banco (R6) e trava de e-mail confirmado (R2).
- Rotas em `/api/v1/me/discord` (R8).
- Exportação (R4) e exclusão de conta (R3), que antes não existiam.
- E2E num config próprio do Playwright, porque o CI reprova teste pulado (`sem-pulados.py`).
- Contrato JSON compartilhado Go e Vitest (`testdata/contrato-discord.json`).
- Quatro sub-PRs (R10), em vez de um PR só.

## Autorrevisão

- **Spec:** fluxo, estados, PKCE, cookie, reserva atômica, rede fora da transação, RLS, worker, 429 e backoff, desvínculo, limpeza, configuração, convite, D3, interface e aceitação real têm task. A exclusão pública de conta, que a spec deixava para depois, agora existe (6.3) e está em R3.
- **Tipos:** `HasLink` (Task 4) é consumido na Task 7; `CodeDiscordLinkActive` nasce na Task 5; `discord_links_user_id_fkey` é fixado na Task 1 e usado na 7; `InDiscordCallbackTx` passa `owner` ao `fn` nas Tasks 1 e 4.
- **Review Focus:** os cinco itens têm teste nas Tasks 2, 4, 5, 6 e 7.
- **Proporção:** o plano dá as assinaturas, as regras e os testes. Os corpos ficam com o implementador, salvo a reserva SQL.
