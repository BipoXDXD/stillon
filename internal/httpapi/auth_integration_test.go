package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/exportacao"
	"github.com/BipoXDXD/stillon/internal/heartbeat"
	"github.com/BipoXDXD/stillon/internal/httpapi"
	"github.com/BipoXDXD/stillon/internal/incident/history"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
	"github.com/BipoXDXD/stillon/internal/tenancy/convitemail"
	"github.com/BipoXDXD/stillon/internal/tenancy/pgstore"
	"github.com/BipoXDXD/stillon/internal/turnstile"
	"github.com/BipoXDXD/stillon/internal/turnstile/turnstiletest"
)

const (
	testEmail = "pessoa@exemplo.com"
	testPass  = "uma-senha-bem-comprida"
)

// As duas chaves têm exatamente 32 bytes: auth.NewManager entra em panic com
// menos que isso, e aqui o Config é construído à mão, sem passar por
// config.Load.
var (
	testJWTSecret = []byte("segredo-de-teste-com-32-bytes!!!")
	testIPHashKey = []byte("chave-de-teste-com-32-bytes-ok!!")
	testMasterKey = []byte("chave-mestra-de-teste-32-bytes!!")
)

// hashDaFixture é o Argon2id de testPass, calculado uma vez por processo: cada
// hash custa mais de 1 s com -race, e toda fixture repetia a mesma conta. Os
// parâmetros são os da produção, então o login dos testes continua pagando a
// verificação real e nenhum deles dispara o rehash por acidente.
var hashDaFixture = sync.OnceValue(func() string {
	hash, err := auth.HashPassword(context.Background(), testPass)
	if err != nil {
		panic(fmt.Errorf("hash da fixture: %w", err))
	}
	return hash
})

type api struct {
	srv    *httptest.Server
	pool   *pgxpool.Pool
	clk    *clock.Fake
	userID uuid.UUID
	// recuperacao guarda os códigos que o último cadastrarTOTP devolveu; eles
	// só aparecem em claro uma vez, e mais de um teste precisa deles.
	recuperacao []string
	// fichaPorPedido faz o relógio andar uma ficha da conta a cada pedido de
	// a.cliente() (ver apiComFichaPorPedido).
	fichaPorPedido bool
	// discord, slack, webhook e email substituem os envios de verificação dos canais.
	discord *discordFalso
	slack   *slackFalso
	webhook *webhookFalso
	email   *carteiroFalso
	// conta grava os e-mails de conta (confirmação, "já tem conta",
	// redefinição); turnstile é o verificador ligado ao siteverify falso.
	conta     *mailerDeContaFalso
	turnstile *turnstile.Verificador
	// rotacao é o rotation da última troca de autenticador que o iniciarTrocaHTTP
	// viu aceita: o confirmarTrocaHTTP o manda de volta.
	rotacao string
	// ctx, cfg e deps são o que subiu o srv: reiniciar monta um servidor novo
	// com eles sobre o mesmo banco.
	ctx  context.Context
	cfg  *config.Config
	deps httpapi.Deps
}

// prazoDeTesteSobCarga substitui os 15 s de produção nos testes de
// integração. Com -race e a máquina carregada, um Argon2id de produção chegou
// a 4,5 s, e a troca de senha paga dois em série antes das consultas: os 15 s
// estouravam em 503.
//
// O custo: com 60 s, um fluxo com Argon2id que passe a gastar mais de 15 s
// já não falha aqui, e estes testes deixam de provar que ele cabe no
// orçamento de produção (hoje um hash leva ~120 ms sem -race). Os 15 s
// continuam provados por TestDeadlineCancelaSQLEEsperaDoPool, que os pede
// explicitamente e mede a resposta entre 14 e 18 s, e o valor de produção por
// config.TestRequestTimeoutDeProducaoEh15s.
const prazoDeTesteSobCarga = 60 * time.Second

func newAPI(t *testing.T) *api {
	t.Helper()
	return newAPIWith(t, nil)
}

// newAPIWith sobe a API real (rotas, middlewares e Postgres) com um usuário
// já cadastrado. O ajuste opcional permite que um teste mexa na configuração
// antes de as rotas serem montadas.
func newAPIWith(t *testing.T, ajustar func(*config.Config)) *api {
	t.Helper()
	return newAPICom(t, ajustar, nil)
}

// newAPICom é newAPIWith com um segundo ajuste, nas dependências, para o
// teste que precisa trocar uma delas (o ping de /readyz, por exemplo).
func newAPICom(t *testing.T, ajustar func(*config.Config), ajustarDeps func(*httpapi.Deps)) *api {
	t.Helper()
	var comBanco func(*httpapi.Deps, *pgxpool.Pool, *clock.Fake)
	if ajustarDeps != nil {
		comBanco = func(d *httpapi.Deps, _ *pgxpool.Pool, _ *clock.Fake) { ajustarDeps(d) }
	}
	return montarAPI(t, ajustar, comBanco)
}

// montarAPI é newAPICom com o pool e o relógio no ajuste das dependências,
// para o teste que monta um serviço sobre o mesmo banco (o do Discord, ligado).
func montarAPI(t *testing.T, ajustar func(*config.Config), ajustarDeps func(*httpapi.Deps, *pgxpool.Pool, *clock.Fake)) *api {
	t.Helper()
	pool := testdb.New(t)
	// O cookiejar do cliente usa o relógio real para avaliar Expires. Uma
	// data fixa faz os cookies de refresh nascerem vencidos após 30 dias.
	// Ancoramos a fixture na hora UTC atual, mantendo o relógio controlável
	// e a hora cheia usada pelos testes de agregação e suas janelas.
	clk := clock.NewFake(time.Now().UTC().Truncate(time.Hour))

	userID := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash, email_verified_at) VALUES ($1, $2, $3, now())`,
		userID, testEmail, hashDaFixture()); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		CORSOrigin:     "https://app.exemplo.com",
		JWTSecret:      testJWTSecret,
		IPHashKey:      testIPHashKey,
		MasterKey:      testMasterKey,
		RequestTimeout: prazoDeTesteSobCarga,
	}
	if ajustar != nil {
		ajustar(cfg)
	}

	// O contexto de vida do servidor: é ele que encerra a varredura de
	// buckets do RateLimit quando o teste termina.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	store := auth.NewPGStore(pool)
	mgr := auth.NewManager(store, clk, cfg.IPHashKey)

	box, err := crypto.NewBox(cfg.MasterKey)
	if err != nil {
		t.Fatal(err)
	}
	segundoFator := auth.NewTOTP(pool, box, "StillOn")

	discord, slack, webhook, email := &discordFalso{}, &slackFalso{}, &webhookFalso{}, &carteiroFalso{}
	contas := account.NewService(pool, segundoFator, clk, cfg.IPHashKey)
	// O cadastro público sai ligado, com o siteverify falso que aceita o
	// token das chaves de teste da Cloudflare.
	emailsDeConta := &mailerDeContaFalso{}
	desafio := turnstiletest.Verificador(t, turnstiletest.SecretPassa)
	sp := statuspage.NewService(pool, clk)
	deps := httpapi.Deps{
		Store: store, Sessions: mgr, TOTP: segundoFator,
		Accounts:        contas,
		EmailConfirmado: contas,
		Cadastro:        account.NewCadastro(pool, clk, emailsDeConta, linksDoPainel),
		Recuperacao:     account.NewRecuperacao(pool, clk, emailsDeConta, linksDoPainel),
		Turnstile:       desafio,
		CadastroPublico: httpapi.ConfigCadastro{Habilitado: true, SiteKey: turnstiletest.SiteKeyPassa},
		Proofs:          auth.NewFamilyProofs(pool, clk),
		Targets:         targets.NewService(pool, box, clk, targets.ComAoInvalidarPaginaPublica(sp.InvalidateSlugs)),
		Incidents:       history.NewService(pool, clk),
		Maintenances:    maintenance.NewService(pool, clk, maintenance.ComAoInvalidarPaginaPublica(sp.InvalidateSlugs)),
		Channels:        notify.NewChannelService(pool, box, clk, discord, email, cfg.PublicBaseURL).WithSlack(slack).WithWebhook(webhook),
		StatusPages:     sp,
		APIKeys:         apikeys.NewService(pool, clk),
		Pings:           heartbeat.NewPingService(pool, clk),
		Heartbeats:      heartbeat.NewService(pool, clk),
		Projects:        tenancy.NewService(pgstore.New(pool), clk),
		Invitations: tenancy.NewInvitations(pgstore.NewInvitations(pool),
			convitemail.New(pool, clk, emailsDeConta, linksDoPainel), clk),
		Clock: clk, Ready: pool.Ping,
		LimitesIP:  storage.NewOrcamentosPorIP(pool, clk),
		Exportacao: exportacao.Novo(pool, box, clk),
		Exclusao:   account.NovaExclusao(contas, box, emailsDeConta),
		// Desligada: os testes da vinculação ligam a sua em montarAPI.
		Discord: discordlink.NewService(pool, discordlink.Options{}, nil, clk, cfg.IPHashKey),
	}
	if ajustarDeps != nil {
		ajustarDeps(&deps, pool, clk)
	}
	srv := httptest.NewServer(httpapi.Routes(ctx, cfg, deps))
	t.Cleanup(srv.Close)
	return &api{srv: srv, pool: pool, clk: clk, userID: userID, discord: discord, slack: slack, webhook: webhook, email: email,
		conta: emailsDeConta, turnstile: desafio, ctx: ctx, cfg: cfg, deps: deps}
}

func post(t *testing.T, c *http.Client, url string, body any) *http.Response {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "stillon")

	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func clientWithJar(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

type envelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	TraceID string `json:"trace_id"`
}

func decodeEnvelope(t *testing.T, resp *http.Response) envelope {
	t.Helper()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("resposta não é o envelope de erro: %v", err)
	}
	return env
}

func refreshCookie(resp *http.Response) *http.Cookie {
	for _, ck := range resp.Cookies() {
		if ck.Name == "stillon_refresh" {
			return ck
		}
	}
	return nil
}

func login(t *testing.T, a *api, c *http.Client, email, senha string) *http.Response {
	t.Helper()
	return post(t, c, a.srv.URL+"/api/v1/auth/login",
		map[string]string{"email": email, "password": senha})
}

// jsonBody serializa o corpo para as requisições montadas à mão, que precisam
// de headers que o post() não conhece.
func jsonBody(t *testing.T, v any) io.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

// postComToken faz um POST autenticado por access token, com os headers que a
// cadeia de middlewares exige.
func postComToken(t *testing.T, c *http.Client, url, token string, body any) *http.Response {
	t.Helper()
	var corpo io.Reader
	if body != nil {
		corpo = jsonBody(t, body)
	}
	req, err := http.NewRequest(http.MethodPost, url, corpo)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "stillon")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestFullAuthFlow(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	// Login.
	resp := login(t, a, c, testEmail, testPass)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", resp.StatusCode)
	}

	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.AccessToken == "" {
		t.Fatal("login não devolveu access token")
	}
	if body.ExpiresIn != int(auth.AccessTTL.Seconds()) {
		t.Errorf("expires_in = %d, queria %d", body.ExpiresIn, int(auth.AccessTTL.Seconds()))
	}

	// O cookie de refresh precisa estar blindado (spec §5.3).
	refresh := refreshCookie(resp)
	if refresh == nil {
		t.Fatal("login não devolveu cookie de refresh")
	}
	if !refresh.HttpOnly {
		t.Error("cookie sem HttpOnly: XSS conseguiria lê-lo")
	}
	if refresh.SameSite != http.SameSiteStrictMode {
		t.Error("cookie sem SameSite=Strict")
	}
	if refresh.Path != "/api/v1/auth" {
		t.Errorf("Path do cookie = %q, queria /api/v1/auth", refresh.Path)
	}

	// Rota protegida com o access token.
	req, err := http.NewRequest(http.MethodGet, a.srv.URL+"/api/v1/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+body.AccessToken)
	me, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer me.Body.Close()
	if me.StatusCode != http.StatusOK {
		t.Fatalf("/me devolveu %d, queria 200", me.StatusCode)
	}
	var quem struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(me.Body).Decode(&quem); err != nil {
		t.Fatal(err)
	}
	if quem.ID != a.userID.String() {
		t.Errorf("/me devolveu id %q, queria %q", quem.ID, a.userID)
	}

	// Refresh: o cookie vai sozinho pelo jar.
	r2 := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	defer r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("refresh devolveu %d", r2.StatusCode)
	}
	if novo := refreshCookie(r2); novo == nil || novo.Value == refresh.Value {
		t.Error("o refresh não rotacionou o cookie")
	}

	// Logout.
	r3 := post(t, c, a.srv.URL+"/api/v1/auth/logout", nil)
	defer r3.Body.Close()
	if r3.StatusCode != http.StatusNoContent {
		t.Errorf("logout devolveu %d, queria 204", r3.StatusCode)
	}

	// Depois do logout o refresh não vale mais.
	r4 := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	defer r4.Body.Close()
	if r4.StatusCode != http.StatusUnauthorized {
		t.Errorf("refresh depois do logout devolveu %d, queria 401", r4.StatusCode)
	}
}

// accessDe lê o access token de uma resposta de login ou de refresh.
func accessDe(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.AccessToken == "" {
		t.Fatal("a resposta não trouxe access token")
	}
	return body.AccessToken
}

// O access token leva a família do refresh que saiu junto com ele (claim sid),
// no login e em cada refresh. É o que GET /sessions usa para
// marcar a sessão atual.
func TestAccessTokenCarriesTheSessionFamily(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)
	ctx := context.Background()

	resp := login(t, a, c, testEmail, testPass)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", resp.StatusCode)
	}
	doLogin, err := auth.ParseAccessToken(testJWTSecret, accessDe(t, resp), a.clk.Now())
	if err != nil {
		t.Fatal(err)
	}

	var familia uuid.UUID
	if err := testdb.Admin(t).QueryRow(ctx,
		`SELECT family_id FROM sessions WHERE user_id = $1`, a.userID).Scan(&familia); err != nil {
		t.Fatal(err)
	}
	if doLogin.FamilyID != familia {
		t.Errorf("sid do login = %s, queria a família gravada %s", doLogin.FamilyID, familia)
	}

	r2 := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	defer r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("refresh devolveu %d", r2.StatusCode)
	}
	doRefresh, err := auth.ParseAccessToken(testJWTSecret, accessDe(t, r2), a.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if doRefresh.FamilyID != familia {
		t.Errorf("sid do refresh = %s, queria a mesma família %s", doRefresh.FamilyID, familia)
	}
}

// E-mail inexistente e senha errada precisam ser indistinguíveis na resposta,
// senão o endpoint vira oráculo de quais contas existem (spec §5.2).
//
// Este teste sozinho passaria se o login SEMPRE devolvesse 401 — inclusive
// para a senha certa. Quem morde na direção oposta é TestFullAuthFlow, que
// exige 200 e um access token para a credencial correta; os dois juntos é que
// prendem o comportamento.
func TestLoginDoesNotRevealWhetherAccountExists(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	inexistente := login(t, a, c, "ninguem@exemplo.com", testPass)
	defer inexistente.Body.Close()

	senhaErrada := login(t, a, c, testEmail, "errada")
	defer senhaErrada.Body.Close()

	if inexistente.StatusCode != senhaErrada.StatusCode {
		t.Errorf("status diferentes: %d vs %d", inexistente.StatusCode, senhaErrada.StatusCode)
	}
	if inexistente.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, queria 401", inexistente.StatusCode)
	}

	ea := decodeEnvelope(t, inexistente).Error
	eb := decodeEnvelope(t, senhaErrada).Error
	if ea != eb {
		t.Errorf("respostas distinguíveis: %+v vs %+v", ea, eb)
	}
	if ea.Code != "invalid_credentials" {
		t.Errorf("code = %q, queria invalid_credentials", ea.Code)
	}
}

// O corpo da resposta não é o único canal: sem VerifyDummy, o login de um
// e-mail inexistente volta em microssegundos e o de senha errada em ~100 ms
// de Argon2id, e essa diferença enumera as contas (spec §5.2).
//
// A trava conta verificações Argon2id (auth.Argon2Verifications), e não mede
// relógio: a versão com tempo oscilava sob carga no CI. A
// propriedade é a mesma — cada caminho de falha paga exatamente um Argon2id.
func TestLoginSpendsTheSameCPUWhetherOrNotTheAccountExists(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	argon2 := func(email, senha string) uint64 {
		t.Helper()
		antes := auth.Argon2Verifications()
		resp := login(t, a, c, email, senha)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("login de %s devolveu %d, queria 401", email, resp.StatusCode)
		}
		return auth.Argon2Verifications() - antes
	}

	// Referência: a conta existe e a senha está errada; o Argon2id roda de
	// verdade.
	if n := argon2(testEmail, "errada"); n != 1 {
		t.Fatalf("senha errada: %d verificações Argon2id, queria 1", n)
	}
	if n := argon2("ninguem@exemplo.com", testPass); n != 1 {
		t.Errorf("e-mail inexistente: %d verificações Argon2id, queria 1: "+
			"o tempo de resposta enumera as contas (falta VerifyDummy)", n)
	}

	// Conta bloqueada é o terceiro caminho de falha, e também precisa pagar.
	bloquearConta(t, a)
	if n := argon2(testEmail, testPass); n != 1 {
		t.Errorf("conta bloqueada: %d verificações Argon2id, queria 1: falta VerifyDummy no caminho de bloqueio", n)
	}
}

func bloquearConta(t *testing.T, a *api) {
	t.Helper()
	ate := a.clk.Now().Add(time.Hour)
	if _, err := a.pool.Exec(context.Background(),
		`UPDATE users SET failed_attempts = $2, locked_until = $3 WHERE id = $1`,
		a.userID, auth.LockThreshold, ate); err != nil {
		t.Fatal(err)
	}
}

// Conta bloqueada recusa até a senha correta, e volta a aceitar quando o
// bloqueio expira.
func TestLockedAccountIsRejectedUntilTheLockExpires(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)
	bloquearConta(t, a)

	bloqueado := login(t, a, c, testEmail, testPass)
	defer bloqueado.Body.Close()
	if bloqueado.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login em conta bloqueada devolveu %d, queria 401", bloqueado.StatusCode)
	}
	if code := decodeEnvelope(t, bloqueado).Error.Code; code != "invalid_credentials" {
		t.Errorf("code = %q, queria invalid_credentials", code)
	}

	// Passado o bloqueio, a mesma credencial entra.
	a.clk.Advance(2 * time.Hour)
	liberado := login(t, a, c, testEmail, testPass)
	defer liberado.Body.Close()
	if liberado.StatusCode != http.StatusOK {
		t.Errorf("login depois do bloqueio expirar devolveu %d, queria 200", liberado.StatusCode)
	}
}

// O bloqueio não pode se anunciar.
//
// Se a conta bloqueada tivesse resposta própria, o VerifyDummy inteiro seria
// anulado: bastaria ao atacante mandar seis senhas erradas por e-mail. Onde
// viesse a resposta distinta, a conta existe; onde viesse sempre 401, não
// existe. As contas ficariam enumeradas apesar de todo o custo de CPU
// igualado — por isso o caminho de bloqueio devolve exatamente o mesmo
// status e o mesmo corpo de um e-mail que nunca existiu.
func TestLockedAccountIsIndistinguishableFromUnknownAccount(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)
	bloquearConta(t, a)

	bloqueada := login(t, a, c, testEmail, testPass)
	defer bloqueada.Body.Close()
	inexistente := login(t, a, c, "ninguem@exemplo.com", testPass)
	defer inexistente.Body.Close()

	if bloqueada.StatusCode != inexistente.StatusCode {
		t.Errorf("status diferentes: conta bloqueada %d, e-mail inexistente %d — "+
			"seis senhas erradas por e-mail enumeram as contas",
			bloqueada.StatusCode, inexistente.StatusCode)
	}

	ea := decodeEnvelope(t, bloqueada).Error
	eb := decodeEnvelope(t, inexistente).Error
	if ea != eb {
		t.Errorf("corpos distinguíveis: conta bloqueada %+v, e-mail inexistente %+v", ea, eb)
	}
	if ea.Code != "invalid_credentials" {
		t.Errorf("code = %q, queria invalid_credentials", ea.Code)
	}
}

// sessoesDoUsuario devolve quantas sessões existem e quantas estão revogadas.
func sessoesDoUsuario(t *testing.T, a *api) (total, revogadas int) {
	t.Helper()
	err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*), count(revoked_at) FROM sessions WHERE user_id = $1`, a.userID).
		Scan(&total, &revogadas)
	if err != nil {
		t.Fatal(err)
	}
	return total, revogadas
}

// Detecção de reúso percorrida pelo caminho que um atacante percorre: HTTP
// inteiro, do cookie ao banco.
//
// Um refresh já rotacionado que reaparece só tem uma explicação: cópia. Não
// há como saber se quem chegou agora é o ladrão ou o dono, então a família
// inteira cai e ambos fazem login de novo.
//
// A asserção que importa é a do banco. Devolver 401 é fácil — o ramo de
// ErrInvalidSession devolve o mesmo 401 e o mesmo cookie limpo, então a
// resposta sozinha não distingue "recusou" de "revogou de verdade". Foi
// exatamente essa distinção que escondeu um bug antigo do Rotate.
func TestReusedRefreshCookieRevokesTheWholeFamily(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	entrada := login(t, a, c, testEmail, testPass)
	entrada.Body.Close()
	if entrada.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", entrada.StatusCode)
	}
	antigo := refreshCookie(entrada)
	if antigo == nil {
		t.Fatal("login não devolveu cookie de refresh")
	}

	// Rotaciona: o cookie capturado acima passa a ser um token já consumido.
	rotacao := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	rotacao.Body.Close()
	if rotacao.StatusCode != http.StatusOK {
		t.Fatalf("refresh devolveu %d", rotacao.StatusCode)
	}
	if novo := refreshCookie(rotacao); novo == nil || novo.Value == antigo.Value {
		t.Fatal("o refresh não rotacionou o cookie; não há reúso a testar")
	}

	// A asserção do banco só tem força se a família ainda estiver viva aqui.
	total, revogadas := sessoesDoUsuario(t, a)
	if total < 2 {
		t.Fatalf("esperava ao menos 2 sessões na família, achei %d", total)
	}
	if revogadas != 0 {
		t.Fatalf("a família já estava revogada antes do reúso (%d de %d): "+
			"a asserção final seria verdadeira por acidente", revogadas, total)
	}

	// O ladrão reenvia o token velho, fora do jar.
	req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/refresh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "stillon")
	req.AddCookie(&http.Cookie{Name: "stillon_refresh", Value: antigo.Value})

	reuso, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer reuso.Body.Close()

	if reuso.StatusCode != http.StatusUnauthorized {
		t.Errorf("reúso devolveu %d, queria 401", reuso.StatusCode)
	}
	if code := decodeEnvelope(t, reuso).Error.Code; code != "invalid_session" {
		t.Errorf("code = %q, queria invalid_session", code)
	}

	// O cookie morto precisa ser limpo, senão o navegador continua reenviando.
	limpo := refreshCookie(reuso)
	if limpo == nil {
		t.Error("o reúso não limpou o cookie")
	} else if limpo.Value != "" || limpo.MaxAge >= 0 {
		t.Errorf("cookie não foi limpo: valor %q, MaxAge %d", limpo.Value, limpo.MaxAge)
	}

	// E a família inteira cai — é isto que separa "recusou" de "revogou".
	total, revogadas = sessoesDoUsuario(t, a)
	if revogadas != total {
		t.Errorf("%d de %d sessões revogadas: a família sobreviveu ao reúso, "+
			"o token roubado continua valendo", revogadas, total)
	}

	// Consequência prática: o cookie legítimo, que ainda está no jar, também
	// morreu. O dono tem de fazer login de novo.
	depois := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	defer depois.Body.Close()
	if depois.StatusCode != http.StatusUnauthorized {
		t.Errorf("o cookie legítimo continuou valendo depois do reúso: %d", depois.StatusCode)
	}
}

// O 401 tem de vir da ausência do cookie, não de o cookie não alcançar a
// rota: o Path é /api/v1/auth e a rota é /api/v1/auth/refresh, então o cookie
// de uma sessão real chega — é o que a segunda metade deste teste prova.
func TestRefreshWithoutCookieIsRejected(t *testing.T) {
	a := newAPI(t)

	semCookie := post(t, clientWithJar(t), a.srv.URL+"/api/v1/auth/refresh", nil)
	defer semCookie.Body.Close()
	if semCookie.StatusCode != http.StatusUnauthorized {
		t.Errorf("sem cookie: status = %d, queria 401", semCookie.StatusCode)
	}
	if code := decodeEnvelope(t, semCookie).Error.Code; code != "invalid_session" {
		t.Errorf("code = %q, queria invalid_session", code)
	}

	// Com cookie de sessão real, a mesma requisição passa.
	c := clientWithJar(t)
	entrada := login(t, a, c, testEmail, testPass)
	entrada.Body.Close()
	if entrada.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", entrada.StatusCode)
	}
	comCookie := post(t, c, a.srv.URL+"/api/v1/auth/refresh", nil)
	defer comCookie.Body.Close()
	if comCookie.StatusCode != http.StatusOK {
		t.Fatalf("com cookie: status = %d, queria 200 — o cookie não chegou à rota", comCookie.StatusCode)
	}
}

// Um refresh forjado é recusado sem revelar nada além de sessão inválida.
func TestRefreshWithUnknownCookieIsRejected(t *testing.T) {
	a := newAPI(t)

	req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/refresh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "stillon")
	req.AddCookie(&http.Cookie{Name: "stillon_refresh", Value: "token-inventado"})

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, queria 401", resp.StatusCode)
	}
	if code := decodeEnvelope(t, resp).Error.Code; code != "invalid_session" {
		t.Errorf("code = %q, queria invalid_session", code)
	}
}

// O 401 precisa vir do Authn, não do CORS nem do header customizado: por isso
// o teste confere o código do envelope (ambos os outros devolveriam
// "forbidden") e exige que um token válido passe pela mesma rota.
func TestProtectedRouteRequiresToken(t *testing.T) {
	a := newAPI(t)

	semToken, err := http.Get(a.srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer semToken.Body.Close()
	if semToken.StatusCode != http.StatusUnauthorized {
		t.Errorf("sem token: status = %d, queria 401", semToken.StatusCode)
	}
	if code := decodeEnvelope(t, semToken).Error.Code; code != "unauthorized" {
		t.Errorf("code = %q, queria unauthorized — o 401 não veio do Authn", code)
	}

	// Token com assinatura de outro segredo também não entra.
	outro, err := auth.NewAccessToken([]byte("outro-segredo-com-32-bytes!!!!!!"), a.userID, uuid.New(), a.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := statusComToken(t, a, outro); got != http.StatusUnauthorized {
		t.Errorf("token de outro segredo: status = %d, queria 401", got)
	}

	// E o token legítimo passa, o que descarta que o 401 venha de qualquer
	// outra camada da cadeia.
	bom := tokenDe(t, a, a.userID)
	if got := statusComToken(t, a, bom); got != http.StatusOK {
		t.Errorf("token válido: status = %d, queria 200", got)
	}
}

func statusComToken(t *testing.T, a *api, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, a.srv.URL+"/api/v1/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// O 403 tem de vir do RequireCustomHeader: o mesmo POST com o header sai do
// 403 (vira 401 de credencial inválida), o que descarta que o 403 seja uma
// propriedade da rota ou de outra camada.
func TestMutationWithoutCustomHeaderIsRejected(t *testing.T) {
	a := newAPI(t)
	body, err := json.Marshal(map[string]string{"email": testEmail, "password": "errada"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, value, code string
		present           bool
		status            int
	}{
		{name: "ausente", status: http.StatusForbidden, code: "forbidden"},
		{name: "vazio", present: true, status: http.StatusForbidden, code: "forbidden"},
		{name: "outro", present: true, value: "outro", status: http.StatusForbidden, code: "forbidden"},
		{name: "caixa diferente", present: true, value: "STILLON", status: http.StatusForbidden, code: "forbidden"},
		{name: "correto chega à autenticação", present: true, value: "stillon", status: http.StatusUnauthorized, code: "invalid_credentials"},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/login", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			if c.present {
				req.Header.Set("x-requested-with", c.value)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != c.status {
				t.Errorf("status%d, esperado%d", resp.StatusCode, c.status)
			}
			env := decodeEnvelope(t, resp)
			if env.Error.Code != c.code {
				t.Errorf("code%q, esperado%q", env.Error.Code, c.code)
			}
			if env.TraceID == "" {
				t.Error("erro sem trace_id na cadeia real")
			}
		})
	}
}

// O cookie só pode sair sem Secure quando a aplicação roda em http — o que
// nos testes é proposital, para o cookiejar funcionar. Em https ele precisa
// ser Secure, senão o refresh trafega em claro num downgrade de protocolo.
func TestRefreshCookieIsSecureWhenPublicBaseURLIsHTTPS(t *testing.T) {
	a := newAPIWith(t, func(cfg *config.Config) {
		cfg.PublicBaseURL = "https://stillon.example"
	})

	resp := login(t, a, http.DefaultClient, testEmail, testPass)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", resp.StatusCode)
	}

	ck := refreshCookie(resp)
	if ck == nil {
		t.Fatal("login não devolveu cookie de refresh")
	}
	if !ck.Secure {
		t.Error("cookie sem Secure com PUBLIC_BASE_URL https: o refresh trafegaria em claro")
	}
}

// O esquema de uma URL não diferencia maiúsculas: PUBLIC_BASE_URL com
// "HTTPS://" é produção, e o cookie tem de sair Secure do mesmo jeito.
func TestRefreshCookieIsSecureWhenPublicBaseURLIsUppercaseHTTPS(t *testing.T) {
	a := newAPIWith(t, func(cfg *config.Config) {
		cfg.PublicBaseURL = "HTTPS://stillon.example"
	})

	resp := login(t, a, http.DefaultClient, testEmail, testPass)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login devolveu %d", resp.StatusCode)
	}

	ck := refreshCookie(resp)
	if ck == nil {
		t.Fatal("login não devolveu cookie de refresh")
	}
	if !ck.Secure {
		t.Error("cookie sem Secure com PUBLIC_BASE_URL HTTPS: o refresh trafegaria em claro")
	}
}

// RequestID precisa ser o middleware MAIS EXTERNO da cadeia montada por
// Routes. Se não for, apierr.WriteError lê um contexto sem trace e todo
// envelope de erro sai com trace_id vazio — o erro visto pelo cliente deixa
// de ser correlacionável com o log do servidor (spec §9.1).
//
// Os testes unitários de middleware não pegam isso porque montam
// as cadeias à mão e sempre põem RequestID na frente; a ordem real vive em
// routes.go. Por isso este teste força erros em três profundidades diferentes
// da cadeia real, sendo a mais externa o 429 do RateLimit — o primeiro
// middleware depois de RequestID que responde sozinho.
func TestEveryErrorEnvelopeCarriesTheTraceID(t *testing.T) {
	a := newAPI(t)

	conferir := func(nome string, resp *http.Response) {
		t.Helper()
		defer resp.Body.Close()
		header := resp.Header.Get("X-Trace-Id")
		env := decodeEnvelope(t, resp)
		if env.TraceID == "" {
			t.Errorf("%s: trace_id vazio no envelope — RequestID não é o middleware mais externo", nome)
		}
		if header == "" {
			t.Errorf("%s: resposta sem X-Trace-Id", nome)
		}
		if env.TraceID != header {
			t.Errorf("%s: trace_id %q difere do header %q", nome, env.TraceID, header)
		}
	}

	// Mais fundo: o 401 sai do próprio handler, no fim da cadeia.
	semToken, err := http.Get(a.srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	conferir("401 do handler", semToken)

	// No meio: o 403 sai do RequireCustomHeader.
	semHeader, err := http.Post(a.srv.URL+"/api/v1/auth/login", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil {
		t.Fatal(err)
	}
	conferir("403 do RequireCustomHeader", semHeader)

	// Mais externo: o 429 sai do RateLimit global, antes de qualquer outra
	// coisa da cadeia rodar.
	var limitado *http.Response
	for range 200 {
		resp, err := http.Get(a.srv.URL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			limitado = resp
			break
		}
		resp.Body.Close()
	}
	if limitado == nil {
		t.Fatal("o rate limit global não disparou em 200 requisições")
	}
	conferir("429 do RateLimit", limitado)
}

// TestSessionsBehindATrustedProxyRecordDistinctOrigins trava, do problema do IP
// atrás do proxy, a metade que não é rate limit e é a que não tem volta.
//
// A §4.2 criou ip_hash para "correlacionar tentativas da mesma origem". Com
// RemoteAddr cru atrás do proxy da plataforma, toda sessão do sistema grava
// o MESMO hash — e linha já gravada com o hash do proxy não é recuperável.
// É a única correção desta leva que fica mais cara a cada dia em produção.
func TestSessionsBehindATrustedProxyRecordDistinctOrigins(t *testing.T) {
	a := newAPIWith(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	})

	entrarComOrigem := func(origem string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/login",
			jsonBody(t, map[string]string{"email": testEmail, "password": testPass}))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "stillon")
		req.Header.Set("X-Forwarded-For", origem)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("login devolveu %d", resp.StatusCode)
		}
	}

	entrarComOrigem("198.51.100.1")
	entrarComOrigem("203.0.113.42")

	var distintos int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(DISTINCT ip_hash) FROM sessions WHERE user_id = $1`, a.userID).
		Scan(&distintos); err != nil {
		t.Fatal(err)
	}
	if distintos != 2 {
		t.Errorf("%d origens distintas gravadas em sessions.ip_hash, queria 2: "+
			"a coluna não correlaciona nada se todo mundo é o proxy", distintos)
	}
}

// TestSessionsBehindFlyRecordDistinctOrigins é a mesma trava no formato do
// Fly: o X-Forwarded-For termina no IP do app, igual para
// todos, e o cliente vem em Fly-Client-IP. Passa pelo wiring inteiro:
// config → Routes → AuthHandlers → ClientIP.
func TestSessionsBehindFlyRecordDistinctOrigins(t *testing.T) {
	a := newAPIWith(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
		cfg.ClientIPHeader = "Fly-Client-IP"
	})

	entrarComOrigem := func(origem string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/login",
			jsonBody(t, map[string]string{"email": testEmail, "password": testPass}))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "stillon")
		req.Header.Set("X-Forwarded-For", origem+", 66.241.124.63")
		req.Header.Set("Fly-Client-IP", origem)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("login devolveu %d", resp.StatusCode)
		}
	}

	entrarComOrigem("198.51.100.1")
	entrarComOrigem("203.0.113.42")

	var distintos int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(DISTINCT ip_hash) FROM sessions WHERE user_id = $1`, a.userID).
		Scan(&distintos); err != nil {
		t.Fatal(err)
	}
	if distintos != 2 {
		t.Errorf("%d origens distintas gravadas em sessions.ip_hash, queria 2: "+
			"no formato do Fly, o último salto do XFF é o app, e todo mundo vira um só", distintos)
	}
}

// TestPasswordChangeBehindFlyAuditsTheClient: as rotas da conta
// também gravam ip_hash, na auditoria. Cada grupo de handlers recebe os
// proxies do Routes por um caminho próprio; o teste do login não trava este.
func TestPasswordChangeBehindFlyAuditsTheClient(t *testing.T) {
	a := newAPIWith(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
		cfg.ClientIPHeader = "Fly-Client-IP"
	})
	_, token := entrar(t, a)

	req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/password",
		jsonBody(t, map[string]string{"current_password": testPass, "new_password": "outra-senha-bem-comprida"}))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "stillon")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Forwarded-For", "198.51.100.9, 66.241.124.63")
	req.Header.Set("Fly-Client-IP", "198.51.100.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("troca devolveu %d, queria 204", resp.StatusCode)
	}

	var gravado []byte
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT ip_hash FROM audit_log WHERE user_id = $1 AND action = 'user.password_changed'`,
		a.userID).Scan(&gravado); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gravado, crypto.HashIP(testIPHashKey, "198.51.100.9")) {
		t.Error("a auditoria da troca de senha não gravou o hash do Fly-Client-IP")
	}
}

// TestTheMiddlewareChainIsActuallyWired trava o wiring, e não os middlewares.
//
// Os testes de middleware montam cadeias À MÃO, então provam cada peça e
// nunca a montagem em routes.go. RequestID, Recover, RateLimit,
// RequireCustomHeader e Authn estavam travados pelos testes de integração;
// SecurityHeaders, CORS e BodyLimit não estavam por nada — apagar as três
// linhas de routes.go deixava a suíte inteira verde e tirava CSP, HSTS e o
// MaxBytesReader do servidor real.
func TestTheMiddlewareChainIsActuallyWired(t *testing.T) {
	a := newAPI(t)

	t.Run("SecurityHeaders", func(t *testing.T) {
		resp, err := http.Get(a.srv.URL + "/api/v1/me")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		for cabecalho, querido := range map[string]string{
			"X-Content-Type-Options":    "nosniff",
			"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
			"Referrer-Policy":           "no-referrer",
			"X-Frame-Options":           "DENY",
		} {
			if got := resp.Header.Get(cabecalho); got != querido {
				t.Errorf("%s = %q, queria %q", cabecalho, got, querido)
			}
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("CSP = %q, queria conter frame-ancestors 'none'", csp)
		}
	})

	t.Run("CORS", func(t *testing.T) {
		pedir := func(origem string) *http.Response {
			t.Helper()
			req, err := http.NewRequest(http.MethodGet, a.srv.URL+"/api/v1/me", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", origem)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			return resp
		}

		legitima := pedir("https://app.exemplo.com")
		defer legitima.Body.Close()
		if got := legitima.Header.Get("Access-Control-Allow-Origin"); got != "https://app.exemplo.com" {
			t.Errorf("origem configurada recebeu ACAO %q, queria o eco da origem", got)
		}

		// A perna que importa: sem ela, um CORS que ecoasse QUALQUER origem
		// passaria no teste acima.
		hostil := pedir("https://atacante.exemplo")
		defer hostil.Body.Close()
		if got := hostil.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origem hostil recebeu ACAO %q, queria vazio", got)
		}
	})

	t.Run("BodyLimit", func(t *testing.T) {
		gigante := bytes.NewReader(bytes.Repeat([]byte("a"), (1<<20)+1))
		req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/login", gigante)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "stillon")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 400 || resp.StatusCode >= 500 {
			t.Errorf("corpo acima do limite devolveu %d, queria recusa 4xx", resp.StatusCode)
		}
	})
}

// TestPreflightIsRateLimitedButKeepsItsCORSHeaders cobre o preflight contado pelo
// limitador e a armadilha da correção óbvia.
//
// O CORS envolvia o limitador e respondia 204 ao OPTIONS antes de ele rodar,
// então preflights eram ilimitados. Mas simplesmente trocar as duas linhas
// quebraria algo pior: com o RateLimit por fora, TODA resposta 429 — e não
// só preflight — perderia Access-Control-Allow-Origin e Vary: Origin. O SPA
// legítimo que batesse no limite veria um erro opaco de CORS e não
// conseguiria nem LER o 429 para dizer "tente de novo"; e perder Vary: Origin
// reabriria o buraco de cache que o Vary: Origin do CORS fechou.
//
// Por isso o CORS ficou dividido: cabeçalhos por fora, atalho do OPTIONS por
// dentro do limitador.
func TestPreflightIsRateLimitedButKeepsItsCORSHeaders(t *testing.T) {
	a := newAPI(t)

	preflight := func() *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodOptions, a.srv.URL+"/api/v1/auth/login", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://app.exemplo.com")
		req.Header.Set("Access-Control-Request-Method", "POST")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	var limitado *http.Response
	for range 200 {
		resp := preflight()
		if resp.StatusCode == http.StatusTooManyRequests {
			limitado = resp
			break
		}
		resp.Body.Close()
	}
	if limitado == nil {
		t.Fatal("200 preflights seguidos e nenhum 429: o OPTIONS atravessa o limitador")
	}
	defer limitado.Body.Close()

	// A perna que a troca ingênua de linhas quebraria.
	if got := limitado.Header.Get("Access-Control-Allow-Origin"); got != "https://app.exemplo.com" {
		t.Errorf("o 429 veio com ACAO %q: o SPA não consegue ler a própria recusa", got)
	}
	if got := limitado.Header.Get("Vary"); !strings.Contains(got, "Origin") {
		t.Errorf("o 429 veio com Vary %q, queria conter Origin mesmo na recusa", got)
	}
}

// A resposta que carrega credencial não deve ser guardada (no-store).
func TestResponsesAreNotCacheable(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	resp := login(t, a, c, testEmail, testPass)
	defer resp.Body.Close()
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("a resposta com access token veio com Cache-Control %q, queria no-store", got)
	}
}

// Corpo acima do limite é 413, e não 400. A requisição já era
// barrada pelo MaxBytesReader; o que faltava era o cliente conseguir
// distinguir "seus dados são inválidos" de "seu corpo é grande demais".
func TestOversizedBodyIsAPayloadTooLarge(t *testing.T) {
	a := newAPI(t)

	gigante := bytes.NewReader(bytes.Repeat([]byte("a"), (1<<20)+1))
	req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/auth/login", gigante)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "stillon")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, queria 413", resp.StatusCode)
	}
	if env := decodeEnvelope(t, resp); env.Error.Code != "payload_too_large" {
		t.Errorf("code = %q, queria payload_too_large", env.Error.Code)
	}
}

// O autocompletar do celular costuma acrescentar um espaço à
// direita do e-mail. citext cobre a caixa, não o espaço.
func TestLoginToleratesSurroundingWhitespaceInTheEmail(t *testing.T) {
	a := newAPI(t)
	c := clientWithJar(t)

	resp := login(t, a, c, "  "+testEmail+"  ", testPass)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("login com espaços em volta do e-mail devolveu %d, queria 200", resp.StatusCode)
	}
}
