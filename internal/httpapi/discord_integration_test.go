package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/discordapi"
	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/httpapi"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

const (
	// baseDoDiscord é o PUBLIC_BASE_URL dos testes com a vinculação ligada:
	// https, para o cookie de ponte sair Secure.
	baseDoDiscord        = "https://stillon.test"
	caminhoDoCallback    = "/api/v1/oauth/discord/callback"
	cookieDePonte        = "stillon_discord_oauth"
	identidadeDoProvedor = "500000000000000001"
)

// provedorFalso é o Discord da troca do code. Guarda os codes recebidos, para
// o teste provar que o canário chegou até ele, e devolve a identidade ou o
// erro configurado.
type provedorFalso struct {
	mu    sync.Mutex
	codes []string
	erro  error
}

func (p *provedorFalso) IdentityFromCode(_ context.Context, code, _, _ string) (discordapi.Identity, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.codes = append(p.codes, code)
	if p.erro != nil {
		return discordapi.Identity{}, p.erro
	}
	return discordapi.Identity{ID: identidadeDoProvedor, DisplayName: "Fulano"}, nil
}

func (p *provedorFalso) Member(context.Context, string, string) (discordapi.Member, error) {
	return discordapi.Member{}, &discordapi.Failure{Kind: discordapi.FailureServer}
}

func (p *provedorFalso) AddRole(context.Context, string, string, string) error {
	return &discordapi.Failure{Kind: discordapi.FailureServer}
}

func (p *provedorFalso) RemoveRole(context.Context, string, string, string) error {
	return &discordapi.Failure{Kind: discordapi.FailureServer}
}

func (p *provedorFalso) recebidos() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.codes)
}

// apiComDiscord é a API com a vinculação ligada sobre o banco do teste, como o
// main a monta: o redirect vem de PUBLIC_BASE_URL.
func apiComDiscord(t *testing.T) (*api, *provedorFalso) {
	t.Helper()
	prov := &provedorFalso{}
	a := montarAPI(t, func(cfg *config.Config) { cfg.PublicBaseURL = baseDoDiscord },
		func(d *httpapi.Deps, pool *pgxpool.Pool, clk *clock.Fake) {
			convite, err := discordlink.ParseInviteURL("https://discord.gg/stillon")
			if err != nil {
				t.Fatal(err)
			}
			d.Discord = discordlink.NewService(pool, discordlink.Options{
				Enabled: true, ClientID: "400000000000000001",
				GuildID: "600000000000000001", RoleID: "700000000000000001",
				RedirectURL: httpapi.DiscordRedirectURL(baseDoDiscord), InviteURL: convite,
			}, prov, clk, testIPHashKey)
		})
	return a, prov
}

// pedidoCru faz uma requisição sem seguir redirects, com os cabeçalhos dados
// e, se houver, o cookie de ponte.
func pedidoCru(t *testing.T, a *api, metodo, caminho, token string, corpo any, ajustar func(*http.Request)) *http.Response {
	t.Helper()
	var r io.Reader
	if corpo != nil {
		r = jsonBody(t, corpo)
	}
	req, err := http.NewRequest(metodo, a.srv.URL+caminho, r)
	if err != nil {
		t.Fatal(err)
	}
	if metodo != http.MethodGet {
		req.Header.Set("X-Requested-With", "stillon")
	}
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if ajustar != nil {
		ajustar(req)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func corpoDe(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cookieDe(resp *http.Response, nome string) *http.Cookie {
	for _, ck := range resp.Cookies() {
		if ck.Name == nome {
			return ck
		}
	}
	return nil
}

// inicio é o que o authorize devolve: a URL de autorização, o state dela e o
// verifier do cookie.
type inicio struct {
	url, state, verifier string
}

func autorizar(t *testing.T, a *api, token string) inicio {
	t.Helper()
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, nil, nil)
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: %d %s", resp.StatusCode, corpo)
	}
	var dto struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	if err := json.Unmarshal([]byte(corpo), &dto); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dto.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	ck := cookieDe(resp, cookieDePonte)
	if ck == nil {
		t.Fatal("authorize sem o cookie de ponte")
	}
	return inicio{url: dto.AuthorizationURL, state: u.Query().Get("state"), verifier: ck.Value}
}

func callback(t *testing.T, a *api, query url.Values, verifier string) *http.Response {
	t.Helper()
	return pedidoCru(t, a, http.MethodGet, caminhoDoCallback+"?"+query.Encode(), "", nil, func(r *http.Request) {
		if verifier != "" {
			r.AddCookie(&http.Cookie{Name: cookieDePonte, Value: verifier})
		}
	})
}

func tentativasDe(t *testing.T, u uuid.UUID) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM discord_oauth_attempts WHERE user_id = $1`, u).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// exigirRetornoFixo: 303 para /settings exato, sem query, e o cookie de ponte
// apagado com o mesmo Path em que nasceu.
func exigirRetornoFixo(t *testing.T, resp *http.Response) {
	t.Helper()
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("status %d, queria 303", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/settings" {
		t.Errorf("Location = %q, queria /settings exato", got)
	}
	ck := cookieDe(resp, cookieDePonte)
	switch {
	case ck == nil:
		t.Error("o callback não apagou o cookie de ponte")
	case ck.MaxAge >= 0 || ck.Value != "":
		t.Errorf("cookie de ponte não apagado: Max-Age %d, valor %q", ck.MaxAge, ck.Value)
	case ck.Path != caminhoDoCallback:
		t.Errorf("cookie apagado no Path %q, queria %q", ck.Path, caminhoDoCallback)
	}
}

// Conta do cadastro público sem e-mail confirmado: 403 antes de qualquer
// tentativa. O check só reconfere um vínculo que já existe.
func TestContaNaoConfirmadaNaoIniciaVinculo(t *testing.T) {
	a, _ := apiComDiscord(t)
	token := tokenDe(t, a, a.userID)
	if _, err := a.pool.Exec(context.Background(),
		`UPDATE users SET email_verified_at = NULL WHERE id = $1`, a.userID); err != nil {
		t.Fatal(err)
	}
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, nil, nil)
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusForbidden || codigoDoCorpoBruto(t, corpo) != "email_not_verified" {
		t.Errorf("authorize de conta não confirmada: %d %s, queria 403 email_not_verified", resp.StatusCode, corpo)
	}
	if ck := cookieDe(resp, cookieDePonte); ck != nil {
		t.Errorf("o 403 gravou o cookie de ponte: %v", ck)
	}
	if n := tentativasDe(t, a.userID); n != 0 {
		t.Errorf("%d tentativas gravadas, queria 0", n)
	}
	if _, ok := postsQueNaoCriam["POST /api/v1/me/discord/check"]; !ok {
		t.Error("o check não está em postsQueNaoCriam")
	}
}

// Início e check dividem um balde por conta: 3 de rajada, somando os dois
// caminhos. A função desligada responde 503 dentro do limite.
func TestInicioECheckDividemOBalde(t *testing.T) {
	a := newAPI(t)
	token := tokenDe(t, a, a.userID)
	caminhos := []string{"authorize", "check", "authorize", "check"}
	for i, c := range caminhos {
		resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/"+c, token, nil, nil)
		corpo := corpoDe(t, resp)
		quer := http.StatusServiceUnavailable
		if i == 3 {
			quer = http.StatusTooManyRequests
		}
		if resp.StatusCode != quer {
			t.Errorf("pedido %d (%s): %d %s, queria %d", i+1, c, resp.StatusCode, corpo, quer)
		}
	}
}

// O início devolve só a URL e o prazo; o verifier vai no cookie de ponte, com
// os atributos das Global Constraints, e é o mesmo do code_challenge.
func TestAuthorizeGravaCookieEDevolveURL(t *testing.T) {
	a, _ := apiComDiscord(t)
	token := tokenDe(t, a, a.userID)
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, nil, nil)
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: %d %s", resp.StatusCode, corpo)
	}
	var campos map[string]json.RawMessage
	if err := json.Unmarshal([]byte(corpo), &campos); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(campos)); !slices.Equal(got, []string{"authorization_url", "expires_at"}) {
		t.Errorf("chaves %v, queria [authorization_url expires_at]", got)
	}
	var dto struct {
		AuthorizationURL string    `json:"authorization_url"`
		ExpiresAt        time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(corpo), &dto); err != nil {
		t.Fatal(err)
	}
	if quer := a.clk.Now().Add(5 * time.Minute); !dto.ExpiresAt.Equal(quer) || dto.ExpiresAt.Location() != time.UTC {
		t.Errorf("expires_at = %v, queria %v em UTC", dto.ExpiresAt, quer)
	}

	ck := cookieDe(resp, cookieDePonte)
	if ck == nil {
		t.Fatal("sem o cookie de ponte")
	}
	if ck.Path != caminhoDoCallback || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.MaxAge != 300 || !ck.Secure {
		t.Errorf("cookie de ponte = Path %q, HttpOnly %v, SameSite %v, Max-Age %d, Secure %v; queria %s, true, Lax, 300, true",
			ck.Path, ck.HttpOnly, ck.SameSite, ck.MaxAge, ck.Secure, caminhoDoCallback)
	}
	if len(ck.Value) != 43 {
		t.Errorf("verifier com %d caracteres, queria 43", len(ck.Value))
	}
	if strings.Contains(corpo, ck.Value) {
		t.Error("o verifier aparece no JSON")
	}
	u, err := url.Parse(dto.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	soma := sha256.Sum256([]byte(ck.Value))
	if got := u.Query().Get("code_challenge"); got != base64.RawURLEncoding.EncodeToString(soma[:]) {
		t.Errorf("code_challenge %q não é o S256 do verifier do cookie", got)
	}
}

// O redirect_uri é o de PUBLIC_BASE_URL, nunca o Host do pedido.
func TestRedirectURIIgnoraHostAdulterado(t *testing.T) {
	a, _ := apiComDiscord(t)
	token := tokenDe(t, a, a.userID)
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, nil, func(r *http.Request) {
		r.Host = "evil.test"
		r.Header.Set("X-Forwarded-Host", "evil.test")
	})
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: %d %s", resp.StatusCode, corpo)
	}
	var dto struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	if err := json.Unmarshal([]byte(corpo), &dto); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dto.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	if got, quer := u.Query().Get("redirect_uri"), baseDoDiscord+caminhoDoCallback; got != quer {
		t.Errorf("redirect_uri = %q, queria %q", got, quer)
	}
}

// Sucesso, falha validada e função desligada: o mesmo 303 sem query. O painel
// lê o desfecho em GET /me/discord.
func TestCallbackRetornaSemQuery(t *testing.T) {
	t.Run("sucesso", func(t *testing.T) {
		a, _ := apiComDiscord(t)
		token := tokenDe(t, a, a.userID)
		ini := autorizar(t, a, token)
		exigirRetornoFixo(t, callback(t, a, url.Values{"state": {ini.state}, "code": {"code-valido"}}, ini.verifier))

		resp := pedidoCru(t, a, http.MethodGet, "/api/v1/me/discord", token, nil, nil)
		var st struct {
			State      string `json:"state"`
			LastResult string `json:"last_result"`
		}
		if err := json.Unmarshal([]byte(corpoDe(t, resp)), &st); err != nil {
			t.Fatal(err)
		}
		if st.State != "role_pending" || st.LastResult != "linked" {
			t.Errorf("depois do callback: state %q, last_result %q; queria role_pending, linked", st.State, st.LastResult)
		}
	})
	t.Run("falha validada", func(t *testing.T) {
		a, _ := apiComDiscord(t)
		token := tokenDe(t, a, a.userID)
		ini := autorizar(t, a, token)
		outro := strings.Repeat("A", 43)
		exigirRetornoFixo(t, callback(t, a, url.Values{"state": {ini.state}, "code": {"code-valido"}}, outro))
		if n := vinculosDe(t, a.userID); n != 0 {
			t.Errorf("%d vínculos com o navegador errado, queria 0", n)
		}
	})
	t.Run("função desligada", func(t *testing.T) {
		a := newAPI(t)
		exigirRetornoFixo(t, callback(t, a, url.Values{"state": {"s"}, "code": {"c"}}, "v"))
	})
}

func vinculosDe(t *testing.T, u uuid.UUID) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM discord_links WHERE user_id = $1`, u).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Nada do code, do state nem do verifier aparece no log, no corpo, nos
// cabeçalhos ou no Location. O erro do provedor também não: o cliente real
// devolve só a categoria (discordapi.Failure), e o falso faz o mesmo com o
// corpo invalid_grant que o Discord mandaria.
func TestCallbackNaoVazaCanario(t *testing.T) {
	exigirSemVazamento := func(t *testing.T, log *logCapturado, resp *http.Response, segredos ...string) {
		t.Helper()
		corpo := corpoDe(t, resp)
		var cabecalhos strings.Builder
		for nome, valores := range resp.Header {
			cabecalhos.WriteString(nome + ": " + strings.Join(valores, ", ") + "\n")
		}
		for _, s := range segredos {
			for onde, texto := range map[string]string{
				"log": log.String(), "corpo": corpo, "cabeçalhos": cabecalhos.String(), "Location": resp.Header.Get("Location"),
			} {
				if strings.Contains(texto, s) {
					t.Errorf("%q vazou em %s", s, onde)
				}
			}
		}
		for _, palavra := range []string{"discord", "token"} {
			if strings.Contains(strings.ToLower(corpo), palavra) {
				t.Errorf("o corpo do erro fala em %q: %s", palavra, corpo)
			}
		}
	}

	t.Run("sem tentativa", func(t *testing.T) {
		canario := "CANARY-" + uuid.NewString()
		log := capturarLog(t)
		a, prov := apiComDiscord(t)
		resp := callback(t, a, url.Values{"state": {canario}, "code": {canario}}, canario)
		exigirRetornoFixo(t, resp)
		exigirSemVazamento(t, log, resp, canario)
		if got := prov.recebidos(); len(got) != 0 {
			t.Errorf("sem tentativa, o code chegou ao provedor: %v", got)
		}
	})
	t.Run("tentativa válida e erro do provedor", func(t *testing.T) {
		canario := "CANARY-" + uuid.NewString()
		log := capturarLog(t)
		a, prov := apiComDiscord(t)
		// O que o discordapi.HTTPClient devolve para o 400
		// {"error":"invalid_grant","error_description":"CANARY-…"}.
		prov.erro = &discordapi.Failure{Kind: discordapi.FailureInvalidResponse}
		token := tokenDe(t, a, a.userID)
		ini := autorizar(t, a, token)
		resp := callback(t, a, url.Values{"state": {ini.state}, "code": {canario}}, ini.verifier)
		exigirRetornoFixo(t, resp)
		exigirSemVazamento(t, log, resp, canario, ini.state, ini.verifier)
		if got := prov.recebidos(); !slices.Equal(got, []string{canario}) {
			t.Errorf("o provedor recebeu %v, queria o canário", got)
		}
	})
}

// A conta que já tem vínculo, em qualquer estado, não começa outro: 409.
func TestAlreadyLinkedDa409(t *testing.T) {
	a, _ := apiComDiscord(t)
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, created_at, updated_at)
		VALUES ($1, '500000000000000009', $2, 'Fulano', '600000000000000001', '700000000000000001', 'present', now(), now())`,
		uuid.New(), a.userID); err != nil {
		t.Fatal(err)
	}
	token := tokenDe(t, a, a.userID)
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, nil, nil)
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusConflict || codigoDoCorpoBruto(t, corpo) != "discord_already_linked" {
		t.Errorf("authorize com vínculo: %d %s, queria 409 discord_already_linked", resp.StatusCode, corpo)
	}
	if ck := cookieDe(resp, cookieDePonte); ck != nil {
		t.Errorf("o 409 gravou o cookie de ponte: %v", ck)
	}
}

// Desligada, nada começa OAuth: 503 sem cookie, e o GET diz unavailable.
func TestDesligadoDa503SemOAuth(t *testing.T) {
	a := newAPI(t)
	token := tokenDe(t, a, a.userID)
	for _, rota := range []struct{ metodo, caminho string }{
		{http.MethodPost, "/api/v1/me/discord/authorize"},
		{http.MethodPost, "/api/v1/me/discord/check"},
		{http.MethodDelete, "/api/v1/me/discord"},
	} {
		esperarVagaNoBaldeDoDiscord(a)
		resp := pedidoCru(t, a, rota.metodo, rota.caminho, token, nil, nil)
		corpo := corpoDe(t, resp)
		if resp.StatusCode != http.StatusServiceUnavailable || codigoDoCorpoBruto(t, corpo) != "unavailable" {
			t.Errorf("%s %s desligada: %d %s, queria 503 unavailable", rota.metodo, rota.caminho, resp.StatusCode, corpo)
		}
		if ck := cookieDe(resp, cookieDePonte); ck != nil {
			t.Errorf("%s %s desligada gravou o cookie de ponte", rota.metodo, rota.caminho)
		}
	}
	resp := pedidoCru(t, a, http.MethodGet, "/api/v1/me/discord", token, nil, nil)
	corpo := strings.TrimSpace(corpoDe(t, resp))
	quer := `{"enabled":false,"state":"unavailable","display_name":"","last_result":"","confirmed_at":null,"retry_at":null,"invite_url":""}`
	if resp.StatusCode != http.StatusOK || corpo != quer {
		t.Errorf("GET desligada: %d %s, queria 200 %s", resp.StatusCode, corpo, quer)
	}
}

// esperarVagaNoBaldeDoDiscord devolve uma ficha ao balde de início e check
// (uma a cada 10 s).
func esperarVagaNoBaldeDoDiscord(a *api) { a.clk.Advance(10 * time.Second) }

// O corpo não escolhe a conta: um user_id de outra pessoa é ignorado, e a
// tentativa é do principal do token. O check fica para a Task 6, que o
// implementa.
func TestCorpoIgnoradoNaoMudaOPrincipal(t *testing.T) {
	a, _ := apiComDiscord(t)
	b := outroUsuario(t, a)
	token := tokenDe(t, a, a.userID)
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/authorize", token, map[string]string{"user_id": b.String()}, nil)
	if corpo := corpoDe(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: %d %s", resp.StatusCode, corpo)
	}
	if n := tentativasDe(t, a.userID); n != 1 {
		t.Errorf("%d tentativas do principal, queria 1", n)
	}
	if n := tentativasDe(t, b); n != 0 {
		t.Errorf("%d tentativas da conta do corpo, queria 0", n)
	}
}

// O ServeMux casa o HEAD no padrão GET do callback. Um HEAD com a prova
// válida (um pré-carregador, por exemplo) não pode consumir a tentativa: sai
// 405, e o GET seguinte ainda vincula.
func TestCallbackRecusaHEADSemConsumirATentativa(t *testing.T) {
	a, _ := apiComDiscord(t)
	token := tokenDe(t, a, a.userID)
	ini := autorizar(t, a, token)
	q := url.Values{"state": {ini.state}, "code": {"code-valido"}}
	resp := pedidoCru(t, a, http.MethodHead, caminhoDoCallback+"?"+q.Encode(), "", nil, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: cookieDePonte, Value: ini.verifier})
	})
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("HEAD no callback: %d, queria 405", resp.StatusCode)
	}
	exigirRetornoFixo(t, callback(t, a, q, ini.verifier))
	if n := vinculosDe(t, a.userID); n != 1 {
		t.Errorf("%d vínculos depois do HEAD e do GET, queria 1", n)
	}
}
