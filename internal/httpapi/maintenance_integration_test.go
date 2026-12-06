package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func TestMaintenanceAndStatusUpdatesHTTPFlow(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	ctx := context.Background()

	var alvo alvoJSON
	lerCorpo(t, chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, alvoValido), &alvo)

	// Cria manutenção.
	inicio := a.clk.Now().Add(time.Hour)
	fim := inicio.Add(time.Hour)
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/maintenances"), tok, map[string]any{
		"title":      "Atualização programada",
		"message":    "Reinício dos nós.",
		"starts_at":  inicio.Format(time.RFC3339),
		"ends_at":    fim.Format(time.RFC3339),
		"scope":      "targets",
		"target_ids": []string{alvo.ID},
	})
	var criada struct {
		ID        string   `json:"id"`
		Title     string   `json:"title"`
		Scope     string   `json:"scope"`
		TargetIDs []string `json:"target_ids"`
	}
	cru := lerCorpo(t, resp, &criada)
	if resp.StatusCode != http.StatusCreated || criada.Title != "Atualização programada" ||
		criada.Scope != "targets" || len(criada.TargetIDs) != 1 || criada.TargetIDs[0] != alvo.ID {
		t.Fatalf("POST /maintenances = %d: %s", resp.StatusCode, cru)
	}

	// Publica update na manutenção.
	resp = chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/maintenances/")+criada.ID+"/updates", tok, map[string]any{
		"status": "in_progress",
		"body":   "Em andamento.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /maintenances/{id}/updates = %d", resp.StatusCode)
	}

	// Abre incidente e publica update manual nele.
	incID := uuid.Must(uuid.NewV7())
	if err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		return q.OpenIncident(ctx, db.OpenIncidentParams{
			ID: incID, TargetID: uuid.MustParse(alvo.ID), StartedAt: a.clk.Now(), Cause: "timeout",
		})
	}); err != nil {
		t.Fatal(err)
	}
	resp = chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/incidents/")+incID.String()+"/updates", tok, map[string]any{
		"status": "investigating",
		"body":   "Investigando perda de pacotes.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /incidents/{id}/updates = %d", resp.StatusCode)
	}

	// Lista manutenções e verifica o update criado.
	var lista struct {
		Items []struct {
			ID      string `json:"id"`
			Updates []struct {
				Status string `json:"status"`
				Body   string `json:"body"`
			} `json:"updates"`
		} `json:"items"`
	}
	resp = chamar(t, a, http.MethodGet, rotaNoPadrao(t, a.userID, "/maintenances"), tok, nil)
	lerCorpo(t, resp, &lista)
	if resp.StatusCode != http.StatusOK || len(lista.Items) != 1 || len(lista.Items[0].Updates) != 1 {
		t.Fatalf("GET /maintenances = %d: %+v", resp.StatusCode, lista)
	}

	// Apaga manutenção.
	resp = chamar(t, a, http.MethodDelete, rotaNoPadrao(t, a.userID, "/maintenances/")+criada.ID, tok, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /maintenances/{id} = %d", resp.StatusCode)
	}
}
