package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// Depois do 7.3, nenhuma das 30 rotas antigas de recurso existe: qualquer uma
// delas, mesmo com sessão viva, cai no fallback da API com 404 not_found (D2 = A).
// Sabotagem: deixar GET /api/v1/heartbeats registrada em routes.go.
func TestLegacyResourceRoutesAreGone(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	id := uuid.NewString()
	incidente := uuid.NewString()

	antigas := []struct {
		metodo, caminho string
		corpo           any
	}{
		// Alvos (7)
		{http.MethodGet, "/api/v1/targets", nil},
		{http.MethodPost, "/api/v1/targets", alvoValido},
		{http.MethodGet, "/api/v1/targets/summary", nil},
		{http.MethodGet, "/api/v1/targets/" + id, nil},
		{http.MethodPatch, "/api/v1/targets/" + id, map[string]string{"name": "x"}},
		{http.MethodDelete, "/api/v1/targets/" + id, nil},
		{http.MethodGet, "/api/v1/targets/" + id + "/checks", nil},
		// Incidentes (2)
		{http.MethodGet, "/api/v1/incidents", nil},
		{http.MethodPost, "/api/v1/incidents/" + incidente + "/ack", nil},
		// Heartbeats (13)
		{http.MethodGet, "/api/v1/heartbeats", nil},
		{http.MethodPost, "/api/v1/heartbeats", map[string]any{"name": "hb"}},
		{http.MethodGet, "/api/v1/heartbeats/cron-preview?expr=0+3+*+*+*&timezone=UTC", nil},
		{http.MethodGet, "/api/v1/heartbeats/" + id, nil},
		{http.MethodPatch, "/api/v1/heartbeats/" + id, map[string]string{"name": "x"}},
		{http.MethodDelete, "/api/v1/heartbeats/" + id, nil},
		{http.MethodPost, "/api/v1/heartbeats/" + id + "/token/rotate", nil},
		{http.MethodPost, "/api/v1/heartbeats/" + id + "/clone", nil},
		{http.MethodPost, "/api/v1/heartbeats/" + id + "/ping-now", nil},
		{http.MethodGet, "/api/v1/heartbeats/" + id + "/events", nil},
		{http.MethodPost, "/api/v1/heartbeats/" + id + "/events/clear", nil},
		{http.MethodGet, "/api/v1/heartbeats/" + id + "/incidents", nil},
		{http.MethodPost, "/api/v1/heartbeats/" + id + "/incidents/" + incidente + "/ack", nil},
		// Canais (5)
		{http.MethodGet, "/api/v1/channels", nil},
		{http.MethodPost, "/api/v1/channels", map[string]string{"kind": "email", "email": "x@exemplo.com"}},
		{http.MethodDelete, "/api/v1/channels/" + id, nil},
		{http.MethodPatch, "/api/v1/channels/" + id, map[string]bool{"enabled": false}},
		{http.MethodPost, "/api/v1/channels/" + id + "/verify/resend", nil},
		// Páginas de status (3)
		{http.MethodGet, "/api/v1/status-pages", nil},
		{http.MethodPost, "/api/v1/status-pages", map[string]string{"slug": "p", "title": "P"}},
		{http.MethodPatch, "/api/v1/status-pages/" + id, map[string]bool{"published": true}},
	}
	if len(antigas) != 30 {
		t.Fatalf("esperava 30 rotas antigas, tem %d", len(antigas))
	}

	for _, r := range antigas {
		t.Run(r.metodo+" "+r.caminho, func(t *testing.T) {
			a.clk.Advance(2 * time.Second)
			resp := chamar(t, a, r.metodo, r.caminho, tok, r.corpo)
			if resp.StatusCode != http.StatusNotFound {
				resp.Body.Close()
				t.Fatalf("status = %d, queria 404", resp.StatusCode)
			}
			var env envelope
			lerCorpo(t, resp, &env)
			if env.Error.Code != "not_found" || env.TraceID == "" {
				t.Errorf("envelope = %+v, queria not_found com trace_id", env)
			}
		})
	}
}

// Quem não tem nenhum projeto chama GET /api/v1/targets com sessão viva: além
// de 404 not_found, a chamada não pode criar o Projeto padrão às escondidas.
// Sabotagem: manter ProjetoPadrao nessa rota.
func TestLegacyRouteDoesNotCreateDefaultProject(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)

	var antes int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM projects WHERE titular_id = $1`, a.userID).Scan(&antes); err != nil {
		t.Fatal(err)
	}
	if antes != 0 {
		t.Fatalf("usuário de newAPI já começou com %d projeto(s)", antes)
	}

	resp := chamar(t, a, http.MethodGet, "/api/v1/targets", tok, nil)
	if resp.StatusCode != http.StatusNotFound {
		resp.Body.Close()
		t.Fatalf("GET /api/v1/targets deu %d, queria 404", resp.StatusCode)
	}
	var env envelope
	lerCorpo(t, resp, &env)
	if env.Error.Code != "not_found" {
		t.Errorf("code = %q, queria not_found", env.Error.Code)
	}

	var depois int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM projects WHERE titular_id = $1`, a.userID).Scan(&depois); err != nil {
		t.Fatal(err)
	}
	if depois != 0 {
		t.Errorf("chamada à rota antiga criou %d projeto(s), queria 0", depois)
	}
}
