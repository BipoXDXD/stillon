package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/heartbeat"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/incident/history"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
	"github.com/BipoXDXD/stillon/internal/webui"
)

// maxBodyBytes cobre com folga qualquer payload legítimo desta API.
const maxBodyBytes = 1 << 20 // 1 MiB

// As rotas que mandam mensagem para fora (criar canal, reenviar
// verificação) ganham um balde próprio por usuário: um envio a cada 6
// minutos, 5 de uma vez. Dá 10 por hora depois do burst (spec §5.8).
const (
	envioACada = 6 * time.Minute
	envioBurst = 5
)

// Criar projeto ganha balde próprio por usuário: um a cada minuto, 5 de uma
// vez.
const (
	projetoNovoACada = time.Minute
	projetoNovoBurst = 5
)

// A exportação da conta tem balde próprio por usuário: uma a cada 10
// minutos, 2 de uma vez.
const (
	exportarACada = 10 * time.Minute
	exportarBurst = 2
)

// O início do vínculo Discord e a reconferência dividem um balde por
// usuário: um a cada 10 segundos, 3 de uma vez. Cada um chama o Discord ou
// abre uma tentativa.
const (
	discordACada = 10 * time.Second
	discordBurst = 3
)

// prazoExportacao é o teto absoluto do contexto da exportação (banco e
// escrita), no lugar do RequestTimeout da API: uma conta grande leva mais que
// 15 s para sair. Cada escrita tem ainda o seu prazo deslizante
// (prazoDeEscrita), que derruba o cliente que parou de ler.
const prazoExportacao = 10 * time.Minute

// verifyBodyBytes: o POST de /verify é um formulário sem campos.
const verifyBodyBytes = 1 << 10

// Deps reúne o que as rotas consomem. Virou struct quando o sétimo
// parâmetro chegou: a lista posicional já não se lia.
type Deps struct {
	Store    *auth.PGStore
	Sessions *auth.Manager
	TOTP     *auth.TOTP
	// Accounts é a conta do dono: GET /me e POST /auth/password.
	Accounts *account.Service
	// Proofs é o contador de provas erradas por família de sessão, no banco:
	// uma instância para a troca de senha e as rotas do 2FA. Nil só onde
	// nenhuma dessas rotas é chamada, como Accounts.
	Proofs    *auth.FamilyProofs
	Targets   *targets.Service
	Incidents *history.Service
	// Maintenances gerencia janelas de manutenção e atualizações manuais de status.
	Maintenances *maintenance.Service
	Channels     *notify.ChannelService
	// StatusPages serve o cadastro do dono e a página pública /p/{slug}.
	StatusPages *statuspage.Service
	// Pings recebe os sinais das tarefas em /ping/{token}.
	Pings *heartbeat.PingService
	// Heartbeats é o cadastro do dono.
	Heartbeats *heartbeat.Service
	// Projects resolve o projeto de cada rota de recurso a partir de
	// {projectID}, com a pertença conferida.
	// Obrigatório; os testes sem banco passam um tenancy.Service sobre um
	// repositório falso.
	Projects *tenancy.Service
	// Invitations serve os convites de projeto e o aceite. Obrigatório; os
	// testes sem banco passam um tenancy.Invitations sobre falsos.
	Invitations *tenancy.Invitations
	// EmailConfirmado é a trava "sem e-mail confirmado não cria" de toda rota
	// de criação: o account.Service em produção. Obrigatório; os testes sem
	// banco passam um conferidor falso.
	EmailConfirmado middleware.ConferidorDeEmail
	// Cadastro, Recuperacao e Turnstile servem as rotas públicas do cadastro,
	// da confirmação de e-mail e da redefinição de senha: account.Cadastro,
	// account.Recuperacao e turnstile.Verificador em produção. Obrigatórios,
	// mesmo com o cadastro desligado (a confirmação, o reenvio e a
	// redefinição continuam no ar); os testes sem banco passam falsos.
	Cadastro    Cadastrador
	Recuperacao Recuperador
	Turnstile   VerificadorTurnstile
	// CadastroPublico liga o signup e o forgot e dá a site key do widget.
	// Desligado (o zero), os dois respondem 404.
	CadastroPublico ConfigCadastro
	Clock           clock.Clock
	// LimitesIP guarda os baldes por IP do login e do /totp/verify. Em
	// produção é o Postgres (storage.OrcamentosPorIP), para que réplicas
	// dividam o orçamento de cada origem; os testes sem banco passam
	// middleware.NovosOrcamentosEmMemoria. Obrigatório.
	LimitesIP middleware.Orcamentos
	// Exportacao escreve GET /api/v1/me/export: o exportacao.Servico em
	// produção. Obrigatório; os testes sem banco passam um falso.
	Exportacao Exportador
	// Exclusao serve GET /api/v1/me/deletion-preview e DELETE /api/v1/me: o
	// account.Exclusao em produção. Obrigatório; os testes sem banco passam
	// um falso.
	Exclusao Excluidor
	// Discord serve a vinculação com o Discord: o discordlink.LinkService em
	// produção, ligado ou desligado. Obrigatório; os testes sem banco passam
	// um serviço desligado.
	Discord *discordlink.LinkService
	// APIKeys autentica e gerencia chaves de API por projeto. Obrigatório; os
	// testes sem banco passam apikeys.NewService(nil, clk).
	APIKeys *apikeys.Service
	// Audit lê a trilha de auditoria do projeto. Nil usa storage.NewAuditReader(Store.Pool()).
	Audit AuditReader
	// PrazoExportacao troca o prazo da rota de exportação; o zero é
	// prazoExportacao (10 min). Existe para os testes não esperarem minutos.
	PrazoExportacao time.Duration
	// Ready é o teste de prontidão de /readyz: o ping no banco em produção.
	Ready func(context.Context) error
	// Painel são os arquivos do painel React. Nil é o embutido no binário
	// (webui.Dist); os testes injetam um fstest.MapFS.
	Painel fs.FS
}

// Routes monta a árvore de rotas e a cadeia de middlewares.
//
// ctx é o contexto de vida do servidor: ele encerra as goroutines de
// varredura dos rate limiters no shutdown, em vez de deixá-las vazar.
func Routes(ctx context.Context, cfg *config.Config, d Deps) http.Handler {
	// O prazo vem do config.Load (15 s). Zero ou negativo deixaria toda
	// requisição vencida na largada: um Config montado sem ele é defeito do
	// código.
	if cfg.RequestTimeout <= 0 {
		panic("httpapi: Config sem RequestTimeout positivo; monte o Config pelo config.Load ou defina RequestTimeout")
	}
	// Sem https não há como marcar o cookie como Secure: o navegador
	// simplesmente não o guardaria, e o desenvolvimento local pararia. Em
	// produção PUBLIC_BASE_URL é https, e o refresh nunca trafega em claro.
	// Sem orçamento, o login ficaria sem limite por IP: defeito de montagem.
	if d.LimitesIP == nil {
		panic("httpapi: Deps sem LimitesIP; passe storage.NewOrcamentosPorIP (ou, sem banco, middleware.NovosOrcamentosEmMemoria)")
	}
	// Sem resolvedor, nenhuma rota de recurso teria escopo: defeito de montagem.
	if d.Projects == nil {
		panic("httpapi: Deps sem Projects; passe tenancy.NewService(pgstore.New(pool), clk)")
	}
	if d.Invitations == nil {
		panic("httpapi: Deps sem Invitations; passe tenancy.NewInvitations(pgstore.NewInvitations(pool), convitemail.New(…), clk)")
	}
	// Sem conferidor, a trava de criação não teria como recusar a conta não
	// confirmada: defeito de montagem, e não "deixa criar".
	if d.EmailConfirmado == nil {
		panic("httpapi: Deps sem EmailConfirmado; passe o account.Service (ou, sem banco, um conferidor falso)")
	}
	// Sem eles, as rotas públicas da conta cairiam em panic no primeiro
	// pedido: defeito de montagem, recusado aqui.
	if d.Cadastro == nil {
		panic("httpapi: Deps sem Cadastro; passe o account.Cadastro (ou, sem banco, um falso)")
	}
	if d.Recuperacao == nil {
		panic("httpapi: Deps sem Recuperacao; passe o account.Recuperacao (ou, sem banco, um falso)")
	}
	if d.Turnstile == nil {
		panic("httpapi: Deps sem Turnstile; passe o turnstile.Verificador (ou, sem banco, um falso)")
	}
	if d.Exportacao == nil {
		panic("httpapi: Deps sem Exportacao; passe exportacao.Novo(pool, box, clk) (ou, sem banco, um falso)")
	}
	if d.Exclusao == nil {
		panic("httpapi: Deps sem Exclusao; passe account.NovaExclusao(contas, box, mailer) (ou, sem banco, um falso)")
	}
	if d.Discord == nil {
		panic("httpapi: Deps sem Discord; passe discordlink.NewService(pool, opts, api, clk, ipKey) (ou, sem banco, um desligado)")
	}
	if d.APIKeys == nil {
		panic("httpapi: Deps sem APIKeys; passe apikeys.NewService(pool, clk)")
	}
	secureCookie := config.EhHTTPS(cfg.PublicBaseURL)
	// O teto de Argon2id simultâneos é do processo, e quem o
	// paga é a API: o config.Load sempre o preenche; um Config montado à mão
	// (testes) sem ele fica com o padrão.
	if cfg.Argon2MaxConcurrent > 0 {
		auth.SetArgon2MaxConcurrent(cfg.Argon2MaxConcurrent)
	} else {
		auth.SetArgon2MaxConcurrent(auth.DefaultArgon2MaxConcurrent())
	}
	// Um contador de provas por família para a troca de senha e as rotas do
	// 2FA: o orçamento é da família, não da rota.
	provas := &provasDaFamilia{contador: d.Proofs, contas: d.Accounts, proxies: proxiesDe(cfg)}
	// O cookie de dispositivo: a chave do MAC vem da MASTER_KEY por HKDF, com
	// rótulo próprio.
	dispositivos := auth.NewDevices(cfg.MasterKey, d.Clock)
	h := NewAuthHandlers(d.Store, d.Sessions, d.TOTP, d.Clock, cfg.JWTSecret, secureCookie, proxiesDe(cfg), provas, dispositivos)
	th := NewTargetHandlers(d.Targets, d.Clock)
	ih := NewIncidentHandlers(d.Incidents)
	maintSvc := d.Maintenances
	if maintSvc == nil {
		maintSvc = maintenance.NewService(nil, d.Clock)
	}
	mwh := NewMaintenanceHandlers(maintSvc)
	hb := NewHeartbeatHandlers(d.Heartbeats, cfg.PublicBaseURL)
	ch := NewChannelHandlers(d.Channels)
	sp := NewStatusPageHandlers(d.StatusPages, cfg.PublicBaseURL, cfg.EmailEnabled())
	ah := NewAccountHandlers(d.Accounts, proxiesDe(cfg), secureCookie, provas)
	ph := NewProjectHandlers(d.Projects)
	mh := NewMemberHandlers(d.Projects)
	cvh := NewInvitationHandlers(d.Invitations)
	xh := NewExclusaoHandlers(d.Exclusao, d.Discord, secureCookie, provas)
	dh := NewDiscordHandlers(d.Discord, proxiesDe(cfg), secureCookie)
	exh := NewExportacaoHandlers(d.Exportacao, d.Clock, proxiesDe(cfg), cfg.IPHashKey)
	cad := NewCadastroHandlers(d.Cadastro, d.Recuperacao, d.Turnstile, d.CadastroPublico, proxiesDe(cfg), cfg.IPHashKey, d.Clock)
	akh := NewAPIKeyHandlers(d.APIKeys)
	auditSvc := d.Audit
	if auditSvc == nil {
		if d.Store != nil {
			auditSvc = storage.NewAuditReader(d.Store.Pool())
		} else {
			auditSvc = storage.NewAuditReader(nil)
		}
	}
	audh := NewAuditHandlers(auditSvc)
	authn := middleware.AuthnWithAPIKeys(cfg.JWTSecret, d.Clock, d.APIKeys)
	// criacao é a trava "sem e-mail confirmado não cria" (403
	// email_not_verified), em todo POST que cria targets, heartbeats (inclusive
	// o clone), canais, páginas de status e projetos, nas duas variantes, e no
	// enroll do 2FA: quem cadastrasse o e-mail da vítima e ligasse o 2FA a
	// trancaria para fora, porque a redefinição de senha mantém o fator. Vem
	// por último, colada no handler: depois da sessão viva e do projeto, então
	// quem não é membro continua vendo o 404 do projeto, e não o 403. Ler,
	// editar e apagar ficam liberados. TestContaNaoConfirmadaNaoCriaPorNenhumaRota
	// enumera as rotas registradas: POST novo sem a trava reprova lá.
	exigeEmail := middleware.ExigeEmailConfirmado(d.EmailConfirmado)
	criacao := func(fn http.HandlerFunc) http.HandlerFunc { return exigeEmail(fn).ServeHTTP }

	mux := http.NewServeMux()

	// Rotas de autenticação: limite mais apertado, porque é onde a força
	// bruta bate.
	//
	// O login tem um limitador por IP e o bloqueio progressivo de
	// auth.LockThreshold, que operam em camadas diferentes e de propósito: o
	// limite é por IP, o bloqueio é por conta. Depois de esgotado o burst ainda
	// passam 10 tentativas por minuto, então cinco falhas na mesma conta chegam
	// em poucos segundos — o bloqueio não fica inalcançável.
	//
	// O limitador NÃO protege o dono contra o bloqueio da própria conta: o burst
	// (5) é igual ao limiar (5), e um único IP tranca a conta com cinco senhas
	// erradas a cada 15 min. Quem deixa o dono entrar mesmo assim é o cookie de
	// dispositivo: o navegador que já completou um login tem um contador próprio,
	// e o bloqueio disparado por outras origens não o alcança.
	//
	// O balde por IP é só do login (e, mais abaixo, do /totp/verify, que tem o
	// seu). A troca de senha e as cinco rotas autenticadas do 2FA têm um balde por
	// CONTA, de que só quem tem token válido gasta ficha: com o IP, quem divide
	// NAT ou um terceiro sem credencial esvaziaria o balde do dono.
	//
	// Os baldes por IP (login e /totp/verify) ficam em d.LimitesIP, no Postgres em
	// produção: réplicas somam as tentativas de uma origem no mesmo orçamento. Os
	// baldes por usuário das rotas que mandam mensagem ou criam projeto (reenvio
	// da confirmação, envio de verificação de canal, criação de projeto) também.
	// Continuam na memória de cada instância o porUsuario (60/min), o limiteConta
	// (senha e 2FA), o piso global por IP, o ping, a página pública e o /verify:
	// são de alto volume ou do caminho de autenticação, e um INSERT ... ON
	// CONFLICT por requisição custaria mais que o ganho.
	limiteLogin := middleware.RateLimitIPCompartilhado(d.LimitesIP,
		middleware.BaldeIP{Nome: "login", PorMinuto: 10, Rajada: 5}, proxiesDe(cfg), cfg.IPHashKey)
	mux.Handle("POST /api/v1/auth/login", limiteLogin(http.HandlerFunc(h.Login)))
	// Uma instância só, e não uma por rota: a troca de senha e as cinco rotas do
	// 2FA dividem o balde. Com instâncias separadas, quem adivinha senha ou código
	// dobraria o orçamento alternando as rotas. A chave é o usuário que authn põe
	// no contexto, e não a sessão: outra família da mesma conta, de qualquer IP,
	// cai no mesmo balde, e logar de novo não rende ficha. A cadeia é authn, viva,
	// limite, handler: sem token válido, 401 e nenhuma ficha gasta; e um token de
	// sessão revogada (ainda no prazo de 15 min) é recusado pelo viva SEM gastar o
	// balde de que o dono precisa para trocar a senha ou o 2FA. O preço é uma
	// consulta de sessão por pedido de quem já tem token assinado, sob o piso
	// global por IP. Mesma taxa do login: 10/min, rajada 5.
	limiteConta := middleware.RateLimitUser(ctx, d.Clock, 10, 5)
	viva := ah.exigirSessaoViva
	vivaOuAPIKey := ah.exigirSessaoOuAPIKey
	autenticadaComLimite := func(fn http.HandlerFunc) http.Handler { return authn(viva(limiteConta(fn))) }
	mux.Handle("POST /api/v1/auth/password", autenticadaComLimite(ah.ChangePassword))
	// A exclusão de conta pede senha (e código): divide o balde por conta e o
	// contador de provas da família com a troca de senha e o 2FA.
	mux.Handle("DELETE /api/v1/me", autenticadaComLimite(xh.Excluir))
	mux.Handle("POST /api/v1/auth/refresh", http.HandlerFunc(h.Refresh))
	mux.Handle("POST /api/v1/auth/logout", http.HandlerFunc(h.Logout))

	// O cadastro público e a recuperação de senha: sem sessão, cada rota com o
	// seu balde por IP em d.LimitesIP (somado entre réplicas). Signup e forgot
	// são os mais apertados (2/min, rajada 5): cada um custa um Argon2id ou um
	// e-mail, e o Turnstile só vem depois da validação. Reset tem o token de 256
	// bits como credencial, e o balde só segura a martelada. Confirm exige o
	// token E a senha do cadastro: com a senha, ganha o balde do login (10/min,
	// rajada 5), e a senha errada conta no bloqueio da conta (o do login).
	baldeIP := func(b middleware.BaldeIP, fn http.HandlerFunc) http.Handler {
		return middleware.RateLimitIPCompartilhado(d.LimitesIP, b, proxiesDe(cfg), cfg.IPHashKey)(fn)
	}
	mux.Handle("GET /api/v1/auth/signup-config", http.HandlerFunc(cad.Config))
	mux.Handle("POST /api/v1/auth/signup",
		baldeIP(middleware.BaldeIP{Nome: "signup", PorMinuto: 2, Rajada: 5}, cad.Signup))
	mux.Handle("POST /api/v1/auth/password/forgot",
		baldeIP(middleware.BaldeIP{Nome: "password_forgot", PorMinuto: 2, Rajada: 5}, cad.EsqueciASenha))
	mux.Handle("POST /api/v1/auth/email/confirm",
		baldeIP(middleware.BaldeIP{Nome: "email_confirm", PorMinuto: 10, Rajada: 5}, cad.ConfirmarEmail))
	mux.Handle("POST /api/v1/auth/password/reset",
		baldeIP(middleware.BaldeIP{Nome: "password_reset", PorMinuto: 10, Rajada: 5}, cad.RedefinirSenha))

	// Todas exigem a família do token viva: um token de sessão encerrada não mexe
	// no 2FA.
	// O enroll passa pela trava de e-mail (criacao): conta não confirmada não
	// liga 2FA. O confirm e o rotate dependem de um enroll, e não precisam dela.
	mux.Handle("POST /api/v1/auth/totp/enroll", autenticadaComLimite(criacao(h.TOTPEnroll)))
	mux.Handle("POST /api/v1/auth/totp/confirm", autenticadaComLimite(h.TOTPConfirm))
	// Desativar é a saída que a recusa do recadastro tirou. Exige senha E posse do
	// fator, no handler — a sessão sozinha aqui seria o bypass de volta.
	mux.Handle("POST /api/v1/auth/totp/disable", autenticadaComLimite(h.TOTPDisable))
	// A troca de autenticador: a mesma cadeia. Duas camadas independentes limitam
	// as provas erradas destas rotas, e das três acima e da troca de senha: o
	// limite por conta (limiteConta, depois de authn e da sessão viva) e o contador
	// por família de sessão (provasDaFamilia), em que a quinta prova errada derruba
	// a família. O 429 sai antes do handler e não conta prova. O contador de tentativas do login (da conta ou, com cookie de
	// dispositivo válido, do dispositivo) é só do login e do /totp/verify.
	mux.Handle("POST /api/v1/auth/totp/rotate", autenticadaComLimite(h.TOTPRotate))
	mux.Handle("POST /api/v1/auth/totp/rotate/confirm", autenticadaComLimite(h.TOTPRotateConfirm))
	// Verify não passa por authn: o usuário ainda não tem sessão, só o
	// desafio. O limitador por IP vem de fora; o contador de tentativas vale aqui,
	// no handler: o código errado entra no mesmo contador do login (h.tentativas:
	// o da conta ou o do dispositivo), porque só o limite por IP não segura quem
	// chuta os seis dígitos de várias origens.
	mux.Handle("POST /api/v1/auth/totp/verify",
		middleware.RateLimitIPCompartilhado(d.LimitesIP,
			middleware.BaldeIP{Nome: "totp_verify", PorMinuto: 20, Rajada: 5}, proxiesDe(cfg), cfg.IPHashKey)(http.HandlerFunc(h.TOTPVerify)))

	// Rotas de recurso: Authn primeiro, depois o limite por USUÁRIO (spec
	// §5.7), que precisa do usuário que Authn põe no contexto. Uma instância
	// só, compartilhada pelas rotas: o orçamento é do usuário, não da rota.
	//
	// 60/min com burst 20 é mais apertado que o por IP (120/min, burst 30)
	// de propósito: um usuário sozinho esgota o seu antes de esgotar o do
	// IP, e é isso que torna a camada observável (TestPerUserRateLimit).
	porUsuario := middleware.RateLimitUser(ctx, d.Clock, 60, 20)
	// Os baldes por usuário das rotas que custam mensagem ou projeto ficam em
	// d.LimitesIP, somados entre réplicas (nomes próprios, chave por usuário).
	baldeUsuario := func(b middleware.BaldeUsuario) func(http.Handler) http.Handler {
		return middleware.RateLimitUserCompartilhado(d.LimitesIP, b, cfg.IPHashKey)
	}
	// Revogar bloqueia novas requisições, mesmo com JWT ainda válido. Uma
	// mutação que já passou pela guarda pode concluir; não há cancelamento
	// retroativo em voo. O limite continua antes da consulta de sessão.
	protegida := func(fn http.HandlerFunc) http.Handler { return authn(porUsuario(viva(fn))) }
	// As rotas de recurso agem no projeto lido do {projectID} no caminho
	// (ProjetoDoCaminho). O projeto vem depois da sessão viva: token de sessão
	// revogada é barrado antes de tocar no projeto. /me, /sessions e
	// GET/POST /projects são da conta, sem projeto no contexto, e ficam em
	// protegida/criacaoDeProjeto. Os handlers leem o escopo por
	// middleware.Projeto.
	doCaminho := middleware.ProjetoDoCaminho(d.Projects)
	noProjeto := func(fn http.HandlerFunc) http.Handler { return authn(porUsuario(viva(doCaminho(fn)))) }
	noProjetoRecurso := func(fn http.HandlerFunc) http.Handler { return authn(porUsuario(vivaOuAPIKey(doCaminho(fn)))) }

	mux.Handle("GET /api/v1/me", protegida(ah.Me))
	mux.Handle("GET /api/v1/me/deletion-preview", protegida(xh.Previa))
	// A exportação lê a conta inteira e os projetos em que ela é owner: balde
	// próprio por usuário (2 de uma vez, depois 1 a cada 10 min), no banco,
	// antes da consulta de sessão. É um GET da conta, sem a trava de e-mail.
	porExportacao := baldeUsuario(middleware.BaldeUsuario{Nome: "conta_exportar", ACada: exportarACada, Rajada: exportarBurst})
	// O padrão GET casa também o HEAD: semHead o recusa antes do balde e da
	// auditoria.
	mux.Handle("GET /api/v1/me/export", semHead(authn(porUsuario(porExportacao(viva(http.HandlerFunc(exh.Exportar)))))))
	// Vinculação Discord: a conta é sempre a do token, nunca a do corpo.
	// Início e reconferência dividem um balde (porDiscord), antes da
	// consulta de sessão; iniciar cria uma tentativa e passa pela trava de
	// e-mail, reconferir só reconfere um vínculo que já existe.
	porDiscord := baldeUsuario(middleware.BaldeUsuario{Nome: "discord", ACada: discordACada, Rajada: discordBurst})
	mux.Handle("GET /api/v1/me/discord", protegida(dh.Get))
	mux.Handle("POST /api/v1/me/discord/authorize", authn(porUsuario(porDiscord(viva(criacao(dh.Authorize))))))
	mux.Handle("POST /api/v1/me/discord/check", authn(porUsuario(porDiscord(viva(http.HandlerFunc(dh.Check))))))
	mux.Handle("DELETE /api/v1/me/discord", protegida(dh.Unlink))
	// O callback é a volta do navegador vindo do Discord: sem sessão (a
	// credencial é a prova dupla de state e cookie), com balde por IP. O
	// padrão GET casa também o HEAD, que consumiria a tentativa sem entregar
	// o redirect: semHead o recusa antes do balde.
	mux.Handle("GET /api/v1/oauth/discord/callback", semHead(
		middleware.RateLimitIPCompartilhado(d.LimitesIP,
			middleware.BaldeIP{Nome: "discord_callback", PorMinuto: 20, Rajada: 10}, proxiesDe(cfg), cfg.IPHashKey)(http.HandlerFunc(dh.Callback))))
	mux.Handle("GET /api/v1/sessions", protegida(ah.ListSessions))
	mux.Handle("DELETE /api/v1/sessions/{id}", protegida(ah.RevokeSession))
	// A lista de projetos é da conta, como /me: protegida, sem projeto no
	// contexto.
	mux.Handle("GET /api/v1/projects", protegida(ph.List))
	// Criar também é da conta (o titular vem do token), com o balde próprio de
	// criação depois do comum e antes da consulta de sessão.
	porProjetoNovo := baldeUsuario(middleware.BaldeUsuario{Nome: "projeto_novo", ACada: projetoNovoACada, Rajada: projetoNovoBurst})
	criacaoDeProjeto := func(fn http.HandlerFunc) http.Handler { return authn(porUsuario(porProjetoNovo(viva(fn)))) }
	mux.Handle("POST /api/v1/projects", criacaoDeProjeto(criacao(ph.Create)))
	// Renomear e a equipe são de um projeto: noProjeto, para o não membro
	// receber o 404 de projeto inexistente. Membros só existem por projeto.
	mux.Handle("PATCH /api/v1/projects/{projectID}", noProjeto(ph.Rename))
	mux.Handle("DELETE /api/v1/projects/{projectID}", noProjeto(ph.Delete))
	mux.Handle("GET /api/v1/projects/{projectID}/members", noProjeto(mh.List))
	mux.Handle("PATCH /api/v1/projects/{projectID}/members/{userID}", noProjeto(mh.ChangeRole))
	mux.Handle("DELETE /api/v1/projects/{projectID}/members/{userID}", noProjeto(mh.Remove))
	// Transferência de titularidade (PR 4.3), em noProjeto: o não membro
	// recebe o 404 de projeto inexistente. Aceitar passa pela trava de e-mail
	// confirmado (criacao): quem recebe ganha um projeto na própria cota, como
	// quem cria. Propor e cancelar não criam nada para ninguém.
	mux.Handle("POST /api/v1/projects/{projectID}/titular-transfer", noProjeto(ph.ProposeTransfer))
	mux.Handle("POST /api/v1/projects/{projectID}/titular-transfer/accept", noProjeto(criacao(ph.AcceptTransfer)))
	mux.Handle("DELETE /api/v1/projects/{projectID}/titular-transfer", noProjeto(ph.CancelTransfer))
	// Convites: listar e revogar em noProjeto. Convidar manda um e-mail:
	// balde próprio por usuário (3 de uma vez, depois 1 a cada 30 min), antes
	// da consulta de sessão, e a trava de e-mail confirmado (criacao). O
	// aceite é da conta (o projeto vem do convite), com balde próprio e sem a
	// trava de e-mail: o token prova a caixa de entrada.
	porConvite := middleware.RateLimitUserEvery(ctx, d.Clock, 30*time.Minute, 3)
	mux.Handle("GET /api/v1/projects/{projectID}/invitations", noProjeto(cvh.List))
	mux.Handle("POST /api/v1/projects/{projectID}/invitations",
		authn(porUsuario(porConvite(viva(doCaminho(criacao(cvh.Create)))))))
	mux.Handle("DELETE /api/v1/projects/{projectID}/invitations/{invitationID}", noProjeto(cvh.Revoke))
	porAceite := middleware.RateLimitUserEvery(ctx, d.Clock, time.Minute, 5)
	mux.Handle("POST /api/v1/invitations/accept", authn(porUsuario(porAceite(viva(http.HandlerFunc(cvh.Accept))))))
	// O reenvio da confirmação é da conta, com sessão, e manda um e-mail: balde
	// próprio por usuário (3 de uma vez, depois 1 a cada 10 min), antes da
	// consulta de sessão. Sem a trava de e-mail, claro: é para quem não
	// confirmou.
	porReenvio := baldeUsuario(middleware.BaldeUsuario{Nome: "conta_reenvio", ACada: 10 * time.Minute, Rajada: 3})
	mux.Handle("POST /api/v1/auth/email/resend", authn(porUsuario(porReenvio(viva(http.HandlerFunc(cad.ReenviarConfirmacao))))))

	mux.Handle("GET /api/v1/projects/{projectID}/api-keys", noProjeto(akh.List))
	mux.Handle("POST /api/v1/projects/{projectID}/api-keys", noProjeto(criacao(akh.Create)))
	mux.Handle("DELETE /api/v1/projects/{projectID}/api-keys/{id}", noProjeto(akh.Revoke))
	mux.Handle("GET /api/v1/projects/{projectID}/audit-logs", noProjeto(audh.List))

	mux.Handle("GET /api/v1/projects/{projectID}/targets", noProjetoRecurso(th.List))
	mux.Handle("POST /api/v1/projects/{projectID}/targets", noProjetoRecurso(criacao(th.Create)))
	// O literal é mais específico que {id} e ganha no ServeMux, sem conflito.
	mux.Handle("GET /api/v1/projects/{projectID}/targets/summary", noProjetoRecurso(th.Summary))
	mux.Handle("GET /api/v1/projects/{projectID}/sla-summary", noProjetoRecurso(th.SLASummary))
	mux.Handle("GET /api/v1/projects/{projectID}/targets/{id}", noProjetoRecurso(th.Get))
	mux.Handle("PATCH /api/v1/projects/{projectID}/targets/{id}", noProjetoRecurso(th.Update))
	mux.Handle("DELETE /api/v1/projects/{projectID}/targets/{id}", noProjetoRecurso(th.Delete))
	mux.Handle("POST /api/v1/projects/{projectID}/targets/{id}/clone", noProjetoRecurso(criacao(th.Clone)))
	mux.Handle("GET /api/v1/projects/{projectID}/targets/{id}/checks", noProjetoRecurso(th.Checks))

	mux.Handle("GET /api/v1/projects/{projectID}/incidents", noProjetoRecurso(ih.List))
	mux.Handle("POST /api/v1/projects/{projectID}/incidents/{id}/ack", noProjetoRecurso(ih.Ack))
	mux.Handle("POST /api/v1/projects/{projectID}/incidents/{id}/updates", noProjetoRecurso(criacao(mwh.AddIncidentUpdate)))

	mux.Handle("GET /api/v1/projects/{projectID}/maintenances", noProjetoRecurso(mwh.List))
	mux.Handle("POST /api/v1/projects/{projectID}/maintenances", noProjetoRecurso(criacao(mwh.Create)))
	mux.Handle("DELETE /api/v1/projects/{projectID}/maintenances/{id}", noProjetoRecurso(mwh.Delete))
	mux.Handle("POST /api/v1/projects/{projectID}/maintenances/{id}/updates", noProjetoRecurso(criacao(mwh.AddMaintenanceUpdate)))

	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats", noProjetoRecurso(hb.List))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats", noProjetoRecurso(criacao(hb.Create)))
	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats/cron-preview", noProjetoRecurso(hb.CronPreview))
	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats/{id}", noProjetoRecurso(hb.Get))
	mux.Handle("PATCH /api/v1/projects/{projectID}/heartbeats/{id}", noProjetoRecurso(hb.Update))
	mux.Handle("DELETE /api/v1/projects/{projectID}/heartbeats/{id}", noProjetoRecurso(hb.Delete))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats/{id}/token/rotate", noProjetoRecurso(hb.RotateToken))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats/{id}/clone", noProjetoRecurso(criacao(hb.Clone)))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats/{id}/ping-now", noProjetoRecurso(hb.PingNow))
	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats/{id}/events", noProjetoRecurso(hb.Events))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats/{id}/events/clear", noProjetoRecurso(hb.ClearEvents))
	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats/{id}/incidents", noProjetoRecurso(hb.Incidents))
	mux.Handle("POST /api/v1/projects/{projectID}/heartbeats/{id}/incidents/{incident_id}/ack", noProjetoRecurso(hb.AckIncident))

	porEnvio := baldeUsuario(middleware.BaldeUsuario{Nome: "canal_envio", ACada: envioACada, Rajada: envioBurst})
	comEnvioNoProjeto := func(fn http.HandlerFunc) http.Handler { return authn(porUsuario(porEnvio(vivaOuAPIKey(doCaminho(fn))))) }
	mux.Handle("GET /api/v1/projects/{projectID}/channels", noProjetoRecurso(ch.List))
	mux.Handle("POST /api/v1/projects/{projectID}/channels", comEnvioNoProjeto(criacao(ch.Create)))
	mux.Handle("DELETE /api/v1/projects/{projectID}/channels/{id}", noProjetoRecurso(ch.Delete))
	// Pausar e retomar não manda mensagem para fora: fica no
	// limitador comum, e não no balde de envio.
	mux.Handle("PATCH /api/v1/projects/{projectID}/channels/{id}", noProjetoRecurso(ch.SetEnabled))
	mux.Handle("PATCH /api/v1/projects/{projectID}/channels/{id}/routing", noProjetoRecurso(ch.UpdateRouting))
	mux.Handle("GET /api/v1/projects/{projectID}/channels/{id}/deliveries", noProjetoRecurso(ch.Deliveries))
	mux.Handle("POST /api/v1/projects/{projectID}/channels/{id}/verify/resend", comEnvioNoProjeto(ch.Resend))

	mux.Handle("GET /api/v1/projects/{projectID}/status-pages", noProjetoRecurso(sp.List))
	mux.Handle("POST /api/v1/projects/{projectID}/status-pages", noProjetoRecurso(criacao(sp.Create)))
	mux.Handle("PATCH /api/v1/projects/{projectID}/status-pages/{id}", noProjetoRecurso(sp.Update))

	// Spec §13: /healthz é raso (o processo responde); /readyz verifica o
	// banco.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /readyz", readyz(d.Ready))

	// Uma instância só do limitador por IP para as duas cadeias da API: a
	// exportação gasta o mesmo balde que o resto.
	limitadorIP := middleware.RateLimit(ctx, d.Clock, 120, 30, proxiesDe(cfg))
	handler := cadeiaAPI(mux, cfg.RequestTimeout, cfg.CORSOrigin, limitadorIP)
	prazoDaExportacao := prazoExportacao
	if d.PrazoExportacao > 0 {
		prazoDaExportacao = d.PrazoExportacao
	}

	// A raiz separa as cadeias pelo prefixo, e o ServeMux escolhe sempre o
	// padrão mais específico: o painel, montado em "/", nunca vê /api/, /p/
	// nem /verify/. Antes do painel, "/" era a API; agora a API tem de ser
	// nomeada, inclusive os dois health checks, que ficam fora de /api/.
	// A exportação é a mesma cadeia com o prazo dela: o padrão com método e
	// caminho completo vence "/api/" (e casa também o HEAD, que o semHead recusa).
	raiz := http.NewServeMux()
	docsh := NewDocsHandlers()
	raiz.Handle("GET /api/openapi.yaml", docsPublico(ctx, cfg, d.Clock, docsh.OpenAPI))
	raiz.Handle("GET /api/docs", docsPublico(ctx, cfg, d.Clock, docsh.Docs))
	raiz.Handle("GET /api/v1/me/export", cadeiaAPI(mux, prazoDaExportacao, cfg.CORSOrigin, limitadorIP))
	raiz.Handle("/api/", handler)
	raiz.Handle("/healthz", handler)
	raiz.Handle("/readyz", handler)
	raiz.Handle("/verify/", verificacao(ctx, cfg, d.Clock, d.Channels))
	raiz.Handle("/badge/", badgePublico(ctx, cfg, d.Clock, (&BadgeHandlers{svc: d.StatusPages}).Badge))
	raiz.Handle("/p/", paginaPublica(ctx, cfg, d.Clock, d.LimitesIP, NewPublicPageHandlers(d.StatusPages, cfg.PublicBaseURL)))
	raiz.Handle("/ping/", pingPublico(ctx, cfg, d.Clock, d.Pings))
	raiz.Handle("/", painel(d.Painel))
	return raiz
}

// cadeiaAPI é a cadeia de middlewares da API em volta do mux, com o prazo de
// contexto dado. limitadorIP é recebido pronto para que todas as cadeias
// dividam a mesma instância (o mesmo balde por IP).
//
// A ordem importa, e se escreve de dentro para fora: a ÚLTIMA linha é o
// middleware mais externo.
//
// RequestID tem de ser o mais externo de todos. apierr.WriteError lê o
// trace do contexto, e o contexto só o tem depois que RequestID rodou —
// um erro produzido por qualquer middleware acima dele sairia com
// trace_id vazio, impossível de correlacionar com o log. Deadline fica
// antes de Recover para que até um erro recuperado observe o prazo;
// Recover captura panic de todo o restante da cadeia.
func cadeiaAPI(mux *http.ServeMux, prazo time.Duration, corsOrigin string, limitadorIP func(http.Handler) http.Handler) http.Handler {
	var handler http.Handler = comEnvelope(mux)
	handler = middleware.RequireCustomHeader(handler)
	handler = middleware.BodyLimit(maxBodyBytes)(handler)
	// Preflight fica DENTRO do rate limit e FORA do RequireCustomHeader: o
	// OPTIONS passa a ser contado pelo limitador sem precisar do
	// cabeçalho customizado, que nenhum preflight carrega. Os cabeçalhos de
	// CORS continuam por fora do limitador, em middleware.CORS, para que o
	// 429 também os leve.
	handler = middleware.Preflight()(handler)
	handler = limitadorIP(handler)
	handler = middleware.CORS(corsOrigin)(handler)
	handler = middleware.SecurityHeaders(handler)
	handler = middleware.Recover(handler)
	handler = middleware.Deadline(prazo)(handler)
	handler = middleware.RequestID(handler)
	return handler
}

// painel é a cadeia do painel React. Só serve GET e HEAD de arquivos que já
// estão em memória: sem CORS, sem RequireCustomHeader, sem BodyLimit e sem
// rate limit — dividir o balde da API com o carregamento do painel geraria
// 429 falso. SecurityHeaders põe HSTS, nosniff e companhia; o handler troca a
// CSP e o Cache-Control pelos dele, como a página pública.
func painel(arquivos fs.FS) http.Handler {
	var h http.Handler
	if arquivos == nil {
		h = painelEmbutido()
	} else {
		h = webui.New(arquivos)
	}
	h = middleware.SecurityHeaders(h)
	h = middleware.Recover(h)
	h = middleware.RequestID(h)
	return h
}

// painelEmbutido lê e comprime o dist embutido uma vez por processo. O New
// lê tudo e comprime no boot; refazer isso a cada Routes()
// custava ~70 s na suíte de integração com -race e um dist real, que monta
// Routes() em quase todo teste.
var painelEmbutido = sync.OnceValue(func() *webui.Painel { return webui.New(webui.Dist()) })

// proxiesDe junta as duas variáveis que decidem de onde vem o IP do cliente.
// Todo limitador por IP e o ip_hash da auditoria passam por aqui: um lugar
// só para errar ou acertar. Com PUBLIC_BASE_URL https, um X-Forwarded-For de
// fora de TRUSTED_PROXIES vira aviso no log.
func proxiesDe(cfg *config.Config) middleware.Proxies {
	return middleware.Proxies{
		Trusted: cfg.TrustedProxies, Header: cfg.ClientIPHeader,
		AvisarXFF: config.EhHTTPS(cfg.PublicBaseURL),
	}
}

// readyzTimeout limita o ping: um banco que não responde tem de virar 503
// rápido, e não segurar o health check do orquestrador.
const readyzTimeout = 2 * time.Second

// readyz responde 200 só com o banco alcançável. Sem ping no Deps também é
// 503: um wiring esquecido não pode parecer pronto.
func readyz(ping func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyzTimeout)
		defer cancel()
		if ping == nil {
			apierr.WriteError(w, r, apierr.CodeUnavailable)
			return
		}
		if err := ping(ctx); err != nil {
			slog.Warn("readyz: banco indisponível", "erro", err)
			apierr.WriteError(w, r, apierr.CodeUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

// verificacao é a cadeia das páginas de /verify/{token}, separada da API.
//
// Ela é aberta ao navegador, e não ao SPA: o POST vem de um <form> HTML,
// que não manda X-Requested-With. Por isso fica fora do RequireCustomHeader.
// Sem cookie e sem sessão, não há o que um CSRF roubaria: a credencial é o
// token no caminho, que o atacante não tem. Também fica fora do CORS, que é
// da API. O limite por IP é mais apertado que o da API.
func verificacao(ctx context.Context, cfg *config.Config, clk clock.Clock, svc *notify.ChannelService) http.Handler {
	vh := NewVerifyHandlers(svc)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /verify/{token}", vh.Page)
	mux.HandleFunc("POST /verify/{token}", vh.Confirm)

	var h http.Handler = mux
	h = middleware.BodyLimit(verifyBodyBytes)(h)
	h = middleware.RateLimit(ctx, clk, 20, 10, proxiesDe(cfg))(h)
	h = middleware.SecurityHeaders(h)
	h = middleware.Recover(h)
	h = middleware.Deadline(cfg.RequestTimeout)(h)
	h = middleware.RequestID(h)
	return h
}
