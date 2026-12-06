package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func TestSLASummaryRouteReturnsContractAndHonorsPermissions(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	projeto := testdb.ProjetoPadrao(t, a.userID)

	criado := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), dono, alvoValido)
	if criado.StatusCode != http.StatusCreated {
		t.Fatalf("POST /targets deu %d: %s", criado.StatusCode, lerCorpo(t, criado, nil))
	}
	criado.Body.Close()

	resp := chamar(t, a, http.MethodGet, rotaNoPadrao(t, a.userID, "/sla-summary"), dono, nil)
	var body map[string]json.RawMessage
	raw := lerCorpo(t, resp, &body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /sla-summary deu %d: %s", resp.StatusCode, raw)
	}
	chaves := []string{"targets_total", "targets_up", "open_incidents", "uptime_24h", "uptime_7d", "uptime_30d", "p50_24h_ms", "p95_24h_ms"}
	if len(body) != len(chaves) {
		t.Fatalf("chaves = %d, queria %d: %s", len(body), len(chaves), raw)
	}
	for _, k := range chaves {
		if _, ok := body[k]; !ok {
			t.Errorf("chave %q ausente: %s", k, raw)
		}
	}
	if string(body["targets_total"]) != "1" || string(body["targets_up"]) != "0" || string(body["open_incidents"]) != "0" {
		t.Errorf("contagens = %s", raw)
	}

	// Viewer pode ler; usuário fora do projeto recebe 404.
	idViewer := outroUsuario(t, a)
	testdb.Membro(t, projeto, idViewer, "viewer")
	viewer := tokenDe(t, a, idViewer)
	respViewer := chamar(t, a, http.MethodGet, "/api/v1/projects/"+projeto.String()+"/sla-summary", viewer, nil)
	respViewer.Body.Close()
	if respViewer.StatusCode != http.StatusOK {
		t.Errorf("viewer deu %d, queria 200", respViewer.StatusCode)
	}

	idIntruso := outroUsuario(t, a)
	respIntruso := chamar(t, a, http.MethodGet, "/api/v1/projects/"+projeto.String()+"/sla-summary", tokenDe(t, a, idIntruso), nil)
	respIntruso.Body.Close()
	if respIntruso.StatusCode != http.StatusNotFound {
		t.Errorf("intruso deu %d, queria 404", respIntruso.StatusCode)
	}
}
