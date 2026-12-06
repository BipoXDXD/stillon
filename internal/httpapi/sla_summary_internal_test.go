package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BipoXDXD/stillon/internal/targets"
)

func TestSLASummaryHandlerWithoutProjectScopeFailsClosed(t *testing.T) {
	h := NewTargetHandlers(nil, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/0190a0b0-0000-7000-8000-000000000001/sla-summary", nil)

	h.SLASummary(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, queria 500: %s", rec.Code, rec.Body.String())
	}
}

func TestToProjectSLASummaryResponseSerializesNullsAndValues(t *testing.T) {
	u24, u7, u30 := 0.995, 0.998, 0.999
	p50, p95 := int32(42), int32(180)
	resp := toProjectSLASummaryResponse(targets.ProjectSLASummary{
		TargetsTotal:  5,
		TargetsUp:     4,
		OpenIncidents: 1,
		Uptime24h:     &u24,
		Uptime7d:      &u7,
		Uptime30d:     &u30,
		P50_24hMS:     &p50,
		P95_24hMS:     &p95,
	})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["targets_total"] != float64(5) || m["targets_up"] != float64(4) || m["open_incidents"] != float64(1) {
		t.Errorf("contagens = %v", m)
	}
	if m["uptime_24h"] != u24 || m["uptime_7d"] != u7 || m["uptime_30d"] != u30 {
		t.Errorf("uptimes = %v", m)
	}
	if m["p50_24h_ms"] != float64(42) || m["p95_24h_ms"] != float64(180) {
		t.Errorf("latências = %v", m)
	}

	vazio, err := json.Marshal(toProjectSLASummaryResponse(targets.ProjectSLASummary{}))
	if err != nil {
		t.Fatal(err)
	}
	var mv map[string]json.RawMessage
	if err := json.Unmarshal(vazio, &mv); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"uptime_24h", "uptime_7d", "uptime_30d", "p50_24h_ms", "p95_24h_ms"} {
		if string(mv[k]) != "null" {
			t.Errorf("%s = %s, queria null", k, mv[k])
		}
	}
}
