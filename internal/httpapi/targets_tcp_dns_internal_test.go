package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/google/uuid"
)

func TestTargetCreateRejectsNullOrEmptyKindAndValidatesTCPDNSBodies(t *testing.T) {
	alvos := &TargetHandlers{}
	agora := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	chave := []byte("segredo-publico-de-teste-32bytes!!")
	tok, err := auth.NewAccessToken(chave, uuid.New(), uuid.New(), agora)
	if err != nil {
		t.Fatal(err)
	}
	chamar := func(metodo string, h http.HandlerFunc, corpo string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(metodo, "/", strings.NewReader(corpo))
		req.SetPathValue("projectID", uuid.NewString())
		req.SetPathValue("id", uuid.NewString())
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		middleware.Authn(chave, clock.NewFake(agora))(noProjetoCaminho(h)).ServeHTTP(rec, req)
		return rec
	}

	for _, caso := range []struct {
		nome   string
		metodo string
		h      http.HandlerFunc
		corpo  string
		reason string
	}{
		{"create kind null", http.MethodPost, alvos.Create, `{"name":"db","kind":null,"url":"tcp://db.exemplo.com:5432"}`, targets.ReasonRequired},
		{"create kind vazio", http.MethodPost, alvos.Create, `{"name":"db","kind":"","url":"tcp://db.exemplo.com:5432"}`, targets.ReasonInvalid},
		{"update kind null", http.MethodPatch, alvos.Update, `{"kind":null}`, targets.ReasonRequired},
	} {
		t.Run(caso.nome, func(t *testing.T) {
			rec := chamar(caso.metodo, caso.h, caso.corpo)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d (%s), queria 400", rec.Code, rec.Body)
			}
			var env struct {
				Error struct {
					Code   string `json:"code"`
					Fields []struct {
						Field  string `json:"field"`
						Reason string `json:"reason"`
					} `json:"fields"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if env.Error.Code != "validation_failed" || len(env.Error.Fields) != 1 ||
				env.Error.Fields[0].Field != "kind" || env.Error.Fields[0].Reason != caso.reason {
				t.Errorf("envelope = %+v, queria kind/%s", env, caso.reason)
			}
		})
	}
}

func TestToTargetResponseIncludesProtocolAndDNSFields(t *testing.T) {
	rec := "TXT"
	exp := "v=spf1 -all"
	resp := toTargetResponse(targets.Target{
		ID:            uuid.New(),
		Kind:          targets.KindDNS,
		Name:          "SPF",
		URL:           "dns://exemplo.com",
		Method:        "GET",
		IntervalSec:   60,
		TimeoutMS:     5000,
		ExpectedStatus: 200,
		Enabled:       true,
		HeaderNames:   []string{},
		Tags:          []string{},
		TLSWarnDays:   14,
		DNSRecordType: &rec,
		DNSExpected:   &exp,
		CreatedAt:     time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	})
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["kind"] != "dns" || m["dns_record_type"] != "TXT" || m["dns_expected"] != "v=spf1 -all" {
		t.Errorf("JSON inesperado: %s", b)
	}
}
