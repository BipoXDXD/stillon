package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/notify"
)

func TestChannelDeliveriesRejectsInvalidFilters(t *testing.T) {
	ch := &ChannelHandlers{}
	h := noProjetoCaminho(ch.Deliveries)
	agora := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	chave := []byte("segredo-publico-de-teste-32bytes!!")
	token, err := auth.NewAccessToken(chave, uuid.New(), uuid.New(), agora)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		query  string
		field  string
		reason string
	}{
		{"status=desconhecido", "status", "invalid"},
		{"event=criado", "event", "invalid"},
		{"limit=0", "limit", "out_of_range"},
		{"limit=101", "limit", "out_of_range"},
		{"cursor=nao-uuid", "cursor", "invalid"},
	} {
		t.Run(c.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/deliveries?"+c.query, nil)
			req.SetPathValue("projectID", uuid.NewString())
			req.SetPathValue("id", uuid.NewString())
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			middleware.Authn(chave, clock.NewFake(agora))(h).ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d (%s), queria 400", rec.Code, rec.Body.String())
			}
			var env struct {
				Error struct {
					Fields []struct {
						Field  string `json:"field"`
						Reason string `json:"reason"`
					} `json:"fields"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if len(env.Error.Fields) != 1 || env.Error.Fields[0].Field != c.field || env.Error.Fields[0].Reason != c.reason {
				t.Errorf("fields = %+v, queria %s/%s", env.Error.Fields, c.field, c.reason)
			}
		})
	}
}

func TestToChannelResponseIncludesNormalizedRouting(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()
	resp := toChannelResponse(notify.Channel{
		ID:        uuid.New(),
		Kind:      notify.KindWebhook,
		Hint:      "hooks.exemplo.com/…",
		Status:    notify.StatusVerified,
		Enabled:   true,
		CreatedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
		Routing: notify.ChannelRouting{
			Scope:        notify.RouteScopeFiltered,
			Events:       []string{notify.RouteEventOpened},
			Tags:         []string{"prod"},
			TargetIDs:    []uuid.UUID{id1},
			HeartbeatIDs: []uuid.UUID{id2},
		},
	})
	if resp.Routing.Scope != "filtered" || !slices.Equal(resp.Routing.Events, []string{"opened"}) ||
		!slices.Equal(resp.Routing.Tags, []string{"prod"}) ||
		!slices.Equal(resp.Routing.TargetIDs, []string{id1.String()}) ||
		!slices.Equal(resp.Routing.HeartbeatIDs, []string{id2.String()}) {
		t.Fatalf("routing inesperado: %+v", resp.Routing)
	}

	b, err := json.Marshal(toChannelDeliveryResponse(notify.Delivery{
		ID:         uuid.New(),
		TargetName: "API",
		Event:      "opened",
		Status:     "sent",
		Attempts:   1,
		CreatedAt:  time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "discord.com") || strings.Contains(string(b), "config_enc") || strings.Contains(string(b), "signing_secret") {
		t.Errorf("resposta de entrega não pode conter segredos: %s", string(b))
	}
}
