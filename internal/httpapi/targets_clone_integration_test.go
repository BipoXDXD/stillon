package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
)

func TestTargetsCloneEndpoint_Integration(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	projA := testdb.ProjetoPadrao(t, a.userID).String()

	outro := outroUsuario(t, a)
	projB := testdb.ProjetoPadrao(t, outro).String()
	tokenOutro := tokenDe(t, a, outro)

	viewerID := outroUsuario(t, a)
	testdb.Membro(t, uuid.MustParse(projA), viewerID, "viewer")
	viewer := tokenDe(t, a, viewerID)

	// 1. Cria alvo HTTP com headers cifrados, tags e content_rule.
	resp := chamar(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets", dono, map[string]any{
		"name":         "Checkout API",
		"kind":         "http",
		"url":          "https://api.exemplo.com/checkout",
		"method":       "POST",
		"interval_sec": 300,
		"timeout_ms":   5000,
		"headers":      map[string]string{"Authorization": "Bearer segredo-http", "X-Trace": "1"},
		"tags":         []string{"pagamentos", "critico"},
		"content_rule": map[string]any{"mode": "contains", "value": "ok"},
	})
	var orig struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		HeaderNames []string `json:"header_names"`
		Tags        []string `json:"tags"`
	}
	cru := lerCorpo(t, resp, &orig)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST alvo original deu %d: %s", resp.StatusCode, cru)
	}

	// 2. Clone com sessão humana (ignora corpo desconhecido, responde 201).
	resp = chamar(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets/"+orig.ID+"/clone", dono, map[string]any{"ignorado": 123})
	var copia struct {
		ID          string   `json:"id"`
		Kind        string   `json:"kind"`
		Name        string   `json:"name"`
		URL         string   `json:"url"`
		Method      string   `json:"method"`
		HeaderNames []string `json:"header_names"`
		Tags        []string `json:"tags"`
		TLS         any      `json:"tls"`
		ContentRule *struct {
			Mode  string `json:"mode"`
			Value string `json:"value"`
		} `json:"content_rule"`
	}
	cru = lerCorpo(t, resp, &copia)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST clone deu %d: %s", resp.StatusCode, cru)
	}
	if copia.ID == "" || copia.ID == orig.ID || copia.Name != "Checkout API (cópia)" ||
		copia.Kind != "http" || copia.Method != "POST" || copia.TLS != nil ||
		!slices.Equal(copia.HeaderNames, []string{"Authorization", "X-Trace"}) ||
		!slices.Equal(copia.Tags, []string{"critico", "pagamentos"}) ||
		copia.ContentRule == nil || copia.ContentRule.Mode != "contains" || copia.ContentRule.Value != "ok" {
		t.Fatalf("cópia inesperada: %s", cru)
	}
	if bytes.Contains([]byte(cru), []byte("segredo-http")) {
		t.Fatal("resposta HTTP do clone vazou valor do header")
	}

	// Confere re-selagem no banco com novo AAD.
	box, err := crypto.NewBox(testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	var enc []byte
	if err := testdb.Admin(t).QueryRow(context.Background(), `SELECT headers_enc FROM targets WHERE id = $1`, copia.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if _, err := targets.OpenHeaders(box, uuid.MustParse(orig.ID), enc); err == nil {
		t.Error("headers_enc da cópia não deveria abrir com o ID do original")
	}
	abertos, err := targets.OpenHeaders(box, uuid.MustParse(copia.ID), enc)
	if err != nil || abertos["Authorization"] != "Bearer segredo-http" {
		t.Errorf("headers re-selados inválidos: %v (%v)", abertos, err)
	}

	// 3. Viewer -> 403; cross-project -> 404.
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets/"+orig.ID+"/clone", viewer, nil); st != http.StatusForbidden {
		t.Errorf("viewer clone deu %d, queria 403: %s", st, corpo)
	}
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projB+"/targets/"+orig.ID+"/clone", tokenOutro, nil); st != http.StatusNotFound {
		t.Errorf("cross-project clone deu %d, queria 404: %s", st, corpo)
	}

	// 4. API Keys: read -> 403, write -> 201 (e audit_log registra target.cloned).
	_, readKey := criarChaveViaAPI(t, a, projA, dono, "Clone Read", "read")
	_, writeKey := criarChaveViaAPI(t, a, projA, dono, "Clone Write", "write")

	if st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets/"+orig.ID+"/clone", readKey, "", false, nil); st != http.StatusForbidden {
		t.Errorf("clone com API key read deu %d, queria 403: %s", st, corpo)
	}
	st, corpo := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets/"+orig.ID+"/clone", writeKey, "", false, nil)
	if st != http.StatusCreated {
		t.Fatalf("clone com API key write deu %d, queria 201: %s", st, corpo)
	}
	var copiaKey struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(corpo), &copiaKey); err != nil {
		t.Fatal(err)
	}

	// Verifica audit_log para target.cloned (sessão e API key).
	var auditTotal int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE project_id = $1 AND action = 'target.cloned' AND entity_id IN ($2, $3)`,
		projA, copia.ID, copiaKey.ID).Scan(&auditTotal); err != nil {
		t.Fatal(err)
	}
	if auditTotal != 2 {
		t.Errorf("esperava 2 entradas target.cloned no audit_log, achei %d", auditTotal)
	}
}
