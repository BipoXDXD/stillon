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

> **Revisado em 28/11 contra accb2fb4** (e contra b3765b99, a `main` com o 5.3 e o 6.4) **mais o plano revisado do 6.2 (`f9378323`)**. A branch parte de `f9378323`, que ainda não tem o 5.3: rebase na `main` antes da Task 5, e de novo na branch do 6.2 quando o código dele existir (a Task 6 consome `DeleteProject`, a política `projects_do_projeto_delete` e as FKs da 00055). Pré-voo com os rulings: `.superpowers/sdd/2026-11-28-pr6-exportar-excluir-legais/preflight-6.3.md`.

**Sem migration.** Tudo o que o 6.3 precisa no banco vem da 00055 do 6.2 (`SET NULL` nos recursos, `RESTRICT` no titular, política de DELETE em `projects`). Queries novas só. Se a revisão pedir migration, ela pega a 00057 provisória (renumerada antes do merge, contígua).

**Pré-requisito de deploy:** o 6.2 **publicado** (run do `Coolify release` verde) antes do merge do 6.3. O binário anterior ao 6.2 não lê `user_id` NULL, e o 6.3 é o primeiro a produzir NULL. O R1 do PR 7 foi resolvido no 6.2 (`recurso_id IS NULL`): o 7.2 deixou de ser pré-requisito.

**Ordem das travas da exclusão** (herdada da "Entrega ao 6.3" do 6.2; a ordem antiga, titular antes dos membros, entra em deadlock com o `AcceptTransfer` da mesma pessoa):
1. `LockUserSessions(U)` e a família viva (`travarFamiliaViva`).
2. `LockProjectMembers(p)` de **todos** os vínculos dela, em ordem crescente de `project_id`, inclusive os projetos de que é titular (o titular é sempre membro owner: FK `projects_titular_e_owner`, 00048).
3. `LockTitularProjects(U)`: congela o conjunto de projetos dela. `CreateProject` e `AcceptTransfer` para ela pegam essa trava.
4. **Relista** os vínculos sob as travas. Um vínculo que não estava na lista do passo 2 (projeto criado em outra aba nesse meio-tempo) faz a transação recomeçar (`errRefazerExclusao`, até 3 vezes). A trava de membros dele não pode ser tomada depois da 3.
5. Linhas de `projects` (o `DELETE` de cada projeto dela) **depois** da 3. É a única exceção à ordem global (3 antes de 4). Ela é segura porque ninguém segura a linha de um projeto cujo titular é U enquanto espera `projects:U`:
   - criar recurso pega `FOR KEY SHARE` na linha e depois as travas de alvos, heartbeats e canais, nunca `projects:<titular>`. O plano revisado do 5.2 mantém isso;
   - o `AcceptTransfer` pega `projects:<receptor>`, e o receptor nunca é o titular;
   - o `CreateProject` não trava linha de projeto.

   Anotar no PR: quem passar a pegar `projects:<titular>` depois da linha de um projeto quebra essa garantia.
6. O `DELETE FROM users` por último. Ele pega a linha de `users` com `FOR UPDATE` e espera os `FOR KEY SHARE` das FKs em voo, que nunca esperam uma trava da exclusão.

**Destino de cada tabela ligada à conta** (schema da `main` em b3765b99 + 00055; quem faz é a FK, salvo indicação):

| Tabela.coluna | Ação | Por quê |
|---|---|---|
| `sessions.user_id` | CASCADE | as sessões morrem; o access token em voo dá 401 no `viva` |
| `totp_recovery_codes.user_id` | CASCADE | segredo da conta |
| `session_family_proofs.user_id` | CASCADE | contador de provas; o `Succeed`/`Release` do handler depois do commit acham 0 linhas (inofensivo) |
| `account_tokens.user_id` | CASCADE | links pendentes de confirmação/redefinição morrem; o `Preparar` do e-mail na fila descarta |
| `project_members.user_id` | CASCADE | vínculos nos projetos alheios (os dos projetos dela saem com o projeto) |
| `project_invitations.invited_by` | CASCADE | convites que ela mandou, pendentes e aceitos (00049, de propósito) |
| `project_invitations.accepted_by` | CASCADE | convites que ela aceitou |
| `account_email_daily_by_user.user_id` (5.3) | CASCADE | **a linha sai** (ruling R3 do pré-voo): conta nova é id novo, então anonimizar não protege nada; o teto global continua |
| `audit_log.user_id` | SET NULL | D3 = A; o `ip_hash` das linhas antigas fica |
| `projects.pending_titular_id` (4.3) | SET NULL | proposta feita **a ela** some; o gatilho `guard_projects_imutavel` (00051) deixa limpar |
| `targets/heartbeats/notif_channels/status_pages.user_id` | SET NULL (00055) | recursos ficam no projeto alheio |
| `projects.titular_id` | RESTRICT (00055) | B5: a aplicação apaga os projetos dela antes (passo 8 abaixo) |
| `notif_channels` de e-mail criados por ela em projeto alheio | **aplicação** (D4 = B) | apaga os que têm o e-mail da conta; desliga os outros |
| `users` (e-mail, hash, segredo TOTP, aceite) | DELETE | a linha |

Fica, sem FK e de propósito:
- `ip_rate_limits`: HMAC do id nos baldes por usuário. Sai pela limpeza oportunista.
- Convites **para** o e-mail dela mandados por outros: são dado de quem convidou e vencem em 7 dias.
- Canais com o e-mail dela criados por outros: o D4 trata só os criados por ela.
- `audit_log.entity_id` = id dela em linhas de outros: id pseudônimo, que sai com a retenção de 12 meses.

**Conta titular de projeto com outros membros (B3, conferido contra a 4.3)**
- Bloqueia, mesmo havendo outro owner.
- Proposta pendente **feita por ela** (`pending_titular_id` = O no projeto dela): bloqueia, porque O é membro. O caminho é O aceitar, e então ela passa a owner comum e pode excluir.
  - A prévia marca `transfer_pending: true`.
  - O aceite e a exclusão disputam `members:p`, e quem chega depois relê (teste da Task 6).
- Proposta pendente **feita a ela** (ela é owner do projeto de A): não bloqueia. A FK anula a proposta.
  - Se ela aceitar em outra aba antes, a exclusão relista sob as travas, vê que agora ela é titular de `p` com A dentro e bloqueia.
- **Projeto padrão com membros:** bloqueia. A transferência não serve, porque a CHECK `projects_padrao_nao_transfere` recusa. O caminho é remover os membros.
  - A prévia marca `is_default: true` para o painel trocar o texto.
  - Depois do contract do PR 7 (D4 = A), excluir o projeto também resolve.
- Convite pendente no projeto dela, sem membro: não bloqueia. O convite morre com o projeto.

#### Task 5: Escopo `InAccountDeletionTx` (esforço S)

**Arquivos**
- Alterar:
  - `internal/storage/scope.go`;
  - `internal/storage/queries/scope.sql` (query nova) e `make sqlc`;
  - `internal/storage/guarda_escopo_test.go`.
- Criar: `internal/storage/scope_exclusao_test.go`.

**Interfaces**
```go
// EntrarNoProjeto liga app.project_id num projeto de que o usuário da
// transação é membro. Sem vínculo: tenancy.ErrNotMember, sem tocar no GUC.
type EntrarNoProjeto func(ctx context.Context, projectID uuid.UUID) error

func InAccountDeletionTx(ctx context.Context, b Beginner, userID uuid.UUID,
    fn func(q *db.Queries, entrar EntrarNoProjeto) error) error
```
- `uuid.Nil` dá `ErrNoUser`. Abre a transação, `ScopeToUser(userID)` e chama `fn`. Commit se `fn` devolver nil.
- `entrar`:
  - `uuid.Nil` dá `ErrNoProject`;
  - roda `MembershipRoleForAccountDeletion` e, só com a linha, `ScopeToProject`. Pode ser chamada várias vezes na mesma transação (troca de projeto).
- Query nova em `scope.sql`, rodando no escopo do usuário (`project_members_own_select`):
```sql
-- A pertença para a exclusão da conta: SEM o filtro de suspensão de
-- ActiveMembershipRole. Quem exclui a conta tem sessão viva (não está
-- suspensa), e o projeto de um titular suspenso ainda tem os canais dela (D4).
-- name: MembershipRoleForAccountDeletion :one
SELECT role FROM project_members WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id);
```
- Contratos:
  - `guarda_escopo_test.go` passa a enxergar o identificador `InAccountDeletionTx` (acrescentar ao `if no.Name == ...` de `usosDeEscopo`);
  - lista nova `chamadoresDeInAccountDeletionTx = map[string]string{"internal/storage/scope.go": "definição", "internal/account/exclusao.go": "exclusão de conta e a prévia (Task 6)"}`;
  - teste `TestInAccountDeletionTxOnlyInKnownCallers` no molde do `TestInProjectPgxTxOnlyInKnownCallers`, com a prova de que a varredura achou o uso em `scope.go`.
- `ScopeToProject` continua só em `scope.go`.

- [ ] **Passo 1 — testes que falham** (`scope_exclusao_test.go`):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestEscopoDeExclusaoSoEntraEmProjetoDoUsuario` | Os projetos: `pa` de A, com um alvo, e `pb` de B. Em `InAccountDeletionTx(B)`: <br>• `entrar(pa)` devolve `tenancy.ErrNotMember`; <br>• `current_setting('app.project_id', true)` continua `''`; <br>• `SELECT count(*) FROM targets WHERE project_id = pa` dá 0; <br>• `entrar(pb)` dá nil e o GUC vira `pb`; <br>• `entrar(pa)` de novo dá `ErrNotMember` e o GUC continua `pb`. | chamar `ScopeToProject` antes da conferência (o GUC vira `pa` e o alvo aparece) |
| `TestEscopoDeExclusaoEntraEmProjetoDeTitularSuspenso` | A é titular de `p` e B é `member`; `testdb.Suspender(t, A)`. `entrar(p)` dá nil, e `ActiveMembershipRole` para o mesmo par dá `pgx.ErrNoRows` (a diferença é de propósito). | usar `ActiveMembershipRole` em `entrar` |
| `TestInAccountDeletionTxOnlyInKnownCallers` | uso fora da lista reprova; a varredura acha o de `scope.go` | tirar `"internal/account/exclusao.go"` da lista depois da Task 6 (reprova) / tirar o identificador da varredura (reprova pela prova de enxergar) |

- [ ] **Passo 2:** `go test ./internal/storage/ -run 'EscopoDeExclusao|InAccountDeletionTx|OnlyScope|InUserTx|InProjectPgxTx'`. Esperado: FAIL (não compila).
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** os testes passam, e o `guarda_escopo_test` inteiro continua verde.
- [ ] **Passo 5:** commit `feat(storage): escopo da exclusão de conta`.

#### Task 6: `account.ExcluirConta` e `PreviaDaExclusao` (esforço L)

> **Leia antes o preâmbulo do Sub-PR 6.3** (ordem das travas, tabela de destinos, regras do B3): esta task o implementa, e o `task-brief` não o extrai.

**Arquivos**
- Criar:
  - `internal/account/exclusao.go`;
  - `internal/account/exclusao_test.go` (integração; pacote `account_test`, que pode importar `tenancy/pgstore`);
  - `internal/storage/queries/exclusao.sql` e `make sqlc`;
  - `internal/storage/exclusao_fks_test.go`.
- Alterar:
  - `internal/account/emails.go` (texto do aviso, D8);
  - `internal/account/export_test.go` (gancho, abaixo);
  - `internal/storage/teto_emails_conta.go` e `teto_emails_conta_test.go` (o 23503, abaixo).

**Por que um tipo novo, e não métodos em `account.Service`:** a regra D4 abre o `config_enc` dos canais e precisa do `*crypto.Box`. `account.NewService` tem 30 chamadores (CLI e testes), e nenhum precisa do cofre. `Exclusao` reaproveita os campos de `Service` (mesmo pacote: `pool`, `users`, `totp`, `verifyPassword`, `clk`).

**Interfaces**
- Consome:
  - `storage.InAccountDeletionTx` (Task 5);
  - do 6.2: `db.DeleteProject` (Task 4), a política `projects_do_projeto_delete` e as FKs da 00055 (Task 3);
  - `CountMembersBesidesTitular`, `LockProjectMembers`, `LockTitularProjects`, `UserIsOperator`, `GetAccount`, `DeleteChannel`, `DisableEmailChannelsCreatedBy`, `InsertAuditEntry`;
  - `travarFamiliaViva`, `provarSegundoFator`, `Service.FamilyIsLive`;
  - `notify.DestinoExportavel` (6.4: abre o selo e devolve o endereço do canal de e-mail);
  - `AccountMailer`.
- Produz:
```go
type ProjetoResumo struct{ ID uuid.UUID; Nome string }
type ProjetoBloqueante struct {
    ID uuid.UUID; Nome string
    Padrao bool                // remédio: remover os membros (o padrão não se transfere)
    TransferenciaPendente bool // ela já propôs; falta o outro aceitar
}
type PreviaDaExclusao struct {
    Operador    bool
    Bloqueantes []ProjetoBloqueante
    Apagados    []ProjetoResumo
}
type ErroDeExclusaoBloqueada struct{ Projetos []ProjetoBloqueante } // Error() fixo, sem nomes
var ErrContaDoOperador = errors.New("account: a conta do operador não se exclui pela API")

type Exclusao struct{ contas *Service; cofre *crypto.Box; mailer AccountMailer }
func NovaExclusao(contas *Service, cofre *crypto.Box, mailer AccountMailer) *Exclusao // nil em qualquer um: panic
func (e *Exclusao) Previa(ctx context.Context, userID uuid.UUID) (PreviaDaExclusao, error)
func (e *Exclusao) Excluir(ctx context.Context, userID, familyID uuid.UUID, senha, codigo string) error
```
- Erros de `Excluir`:
  - `ErrSessionGone`;
  - `ErrInvalidCredentials`;
  - `ErroDeExclusaoBloqueada`;
  - `ErrContaDoOperador`;
  - `auth.ErrArgon2Busy` (via `verifyPassword`);
  - o resto é erro interno.
- Sem `ipHash`: o D3 grava a auditoria sem IP. Com `contas.totp == nil`, `Excluir` recusa como o `ChangePassword`.
- Queries novas (`exclusao.sql`):
```sql
-- Os vínculos da pessoa, para a prévia e a exclusão da conta. Escopo do
-- usuário: project_members_own_select e projects_member_select. Sem o filtro
-- de suspensão do titular (ver MembershipRoleForAccountDeletion).
-- name: ListMembershipsForAccountDeletion :many
SELECT p.id, p.name, p.is_default,
       (p.titular_id = m.user_id)::boolean AS is_titular,
       (p.pending_titular_id IS NOT NULL)::boolean AS transfer_pending
  FROM project_members m JOIN projects p ON p.id = m.project_id
 WHERE m.user_id = sqlc.arg(user_id)
 ORDER BY p.id;

-- D4: os canais de e-mail que ela criou no projeto do escopo.
-- name: ListEmailChannelsCreatedBy :many
SELECT id, config_enc FROM notif_channels
 WHERE project_id = sqlc.arg(project_id)::uuid AND user_id = sqlc.arg(user_id)::uuid AND kind = 'email';

-- CAS da senha e a remoção numa linha só: 0 linhas = a senha mudou depois de
-- verificada. users não tem RLS.
-- name: DeleteUserAccount :execrows
DELETE FROM users WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(password_hash);
```

**`Previa`.** Roda numa `InAccountDeletionTx` só de leitura e sem travas:
- `UserIsOperator` → `Operador`;
- `ListMembershipsForAccountDeletion`;
- para cada projeto de que é titular, `entrar` e depois `CountMembersBesidesTitular`:
  - com algum membro, vai para `Bloqueantes`;
  - sem membro, vai para `Apagados`;
- as listas saem vazias, nunca nil.

**Ordem do `Excluir`** (espelha o `ChangePassword`)

*Antes da transação*
1. `contas.FamilyIsLive`. Morta → `ErrSessionGone`.
2. `Previa` (B12, só leitura):
   - `Operador` → `ErrContaDoOperador`;
   - algum bloqueante → `ErroDeExclusaoBloqueada`.

   Nenhum código de recuperação é gasto nesses casos.
3. `contas.users.ByID` → hash. `auth.ErrNotFound` → `ErrSessionGone`.
4. `verifyPassword`. Falso → `ErrInvalidCredentials`.
5. `provarSegundoFator`.

*Dentro da `InAccountDeletionTx`* (laço de até 3 tentativas, só para `errRefazerExclusao`; na 3ª, `fmt.Errorf` com "a lista de projetos mudou durante a exclusão")
1. `travarFamiliaViva`. Morta → `ErrSessionGone`.
2. `UserIsOperator` → `ErrContaDoOperador` (a checagem que vale).
3. `GetAccount` → e-mail (para o D4 e o D8).
4. `ListMembershipsForAccountDeletion` → `travados`. `LockProjectMembers` de cada um, em ordem crescente.
5. `LockTitularProjects(U)`.
6. `ListMembershipsForAccountDeletion` de novo → `atual`. Algum id fora de `travados` → `errRefazerExclusao`.
7. Para cada titular em `atual`: `entrar` + `CountMembersBesidesTitular`. Com algum bloqueante → `ErroDeExclusaoBloqueada` (rollback).
8. Para cada titular em `atual`:
   - `entrar`;
   - `DeleteProject`. `n != 1` é defeito (a trava de membros impede o 6.2 de apagar em paralelo);
   - auditoria `project.deleted` com `UserID: nil` e `entity_id` = projeto.
9. Para cada vínculo **não** titular em `atual`:
   - `entrar`;
   - `ListEmailChannelsCreatedBy`;
   - abrir cada um com `notify.DestinoExportavel(e.cofre, id, "email", sealed)`. Erro de selo → erro interno, porque apagar às cegas não serve;
   - endereço com `strings.EqualFold(endereco, email)` → `DeleteChannel`;
   - depois, `DisableEmailChannelsCreatedBy` desliga os que sobraram (D4 = B).
10. `DeleteUserAccount(id, hash verificado no passo 3)`:
    - 0 linhas → `ErrInvalidCredentials` (CAS; rollback de tudo);
    - 23503 aqui é defeito (sobrou projeto dela).
11. Auditoria `user.deleted`: `UserID: nil`, `Entity: "user"`, `EntityID: &userID`, `IpHash: nil` (D3).

*Depois do commit* (D8):
- `enviarEmailDeConta(ctx, e.mailer, email, assunto, corpo, EntregaDeEmail{})`.
- `Conta` = `uuid.Nil`: a conta já não existe, então só o teto global vale. Com conta, a reserva daria 23503.
- Falha no enfileiramento só vai para o log. A exclusão já aconteceu.

Texto (`emailDeContaExcluida()` em `emails.go`; o dono pode revisar no D1):
- Assunto: "Sua conta no StillOn foi excluída".
- Corpo: "Olá,\n\nA sua conta no StillOn foi excluída agora, junto com os projetos que eram só seus. O pedido veio de uma sessão aberta com a sua senha.\n\nSe não foi você, alguém sabia a sua senha: troque-a nos outros serviços em que a usa.\n\nStillOn\n".

**Gancho de teste** (`export_test.go`): `func (e *Exclusao) SetAntesDaTransacao(fn func())` roda entre o passo 5 de fora e a transação. É ele que permite trocar o hash (CAS) e montar a corrida do projeto novo.

**5.3: conta apagada com e-mail na fila.**
- Hoje `ReserveAccountEmailForUser` com o id de uma conta apagada dá 23503. O `liberar` loga "teto de e-mails de conta falhou" e descarta.
- O caso: uma verificação de canal que ela pediu e ainda está na fila.
- Correção: em `TetoDeEmailsDeConta.Reservar`, 23503 na reserva da conta vira `RecusaConta`, sem erro.

- [ ] **Passo 1 — testes que falham** (`exclusao_test.go`, salvo indicação). Senhas com o verificador rápido (`SetPasswordVerifier`), como nos testes de troca de senha.

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirContaApagaProjetosSoDela` | Setup: U com o Projeto padrão e "Solo", alvo com checks, heartbeat com eventos, canal com notificação pendente, página de status, convite pendente que ela mandou em "Solo". Depois de `Excluir` (nil): <br>• pelo `Admin`, 0 linhas em `projects WHERE titular_id = U`, nos recursos desses projetos e em `users WHERE id = U`; <br>• `contas.CreateUser(ctx, mesmoEmail, senha)` funciona (e-mail liberado). | pular o passo 8 (o `RESTRICT` dá 23503 no passo 10) |
| `TestExcluirContaLimpaAsTabelasDaConta` | Setup: U com 2FA ligado (códigos de recuperação), duas sessões, uma prova de família, um `account_tokens` pendente, uma linha em `account_email_daily_by_user` (reserva com conta U), membro do projeto de A, e uma linha de `audit_log` com `ip_hash`. Depois: 0 linhas em `sessions`, `totp_recovery_codes`, `session_family_proofs`, `account_tokens`, `account_email_daily_by_user`, `project_members` com `user_id = U`; a linha antiga de auditoria fica com `user_id` NULL e o mesmo `ip_hash` (D3 = A). | (prova de FK: tirar o passo 10 faz todas falharem) |
| `TestExcluirContaBloqueiaTitularDeProjetoCompartilhado` | "Equipe" de U com O (`owner`). `errors.As(err, &ErroDeExclusaoBloqueada{})`, com "Equipe" listado e `Padrao=false`; nada muda (projetos, `users`, sessões). O código de recuperação passado **não** é consumido (B12). | pular a contagem (o erro vira 23503) / checar o bloqueio só dentro da transação (o código é consumido) |
| `TestExcluirContaBloqueiaPadraoComMembro` | X (`viewer`) no Projeto padrão de U: bloqueado com `Padrao=true`; `Previa` igual | `Padrao` fixo em false |
| `TestExcluirContaComPropostaFeitaPorEla` | U titular de "Equipe" propôs a O (`pending_titular_id = O`): bloqueado com `TransferenciaPendente=true`. O aceita (`pgstore.Store.AcceptTransfer`); agora `Excluir` dá nil, "Equipe" continua com O titular e U fora | `TransferenciaPendente` fixo em false |
| `TestExcluirContaAnulaPropostaFeitaAEla` | A titular de "Equipe" propôs a U (owner). `Excluir` dá nil; "Equipe" tem `pending_titular_id` NULL e `titular_id = A`, e o gatilho não recusou | (prova de FK e do gatilho da 00051) |
| `TestExcluirContaNaoTravaComAceiteDeTransferencia` | Foco da ordem das travas. A titular de `p` propôs a U. O `Admin` segura `stillon.members:p`. `AcceptTransfer(U, p)` numa goroutine; `EsperarBloqueados(…, 1, …)`. `Excluir(U)` noutra; `EsperarBloqueados(…, 2, …)`. Solta. O aceite (primeiro da fila) devolve nil; a exclusão devolve `ErroDeExclusaoBloqueada` com `p` (relistou e viu U titular com A dentro). Nenhum erro tem SQLSTATE 40P01, e os dois voltam em menos de 5 s. | pegar `LockTitularProjects(U)` antes das travas de membros (a exclusão segura `projects:U`, o aceite quer essa trava segurando `members:p`: 40P01 em ~1 s) |
| `TestExcluirContaCorreComAceiteDeConvite` | Foco 2. "Solo" de U com convite pendente para X. O `Admin` segura `members:Solo`. <br>• Subteste "aceite primeiro": `Invitations.Accept(X)` bloqueia (1), depois `Excluir(U)` bloqueia (2). Solta. O aceite dá nil; a exclusão dá `ErroDeExclusaoBloqueada`, e "Solo" continua com X. <br>• Subteste "exclusão primeiro": a ordem inversa. A exclusão dá nil; o aceite dá `tenancy.ErrInvitationInvalid`, e nada sobra. | contar com a `Previa` de fora (ou antes das travas) e não de novo no passo 7 (o "aceite primeiro" apaga "Solo" com X dentro) |
| `TestExcluirContaRelistaSobAsTravas` | O `Admin` segura `members:<padrão de U>`; `Excluir(U)` bloqueia (o gancho `SetAntesDaTransacao` não interfere). Enquanto isso, `pgstore.Store.Create` cria "Nova" para U (pega só `projects:U`, livre). Solta. A exclusão dá nil, os dois projetos somem, e `users` também. | usar a lista do passo 4 no lugar da relistagem do passo 6 ("Nova" sobra e o passo 10 dá 23503) |
| `TestExcluirContaDeMembroPreservaRecursosNoProjetoAlheio` | U `member` do projeto `p` de A cria ali alvo, heartbeat, canal Discord e página de status. Depois: as quatro linhas existem com `user_id` NULL e `project_id = p`; `p` continua; o Discord continua `enabled` | apagar por `user_id` no passo 9 |
| `TestExcluirContaTrataCanaisDeEmailConformeD4` | Conta `ana@exemplo.com` cria no projeto de A um canal `Ana@Exemplo.com` (outra caixa) e outro `equipe@exemplo.com`, os dois verificados. Depois: o primeiro some (com as notificações e o `channel_health`, pela cascata); o segundo fica com `enabled=false` e `user_id` NULL | inverter a regra / comparar com `==` (o de caixa diferente fica) / pular o `DisableEmailChannelsCreatedBy` |
| `TestExcluirContaExigeSenhaE2FA` | Senha errada → `ErrInvalidCredentials`. Com 2FA, código vazio → `ErrInvalidCredentials`. Com um código de recuperação → nil, e o código não existe mais (a linha some com a conta; confira que `Verify` foi chamado pelo erro do subteste anterior) | não chamar `provarSegundoFator` |
| `TestExcluirContaCASDaSenha` | `SetAntesDaTransacao` troca o hash pelo `Admin`. `ErrInvalidCredentials`; nada é apagado; o mailer falso recebeu 0 avisos | `DeleteUserAccount` sem `AND password_hash` |
| `TestExcluirContaFamiliaMortaNoMeio` | `SetAntesDaTransacao` revoga a família (`RevokeSession`). `ErrSessionGone`; nada é apagado | não chamar `travarFamiliaViva` dentro |
| `TestExcluirContaRecusaOperador` | `testdb.Operador(t, U)`. `ErrContaDoOperador` antes de verificar a senha (com a senha errada, o erro continua `ErrContaDoOperador`); `Previa.Operador == true` | tirar a checagem de fora (o erro vira `ErrInvalidCredentials`) |
| `TestExcluirContaGravaAuditoriaSemDadoPessoal` | Uma linha `user.deleted` com `user_id` NULL, `entity = 'user'`, `entity_id = U` e `ip_hash` NULL; uma `project.deleted` por projeto apagado, com `user_id` NULL; nenhuma linha traz o e-mail (`action`/`entity` não o contêm) | gravar `user.deleted` com `UserID: &userID` (23503 depois do passo 10) / `EntityID: nil` |
| `TestExcluirContaEnviaAvisoDepoisDoCommit` | Mailer falso: sucesso dá 1 aviso ao e-mail antigo, com `EntregaDeEmail.Conta == uuid.Nil`; bloqueada dá 0 | enviar antes da transação (o caso do CAS acima vê 1) / `Conta: userID` |
| `TestPreviaSeparaBloqueantesEApagados` | U com padrão (só), "Solo" e "Equipe" (com O): `Apagados` = padrão e "Solo" em ordem de id; `Bloqueantes` = "Equipe". Sem projetos compartilhados, `Bloqueantes` é `[]` e não nil | inverter as listas |
| `TestTodaFKParaUsersTemDestinoDecidido` (`internal/storage/exclusao_fks_test.go`) | `pg_constraint` (`contype='f' AND confrelid='users'::regclass`) dá exatamente a tabela acima: `(tabela, coluna, confdeltype)`. São 14 linhas: <br>• `c` em `sessions`, `totp_recovery_codes`, `session_family_proofs`, `account_tokens`, `project_members`, `project_invitations` (2), `account_email_daily_by_user`; <br>• `n` em `audit_log`, `projects.pending_titular_id`, `targets`, `heartbeats`, `notif_channels`, `status_pages`; <br>• `r` em `projects.titular_id`. <br>Uma FK nova para `users` reprova até alguém decidir o destino dela. | tirar uma linha da lista esperada |
| `TestReservarComContaApagadaRecusa` (`teto_emails_conta_test.go`) | `Reservar(ctx, idQueNaoExiste)` dá `RecusaConta`, sem erro; o global não muda | tirar a tradução do 23503 |

- [ ] **Passo 2:** `go test ./internal/account/ ./internal/storage/ -run 'ExcluirConta|Previa|FKParaUsers|ContaApagadaRecusa'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test`.
- [ ] **Passo 5:** commit `feat(conta): exclusão de conta com prévia e bloqueio do titular`.

#### Task 7: Rotas `GET /me/deletion-preview` e `DELETE /me` (esforço M)

**Arquivos**
- Criar:
  - `internal/httpapi/exclusaohandlers.go`;
  - `internal/httpapi/exclusao_integration_test.go`.
- Alterar:
  - `internal/httpapi/routes.go` (campo `Deps.Exclusao`, rotas);
  - `cmd/stillon/main.go` (`account.NovaExclusao(contas, box, mailerDeConta(enviador))`);
  - `internal/apierr/errors.go`;
  - `web/src/test/api-falsa.ts`.
  - Contratos: `dto_estrito_internal_test.go`, `rotas_protegidas_test.go`, `recursos_sessao_viva_integration_test.go`, `provas_familia_integration_test.go`, `totp_limite_conta_integration_test.go`, `erro_forcado_sem_banco_test.go` (o `apiSemBanco` ganha `Exclusao`).

**Interfaces**
```go
// Excluidor é a exclusão de conta: *account.Exclusao em produção. Obrigatório.
type Excluidor interface {
    Previa(ctx context.Context, userID uuid.UUID) (account.PreviaDaExclusao, error)
    Excluir(ctx context.Context, userID, familyID uuid.UUID, senha, codigo string) error
}
```
- `apierr`:
  - `CodeAccountDeletionBlocked = "account_deletion_blocked"`: 409, "Transfira a titularidade ou remova os membros dos projetos compartilhados antes de excluir a conta.";
  - `CodeOperatorAccount = "operator_account"`: 409, "A conta do operador não pode ser excluída pela API.";
  - os dois entram também no `ERROS_DO_SERVIDOR`, com 409.
- Rotas:
  - `mux.Handle("GET /api/v1/me/deletion-preview", protegida(xh.Previa))`;
  - `mux.Handle("DELETE /api/v1/me", autenticadaComLimite(xh.Excluir))`, a mesma instância `limiteConta` da troca de senha e do 2FA.
- `GET /me/deletion-preview` → 200:
```json
{"operator": false,
 "blocking_projects": [{"id": "…", "name": "…", "is_default": false, "transfer_pending": true}],
 "projects_to_delete": [{"id": "…", "name": "…"}]}
```
  Arrays sempre presentes (`[]`).
- `DELETE /me`, corpo estrito `{"password": string, "totp_code": string}` (`totp_code` opcional). Ordem do handler (molde de `ChangePassword`):
  1. `decodeJSON`;
  2. `provas.reservar` (nil → já respondeu);
  3. `defer res.Release()`;
  4. `svc.Excluir`.
- Mapeamento das respostas:
  - `ErrSessionGone` → 401 `unauthorized`;
  - `ErrInvalidCredentials` → `provas.errou(…, CodeInvalidCredentials)`;
  - `ErroDeExclusaoBloqueada` → 409 `account_deletion_blocked` (B11: sem a lista);
  - `ErrContaDoOperador` → 409 `operator_account`;
  - o resto → `erroInterno` (o mesmo caminho do `ChangePassword` para o `ErrArgon2Busy`);
  - nil → `res.Succeed()`, `apagarCookieDeRefresh(w, secure)` e 204.
- O 409 não conta prova: `Release` devolve a reserva.

- [ ] **Passo 1 — testes que falham** (`exclusao_integration_test.go`, salvo indicação):

| Teste | Afirma | Sabotagem |
|---|---|---|
| `TestExcluirContaPelaAPI` | 204; `Set-Cookie` de refresh com `Max-Age=0`; o **mesmo access token** em `GET /api/v1/me` dá 401 `unauthorized`; o refresh com o cookie antigo falha; o mailer falso da API recebeu o aviso | não apagar o cookie |
| `TestExcluirContaBloqueada409` | "Equipe" com outro membro: 409 `account_deletion_blocked`, e o corpo não traz o nome do projeto; `GET /me/deletion-preview` lista "Equipe" em `blocking_projects`; o contador de provas da família continua em 0 | mapear para 500 / chamar `errou` |
| `TestExcluirContaDoOperador409` | `operator_account` 409 | mapear para 500 |
| `TestPreviaDaExclusaoPelaAPI` | os dois arrays com `id` e `name`, `is_default` e `transfer_pending`; sem projeto compartilhado, `"blocking_projects":[]` literal | `omitempty` nos arrays (vira ausente) |
| caso "exclusão de conta" em `TestFifthWrongProofDropsTheFamily` (`provas_familia_integration_test.go`) | Foco 3: 4 senhas erradas dão 401 `invalid_credentials`; a 5ª derruba a família (401 `unauthorized`, `GET /sessions` recusa, `session.proof_limit` na auditoria). O helper `postEProva` passa a aceitar o método (`pedirEProva(metodo, rota, corpo)`) | não chamar `errou` |
| `DELETE /api/v1/me` em `rotasDaConta` (`totp_limite_conta_integration_test.go`) | a rota divide o balde por conta com a troca de senha e o 2FA (`pedirComCorpo` ganha o método) | registrar com `protegida` (sem `limiteConta`) |
| `TestProtectedRoutesRequireAuthentication` | `{GET, /api/v1/me/deletion-preview}` e `{DELETE, /api/v1/me}`: 401 `unauthorized` | — (a matriz) |
| `TestProtectedMutationsPassThroughTheChain` | `{DELETE, /api/v1/me}` sem `X-Requested-With`: 403 | — |
| `TestEveryResourceRouteRejectsRevokedFamily` | `{"GET /api/v1/me/deletion-preview", …, nil}` e `{"DELETE /api/v1/me", "/api/v1/me", map[string]string{"password": testPass}}`: 401; a conta continua (a matriz exige toda rota `/api/v1/` fora de `/auth/`) | — |
| `corposEstritos()` | `"ExclusaoHandlers.Excluir": {handler: (&ExclusaoHandlers{}).Excluir, valido: `{"password":"x","totp_code":""}`}` | — |
| `TestBancoForaNaoVazaNadaEmNenhumaRota` | `corpos["DELETE /api/v1/me"]` com o canário na senha e no código; 500 `internal_error` sem o canário | — |

- [ ] **Passo 2:** `go test ./internal/httpapi/ -run 'ExcluirConta|PreviaDaExclusao|FifthWrongProof|ProtectedRoutes|ProtectedMutations|RejectsRevokedFamily|Estrito|BancoFora|LimiteConta'`. Esperado: FAIL.
- [ ] **Passo 3:** implementar; os códigos novos em `apierr` e no `ERROS_DO_SERVIDOR`.
- [ ] **Passo 4:** `go build ./... && go vet ./... && make test` e `cd web && npm test -- --run api-falsa` (a paridade dos códigos).
- [ ] **Passo 5:** commit `feat(api): rotas da exclusão de conta`.

**Entrega ao 6.5 (painel):**
- A prévia não carrega a exportação: o diálogo de exclusão mostra antes o botão "Exportar meus dados" (`GET /me/export`, 6.4). A prévia de verdade só existe enquanto a conta existe.
- O texto do bloqueio muda conforme a flag:
  - `is_default`: "remova os membros";
  - `transfer_pending`: "aguardando o aceite de …";
  - nenhuma: "transfira a titularidade".
- O zod ganha o schema da prévia.

**Fica para depois:**
- `stillon user delete` (a CLI do operador).
- Lista dos projetos de que ela sai (não titular) na prévia.
- O e-mail de aviso com o texto final do D1.
- A criação de recurso que chega durante a exclusão e recebe `pgx.ErrNoRows`/23503 vira 500 (o mesmo risco aceito no 6.2).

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
