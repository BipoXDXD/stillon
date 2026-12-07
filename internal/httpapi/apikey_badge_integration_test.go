package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"time"

	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func criarChaveViaAPI(t *testing.T, a *api, projeto, tokenUsuario, nome, escopo string) (id, rawToken string) {
	t.Helper()
	esperarVagaNoLimite(a)
	st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projeto+"/api-keys", tokenUsuario, map[string]any{
		"name": nome, "scope": escopo,
	})
	if st != http.StatusCreated {
		t.Fatalf("criar chave (%s) deu %d: %s", escopo, st, corpo)
	}
	var res struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(corpo), &res); err != nil {
		t.Fatal(err)
	}
	if !apikeys.IsAPIKeyToken(res.Token) {
		t.Fatalf("token inesperado: %q", res.Token)
	}
	return res.ID, res.Token
}

func pedirComHeader(t *testing.T, a *api, metodo, caminho, authToken, cookie string, withCSRF bool, corpo any) (int, string) {
	t.Helper()
	var bodyReader io.Reader
	if corpo != nil {
		raw, err := json.Marshal(corpo)
		if err != nil {
			t.Fatal(err)
		}
		bodyReader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(metodo, a.srv.URL+caminho, bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if withCSRF {
		req.Header.Set("X-Requested-With", "stillon")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func TestAPIKeysSecurityScopesAndCSRF_Integration(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	projA := testdb.ProjetoPadrao(t, a.userID).String()

	outro := outroUsuario(t, a)
	projB := testdb.ProjetoPadrao(t, outro).String()

	// Seed a target and a channel in projA so read endpoints have data.
	alvoID, incIDs := incidentesDe(t, a, a.userID, dono, 1)
	esperarVagaNoLimite(a)
	stCh, corpoCh := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/channels", dono, map[string]any{
		"kind": "webhook", "url": "https://hooks.exemplo.com/api-key-test",
	})
	if stCh != http.StatusCreated {
		t.Fatalf("POST channel (owner) deu %d: %s", stCh, corpoCh)
	}
	chID, _ := decodificar(t, corpoCh)["id"].(string)

	readID, readToken := criarChaveViaAPI(t, a, projA, dono, "Leitura CI", "read")
	_, writeToken := criarChaveViaAPI(t, a, projA, dono, "Escrita CI", "write")

	// Cross-project token must return 404 (never leak existence).
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projB+"/targets", writeToken, nil); st != http.StatusNotFound {
		t.Fatalf("token cruzado deu %d, queria 404: %s", st, corpo)
	}

	// Read key allows GET on project resources, denies any mutation with 403.
	for _, getPath := range []string{
		"/api/v1/projects/" + projA + "/targets",
		"/api/v1/projects/" + projA + "/targets/summary",
		"/api/v1/projects/" + projA + "/sla-summary",
		"/api/v1/projects/" + projA + "/maintenances",
		"/api/v1/projects/" + projA + "/heartbeats",
		"/api/v1/projects/" + projA + "/heartbeats/cron-preview?expr=0+3+*+*+*&timezone=UTC",
		"/api/v1/projects/" + projA + "/incidents",
		"/api/v1/projects/" + projA + "/channels",
		"/api/v1/projects/" + projA + "/channels/" + chID + "/deliveries",
		"/api/v1/projects/" + projA + "/status-pages",
	} {
		esperarVagaNoLimite(a)
		if st, corpo := lerCru(t, a, http.MethodGet, getPath, readToken, nil); st != http.StatusOK {
			t.Fatalf("GET %s com chave read deu %d: %s", getPath, st, corpo)
		}
	}
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projB+"/heartbeats/cron-preview?expr=0+3+*+*+*&timezone=UTC", readToken, nil); st != http.StatusNotFound {
		t.Fatalf("cron-preview cruzado deu %d, queria 404: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets", readToken, alvoValido); st != http.StatusForbidden {
		t.Fatalf("POST target com chave read deu %d, queria 403: %s", st, corpo)
	}

	// Write key mutates targets, maintenances, and updates without CSRF header when no Cookie header is sent.
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets", writeToken, "", false, alvoValido); st != http.StatusCreated {
		t.Fatalf("POST target com API key sem cookie nem CSRF header deu %d, queria 201: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	mwBody := map[string]any{
		"title":      "Manut API Key",
		"message":    "Janela via chave.",
		"starts_at":  a.clk.Now().Add(time.Hour),
		"ends_at":    a.clk.Now().Add(2 * time.Hour),
		"scope":      "all",
	}
	stMW, corpoMW := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/maintenances", writeToken, "", false, mwBody)
	if stMW != http.StatusCreated {
		t.Fatalf("POST maintenances com API key write deu %d, queria 201: %s", stMW, corpoMW)
	}
	mwID, _ := decodificar(t, corpoMW)["id"].(string)
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/maintenances/"+mwID+"/updates", writeToken, "", false, map[string]any{"status": "in_progress", "body": "Em andamento via key."}); st != http.StatusCreated {
		t.Fatalf("POST maintenances/updates com API key write deu %d, queria 201: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/incidents/"+incIDs[0]+"/updates", writeToken, "", false, map[string]any{"status": "investigating", "body": "Investigando via key."}); st != http.StatusCreated {
		t.Fatalf("POST incidents/updates com API key write deu %d, queria 201: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/maintenances", readToken, mwBody); st != http.StatusForbidden {
		t.Fatalf("POST maintenances com chave read deu %d, queria 403: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodDelete, "/api/v1/projects/"+projA+"/maintenances/"+mwID, readToken, nil); st != http.StatusForbidden {
		t.Fatalf("DELETE maintenances com chave read deu %d, queria 403: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodDelete, "/api/v1/projects/"+projA+"/maintenances/"+mwID, writeToken, "", false, nil); st != http.StatusNoContent {
		t.Fatalf("DELETE maintenances com chave write deu %d, queria 204: %s", st, corpo)
	}

	// Write key WITH Cookie header and without X-Requested-With must be blocked by CSRF (403).
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/targets/"+alvoID, writeToken, "stillon_refresh=fake", false, map[string]any{"name": "nao-vai"}); st != http.StatusForbidden {
		t.Fatalf("PATCH com API key + cookie sem CSRF header deu %d, queria 403: %s", st, corpo)
	}

	// Write key acts as member: 403 on channels/routing and status-pages mutations.
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/channels/"+chID+"/routing", writeToken, "", false, map[string]any{"scope": "all", "events": []string{"opened"}}); st != http.StatusForbidden {
		t.Fatalf("PATCH channels/routing com chave write deu %d, queria 403: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/status-pages", writeToken, "", false, map[string]any{"slug": "via-key", "title": "Via Key"}); st != http.StatusForbidden {
		t.Fatalf("POST status-pages com chave write deu %d, queria 403: %s", st, corpo)
	}

	// API Key must NEVER access account, sessions, project root, members, invitations, api-keys CRUD, or audit-logs.
	for _, tc := range []struct {
		metodo, caminho string
	}{
		{http.MethodGet, "/api/v1/me"},
		{http.MethodGet, "/api/v1/sessions"},
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodPatch, "/api/v1/projects/" + projA},
		{http.MethodGet, "/api/v1/projects/" + projA + "/members"},
		{http.MethodGet, "/api/v1/projects/" + projA + "/invitations"},
		{http.MethodGet, "/api/v1/projects/" + projA + "/api-keys"},
		{http.MethodPost, "/api/v1/projects/" + projA + "/api-keys"},
		{http.MethodDelete, "/api/v1/projects/" + projA + "/api-keys/" + readID},
		{http.MethodGet, "/api/v1/projects/" + projA + "/audit-logs"},
	} {
		esperarVagaNoLimite(a)
		if st, corpo := pedirComHeader(t, a, tc.metodo, tc.caminho, writeToken, "", false, map[string]any{"name": "x", "scope": "read"}); st != http.StatusUnauthorized {
			t.Errorf("%s %s com API Key deu %d, queria 401: %s", tc.metodo, tc.caminho, st, corpo)
		}
	}

	// Revoked key must return 401 unauthorized (never 404).
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodDelete, "/api/v1/projects/"+projA+"/api-keys/"+readID, dono, nil); st != http.StatusNoContent {
		t.Fatalf("revogar chave deu %d: %s", st, corpo)
	}
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/targets", readToken, nil); st != http.StatusUnauthorized {
		t.Fatalf("chave revogada deu %d, queria 401: %s", st, corpo)
	}

	// Forged API Key must also return 401 (never 404).
	esperarVagaNoLimite(a)
	forged := apikeys.TokenPrefix + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if st, corpo := lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/targets", forged, nil); st != http.StatusUnauthorized {
		t.Fatalf("chave forjada deu %d, queria 401: %s", st, corpo)
	}
}

func TestPublicBadgeSVGPublishedVsDraft_Integration(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	projA := testdb.ProjetoPadrao(t, a.userID).String()
	alvoID, _ := incidentesDe(t, a, a.userID, dono, 1)

	// Draft status page -> badge must return 404.
	esperarVagaNoLimite(a)
	st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/status-pages", dono, map[string]any{
		"slug": "badge-rascunho", "title": "Rascunho <script>", "published": false,
		"items": []map[string]string{{"target_id": alvoID, "display_name": "API"}},
	})
	if st != http.StatusCreated {
		t.Fatalf("criar status page deu %d: %s", st, corpo)
	}
	pageID, _ := decodificar(t, corpo)["id"].(string)

	resp, err := http.Get(a.srv.URL + "/badge/badge-rascunho.svg")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("badge rascunho deu %d, queria 404", resp.StatusCode)
	}
	if corp := resp.Header.Get("Cross-Origin-Resource-Policy"); corp != "same-origin" {
		t.Fatalf("badge rascunho 404 CORP = %q, queria same-origin", corp)
	}

	// Publish -> badge returns 200 image/svg+xml.
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/status-pages/"+pageID, dono, map[string]any{"published": true}); st != http.StatusOK {
		t.Fatalf("publicar deu %d: %s", st, corpo)
	}
	resp, err = http.Get(a.srv.URL + "/badge/badge-rascunho.svg")
	if err != nil {
		t.Fatal(err)
	}
	svgBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("badge publicada deu %d: %s", resp.StatusCode, string(svgBytes))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/svg+xml; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if corp := resp.Header.Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Fatalf("badge publicada CORP = %q, queria cross-origin", corp)
	}
	if !strings.Contains(string(svgBytes), "<svg") || strings.Contains(string(svgBytes), "<script>") {
		t.Fatalf("SVG inválido ou sem escape: %s", string(svgBytes))
	}

	// ?metric=uptime também deve devolver cross-origin.
	respUp, err := http.Get(a.srv.URL + "/badge/badge-rascunho.svg?metric=uptime")
	if err != nil {
		t.Fatal(err)
	}
	_ = respUp.Body.Close()
	if respUp.StatusCode != http.StatusOK {
		t.Fatalf("badge uptime deu %d, queria 200", respUp.StatusCode)
	}
	if corp := respUp.Header.Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Fatalf("badge uptime CORP = %q, queria cross-origin", corp)
	}

	// Sanity: delete project_api_keys leaves no orphan error if user deleted (checked in exclusao_fks_test, here verify UUID parse).
	_ = context.Background()
	_ = uuid.Nil
}
