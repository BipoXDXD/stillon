package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func TestChannelRoutingAndDeliveriesIntegration(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	projA := testdb.ProjetoPadrao(t, a.userID).String()

	// Criar alvo e heartbeat no projeto A.
	st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets", dono, map[string]any{
		"name": "API Prod", "url": "https://api.exemplo.com/", "tags": []string{"prod"},
	})
	if st != http.StatusCreated {
		t.Fatalf("criar alvo: %d %s", st, corpo)
	}
	alvoA, _ := decodificar(t, corpo)["id"].(string)
	hbA, _ := criarHB(t, a, a.userID, dono, corpoDePeriodo)
	canalA := criarCanalDiscord(t, a, dono)

	// Criar alvo e heartbeat no projeto B (outro usuário).
	outroID := outroUsuario(t, a)
	outroTok := tokenDe(t, a, outroID)
	projB := testdb.ProjetoPadrao(t, outroID).String()
	st, corpo = lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projB+"/targets", outroTok, alvoValido)
	if st != http.StatusCreated {
		t.Fatalf("criar alvo B: %d %s", st, corpo)
	}
	alvoB, _ := decodificar(t, corpo)["id"].(string)
	hbB, _ := criarHB(t, a, outroID, outroTok, corpoDePeriodo)

	// Review Focus #1: cross-project em PATCH /routing deve falhar com 400 validation_failed.
	st, corpo = lerCru(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/channels/"+canalA+"/routing", dono, map[string]any{
		"scope": "filtered", "events": []string{"opened"}, "target_ids": []string{alvoB},
	})
	if st != http.StatusBadRequest || !strings.Contains(corpo, `"validation_failed"`) {
		t.Errorf("target_id de outro projeto deu %d %s, queria 400 validation_failed", st, corpo)
	}
	st, corpo = lerCru(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/channels/"+canalA+"/routing", dono, map[string]any{
		"scope": "filtered", "events": []string{"opened"}, "heartbeat_ids": []string{hbB},
	})
	if st != http.StatusBadRequest || !strings.Contains(corpo, `"validation_failed"`) {
		t.Errorf("heartbeat_id de outro projeto deu %d %s, queria 400 validation_failed", st, corpo)
	}

	// Atualização válida reflete em GET /channels.
	st, corpo = lerCru(t, a, http.MethodPatch, "/api/v1/projects/"+projA+"/channels/"+canalA+"/routing", dono, map[string]any{
		"scope":         "filtered",
		"events":        []string{"opened", "resolved"},
		"tags":          []string{"Prod"},
		"target_ids":    []string{alvoA},
		"heartbeat_ids": []string{hbA},
	})
	if st != http.StatusOK {
		t.Fatalf("PATCH routing deu %d %s", st, corpo)
	}

	st, corpo = lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/channels", dono, nil)
	if st != http.StatusOK {
		t.Fatalf("GET channels deu %d %s", st, corpo)
	}
	var listaCanais struct {
		Items []struct {
			ID      string `json:"id"`
			Routing struct {
				Scope        string   `json:"scope"`
				Events       []string `json:"events"`
				Tags         []string `json:"tags"`
				TargetIDs    []string `json:"target_ids"`
				HeartbeatIDs []string `json:"heartbeat_ids"`
			} `json:"routing"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(corpo), &listaCanais); err != nil {
		t.Fatal(err)
	}
	if len(listaCanais.Items) != 1 || listaCanais.Items[0].Routing.Scope != "filtered" ||
		!slices.Equal(listaCanais.Items[0].Routing.Tags, []string{"prod"}) ||
		!slices.Equal(listaCanais.Items[0].Routing.TargetIDs, []string{alvoA}) ||
		!slices.Equal(listaCanais.Items[0].Routing.HeartbeatIDs, []string{hbA}) {
		t.Fatalf("GET channels routing inesperado: %+v", listaCanais)
	}

	// Histórico de entregas: semear 3 notificações e validar paginação + filtros + ausência de segredos.
	admin := testdb.Admin(t)
	ctx := context.Background()
	inc1 := uuid.Must(uuid.NewV7())
	inc2 := uuid.Must(uuid.NewV7())
	agora := a.clk.Now()
	if _, err := admin.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, resolved_at, cause) VALUES ($1, $2, $3, $4, 'timeout')`,
		inc1, uuid.MustParse(alvoA), agora.Add(-3*time.Minute), agora.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		inc2, uuid.MustParse(alvoA), agora.Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	n1 := uuid.MustParse("01900000-0000-7000-8000-000000000011")
	n2 := uuid.MustParse("01900000-0000-7000-8000-000000000012")
	n3 := uuid.MustParse("01900000-0000-7000-8000-000000000013")
	for _, item := range []struct {
		id     uuid.UUID
		inc    uuid.UUID
		ev, st string
		at     time.Time
		sentAt *time.Time
	}{
		{n1, inc1, "opened", "sent", agora.Add(-3 * time.Minute), &agora},
		{n2, inc2, "opened", "failed", agora.Add(-2 * time.Minute), nil},
		{n3, inc1, "resolved", "sent", agora.Add(-time.Minute), &agora},
	} {
		if _, err := admin.Exec(ctx, `
			INSERT INTO notifications (id, incident_id, channel_id, event, status, attempts, next_attempt_at, created_at, sent_at, target_name)
			VALUES ($1, $2, $3, $4, $5, 1, $6, $6, $7, 'API Prod')`,
			item.id, item.inc, uuid.MustParse(canalA), item.ev, item.st, item.at, item.sentAt); err != nil {
			t.Fatal(err)
		}
	}

	st, corpo = lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/channels/"+canalA+"/deliveries?limit=2", dono, nil)
	if st != http.StatusOK {
		t.Fatalf("GET deliveries p1 deu %d %s", st, corpo)
	}
	if strings.Contains(corpo, webhookDeTeste) || strings.Contains(corpo, "config_enc") || strings.Contains(corpo, "signing_secret") || strings.Contains(corpo, string(notify.ReasonUnknown)) {
		t.Errorf("deliveries vazou destino ou dado inesperado: %s", corpo)
	}
	var p1 struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(corpo), &p1); err != nil {
		t.Fatal(err)
	}
	if len(p1.Items) != 2 || p1.Items[0].ID != n3.String() || p1.Items[1].ID != n2.String() || p1.NextCursor != n2.String() {
		t.Fatalf("página 1 inesperada: %+v", p1)
	}

	st, corpo = lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/channels/"+canalA+"/deliveries?limit=2&cursor="+p1.NextCursor, dono, nil)
	if st != http.StatusOK {
		t.Fatalf("GET deliveries p2 deu %d %s", st, corpo)
	}
	var p2 struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(corpo), &p2); err != nil {
		t.Fatal(err)
	}
	if len(p2.Items) != 1 || p2.Items[0].ID != n1.String() || p2.NextCursor != "" {
		t.Fatalf("página 2 inesperada: %+v", p2)
	}

	st, corpo = lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projA+"/channels/"+canalA+"/deliveries?status=failed&event=opened", dono, nil)
	if st != http.StatusOK {
		t.Fatalf("GET deliveries filtradas deu %d %s", st, corpo)
	}
	var pf struct {
		Items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Event  string `json:"event"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(corpo), &pf); err != nil {
		t.Fatal(err)
	}
	if len(pf.Items) != 1 || pf.Items[0].ID != n2.String() {
		t.Fatalf("filtro inesperado: %+v", pf)
	}
}
