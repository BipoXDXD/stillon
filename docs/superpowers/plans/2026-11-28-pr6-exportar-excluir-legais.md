# PR 6 — Exportar, excluir conta e textos legais: plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: superpowers:subagent-driven-development (recomendada) ou superpowers:executing-plans, tarefa a tarefa. Os passos usam checkbox (`- [ ]`).

**Objetivo:**
- A pessoa exporta tudo o que é dela.
- Exclui a própria conta e os projetos que são só dela.
- Exclui projetos dos quais é owner.
- Aceita termos versionados no cadastro.
- No fim, o cadastro público liga em produção.

**Arquitetura:**
- **Exclusão de conta:** uma transação só, num escopo novo (`storage.InAccountDeletionTx`).
  - Entra em cada projeto pelo `ActiveMembershipRole`.
  - Trava na ordem que o resto do código já usa: titular → membros.
  - Recusa quando ela é titular de um projeto compartilhado.
  - Apaga os projetos só dela.
  - Remove o `users`. As FKs anulam o "criado por" nos recursos alheios.
- **Exportação:** um `io.Writer` em streaming, lendo cada projeto no seu `InProjectTx`.
- **Aceite:** duas colunas em `users`, mais uma constante de versão espelhada no painel.

**Stack:** Go 1.26, pgx v5 + sqlc, goose, testcontainers; React 19, TanStack Query 5, zod 4, Vitest + MSW, Playwright + axe.

**Spec:** `docs/superpowers/specs/2026-11-22-multiinquilino-cadastro-design.md`. Seções Contas (Exportar, Excluir conta), Textos legais, Testes e Fica com o builder.

## Restrições globais

**Processo**
- Tudo em pt-BR. Commits no formato `tipo(escopo): descrição`. Busca com `git grep`.
- Nada é declarado pronto sem `go build ./... && go vet ./... && make test`.
- Um teste só conta depois de visto falhando com o código sabotado. Cada teste deste plano traz a sua sabotagem.

**Migrations**
- Os números são relativos: M e M+1. Cada uma pega o próximo número livre no dia.
  - Hoje a main está em 00048; 00049 é do 4.2, 00050 do 4.3, e o PR 5 usa os seguintes.
- goose com `SET LOCAL lock_timeout = '5s'` e seção Down.
- Expand → migrate → contract: todo sub-PR sobe com o binário anterior ainda rodando.

**Contratos que toda rota nova cumpre**
- `set_config` só em `internal/storage/scope.go`. Arquivo novo que abre escopo entra nas listas do `guarda_escopo_test.go`.
- Código de erro novo entra em `internal/apierr/errors.go` e no `ERROS_DO_SERVIDOR` de `web/src/test/api-falsa.ts`.
- Handler que decodifica JSON entra no `corposEstritos()`.
- Rota mutante de projeto ganha entrada no `corpoMinimo` do `TestEveryMutatingProjectRouteRefusesViewer`.
- Rota autenticada nova entra no `TestProtectedRoutesRequireAuthentication`.

**Textos legais**
- Nunca publicar nome da empresa nem CNPJ. O operador aparece como "[operador]".

**Segredos**
- O dono nunca cola segredo no chat. Segredos vão para o Bitwarden (pasta "StillOn") e para o Coolify.
- DNS se mexe em Hostinger → **Registros DNS**, nunca em Nameservers.
- Merge é deploy: conferir a run `Coolify release`.

**Painel**
- Direção C ("Editorial claro", Fraunces + Inter, índigo) e WCAG 2.2 AA.
- A tarefa de design para e espera a decisão do dono.

## O que já existe (não refazer)

| Peça | Onde |
|---|---|
| Ordem senha → 2FA → CAS do hash → revogação | `account.ChangePassword` / `gravarTroca` (`internal/account/account.go`) |
| Contagem de prova errada por família | `provasDaFamilia.reservar/errou`, `res.Succeed()` (`internal/httpapi/provas.go`) |
| Cadeia autenticada com limite | `autenticadaComLimite` (`internal/httpapi/routes.go`) |
| Travas | `LockUserSessions`, `LockTitularProjects`, `LockProjectMembers`, `travarFamiliaViva` |
| Contagem de membros além do titular | `CountMembersBesidesTitular` (`queries/invitations.sql`, 4.2) |
| Desligar canais de e-mail de quem sai | `DisableEmailChannelsCreatedBy` (usado em `pgstore/members.go`) |
| Apagar cookie de refresh | `apagarCookieDeRefresh` (`accounthandlers.go`) |
| Retenção | `internal/storage/maintenance.go`: checks 30 dias, rollups 13 meses, auditoria 12 meses, notificações e eventos 30 dias |
| Backups | Artifact diário de 30 dias + backup semanal da Hostinger (`docs/deploy/vps.md`) |
| Cadastro | `Cadastro.Cadastrar`; handler `Signup` (`cadastrohandlers.go`) com a ordem: decode → campos → Turnstile → serviço |
| Transferência de titular | Sub-PR 4.3: `projects.pending_titular_id ... ON DELETE SET NULL` |

## Foco da revisão

1. **Exclusão da conta de um membro apaga recursos no projeto de outra pessoa.** Hoje `targets/heartbeats/notif_channels/status_pages.user_id` são `ON DELETE CASCADE`.
   - Esperado: os recursos ficam, com `user_id` NULL.
   - Teste: `TestExcluirContaDeMembroPreservaRecursosNoProjetoAlheio` (Task 6).
2. **Corrida entre exclusão de conta e aceite de convite no projeto que era só dela.**
   - Esperado: ou a exclusão vê o membro novo e recusa, ou o aceite falha.
   - Nunca: o projeto apagado com o membro novo dentro.
   - Teste: `TestExcluirContaCorreComAceiteDeConvite` (Task 6).
3. **Sessão roubada exclui a conta sem o segundo fator, ou adivinha a senha sem custo.**
   - Esperado: com 2FA ligado, exige o código (ou um código de recuperação). Cada prova errada conta na família; a 5ª derruba a família.
   - Teste: `TestExcluirContaProvaErradaContaNaFamilia` (Task 7).
4. **Exportação vaza segredo ou dado de outro inquilino.** Segredos: hash, segredo TOTP, URL do webhook, valor de header, token de ping, ip_hash.
   - Esperado: nenhum segredo no arquivo. Projetos onde ela não é owner aparecem só como vínculo.
   - Teste: `TestExportacaoNaoVazaSegredoNemProjetoAlheio` (Task 8).
5. **Cadastro sem aceite, ou com versão velha (aba aberta antes da troca dos termos).**
   - Esperado: 400 no campo, antes do Turnstile, sem gravar nada.
   - Teste: `TestCadastroSemAceiteRecusaAntesDoTurnstile` (Task 1).

---

## Decisões do dono

**Decidido pelo dono em 2026-11-28:**
- **D2:** o builder escreve os textos inteiros (não só esqueleto), revisa e passa um resumo ao dono. O operador continua como "[operador]" e "[contato do operador]": nada de nome nem CNPJ.
- **D3 = A:** auditoria anônima (`user_id` NULL) até a retenção de 12 meses; `ip_hash` fica; a política informa os backups.
- **D4 = B:** apaga os canais criados por ela cujo endereço é o e-mail da conta; desliga os outros.
- **D5 = A, D7 = A, D8 = A:** recomendação seguida (checks fora da exportação; sem novo aceite por ora; aviso de exclusão por e-mail).
- **D6 (novo valor):** remetente `StillOn <avisos@stillon.tech>`, no domínio raiz. A caixa `avisos@stillon.tech` é criada no Zoho Mail (MX do domínio raiz) pelo builder, no 6.6. O envio continua pelo Resend, que precisa do domínio `stillon.tech` verificado (DKIM `resend._domainkey` e SPF/MX do subdomínio de retorno `send`), sem conflitar com o MX do Zoho. O passo 3 do runbook da Task 12 segue esta opção, não a A nem a B abaixo.
- **D1:** continua pendente; a Task 10 para com as maquetes.

Não decido estas. Cada uma traz opções, prós e contras, e uma recomendação.

**D1 — Telas de exportar, excluir conta, excluir projeto, aceite e páginas legais**

| Opção | O que é | Prós | Contras |
|---|---|---|---|
| A (recomendada) | Em Configurações, seção "Seus dados" (botão Exportar) e, embaixo, "Excluir conta" numa zona de perigo. Um diálogo mostra a prévia (projetos bloqueantes, com link para transferir a titularidade; projetos que somem junto) e pede senha + código. "Excluir projeto" fica nas configurações do projeto e exige digitar o nome. | Uma página só; padrão conhecido; a prévia evita surpresa | O diálogo fica denso quando há muitos projetos |
| B | Página própria `/settings/excluir-conta` em etapas: prévia → confirmação → feito | Respira melhor; dá para explicar cada consequência | Mais rota, mais estado, mais teste E2E |

A Task 10 traz as maquetes e para para o dono escolher.

**D2 — Conteúdo dos termos e da política de privacidade**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | O builder escreve um esqueleto com "[operador]" e "[contato do operador]", seções padrão e os prazos reais de retenção. O dono (ou um advogado) revisa antes do 6.6. | Destrava o 6.1 já; os prazos saem do código | Não é texto jurídico final |
| B | O dono entrega o texto antes do 6.1 | Texto final desde o início | Trava o 6.1 |

Nas duas opções, nada sai com nome nem CNPJ. O 6.6 só começa com o texto aprovado pelo dono.

**D3 — Retenção depois da exclusão**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | Mantém as linhas de `audit_log` dela com `user_id` NULL, como a spec diz ("já é"), até a retenção de 12 meses. Grava `user.deleted` com `entity_id` = id antigo, sem e-mail nem IP. A política informa que os backups (30 dias + semanal da Hostinger) guardam o dado até a rotação. | Mantém um rastro para investigar abuso sem dado pessoal direto | O `ip_hash` das linhas antigas continua lá (pseudônimo) por até 12 meses |
| B | A + zerar o `ip_hash` das linhas dela | Menos dado pseudônimo | Perde o sinal de abuso por IP |
| C | Apagar as linhas de auditoria dela | O mínimo de dados | Perde a trilha da conta e diverge da spec |

**D4 — Canais de e-mail que ela criou em projetos de outras pessoas**

Os outros recursos ficam com `user_id` NULL; esta decisão é só sobre os canais.

| Opção | Prós | Contras |
|---|---|---|
| A | Desliga, como o `RemoveMember` já faz | Consistente; reversível pelo owner | O endereço dela fica guardado num projeto do qual saiu |
| B (recomendada) | Apaga os canais criados por ela cujo endereço é o e-mail da conta; desliga os outros | Tira o dado pessoal; preserva endereços de equipe | Duas regras em vez de uma |
| C | Apaga todos os canais criados por ela | Simples | Pode apagar o canal de alerta da equipe |

**D5 — Checks brutos na exportação**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | Fora: entram incidentes e rollups | Arquivo pequeno, sem risco de timeout | Não traz cada medição |
| B | Últimos 30 dias de checks | Completo | Plano grátis: até ~170 mil linhas por projeto; operador: muito mais |

**D6 — Remetente dos e-mails de conta (`ACCOUNT_EMAIL_FROM`)**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | `StillOn <conta@avisos.stillon.tech>` | Domínio já verificado; nenhum DNS novo; a chave atual cobre | Reputação compartilhada com os alertas |
| B | Subdomínio novo (ex.: `conta.stillon.tech`) | Reputação separada | DNS novo; o plano grátis do Resend pode limitar a um domínio (conferir no painel); a chave pode precisar ser trocada |

**D7 — Novo aceite quando os termos mudarem**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | Agora não: grava só a versão aceita no cadastro; aviso/novo aceite num PR futuro | Escopo menor | Contas antigas ficam sem registro de aceite |
| B | Bloqueia o login até aceitar a versão nova | Registro completo | Fluxo novo no login; risco de travar o operador |

**D8 — E-mail avisando que a conta foi excluída**

| Opção | Prós | Contras |
|---|---|---|
| A (recomendada) | Envia, depois do commit, ao endereço antigo; texto curto definido no D1 | A pessoa descobre se foi uma sessão roubada | Gasta uma unidade da cota de e-mail |
| B | Não envia | Simples | Exclusão silenciosa |

## Decisões que eu tomei

- **B1. Exclusão numa transação só**, no escopo `InAccountDeletionTx`. Assim não sobra estado parcial: ou tudo, ou nada.
- **B2. Reautenticação igual à troca de senha:** senha + 2FA (TOTP ou código de recuperação); provas contadas pela família; cadeia `autenticadaComLimite`. Reaproveita a defesa que já existe.
- **B3. Quando a exclusão é recusada.** É recusada quando ela é **titular** de um projeto com ao menos um outro membro, mesmo que haja outro owner. O titular é sempre owner e a FK do titular apagaria o projeto, então o caminho é transferir a titularidade (4.3). Owner que não é titular pode sair: o titular continua owner.
- **B4. Projetos só dela somem junto,** com convites, membros e recursos (cascade por `project_id`).
- **B5. `projects.titular_id` passa a `ON DELETE RESTRICT`.** É uma segunda barreira: nenhum caminho apaga um projeto compartilhado sem passar pela regra B3.
- **B6. `user_id` dos recursos passa a `ON DELETE SET NULL`,** e a trigger da 00031 aceita NULL só quando o usuário já não existe.
- **B7. A conta do operador não se exclui pela API** (409 `operator_account`). É a conta que mantém a instância.
- **B8. Excluir projeto exige owner (`PermManageProject`) e o nome digitado no corpo** (`{"name": "..."}`). O projeto padrão é recusado (409 `default_project_protected`) enquanto existirem as rotas legadas (o PR 7 decide).
- **B9. A exportação não pede senha.** É um GET de dados que a mesma sessão já vê no painel. Tem limite por usuário e registro na auditoria (`account.exported`).
- **B10. Uma versão só para termos e privacidade:** `legal.VersaoAtual = "2026-11-28"`. Contas criadas pela CLI ficam com as duas colunas NULL.
- **B11. O 409 da exclusão bloqueada não carrega a lista de projetos.** O envelope só tem `fields`; o painel relê `GET /me/deletion-preview`.
- **B12. A checagem de bloqueio roda também antes das provas.** É só leitura e evita gastar um código de recuperação no caso comum. A checagem que vale é a de dentro da transação.

## Sub-PRs

| Sub-PR | Tarefas | Migration | Depende de | Esforço |
|---|---|---|---|---|
| 6.1 Textos legais e aceite | Task 1, Task 2 | M | PR 3 na main | M |
| 6.2 Expand + excluir projeto | Task 3, Task 4 | M+1 | 4.2 na main | L |
| 6.3 Excluir conta | Task 5, Task 6, Task 7 | — | 6.2 **no ar** e 4.3 na main | L |
| 6.4 Exportar | Task 8, Task 9 | — | 4.2 na main (paralelo ao 6.3) | M |
| 6.5 Painel | Task 10 (para), Task 11 | — | 6.3, 6.4 e D1 | M |
| 6.6a / 6.6b Ligar o cadastro em produção | Task 12 | — | 6.1–6.5 no ar, D2 aprovado, D6 decidido; passos do dono | S de código + runbook |

**Por que o 6.2 sobe antes do 6.3:** a M+1 só torna `user_id` anulável. NULL só aparece quando alguém exclui a conta (6.3). Então o binário anterior nunca encontra um NULL que não consegue ler.

**Por que o `RESTRICT` não quebra o binário anterior:** nenhum caminho de produção apaga `users` antes do 6.3.

## Estrutura de arquivos

**Criar**
- `internal/legal/versao.go`, `internal/legal/versao_test.go`
- `internal/storage/migrations/<M>_aceite_dos_termos.sql`
- `internal/storage/migrations/<M+1>_exclusao_de_conta_expand.sql`
- `internal/storage/queries/exclusao.sql`
- `internal/storage/testdb/usuario.go` (`ApagarUsuario`)
- `internal/account/exclusao.go`, `internal/account/exclusao_test.go`
- `internal/exportacao/exportacao.go`, `internal/exportacao/exportacao_test.go`
- `internal/httpapi/exclusaohandlers.go`, `internal/httpapi/exportacaohandlers.go`, mais os testes de integração
- `web/src/features/legal/` (`versao.json`, `PaginaTermos.tsx`, `PaginaPrivacidade.tsx`, `legal.test.tsx`)
- `web/src/features/configuracoes/` (`SeusDados.tsx`, `ExclusaoDeConta.tsx`)

**Alterar**
- `internal/storage/queries/users.sql` e `projects.sql`
- `internal/account/cadastro.go`, `internal/httpapi/cadastrohandlers.go`
- `internal/tenancy/{role,ports,service}.go`, `internal/tenancy/pgstore/`
- `internal/httpapi/routes.go`, `internal/apierr/errors.go`
- Leitores de `user_id`:
  - `internal/heartbeat/service.go:219`;
  - `internal/notify/dispatcher.go:575`;
  - `internal/statuspage/service.go:83`;
  - `queries/incidents.sql:54`.
- `web/src/app/rotas.tsx`, `web/src/features/conta/PaginaCadastro.tsx`, `web/src/test/api-falsa.ts`
- `deploy/coolify/app.json`, `deploy/coolify/infra-fixada`
- `internal/config/{manifestos_coolify_test,infra_fixada_test}.go`
- `docs/deploy/vps.md`, `CLAUDE.md`

## Contrato HTTP novo

| Método e rota | Cadeia | Corpo | Respostas |
|---|---|---|---|
| `GET /api/v1/auth/signup-config` | pública | — | ganha `terms_version` |
| `POST /api/v1/auth/signup` | pública | ganha `accepted_terms_version` | 400 `fields[accepted_terms_version]` com motivo `required` ou `outdated` |
| `DELETE /api/v1/projects/{projectID}` | `noProjeto` | `{name}` | 204; 403 `forbidden`; 404; 409 `default_project_protected`; 400 `fields[name]` = `mismatch` |
| `GET /api/v1/me/deletion-preview` | `protegida` | — | 200 `{blocking_projects:[{id,name}], projects_to_delete:[{id,name}]}` |
| `DELETE /api/v1/me` | `autenticadaComLimite` | `{password, totp_code}` | 204 + cookie apagado; 401 com os mesmos códigos do `ChangePassword`; 409 `account_deletion_blocked`; 409 `operator_account` |
| `GET /api/v1/me/export` | `protegida` + limite de exportação | — | 200 anexo JSON; 429 |

---

## Tarefas

### Sub-PR 6.1 — Textos legais e aceite

#### Task 1: Versão dos termos, migration M e gravação no cadastro (esforço M)

**Arquivos**
- Criar: `internal/legal/versao.go`, `internal/legal/versao_test.go`, `internal/storage/migrations/<M>_aceite_dos_termos.sql`.
- Alterar: `queries/users.sql` (`InsertSignupUser` grava as duas colunas), `internal/account/cadastro.go`, `internal/httpapi/cadastrohandlers.go`.
- Testes: `internal/account/cadastro_test.go`, `internal/httpapi/cadastro_integration_test.go` (os arquivos atuais do cadastro).

**Interfaces**
- Produz:
  - `legal.VersaoAtual string = "2026-11-28"`.
  - `Cadastrar` ganha o parâmetro `versaoDosTermos string`. O ramo de e-mail já cadastrado não grava nada.
  - `signupRequest.AcceptedTermsVersion *string` com a tag `json:"accepted_terms_version"`.
  - `signup-config` devolve `terms_version`.
- Consome: o handler `Signup` existente e o `VerificadorTurnstile`.

**Migration M:**
```sql
-- +goose Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE users ADD COLUMN terms_version text, ADD COLUMN terms_accepted_at timestamptz;
ALTER TABLE users ADD CONSTRAINT users_aceite_em_par
  CHECK ((terms_version IS NULL) = (terms_accepted_at IS NULL));
-- +goose Down
SET LOCAL lock_timeout = '5s';
ALTER TABLE users DROP CONSTRAINT users_aceite_em_par, DROP COLUMN terms_accepted_at, DROP COLUMN terms_version;
```
O binário anterior insere sem as colunas: as duas ficam NULL e o CHECK aceita. Por isso é expand seguro.

- [ ] **Passo 1 — testes que falham:**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestAceiteDosTermosExigeParDeColunas` | INSERT com só uma das colunas dá 23514 | remover o CHECK |
| `TestCadastroGravaVersaoAceita` | depois do `Cadastrar`, `terms_version = legal.VersaoAtual` e `terms_accepted_at = clk.Now()` | não passar a versão ao INSERT |
| `TestCadastroDeEmailExistenteNaoTrocaAceite` | as colunas da conta antiga não mudam | gravar também no ramo de conflito |
| `TestCadastroSemAceiteRecusaAntesDoTurnstile` | corpo sem o campo dá 400 com `fields[0] = {accepted_terms_version, required}`; o Turnstile falso registra **0** chamadas; nenhuma linha em `users` | validar depois do Turnstile |
| `TestCadastroComVersaoVelhaRecusa` | `"2020-01-01"` dá 400 com o motivo `outdated` | aceitar qualquer valor não vazio |
| `TestSignupConfigInformaVersaoDosTermos` | `terms_version == legal.VersaoAtual` | omitir o campo |
| `TestVersaoDosTermosIgualAoPainel` | lê `web/src/features/legal/versao.json` e compara com `legal.VersaoAtual` | mudar o JSON |

- [ ] **Passo 2:** rodar `go test ./internal/legal/ ./internal/account/ ./internal/httpapi/ -run 'Aceite|Cadastro|SignupConfig|VersaoDosTermos'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. A validação do campo fica junto da de `email` e `password`, antes do Turnstile.
- [ ] **Passo 4:** os mesmos testes passam. Rodar `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(cadastro): grava a versão dos termos aceita`.

#### Task 2: Páginas `/termos` e `/privacidade` e caixa de aceite (esforço M)

O visual é funcional, no padrão das telas públicas atuais. O acabamento fica para a Task 11.

**Arquivos**
- Criar: `web/src/features/legal/{versao.json,PaginaTermos.tsx,PaginaPrivacidade.tsx,legal.test.tsx}`.
- Alterar: `web/src/app/rotas.tsx` (rotas públicas fora de `ExigirSessao`), `web/src/features/conta/PaginaCadastro.tsx`, `web/src/test/api-falsa.ts`, `web/e2e/cadastro.spec.ts`, `web/e2e/a11y.spec.ts`.

**Interfaces**
- Produz: `versao.json` = `{"versao":"2026-11-28"}`. O cadastro envia `accepted_terms_version` com esse valor.
- Conteúdo do esqueleto (D2-A):
  - **Quem opera:** "[operador]".
  - **Contato:** "[contato do operador]".
  - **Dados tratados:** e-mail, hash da senha, IP só como hash, dados de monitoramento.
  - **Finalidade.**
  - **Prazos**, saídos do `maintenance.go`: checks 30 dias, rollups 13 meses, auditoria 12 meses, notificações 30 dias, backups 30 dias + semanal da Hostinger. O texto sobre o pós-exclusão vem do D3.
  - **Direitos:** exportar e excluir pelo painel.
- Os links da caixa abrem em aba nova (`target="_blank" rel="noopener"`) para não perder o formulário.

- [ ] **Passo 1 — testes que falham (Vitest + MSW):**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `cadastro exige marcar o aceite` | enviar sem marcar mostra o erro no campo e nenhuma requisição sai | remover o `required` |
| `cadastro envia a versão aceita` | o corpo capturado pelo MSW tem `accepted_terms_version: "2026-11-28"` | enviar a versão fixa errada |
| `cadastro mostra o erro de versão desatualizada` | a resposta `outdated` vira um aviso pedindo para recarregar | ignorar o motivo |
| `páginas legais abrem sem sessão` | `/termos` e `/privacidade` renderizam sem `/api/v1/me` | pôr as rotas dentro de `ExigirSessao` |
| `textos legais não citam empresa` | o texto renderizado contém "[operador]" e não casa `/\d{2}\.\d{3}\.\d{3}\/\d{4}-\d{2}/` | colar um CNPJ de exemplo |

- O E2E do cadastro marca a caixa.
- O axe cobre as duas páginas.
- [ ] **Passo 2:** rodar os testes do `web/`. Esperado: FAIL.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** os testes passam, e também o E2E e o axe.
- [ ] **Passo 5:** commit `feat(painel): termos, privacidade e aceite no cadastro`.

### Sub-PR 6.2 — Expand e excluir projeto

> **Revisado em 28/11 contra accb2fb4.** Depois disso o 6.4 (#473) entrou na `main` (`2b6e00ca`): rebase antes da Task 3 e refaça os `git grep` dos Passos 0. Pré-voo com os rulings: `.superpowers/sdd/2026-11-28-pr6-exportar-excluir-legais/preflight-6.2.md`.

**Migration provisória `00055_exclusao_de_conta_expand.sql`** (o 5.2 fica com a 00054). A numeração é refeita antes do merge, contígua com o que estiver na `main`, e o nome do arquivo segue o número.

**Ordem global das travas** (vale para o 6.2 e é o contrato que o 6.3 herda). Quem pega mais de uma segue esta ordem; ninguém pega uma de cima depois de uma de baixo.
1. Sessões e família da conta: `LockUserSessions`, `travarFamiliaViva` (só o 6.3).
2. `stillon.members:<projeto>` (`LockProjectMembers`, via `travarEReler`). Mais de uma: em ordem crescente de `project_id`.
3. Linha de `projects`: `FOR UPDATE` (`ProjectTransferState`, `ProjectForDeletion`), `DELETE`, ou o `FOR KEY SHARE` das criações (`ProjectTitular`, a FK de `project_id`).
4. Travas do titular: `stillon.projects:<titular>` → alvos → heartbeats → `LockUser` → canais.

Quem já segue: `AcceptTransfer` (2 → 3 → 4), criação de projeto (só 4), criação de recurso (3 → 4), convites e membros (2 → 3 pela FK). A exclusão de projeto pega 2 → 3 e **não** pega a 4: excluir só diminui contagem, e uma criação que contou antes do commit só erra para o lado seguro (recusa e a pessoa tenta de novo).

**Entrega ao 6.3** (não implementar aqui; anotar no plano do 6.3 quando ele for revisado):
- O esboço atual da Task 6 pega `LockTitularProjects(user)` antes de `LockProjectMembers`. Isso inverte 2 e 4, e entra em deadlock com o `AcceptTransfer` da mesma pessoa noutra aba (ela aceita o projeto `p` e exclui a conta: o aceite segura `members:p` e quer `projects:U`; a exclusão segura `projects:U` e quer `members:p`). O Postgres derruba um dos dois com 40P01 depois de 1 s, e um deles vira 500. Ordem para o 6.3: família → `members` de todos os vínculos em ordem crescente → `projects:U` → relista os projetos de que é titular.
- Um projeto que some entre a listagem e a trava (excluído pelo 6.2 nesse meio-tempo) dá `ErrProjectNotFound` no `entrar` e 0 linhas no `DeleteProject`: o 6.3 pula, não falha.

#### Task 3: Migration M+1 e leitores de `user_id` anulável (esforço L)

**Passo 0 — inventário (anote no PR):**
- `ls internal/storage/migrations | tail -3`: o número livre.
- `git grep -n "DELETE FROM users" -- internal`: em accb2fb4 são 8 lugares (lista abaixo). Lugar novo entra na mesma troca.
- `git grep -n "UserID" -- internal/exportacao`: em `2b6e00ca` o pacote não lê o `user_id` de recurso (só `esc.UserID` e o `userID` da conta). Se passar a ler, entra na lista de leitores.
- No banco de teste: `SELECT conname FROM pg_constraint WHERE contype = 'f' AND conrelid IN ('targets'::regclass, 'heartbeats'::regclass, 'notif_channels'::regclass, 'status_pages'::regclass, 'projects'::regclass) AND conname LIKE '%user_id%' OR conname = 'projects_titular_id_fkey'`. Esperado: `<t>_user_id_fkey` nas quatro e `projects_titular_id_fkey`.
- No banco de teste: `SELECT polrelid::regclass, polname FROM pg_policy WHERE pg_get_expr(polqual, polrelid) ~ '(^|[^.])user_id' AND polrelid IN (…as quatro…)`. Esperado: nenhuma linha (a 00044 tirou as políticas de dono). Se houver, a política entra na lista de leitores.

**Leitores de `user_id` (lista fechada, conferida com `sqlc generate` + `go build` + `go test -c` em accb2fb4)**

| Leitor | O que acontece com NULL | O que fazer |
|---|---|---|
| Tipos gerados: `db.Target`, `db.Heartbeat`, `db.NotifChannel`, `db.StatusPage`, `db.ClaimDueNotificationsRow` | `UserID` vira `*uuid.UUID` | regenerar (`make sqlc`) |
| `InsertTarget`, `InsertHeartbeat`, `InsertChannel`, `InsertStatusPage` (escritores) | o parâmetro viraria `*uuid.UUID` e quebraria `targets/service.go:434`, `heartbeat/service.go:219` e `:316`, `statuspage/service.go:83`, `notify/service.go:209` e testes | trocar `sqlc.arg(user_id)` por `sqlc.arg(user_id)::uuid` no `VALUES`: o parâmetro continua `uuid.UUID` (conferido). A aplicação nunca grava NULL. |
| `DisableEmailChannelsCreatedBy` (`queries/channels.sql:97`) | idem no `WHERE` | `sqlc.arg(user_id)::uuid`. NULL nunca casa, que é o certo |
| `internal/notify/dispatcher.go:575` (auditoria `notification.failed`) | `n.UserID` é o criador do **canal** | `UserID: n.UserID` (o campo de `audit_log` já é anulável). Canal sem criador grava a auditoria com `user_id` NULL |
| `queries/incidents.sql:59` (`ListDeliverableChannelsForIncident`, ramo legado) | `c.user_id = COALESCE(t.user_id, h.user_id)` dá NULL e não casa | só comentário: recurso ou canal sem criador não casa pelo ramo legado (fail closed). O ramo é inalcançável desde o backfill da 00044 e sai no PR 7 |
| `guardar_notificacao_no_projeto` (00043) | `recurso_dono IS NULL` descartaria o aviso do recurso cujo criador excluiu a conta (R1 do plano do PR 7) | trocar na 00055 (abaixo) |
| `guard_user_id_imutavel` (00031) | o `SET NULL` da FK é um UPDATE e daria 42501 | trocar na 00055 (abaixo) |
| `preencher_project_id_padrao` (00040, BEFORE INSERT) | lê `NEW.user_id`; ninguém insere NULL | nada (sai no PR 7) |
| Testes que comparam `X.UserID != a` | não compilam | `filtro_dono_canais_test.go:39`, `filtro_dono_heartbeats_test.go:39`, `filtro_dono_paginas_test.go:162`, `filtro_dono_test.go:86` e `:376`, `notify_rls_test.go:288`: comparar `X.UserID == nil \|\| *X.UserID != a` |
| Não são leitores | — | `projects.pending_titular_id` (4.3) já é anulável com `SET NULL`; `cota_do_receptor`/`cota_urls_com_regra_do_receptor` (00051) e as funções da 00045 contam por projeto; `internal/exportacao` (6.4) não lê; nenhum DTO da API expõe o criador |

**Arquivos**
- Criar:
  - `internal/storage/migrations/00055_exclusao_de_conta_expand.sql`;
  - `internal/storage/testdb/usuario.go`;
  - `internal/storage/exclusao_expand_test.go`;
  - `internal/notify/canal_sem_criador_test.go`.
- Alterar:
  - `internal/storage/queries/{targets,heartbeats,channels,statuspages}.sql` (os casts) e `incidents.sql` (o comentário); `make sqlc`;
  - `internal/notify/dispatcher.go`;
  - os seis testes da tabela acima;
  - `internal/storage/guarda_notificacao_projeto_test.go` (dois testes novos da guarda).
- Trocar o `DELETE FROM users` direto pelo helper:
  - `testdb.ApagarUsuario`: `internal/auth/provas_test.go:431`, `internal/httpapi/auth_lacunas_integration_test.go:230`, `internal/storage/convites_rls_test.go:251`, `heartbeat_rls_test.go:582`, `target_tls_test.go:245`;
  - `internal/storage/project_id_recursos_test.go:228` (`TestDeletingUserTakesDefaultProjectAlong`): usar `ApagarUsuario` e corrigir o comentário. Os recursos saem pela cascata do `project_id`; o caminho do `user_id` passou a `SET NULL`;
  - `testdb.ApagarProjetosDoTitular` **antes** do `DELETE` que já existe: `internal/httpapi/risco6a10_internal_test.go:42` (o `DELETE` roda no tracer, noutra conexão) e `totp_prova_integration_test.go:290` (roda numa tx com `LOCK TABLE users`). Os dois apagam só a linha de `users`, que o `RESTRICT` deixa passar quando não sobrou projeto.

**Interfaces**
- Produz `internal/storage/testdb/usuario.go`, pelo pool `Admin(t)` (superusuário, fora da RLS):
  - `ApagarProjetosDoTitular(t *testing.T, id uuid.UUID)`: `DELETE FROM projects WHERE titular_id = $1`;
  - `ApagarUsuario(t *testing.T, id uuid.UUID)`: o de cima, e depois `DELETE FROM users WHERE id = $1`.
- Produz a política `projects_do_projeto_delete`, que a Task 4 e a Task 6 usam.
- Produz `projects_titular_id_fkey ... ON DELETE RESTRICT` e `<t>_user_id_fkey ... ON DELETE SET NULL`, que a Task 6 assume.

**Esboço da 00055.** Um arquivo só, porque o goose roda cada arquivo numa transação. Sem `NOT VALID` + `VALIDATE`: na mesma transação o `ACCESS EXCLUSIVE` do `DROP CONSTRAINT` fica até o commit de qualquer jeito, e as tabelas são pequenas. Se o `lock_timeout` estourar (o sondador segura linhas de `targets`), a migration desiste inteira, o boot do binário novo cai, o anterior segue servindo e rodar de novo resolve.
```sql
-- +goose Up
SET LOCAL lock_timeout = '5s';

-- 1. Quem criou o recurso pode excluir a conta: o recurso fica no projeto, com
--    user_id NULL. A ação da FK é um UPDATE feito pelo dono da tabela e não
--    passa pela RLS (nem com FORCE).
ALTER TABLE targets ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT targets_user_id_fkey,
    ADD CONSTRAINT targets_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
-- idem heartbeats, notif_channels, status_pages

-- 2. Segunda barreira (B5): apagar o titular sem apagar antes os projetos dele dá 23503.
ALTER TABLE projects DROP CONSTRAINT projects_titular_id_fkey,
    ADD CONSTRAINT projects_titular_id_fkey FOREIGN KEY (titular_id) REFERENCES users(id) ON DELETE RESTRICT;

-- 3. 00031: a troca de dono continua proibida; NULL só quando a conta já não
--    existe (é a ação da FK). users não tem RLS: o NOT EXISTS vê qualquer conta.
CREATE OR REPLACE FUNCTION guard_user_id_imutavel() RETURNS trigger
LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.user_id IS DISTINCT FROM OLD.user_id
       AND NOT (NEW.user_id IS NULL
                AND NOT EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id)) THEN
        RAISE EXCEPTION 'O dono (user_id) de % não muda.', TG_TABLE_NAME USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END $$;

-- 4. 00043 (R1): "recurso escondido" passa a ser "nenhum de alvo/heartbeat
--    casou" (recurso_id NULL), e não user_id NULL. IF NOT FOUND não serve: com o
--    incidente visível, o LEFT JOIN devolve uma linha mesmo com o recurso
--    escondido. No ramo legado (algum project_id NULL), recurso sem criador
--    descarta: NULL IS DISTINCT FROM NULL é falso e entregaria o aviso.
CREATE OR REPLACE FUNCTION guardar_notificacao_no_projeto() ... -- mesmo cabeçalho da 00043
DECLARE recurso_id uuid; recurso_projeto uuid; recurso_dono uuid; canal_projeto uuid; canal_dono uuid;
BEGIN
    IF NEW.incident_id IS NULL THEN RETURN NEW; END IF;
    SELECT COALESCE(t.id, h.id), COALESCE(t.project_id, h.project_id), COALESCE(t.user_id, h.user_id)
      INTO recurso_id, recurso_projeto, recurso_dono
      FROM incidents i
      LEFT JOIN targets t    ON t.id = i.target_id
      LEFT JOIN heartbeats h ON h.id = i.heartbeat_id
     WHERE i.id = NEW.incident_id;
    IF recurso_id IS NULL THEN
        RAISE WARNING 'notificação descartada: canal % fora do projeto do incidente %', NEW.channel_id, NEW.incident_id;
        RETURN NULL;
    END IF;
    SELECT c.project_id, c.user_id INTO canal_projeto, canal_dono FROM notif_channels c WHERE c.id = NEW.channel_id;
    IF NOT FOUND
       OR (recurso_projeto IS NOT NULL AND canal_projeto IS NOT NULL
           AND recurso_projeto IS DISTINCT FROM canal_projeto)
       OR ((recurso_projeto IS NULL OR canal_projeto IS NULL)
           AND (recurso_dono IS NULL OR recurso_dono IS DISTINCT FROM canal_dono)) THEN
        RAISE WARNING ...; RETURN NULL;   -- a mesma mensagem
    END IF;
    RETURN NEW;
END $$;

-- 5. Excluir projeto (Task 4) e os projetos da conta (Task 6), sob InProjectTx.
CREATE POLICY projects_do_projeto_delete ON projects FOR DELETE
    USING (id = NULLIF(current_setting('app.project_id', true), '')::uuid);

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP POLICY projects_do_projeto_delete ON projects;
-- corpos literais da 00043 e da 00031 (CREATE OR REPLACE)
-- FK do titular de volta a ON DELETE CASCADE; FKs de user_id de volta a CASCADE;
ALTER TABLE targets ALTER COLUMN user_id SET NOT NULL;   -- ×4, por último
```
- **Down com linha NULL:** sem bloco `DO`. A migration roda como dono das tabelas, sob `FORCE ROW LEVEL SECURITY`, e um `SELECT count(*)` sem escopo veria zero e deixaria passar. O `SET NOT NULL` varre a tabela sem RLS e falha sozinho com `column "user_id" of relation "<t>" contains null values` (23502). Como é tudo uma transação, nada fica pela metade. Escrever isso no comentário do Down.
- **`status_pages`** não tem o gatilho da 00031, e continua sem ele (fora do escopo).
- **`project_invitations.invited_by/accepted_by`** continuam `ON DELETE CASCADE`, de propósito: está no comentário da 00049 ("o convite de quem teve a conta apagada não sobrevive a ela").

- [ ] **Passo 1 — testes que falham** (`internal/storage/exclusao_expand_test.go`, salvo indicação):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirUsuarioAnulaUserIDDosRecursos` | `p := testdb.NovoProjeto(t, A, "Equipe")`; B entra como `member` (`testdb.Membro`) e cria, em `InProjectTx(B, p)`, um alvo, um heartbeat, um canal e a página de status. `testdb.ApagarProjetosDoTitular(t, B)` e depois `DELETE FROM users WHERE id = B` **pelo pool da aplicação, sem escopo**. As quatro linhas continuam (relidas pelo `Admin`) com `user_id` NULL e `project_id = p`; a linha de B em `project_members` sumiu. Se a ação da FK passasse pela RLS, o UPDATE não veria nada e o DELETE daria 23503. | manter `ON DELETE CASCADE` numa das quatro (as linhas somem) |
| `TestGuardaUserIDAindaRecusaTroca` | Em `InProjectTx(A, p)`, sobre o alvo criado por B (B existe): `UPDATE targets SET user_id = A` dá 42501; `SET user_id = NULL` dá 42501. Depois de `ApagarUsuario(t, B)`, `UPDATE ... SET user_id = A` sobre a linha NULL dá 42501 (NULL → valor continua proibido). | trocar a condição por `NEW.user_id IS NULL` (aceita qualquer NULL) |
| `TestApagarTitularDiretoRecusa23503` | `DELETE FROM users WHERE id = A` pelo `Admin`, com o Projeto padrão de A vivo, dá 23503 com `ConstraintName = "projects_titular_id_fkey"`; o projeto e os recursos continuam. | manter `ON DELETE CASCADE` no titular |
| `TestDownDaExclusaoExpand` | Banco vazio (`testdb.EmptyDatabase`) migrado até a 00055 (`versaoDaMigration(t, "exclusao_de_conta_expand")`, `storage.MigrateUpTo/DownTo`, como em `TestGuardaNotificacaoMigrationDownReverte`). Subteste "sem nulos": o Down volta `attnotnull`, `pg_get_constraintdef` das cinco FKs, o `prosrc` das duas funções e a lista de políticas de `projects` ao que eram na versão anterior. Subteste "com nulo": com um alvo de `user_id` NULL (gravado pelo `Admin`), o Down falha com `contains null values` e a coluna continua anulável. | Down sem o `SET NOT NULL` (o "sem nulos" vê a coluna anulável) |
| `TestNotificacaoComCriadorApagadoPassa` (em `guarda_notificacao_projeto_test.go`) | Alvo com incidente aberto e canal verificado, os dois no projeto `p` de A e criados por B; `ApagarUsuario(t, B)`; o INSERT em `notifications` sob `InProberTx` entra (`count = 1`) | manter o `IF recurso_dono IS NULL` |
| `TestNotificacaoLegadaSemProjetoESemCriadorDescarta` (idem) | Pelo `Admin` (com `app.project_id` ligado, para o gatilho da 00040 não preencher): alvo com incidente e canal, os dois com `project_id` NULL e `user_id` NULL. O INSERT sob `InProberTx` não grava nada. `TestNotificacaoLegadaSemProjetoPassaPeloCriador`, que já existe, continua verde. | tirar `recurso_dono IS NULL OR` do ramo legado |
| `TestDispatcherComCanalSemCriador` (`internal/notify/canal_sem_criador_test.go`) | Canal de e-mail criado por B no projeto de A, com notificação pendente; `ApagarUsuario(t, B)`; uma entrega com falha definitiva grava `notification.failed` em `audit_log` com `user_id` NULL e `entity_id` = canal, sem pânico e sem erro no `persistir` | trocar por `UserID: &uuid.UUID{}` quando `n.UserID` é nil (a FK de `audit_log.user_id` dá 23503 e a auditoria não entra) |

- [ ] **Passo 2:** `go test ./internal/storage/ ./internal/notify/ -run 'ExcluirUsuario|GuardaUserID|ApagarTitular|DownDaExclusao|CriadorApagado|SemProjetoESemCriador|CanalSemCriador'`. Esperado: FAIL (sem a migration, os testes falham no setup ou nas afirmações).
- [ ] **Passo 3:** escrever a migration, os casts, `make sqlc`, o `dispatcher.go`, o helper, e trocar os oito `DELETE FROM users` e os seis comparadores.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(storage): exclusão de conta preserva recursos em projetos alheios`.

**Fica para depois:** a exclusão de conta em si (6.3); o `COMMENT ON COLUMN` e o `NOT NULL` de `project_id` (PR 7, que no Passo 0 da T3 acha a guarda já corrigida e só a simplifica, conforme o R1 dele).

#### Task 4: `DELETE /api/v1/projects/{projectID}` (esforço M)

**Regras (spec, linha 105 "owner: tudo + membros e papéis, renomear e excluir o projeto"; B8):**
- Quem pode: **owner**, não só o titular (`PermManageProject`, a mesma do renomear). Trocar para "só o titular", se o dono pedir, é uma linha (`sc.UserID == titular`).
- Projeto padrão: 409 `default_project_protected`, enquanto existirem as rotas antigas (o 7.3 decide).
- Transferência pendente: não impede. A proposta some com a linha, e o pendente que tentar aceitar depois recebe 404.
- Confirmação: `{"name": "..."}`, comparado com `strings.TrimSpace(name) == projects.name`, com caixa e acentos exatos (o nome gravado já vem aparado por `ParseProjectName`). Vazio ou diferente dá 400 `fields[name] = mismatch`.

**Arquivos**
- Alterar:
  - `internal/storage/queries/projects.sql` e `make sqlc`;
  - `internal/tenancy/project.go` (erros), `ports.go`, `service.go`, `service_test.go` (o repositório falso ganha `Delete`);
  - `internal/tenancy/pgstore/members.go` (`Delete`, ao lado de `Rename`: arquivo que já abre `InProjectTx`, sem mudança no `guarda_escopo_test.go`);
  - `internal/httpapi/projecthandlers.go`, `routes.go`;
  - `internal/apierr/errors.go` e `web/src/test/api-falsa.ts` (`default_project_protected: 409`);
  - contratos: `corposEstritos()` (`"ProjectHandlers.Delete": {handler: noProjetoPadrao(projetos.Delete), valido: `{"name":"Projeto"}`}`), `TestEveryResourceRouteRejectsRevokedFamily` (`{"DELETE /api/v1/projects/{projectID}", noProjeto, map[string]string{"name": "Revogado"}}`; a matriz exige), `TestProtectedRoutesRequireAuthentication` (`{http.MethodDelete, "/api/v1/projects/" + uuid.NewString()}`).
  - **Não** entra em `corpoDaGemea`/`TestViewerGetsForbiddenOnEveryMutatingProjectRoute`: o prefixo das gêmeas é `/api/v1/projects/{projectID}/`, com a barra, e a rota não casa. O viewer é coberto pelo `TestExcluirProjetoSoOwner`. Não é POST que cria: fora do `TestContaNaoConfirmadaNaoCriaPorNenhumaRota`.
- Criar: `internal/tenancy/pgstore/exclusao_test.go`, `internal/httpapi/projeto_exclusao_integration_test.go`.

**Interfaces**
- Queries novas:
```sql
-- name: ProjectForDeletion :one
SELECT name, is_default FROM projects WHERE id = sqlc.arg(project_id) FOR UPDATE;
-- name: DeleteProject :execrows
DELETE FROM projects WHERE id = sqlc.arg(project_id);
```
- `tenancy.ErrDefaultProjectProtected`, `tenancy.ErrConfirmationMismatch` (em `project.go`).
- `ProjectRepository.Delete(ctx context.Context, actorID, projectID uuid.UUID, nomeConfirmado string, now time.Time) error`.
- `Service.Delete(ctx context.Context, actorID, projectID uuid.UUID, nomeConfirmado string) error`: apara o nome e passa `s.clk.Now()`.
- `apierr.CodeDefaultProjectProtected ErrorCode = "default_project_protected"`, 409, "O Projeto padrão não pode ser excluído."
- `DeleteProject` é consumida pela Task 6.

**Ordem dentro do `InProjectTx` (`pgstore.Store.Delete`):**
1. `InProjectTx`: `ActiveMembershipRole` (não membro → `ErrProjectNotFound`);
2. `travarEReler` (`stillon.members:<p>` e o papel relido sob a trava). `ErrNotMember` aqui (outra exclusão comitou enquanto esperava) vira `ErrProjectNotFound`;
3. `sc.Require(PermManageProject)` com o papel relido → `ErrForbidden`;
4. `ProjectForDeletion` (`FOR UPDATE`: espera as criações em voo, que seguram `FOR KEY SHARE`, e o renomear). `pgx.ErrNoRows` → `ErrProjectNotFound`;
5. `is_default` → `ErrDefaultProjectProtected`;
6. nome diferente → `ErrConfirmationMismatch`;
7. `DeleteProject`; `n != 1` é defeito (a linha está travada): `fmt.Errorf`;
8. `InsertAuditEntry{UserID: &actorID, Action: "project.deleted", Entity: "project", EntityID: &projectID, At: now}`.

Handler `ProjectHandlers.Delete`: `escopo` → `decodeJSON(projectRequest)` → `svc.Delete`. Respostas: 204; `ErrForbidden` 403 `forbidden`; `ErrProjectNotFound` 404 `not_found`; `ErrDefaultProjectProtected` 409; `ErrConfirmationMismatch` 400 `fields[name]=mismatch` (`campoInvalido(w, r, "name", "mismatch")`); o resto, `erroInterno`. Rota: `mux.Handle("DELETE /api/v1/projects/{projectID}", noProjeto(ph.Delete))`.

**Check em voo:** apagar o projeto apaga os alvos pela cascata, que para o sondador é igual a `DeleteTarget`: o 42501/23503 da gravação cai em `alvoApagado` (`internal/prober/scheduler.go:743-766`), já coberto por `TestDesfechoComAlvoApagadoNoMeioDoCiclo`. Sem teste novo: ele seria idêntico e falharia com a mesma sabotagem.

- [ ] **Passo 1 — testes que falham** (`projeto_exclusao_integration_test.go`, salvo indicação):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirProjetoSoOwner` | No projeto `p` de A (`testdb.NovoProjeto`), `viewer`, `member` e `manager` recebem 403 `forbidden` e `p` continua; um segundo `owner` (não titular) recebe 204 | `Require(PermEditMonitors)` (o `member` passa) |
| `TestExcluirProjetoPadraoRecusa409` | o titular, com o nome certo, no Projeto padrão: 409 `default_project_protected`; a linha e os recursos continuam | tirar a checagem de `is_default` |
| `TestExcluirProjetoExigeNomeConfirmado` | `{"name":"equipe"}` para "Equipe": 400 `fields[name]=mismatch`, nada muda; `{"name":"  Equipe  "}`: 204 | comparar com `strings.EqualFold` (o primeiro passa) |
| `TestExcluirProjetoLevaRecursosEConvites` | `p` com alvo e checks, heartbeat e eventos, canal com notificação pendente, página de status, convite pendente e um membro: depois do 204, nada disso existe (contado pelo `Admin`); o Projeto padrão de A e os recursos dele ficam iguais; `audit_log` tem `project.deleted` com `entity_id = p` e `user_id = A` | tirar a política `projects_do_projeto_delete` (o `DELETE` dá 0 linhas e cai no `n != 1`: 500) |
| `TestExcluirProjetoDeOutroInquilino404` | C, que não é membro, recebe 404 `not_found`, com o mesmo corpo de um projeto inexistente (`semTrace`) | trocar a ordem e chamar `Require` antes do `ActiveMembershipRole` (vira 403) |
| `TestExcluirProjetoLiberaCota` | A no teto de projetos do plano grátis (`LimitesDe(false).Projetos`); `POST /api/v1/projects` dá 409 `project_limit_reached`; depois de excluir um, o `POST` dá 201 | pular o `DeleteProject` e devolver nil |
| `TestExcluirProjetoComTransferenciaPendente` | A propõe a titularidade a O (owner); A exclui: 204; o `POST .../titular-transfer/accept` de O dá 404 | (prova de comportamento: a CHECK `projects_padrao_nao_transfere` e o gatilho `guard_projects_imutavel` não interferem no `DELETE`) |
| `TestExcluirProjetoRelePapelSobATrava` (`pgstore/exclusao_test.go`) | O `Admin` segura `pg_advisory_lock(hashtextextended('stillon.members:'\|\|p, 0))` numa conexão; o `Delete` do owner O bloqueia (`testdb.EsperarBloqueados(t, pool, 1, fim)`); o `Admin` rebaixa O a `member` e solta; o `Delete` devolve `ErrForbidden` e `p` continua | usar o `sc.Role` do `InProjectTx` em vez do relido por `travarEReler` |
| `TestExcluirProjetoSimultaneoUmSo` (`pgstore/exclusao_test.go`) | Com a mesma trava segura pelo `Admin`, dois `Delete` (A e O, ambos owners) bloqueiam (`EsperarBloqueados(…, 2, …)`); ao soltar, um devolve nil e o outro `ErrProjectNotFound` | não traduzir o `ErrNotMember` de `travarEReler` (o segundo devolve `ErrNotMember`) |

- [ ] **Passo 2:** `go test ./internal/tenancy/... ./internal/httpapi/ -run 'ExcluirProjeto|Estrito|RejectsRevokedFamily|ProtectedRoutesRequireAuthentication'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar; código novo em `apierr` e no `ERROS_DO_SERVIDOR`.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test` e `cd web && npm test -- --run api-falsa` (a paridade dos códigos).
- [ ] **Passo 5:** commit `feat(projetos): owner exclui projeto confirmando o nome`.

**Fica para depois:**
- Botão e diálogo no painel (6.5, D1). O zod do painel ainda não conhece `pending_titular`.
- Uma criação de recurso que chega **durante** a exclusão espera o `FOR KEY SHARE` e, depois do commit, recebe `pgx.ErrNoRows` de `ProjectTitular` (`targets/service.go:148`, `heartbeat/service.go:236`, `notify/service.go:273`) ou 23503 da FK: hoje vira 500. Não há dado órfão, e a próxima tentativa dá 404. Traduzir para `ErrProjectNotFound` toca três serviços que o 5.2 está reescrevendo; fica para depois do 5.2 (risco aceito, anotado no PR).

### Sub-PR 6.3 — Excluir conta

#### Task 5: Escopo `InAccountDeletionTx` (esforço S)

**Arquivos**
- Alterar: `internal/storage/scope.go`.
- Teste: `internal/storage/scope_exclusao_test.go`.

**Interfaces**
- Produz:
```go
type EntrarNoProjeto func(ctx context.Context, projectID uuid.UUID) (role string, err error)
func InAccountDeletionTx(ctx context.Context, b Beginner, userID uuid.UUID,
    fn func(q *db.Queries, entrar EntrarNoProjeto) error) error
```
- Abre no escopo do usuário (`ScopeToUser`).
- `entrar` roda `ActiveMembershipRole` e só depois `ScopeToProject`. Se ela não for membro, devolve `tenancy.ErrNotMember` sem tocar no GUC.

- [ ] **Passo 1 — teste:** `TestEscopoDeExclusaoSoEntraEmProjetoDoUsuario`.
  - `entrar` num projeto alheio devolve `ErrNotMember`.
  - Depois disso, um `SELECT` em `targets` ainda não enxerga nada daquele projeto.
  - Sabotagem: chamar `ScopeToProject` antes da checagem.
- [ ] **Passo 2:** o teste falha.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** o teste passa, e o `guarda_escopo_test` continua verde.
- [ ] **Passo 5:** commit `feat(storage): escopo da exclusão de conta`.

#### Task 6: `account.ExcluirConta` e `PreviaDaExclusao` (esforço L)

**Arquivos**
- Criar: `internal/account/exclusao.go`, `internal/account/exclusao_test.go`, `internal/storage/queries/exclusao.sql`.
  - `ListTitularProjectsForDeletion :many`: `id, name` com `titular_id = $1`, `ORDER BY id`.
  - `ListNonTitularMemberships :many`.
  - `DeleteUserAccount :execrows`.
  - A query de canais de e-mail conforme o D4.

**Interfaces**
- Consome: `InAccountDeletionTx` (Task 5), `DeleteProject` (Task 4), `CountMembersBesidesTitular`, `LockUserSessions`, `LockTitularProjects`, `LockProjectMembers`, `travarFamiliaViva`, `provarSegundoFator`.
- Produz:
```go
type ProjetoResumo struct { ID uuid.UUID; Nome string }
type PreviaDaExclusao struct { Bloqueantes, Apagados []ProjetoResumo }
type ErroDeExclusaoBloqueada struct { Projetos []ProjetoResumo } // implementa error
var ErrContaDoOperador = errors.New("account: a conta do operador não se exclui pela API")
func (s *Service) PreviaDaExclusao(ctx context.Context, userID uuid.UUID) (PreviaDaExclusao, error)
func (s *Service) ExcluirConta(ctx context.Context, userID, familyID uuid.UUID,
    senha, codigo string, ipHash []byte) (emailAntigo string, err error)
```

**Ordem do `ExcluirConta`** (espelha o `ChangePassword`):

*Antes da transação*
1. `FamilyIsLive`.
2. `PreviaDaExclusao`: se houver bloqueantes, `ErroDeExclusaoBloqueada` (B12).
3. Lê o hash.
4. `verifyPassword`.
5. `provarSegundoFator`.

*Dentro da `InAccountDeletionTx`*
1. `LockUserSessions`, `travarFamiliaViva`.
2. Relê o hash e compara com o verificado; se mudou, `ErrInvalidCredentials`.
3. `UserIsOperator` dá `ErrContaDoOperador`.
4. `LockTitularProjects(user)`.
5. Para cada projeto de que é titular: `entrar` + `LockProjectMembers` + contagem. Se houver bloqueantes, `ErroDeExclusaoBloqueada` (rollback).
6. Para cada um: `entrar` + `DeleteProject`.
7. Para cada vínculo em que não é titular: `entrar` + `LockProjectMembers` + canais (D4).
8. `DeleteUserAccount`, que precisa afetar exatamente 1 linha.
9. Auditoria `user.deleted` com `user_id` NULL e `entity_id` = id antigo (D3).

O e-mail de aviso (D8) sai no handler, depois do commit.

- [ ] **Passo 1 — testes que falham (integração):**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirContaApagaProjetosSoDela` | projetos, alvos e checks dela somem; a linha em `users` some; `InsertSignupUser` com o mesmo e-mail funciona (e-mail liberado) | pular o `DeleteProject` (o RESTRICT dá 23503) |
| `TestExcluirContaBloqueiaTitularDeProjetoCompartilhado` | `errors.As(err, &ErroDeExclusaoBloqueada{})` com o projeto listado, mesmo havendo outro owner; nada é apagado | pular a contagem (o erro vira 23503, não o tipo) |
| `TestExcluirContaDeMembroPreservaRecursosNoProjetoAlheio` | os recursos dela no projeto de A ficam com `user_id` NULL e o projeto de A continua | apagar os recursos por `user_id` |
| `TestExcluirContaCorreComAceiteDeConvite` | o admin segura `stillon.members:<p>`; a exclusão bloqueia (`testdb.EsperarBloqueados`); o aceite de convite grava um membro; ao soltar, a exclusão devolve `ErroDeExclusaoBloqueada` e o projeto continua. Antes, confira que o aceite do 4.2 pega `LockProjectMembers`. | contar antes de travar |
| `TestExcluirContaExigeSenhaE2FA` | senha errada dá `ErrInvalidCredentials`; com 2FA ligado e sem código, o erro do `ChangePassword`; um código de recuperação é aceito e fica consumido | não chamar `provarSegundoFator` |
| `TestExcluirContaCASDaSenha` | o hash trocado entre a verificação e a transação dá `ErrInvalidCredentials` | não reler o hash |
| `TestExcluirContaRecusaOperador` | `ErrContaDoOperador` | tirar a checagem |
| `TestExcluirContaAnulaTransferenciaPendente` | `pending_titular_id` (4.3) que apontava para ela vira NULL | (prova de FK) |
| `TestExcluirContaTrataCanaisDeEmailConformeD4` | segue a opção escolhida no D4 | inverter a regra |
| `TestExcluirContaGravaAuditoriaSemDadoPessoal` | `user.deleted` com `entity_id` certo, sem e-mail e sem `ip_hash` (D3) | gravar o `ipHash` |

- [ ] **Passo 2:** rodar `go test ./internal/account/ -run 'ExcluirConta|Previa'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(conta): exclusão de conta com prévia e bloqueio do titular`.

#### Task 7: Rotas `GET /me/deletion-preview` e `DELETE /me` (esforço M)

**Arquivos**
- Criar: `internal/httpapi/exclusaohandlers.go`, `internal/httpapi/exclusao_integration_test.go`.
- Alterar: `routes.go`, `apierr/errors.go` (`account_deletion_blocked`, `operator_account`), `api-falsa.ts`, `corposEstritos()`, `TestProtectedRoutesRequireAuthentication`.

**Interfaces**
- Consome: `ExcluirConta`, `PreviaDaExclusao` (Task 6); `provasDaFamilia` (`reservar`, `errou`, `Succeed`); `apagarCookieDeRefresh`; o `AccountMailer` para o aviso (D8, sem bloquear a resposta).
- Corpo estrito: `{password string, totp_code string}`.

- [ ] **Passo 1 — testes que falham:**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirContaPelaAPI` | 204; `Set-Cookie` de refresh com `Max-Age=0`; o **mesmo access token** em `GET /api/v1/me` dá 401 (o `viva` não acha a sessão) | não apagar o cookie |
| `TestExcluirContaProvaErradaContaNaFamilia` | 4 senhas erradas dão 401 cada; a 5ª revoga a família e o refresh falha | não chamar `errou` |
| `TestExcluirContaBloqueada409` | 409 `account_deletion_blocked`; a prévia lista o projeto em `blocking_projects` | mapear para 500 |
| `TestPreviaDaExclusaoSeparaBloqueantesEApagados` | os dois arrays com `id` e `name` | inverter as listas |
| `TestExcluirContaEnviaAvisoDepoisDoCommit` | o mailer falso recebe 1 aviso; com a exclusão bloqueada, recebe 0 (D8) | enviar antes do commit |

- [ ] **Passo 2:** rodar `go test ./internal/httpapi/ -run 'ExcluirConta|PreviaDaExclusao|ProtectedRoutes|TodoHandlerComCorpo'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(api): rotas da exclusão de conta`.

### Sub-PR 6.4 — Exportar

#### Task 8: Pacote `internal/exportacao` (esforço M)

**Arquivos**
- Criar: `internal/exportacao/exportacao.go`, `internal/exportacao/exportacao_test.go`.

**Interfaces**
- Produz:
  - `exportacao.Novo(pool *pgxpool.Pool, clk clock.Clock) *Servico` (usar o tipo de relógio que o `account` já usa);
  - `func (s *Servico) Escrever(ctx context.Context, userID uuid.UUID, w io.Writer) error`.
- Reaproveita as queries sqlc de listagem. Os DTOs são próprios do pacote; não importa `httpapi`.
- Formato versão 1:
```json
{"format":"stillon-export","version":1,"generated_at":"…",
 "account":{"id","email","email_verified","totp_enabled","created_at","terms_version","terms_accepted_at"},
 "sessions":[{"id","created_at","last_used_at","expires_at"}],
 "audit":[{"action","entity","entity_id","at"}],
 "memberships":[{"project_id","project_name","role","is_titular"}],
 "projects":[{"id","name","is_default","created_at","members":[{"email","role"}],
   "invitations":[{"email","role","expires_at"}],"targets":[…],"heartbeats":[…],
   "channels":[{"id","kind","hint","email","enabled"}],"status_pages":[…],"incidents":[…],"rollups":[…]}]}
```
- `projects` traz só os projetos onde o papel dela é `owner`. Os outros aparecem só em `memberships`.
- Nunca entram:
  - hash de senha, segredo TOTP, códigos de recuperação;
  - hashes de token, `ip_hash`;
  - URL do webhook (vai só o `hint`);
  - valores de header (vão só os nomes, com o valor `"[omitido]"`);
  - token de ping;
  - checks brutos (D5-A).
- Cada projeto é lido no seu `InProjectTx`, sem snapshot único; o comentário documenta isso.
- Erro depois do primeiro byte: devolve o erro e o handler faz `panic(http.ErrAbortHandler)`, para o download falhar em vez de chegar um JSON truncado.

- [ ] **Passo 1 — testes que falham:**

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExportacaoTemFormatoVersionado` | `format`, `version == 1`, `generated_at` igual ao relógio | omitir `version` |
| `TestExportacaoChavesDaVersao1` | o conjunto de chaves de topo e de `projects[0]` é exatamente o da lista acima | acrescentar uma chave |
| `TestExportacaoIncluiProjetosOndeEOwner` | owner não titular aparece em `projects`; projeto onde é editor só em `memberships` | filtrar por titular |
| `TestExportacaoNaoVazaSegredoNemProjetoAlheio` | semeia `https://discord.com/api/webhooks/123/segredo`, o header `Bearer segredo-xyz`, o token de ping, o segredo TOTP, um código de recuperação, o hash da senha, o `ip_hash` (hex e base64) e um projeto alheio "Projeto-Alheio"; **nenhuma** dessas strings aparece nos bytes | exportar a URL do webhook |

- [ ] **Passo 2:** rodar `go test ./internal/exportacao/`. Esperado: FAIL.
- [ ] **Passo 3:** implementar. Um `json.Encoder` por seção, com o objeto externo escrito à mão.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(conta): exportação dos dados da conta`.

#### Task 9: Rota `GET /api/v1/me/export` (esforço S)

**Arquivos**
- Criar: `internal/httpapi/exportacaohandlers.go`, mais o teste de integração.
- Alterar: `routes.go` (`Deps` ganha `Exportacao`; `nil` dá pânico como as outras dependências), `TestProtectedRoutesRequireAuthentication`.

**Interfaces**
- Limite: 1 por 10 minutos, rajada de 2, por usuário.
  - Com o PR 5 mesclado: uma chave nova em `middleware.Orcamentos`.
  - Sem ele: `RateLimitUser`.
- Headers:
  - `Content-Type: application/json`;
  - `Content-Disposition: attachment; filename="stillon-export-AAAA-MM-DD.json"`;
  - `Cache-Control: no-store`.
- Auditoria `account.exported`.

- [ ] **Passo 1 — testes:**
  - `TestExportarPelaAPIAnexoSemCache`: headers exatos, e o corpo passa no `json.Valid`. Sabotagem: tirar o `no-store`.
  - `TestExportarTemLimitePorUsuario`: a 3ª chamada na janela dá 429 e a de outro usuário dá 200. Sabotagem: tirar o limite.
- [ ] **Passo 2:** os testes falham.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(api): rota de exportação`.

### Sub-PR 6.5 — Painel

#### Task 10: Design das telas de conta (para e espera o dono) (esforço M)

- Skills: `frontend-design:frontend-design`, `design-skills:ux-writing`, `design-skills:interaction-design`, `design-skills:design-systems`, `design-skills:accessibility-audit` (WCAG 2.2 AA).
- Entrega:
  - as duas opções do D1 em maquete no painel local;
  - os textos de exportar, prévia, bloqueio (com link para a transferência do 4.3), confirmação e sucesso;
  - o texto do aviso por e-mail (D8);
  - a tipografia das páginas legais.
- **PARE** e apresente ao dono. Só siga para a Task 11 com o D1 decidido.

#### Task 11: Telas de exportar, excluir conta e excluir projeto (esforço M)

**Arquivos**
- Criar: `web/src/features/configuracoes/SeusDados.tsx`, `ExclusaoDeConta.tsx`.
- Alterar:
  - `PaginaConfiguracoes`;
  - a tela de configurações do projeto (onde está o renomear);
  - o cliente da API (schemas zod da prévia);
  - `api-falsa.ts`;
  - `web/e2e/jornadas.spec.ts`, `web/e2e/a11y.spec.ts`.

**Interfaces**
- Exportar: `fetch`, depois `Blob`, depois `<a download>`. O 429 vira uma mensagem com o prazo.
- Excluir conta:
  - `useQuery` da prévia;
  - mutação `DELETE /me`;
  - no 204: limpa o cache do TanStack Query e vai para `/login` com um aviso.
- Excluir projeto: o botão só aparece para owner e nunca no projeto padrão.

- [ ] **Passo 1 — testes (Vitest + MSW):**
  - `exportar baixa o arquivo`;
  - `exclusão bloqueada mostra os projetos e o caminho da transferência`;
  - `exclusão pede o código quando a conta tem 2FA`;
  - `exclusão concluída sai da sessão`;
  - `excluir projeto exige digitar o nome`;
  - `projeto padrão não oferece excluir`.
  - Cada um com a sabotagem correspondente: remover a checagem no componente.
  - E2E: a jornada "cria conta → exclui conta → e-mail livre para novo cadastro".
  - axe nas telas novas.
- [ ] **Passos 2 a 4:** falha, implementação, verde (`make test` e o E2E).
- [ ] **Passo 5:** commit `feat(painel): exportar, excluir conta e excluir projeto`.

### Sub-PR 6.6 — Ligar o cadastro público em produção (por último)

#### Task 12: Manifesto, testes de infraestrutura e runbook (esforço S de código)

**Pré-requisitos**
- 6.1–6.5 no ar.
- D2 aprovado (o texto continua com "[operador]").
- D6 decidido.

**6.6a (código)**
- `deploy/coolify/app.json`: acrescentar `ACCOUNT_EMAIL_FROM: ${ACCOUNT_EMAIL_FROM:-}`, `TURNSTILE_SITE_KEY: ${TURNSTILE_SITE_KEY:-}` e `TURNSTILE_SECRET_KEY: ${TURNSTILE_SECRET_KEY:-}`.
- `internal/config/manifestos_coolify_test.go`: remover as três entradas de `diferencasAceitas` e a constante `motivoCadastro`.
- `internal/config/infra_fixada_test.go` (`variaveisDoRecurso`): os três nomes com valores sintéticos.
  - Os valores do Turnstile **não** podem começar com `1x00000000`, `2x00000000` nem `3x00000000`, que a produção recusa. Exemplo: `0x4AAAAAAAsintetico`.
  - O `ACCOUNT_EMAIL_FROM` precisa ser um endereço válido no formato do D6.
- `docs/deploy/vps.md`: reescrever "Cadastro público: Turnstile e remetente de conta" com o runbook abaixo.
- Não leva `[skip ci]`: tem código e configuração.

**6.6b (depois do Passo 7)**
- Atualizar `deploy/coolify/infra-fixada` para o SHA do merge do 6.6a.
- Registrar no `CLAUDE.md` que o cadastro está ligado e qual é o remetente.

**Testes do 6.6a**
- `TestOAppDesteCommitSobeComOManifestoDaArvore` e `TestOAppDesteCommitSobeNaInfraestruturaFixada` verdes.
- Sabotagem: tirar um dos três nomes do `variaveisDoRecurso` deve reprovar o primeiro.

**Runbook (um passo por vez, cada um com um Confira)**

0. **Antes de tudo (o dono).** Nunca cole uma chave no chat. Copie do painel direto para o Bitwarden e do Bitwarden direto para o Coolify.
1. **Bitwarden.** Crie o item "StillOn / Turnstile" na pasta "StillOn", com os campos "site key" e "secret key" (vazios por enquanto).
   - **Confira:** o item aparece na pasta.
2. **Cloudflare.** Turnstile → Add widget: nome "StillOn", hostname `stillon.tech`, modo Managed. Copie as duas chaves para o item do passo 1.
   - **Confira:** o widget lista o hostname `stillon.tech` e o item do Bitwarden tem os dois campos preenchidos.
3. **Remetente (D6).**
   - **Opção A:** no Resend → Domains, confira que `avisos.stillon.tech` está Verified. Em API Keys, confira que a chave em uso tem "Sending access" e que o domínio dela cobre `avisos.stillon.tech`.
   - **Opção B:** Add domain `conta.stillon.tech`. Crie os registros em Hostinger → **Registros DNS** e clique em Verify. Se a chave atual não cobrir o domínio novo, crie outra com "Sending access" para os dois domínios, guarde-a em "StillOn / Resend" e troque o `RESEND_API_KEY` no passo 4. Só apague a chave antiga depois do passo 8.
   - **Confira:** domínio Verified. Veja também, no painel, o limite de domínios e de envios do plano.
4. **Coolify.** Recurso do app → Environment Variables. Acrescente `ACCOUNT_EMAIL_FROM` (o valor do D6), `TURNSTILE_SITE_KEY` e `TURNSTILE_SECRET_KEY` (marcada como segredo), colando do Bitwarden. Não faça Redeploy: o `app.json` atual ainda não repassa essas variáveis.
   - **Confira:** os três nomes aparecem na lista.
5. **Builder:** abre o 6.6a, espera o CI verde e faz o merge.
   - **Confira:** a run `Coolify release` verde, e `curl -s https://stillon.tech/api/v1/auth/signup-config` ainda mostra `"enabled":false` (o recurso continua no commit de infraestrutura antigo).
6. **Passo 7 (atualizar o commit de infraestrutura).**
   - Confira que a fila da VPS não tem `pending.json` e que nenhuma `Coolify release` está em andamento (`gh run list --workflow coolify.yml --limit 5`).
   - Revise `git diff <infra-fixada atual>..<SHA do merge> -- deploy/coolify/`.
   - No recurso, troque o commit de infraestrutura para o SHA do merge e publique.
   - **Confira:**
     - o deploy está `finished`;
     - `curl -s -o /dev/null -w '%{http_code}' https://stillon.tech/readyz` devolve `200`;
     - `curl -s https://stillon.tech/api/v1/auth/signup-config` mostra `"enabled":true` e `terms_version` (a site key é pública e pode aparecer).
7. **Builder:** abre o 6.6b (`infra-fixada` + `CLAUDE.md`).
   - **Confira:** CI verde e merge feito.
8. **Cadastro real.** O dono, numa janela anônima e com um e-mail secundário dele:
   - faz o cadastro em `/signup` marcando o aceite;
   - recebe a confirmação vinda do remetente do D6 (olhe também o spam) e confirma;
   - abre `/termos` e `/privacidade`;
   - exclui essa conta pelo painel.
   - **Confira:** os dois e-mails chegaram (confirmação e aviso do D8), a exclusão deu certo e o mesmo e-mail pode se cadastrar de novo.
9. **Se der errado.** Volte o commit de infraestrutura do recurso para o SHA anterior (Passo 7 ao contrário). O `app.json` antigo não repassa as variáveis e o cadastro desliga. **Não** apague só uma das chaves do Turnstile no Coolify: a produção recusa o par incompleto e o app não sobe.

---

## Verificação

- Em todo sub-PR: `go build ./... && go vet ./... && make test`.
- Nos sub-PRs com painel: também os alvos de teste e E2E do `web/` que o `Makefile` expõe.
- Depois de cada merge: run `Coolify release` verde e `readyz` 200.

## Autorrevisão

**Cobertura da spec**

| Requisito da spec | Onde |
|---|---|
| Exportar | Task 8, Task 9 |
| Excluir conta: senha + 2FA | Task 6, Task 7 |
| Bloqueio do último owner | B3 / Task 6 |
| Projetos só dela | Task 6 |
| Sessões revogadas | cascade + teste do `viva` em Task 7 |
| E-mail liberado | Task 6 |
| `audit_log.user_id` SET NULL | D3 / Task 6 |
| `/termos` e `/privacidade` com "[operador]" | Task 2 |
| Aceite gravado | Task 1 |
| Excluir projeto (adiado do PR 4) | Task 4 |
| Ligar o cadastro | Task 12 |

O destino de `user_id` nas tabelas de recurso fica para o contract do PR 7. Este plano só o torna anulável.

**Tipos**
- `ProjetoResumo` e `ErroDeExclusaoBloqueada` (Task 6) são os mesmos que a Task 7 usa.
- `EntrarNoProjeto` (Task 5) é o mesmo tipo consumido na Task 6.
- `DeleteProject` (Task 4) é reaproveitado na Task 6.

**Proporção:** os blocos de código ficam só no esboço da migration, nas assinaturas e no formato da exportação.

### Critical Files for Implementation
- internal/account/account.go (padrão do `ChangePassword` que o `ExcluirConta` segue; o novo `exclusao.go` fica ao lado)
- internal/storage/scope.go (escopo novo `InAccountDeletionTx`)
- internal/storage/migrations/00031_user_id_imutavel.sql (a trigger que precisa afrouxar na migration M+1)
- internal/httpapi/routes.go (rotas novas e cadeias)
- internal/config/infra_fixada_test.go (com `manifestos_coolify_test.go`, `deploy/coolify/app.json` e `docs/deploy/vps.md`, para ligar o cadastro no 6.6)
