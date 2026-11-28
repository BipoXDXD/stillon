package discordapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BipoXDXD/stillon/internal/crypto"
)

// Valores sintéticos: nenhum segredo real passa pelos testes.
const (
	idCliente      = "123456789012345678"
	segredoCliente = "segredo-do-cliente-sintetico"
	tokenBot       = "token-do-bot-sintetico"
	tokenAcesso    = "token-de-acesso-sintetico"
	guildID        = "223456789012345678"
	usuarioID      = "323456789012345678"
	cargoID        = "423456789012345678"
	codigoOAuth    = "codigo-oauth-sintetico"
	verifierOAuth  = "verifier-sintetico-com-43-caracteres-abcdef"
	redirectOAuth  = "https://stillon.example/api/v1/oauth/discord/callback"
	caminhoToken   = "/api/v10/oauth2/token"
	caminhoEu      = "/api/v10/users/@me"
	caminhoMembro  = "/api/v10/guilds/" + guildID + "/members/" + usuarioID
	caminhoCargo   = caminhoMembro + "/roles/" + cargoID
)

// servidor é o Discord falso. Toda requisição com query string reprova o
// teste: segredo, code e token só podem ir no corpo ou no cabeçalho.
func servidor(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("query string na URL: %q", r.URL.RawQuery)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func clientePara(srv *httptest.Server) *HTTPClient {
	return newClient(idCliente, crypto.Secret(segredoCliente), crypto.Secret(tokenBot), srv.URL, srv.Client())
}

// exigirBot recusa (401) o que não vier com o token do bot. Um bearer de
// usuário numa operação de bot é exatamente o erro que ele pega.
func exigirBot(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bot "+tokenBot {
		t.Errorf("Authorization = %q, queria o token do bot", got)
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func responderJSON(w http.ResponseWriter, status int, corpo string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(corpo))
}

func tipoDaFalha(t *testing.T, err error) FailureKind {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("erro %v (%T) não é *Failure", err, err)
	}
	return f.Kind
}

// handlerOAuth atende a troca e o /users/@me, conferindo cada um.
func handlerOAuth(t *testing.T, eu string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case caminhoToken:
			if r.Method != http.MethodPost {
				t.Errorf("troca com %s", r.Method)
			}
			if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
				t.Errorf("Content-Type da troca = %q", ct)
			}
			id, segredo, ok := r.BasicAuth()
			if !ok || id != idCliente || segredo != segredoCliente {
				t.Errorf("Basic da troca = %q/%q (ok=%v)", id, segredo, ok)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("form da troca: %v", err)
			}
			if r.PostForm.Get("client_secret") != "" {
				t.Errorf("client_secret no corpo além do Basic")
			}
			if r.PostForm.Get("code_verifier") == "" {
				responderJSON(w, http.StatusBadRequest, `{"error":"invalid_grant"}`)
				return
			}
			responderJSON(w, http.StatusOK, `{"access_token":"`+tokenAcesso+`","token_type":"Bearer","expires_in":604800,"refresh_token":"refresh-sintetico","scope":"identify"}`)
		case caminhoEu:
			if r.Method != http.MethodGet {
				t.Errorf("identidade com %s", r.Method)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+tokenAcesso {
				t.Errorf("Authorization do /users/@me = %q", got)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			responderJSON(w, http.StatusOK, eu)
		default:
			t.Errorf("caminho inesperado %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestTrocaEnviaOVerifierDaTentativa(t *testing.T) {
	desafioEsperado := desafioS256(verifierOAuth)
	var recebido atomic.Value
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == caminhoToken {
			if err := r.ParseForm(); err != nil {
				t.Fatalf("form: %v", err)
			}
			form := r.PostForm
			for chave, queria := range map[string]string{
				"grant_type":   "authorization_code",
				"code":         codigoOAuth,
				"redirect_uri": redirectOAuth,
			} {
				if got := form.Get(chave); got != queria {
					t.Errorf("%s = %q, queria %q", chave, got, queria)
				}
			}
			recebido.Store(form.Get("code_verifier"))
		}
		handlerOAuth(t, `{"id":"`+usuarioID+`","username":"fulano","global_name":"Fulano"}`)(w, r)
	})

	if _, err := clientePara(srv).IdentityFromCode(context.Background(), codigoOAuth, verifierOAuth, redirectOAuth); err != nil {
		t.Fatalf("IdentityFromCode: %v", err)
	}
	v, _ := recebido.Load().(string)
	if got := desafioS256(v); got != desafioEsperado {
		t.Errorf("S256 do verifier recebido (%q) = %q, queria o challenge %q", v, got, desafioEsperado)
	}
}

func desafioS256(verifier string) string {
	soma := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(soma[:])
}

func TestIdentidadeDescartaTokens(t *testing.T) {
	t.Run("ID canônico", func(t *testing.T) {
		srv := servidor(t, handlerOAuth(t, `{"id":"`+usuarioID+`","username":"fulano","global_name":"Fulano"}`))
		id, err := clientePara(srv).IdentityFromCode(context.Background(), codigoOAuth, verifierOAuth, redirectOAuth)
		if err != nil {
			t.Fatalf("IdentityFromCode: %v", err)
		}
		if id != (Identity{ID: usuarioID, DisplayName: "Fulano"}) {
			t.Errorf("Identity = %+v", id)
		}
	})
	for nome, idJSON := range map[string]string{
		"número JSON":     usuarioID,
		"zero à esquerda": `"023456789012345678"`,
		"curto":           `"1234"`,
		"longo":           `"123456789012345678901"`,
		"letras":          `"32345678901234567a"`,
		"vazio":           `""`,
		"nulo":            `null`,
	} {
		t.Run(nome, func(t *testing.T) {
			srv := servidor(t, handlerOAuth(t, `{"id":`+idJSON+`,"username":"fulano"}`))
			_, err := clientePara(srv).IdentityFromCode(context.Background(), codigoOAuth, verifierOAuth, redirectOAuth)
			if k := tipoDaFalha(t, err); k != FailureInvalidResponse {
				t.Errorf("FailureKind = %q, queria %q", k, FailureInvalidResponse)
			}
		})
	}
}

func TestNomeDeExibicaoHostilENormalizado(t *testing.T) {
	longo := strings.Repeat("é", 150)
	casos := []struct {
		nome, globalName, queria string
	}{
		{"controles removidos", `"Ful\u0000ano\u0007\n\u009b"`, "Fulano"},
		{"truncado em 100 caracteres", `"` + longo + `"`, strings.Repeat("é", 100)},
		{"vazio usa o username", `""`, "fulano"},
		{"nulo usa o username", `null`, "fulano"},
		{"só controles usa o username", `"\u0001\u0002"`, "fulano"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			srv := servidor(t, handlerOAuth(t, `{"id":"`+usuarioID+`","username":"fulano","global_name":`+c.globalName+`}`))
			id, err := clientePara(srv).IdentityFromCode(context.Background(), codigoOAuth, verifierOAuth, redirectOAuth)
			if err != nil {
				t.Fatalf("IdentityFromCode: %v", err)
			}
			if id.DisplayName != c.queria {
				t.Errorf("DisplayName = %q, queria %q", id.DisplayName, c.queria)
			}
			if n := utf8.RuneCountInString(id.DisplayName); n > 100 {
				t.Errorf("DisplayName com %d caracteres", n)
			}
			if strings.IndexFunc(id.DisplayName, unicode.IsControl) >= 0 {
				t.Errorf("DisplayName com caractere de controle: %q", id.DisplayName)
			}
		})
	}
}

func TestCargoUnicoSemSubstituirArray(t *testing.T) {
	var (
		mu       sync.Mutex
		chamadas []string
	)
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		chamadas = append(chamadas, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Method == http.MethodPatch {
			t.Errorf("PATCH do membro: substituiria o array de cargos")
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "DiscordBot (") {
			t.Errorf("User-Agent = %q, o Discord exige DiscordBot (url, versão)", ua)
		}
		if !exigirBot(t, w, r) {
			return
		}
		if r.URL.Path != caminhoCargo || (r.Method != http.MethodPut && r.Method != http.MethodDelete) {
			t.Errorf("chamada inesperada: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	c := clientePara(srv)
	if err := c.AddRole(context.Background(), guildID, usuarioID, cargoID); err != nil {
		t.Fatalf("AddRole: %v", err)
	}
	if err := c.RemoveRole(context.Background(), guildID, usuarioID, cargoID); err != nil {
		t.Fatalf("RemoveRole: %v", err)
	}
	queria := []string{"PUT " + caminhoCargo, "DELETE " + caminhoCargo}
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(chamadas) != fmt.Sprint(queria) {
		t.Errorf("chamadas = %v, queria %v", chamadas, queria)
	}
}

func TestMembroPresenteDevolveCargosEPending(t *testing.T) {
	srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
		if !exigirBot(t, w, r) {
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != caminhoMembro {
			t.Errorf("chamada inesperada: %s %s", r.Method, r.URL.Path)
		}
		responderJSON(w, http.StatusOK, `{"user":{"id":"`+usuarioID+`"},"roles":["`+cargoID+`"],"pending":true}`)
	})
	m, err := clientePara(srv).Member(context.Background(), guildID, usuarioID)
	if err != nil {
		t.Fatalf("Member: %v", err)
	}
	if !m.Exists || !m.Pending || len(m.Roles) != 1 || m.Roles[0] != cargoID {
		t.Errorf("Member = %+v", m)
	}
}

func Test404DistinguidoPeloCodigo(t *testing.T) {
	type chamada func(c *HTTPClient) (Member, error)
	endpoints := map[string]chamada{
		"membro": func(c *HTTPClient) (Member, error) {
			return c.Member(context.Background(), guildID, usuarioID)
		},
		"PUT": func(c *HTTPClient) (Member, error) {
			return Member{}, c.AddRole(context.Background(), guildID, usuarioID, cargoID)
		},
		"DELETE": func(c *HTTPClient) (Member, error) {
			return Member{}, c.RemoveRole(context.Background(), guildID, usuarioID, cargoID)
		},
	}
	corpos := map[string]string{
		"10007":      `{"message":"Unknown Member","code":10007}`,
		"10004":      `{"message":"Unknown Guild","code":10004}`,
		"10011":      `{"message":"Unknown Role","code":10011}`,
		"outro":      `{"message":"Unknown User","code":10013}`,
		"sem JSON":   `<html>404</html>`,
		"sem código": `{"message":"404: Not Found"}`,
	}
	for nomeEndpoint, chamar := range endpoints {
		for nomeCorpo, corpo := range corpos {
			t.Run(nomeEndpoint+"/"+nomeCorpo, func(t *testing.T) {
				srv := servidor(t, func(w http.ResponseWriter, r *http.Request) {
					if !exigirBot(t, w, r) {
						return
					}
					responderJSON(w, http.StatusNotFound, corpo)
				})
				m, err := chamar(clientePara(srv))
				switch {
				case nomeCorpo == "10007" && nomeEndpoint == "membro":
					if err != nil || m.Exists {
						t.Errorf("Member = %+v, err = %v; queria membro ausente sem erro", m, err)
					}
				case nomeCorpo == "10007":
					if k := tipoDaFalha(t, err); k != FailureNotFound {
						t.Errorf("FailureKind = %q, queria %q", k, FailureNotFound)
					}
				case nomeCorpo == "10004" || nomeCorpo == "10011":
					if k := tipoDaFalha(t, err); k != FailureConfig {
						t.Errorf("FailureKind = %q, queria %q", k, FailureConfig)
					}
				default:
					if k := tipoDaFalha(t, err); k != FailureInvalidResponse {
						t.Errorf("FailureKind = %q, queria %q", k, FailureInvalidResponse)
					}
				}
			})
		}
	}
}

// marcadorDoCorpo aparece no corpo de toda resposta de erro: se surgir no
// Error(), o corpo vazou.
const marcadorDoCorpo = "MARCADOR-DO-CORPO-DA-RESPOSTA"

func TestFalhasCategorizadas(t *testing.T) {
	casos := []struct {
		nome    string
		handler func(w http.ResponseWriter, r *http.Request)
		prazo   time.Duration
		queria  FailureKind
	}{
		{"401", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusUnauthorized, `{"message":"`+marcadorDoCorpo+`","code":0}`)
		}, 0, FailureUnauthorized},
		{"403", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusForbidden, `{"message":"`+marcadorDoCorpo+`","code":50013}`)
		}, 0, FailureForbidden},
		{"500", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusInternalServerError, marcadorDoCorpo)
		}, 0, FailureServer},
		{"503", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusServiceUnavailable, marcadorDoCorpo)
		}, 0, FailureServer},
		{"400", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusBadRequest, `{"message":"`+marcadorDoCorpo+`"}`)
		}, 0, FailureInvalidResponse},
		{"JSON inválido", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusOK, `{"roles": [`+marcadorDoCorpo)
		}, 0, FailureInvalidResponse},
		{"corpo acima de 64 KiB", func(w http.ResponseWriter, _ *http.Request) {
			responderJSON(w, http.StatusOK, `{"roles":["`+strings.Repeat("1", 70<<10)+`"],"pending":false}`)
		}, 0, FailureInvalidResponse},
		{"timeout depois do efeito", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(time.Second):
			case <-r.Context().Done():
			}
		}, 100 * time.Millisecond, FailureTimeout},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/desvio" {
				t.Errorf("o cliente seguiu o redirect")
				return
			}
			http.Redirect(w, r, "/desvio", http.StatusTemporaryRedirect)
		}, 0, FailureInvalidResponse},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			srv := servidor(t, c.handler)
			hc := srv.Client()
			hc.Timeout = c.prazo
			cli := newClient(idCliente, crypto.Secret(segredoCliente), crypto.Secret(tokenBot), srv.URL, hc)

			// Uma chamada de bot e a troca de OAuth: o erro de nenhuma das
			// duas pode carregar corpo, segredo, code, verifier, URL ou header.
			_, errMembro := cli.Member(context.Background(), guildID, usuarioID)
			_, errTroca := cli.IdentityFromCode(context.Background(), codigoOAuth, verifierOAuth, redirectOAuth)
			for nome, err := range map[string]error{"Member": errMembro, "IdentityFromCode": errTroca} {
				if k := tipoDaFalha(t, err); k != c.queria {
					t.Errorf("%s: FailureKind = %q, queria %q", nome, k, c.queria)
				}
				if got, queria := err.Error(), "discord: "+string(c.queria); got != queria {
					t.Errorf("%s: Error() = %q, queria %q", nome, got, queria)
				}
				for _, proibido := range []string{marcadorDoCorpo, tokenBot, segredoCliente, codigoOAuth, verifierOAuth, srv.URL, "127.0.0.1", "Authorization"} {
					if strings.Contains(err.Error(), proibido) {
						t.Errorf("%s: Error() vaza %q: %q", nome, proibido, err.Error())
					}
				}
			}
		})
	}
}

func retryAfterDe(t *testing.T, cabecalho, corpo string) time.Duration {
	t.Helper()
	srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) {
		if cabecalho != "" {
			w.Header().Set("Retry-After", cabecalho)
		}
		responderJSON(w, http.StatusTooManyRequests, corpo)
	})
	_, err := clientePara(srv).Member(context.Background(), guildID, usuarioID)
	var f *Failure
	if !errors.As(err, &f) || f.Kind != FailureRateLimited {
		t.Fatalf("erro = %v, queria %q", err, FailureRateLimited)
	}
	return f.RetryAfter
}

func TestRetryAfterUsaOMaiorEArredondaParaCima(t *testing.T) {
	casos := []struct {
		nome, cabecalho, corpo string
		queria                 time.Duration
	}{
		{"corpo fracionário, cabeçalho ausente", "", `{"message":"You are being rate limited.","retry_after":1.234,"global":false}`, 2 * time.Second},
		{"cabeçalho maior que o corpo", "5", `{"retry_after":1.2}`, 5 * time.Second},
		{"corpo maior que o cabeçalho", "1", `{"retry_after":1.5}`, 2 * time.Second},
		{"os dois ausentes", "", `{"message":"sem prazo"}`, 0},
		{"corpo sem JSON, cabeçalho presente", "3", `<html>429</html>`, 3 * time.Second},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if got := retryAfterDe(t, c.cabecalho, c.corpo); got != c.queria {
				t.Errorf("RetryAfter = %v, queria %v", got, c.queria)
			}
		})
	}
}

func TestRetryAfterAbsurdoFicaNoTeto(t *testing.T) {
	for nome, c := range map[string][2]string{
		"no corpo":     {"", `{"retry_after":1000000000}`},
		"no cabeçalho": {"1000000000", `{}`},
	} {
		t.Run(nome, func(t *testing.T) {
			if got := retryAfterDe(t, c[0], c[1]); got != 24*time.Hour {
				t.Errorf("RetryAfter = %v, queria 24h", got)
			}
		})
	}
}

func TestIDForaDoFormatoNaoSaiDoProcesso(t *testing.T) {
	var chamadas atomic.Int32
	srv := servidor(t, func(w http.ResponseWriter, _ *http.Request) {
		chamadas.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	c := clientePara(srv)
	for nome, err := range map[string]error{
		"guild":   c.AddRole(context.Background(), "../../users/@me", usuarioID, cargoID),
		"usuário": c.RemoveRole(context.Background(), guildID, "0", cargoID),
		"cargo":   c.AddRole(context.Background(), guildID, usuarioID, cargoID+"/x"),
	} {
		if k := tipoDaFalha(t, err); k != FailureConfig {
			t.Errorf("%s: FailureKind = %q, queria %q", nome, k, FailureConfig)
		}
	}
	if _, err := c.Member(context.Background(), guildID, "abc"); tipoDaFalha(t, err) != FailureConfig {
		t.Errorf("Member com ID inválido: %v", err)
	}
	if n := chamadas.Load(); n != 0 {
		t.Errorf("%d chamadas chegaram ao Discord com ID fora do formato", n)
	}
}
