package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func TestTCPAndDNSTargetsRoundTripAndChecksBreakdown(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	ctx := context.Background()

	// 1. Criar alvo TCP sem campos HTTP e conferir resposta.
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, map[string]any{
		"name": "Postgres",
		"kind": "tcp",
		"url":  "tcp://db.exemplo.com:5432",
	})
	var tcpAlvo map[string]any
	cru := lerCorpo(t, resp, &tcpAlvo)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST tcp deu %d: %s", resp.StatusCode, cru)
	}
	if tcpAlvo["kind"] != "tcp" || tcpAlvo["dns_record_type"] != nil || tcpAlvo["dns_expected"] != nil {
		t.Errorf("tcp criado inesperado: %s", cru)
	}

	// 2. Criar alvo DNS e rejeitar domínio .local/.internal.
	resp = chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, map[string]any{
		"name":            "DNS bloqueado",
		"kind":            "dns",
		"url":             "dns://db.internal",
		"dns_record_type": "A",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("POST dns .internal deu %d, queria 400", resp.StatusCode)
	}
	resp.Body.Close()

	resp = chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, map[string]any{
		"name":            "SPF",
		"kind":            "dns",
		"url":             "dns://exemplo.com",
		"dns_record_type": "TXT",
		"dns_expected":    "v=spf1 -all",
	})
	var dnsAlvo map[string]any
	cru = lerCorpo(t, resp, &dnsAlvo)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST dns deu %d: %s", resp.StatusCode, cru)
	}
	if dnsAlvo["kind"] != "dns" || dnsAlvo["dns_record_type"] != "TXT" || dnsAlvo["dns_expected"] != "v=spf1 -all" {
		t.Errorf("dns criado inesperado: %s", cru)
	}

	// 3. Checks com breakdown preenchido e check legado (fases nil -> null).
	tcpID := uuid.MustParse(tcpAlvo["id"].(string))
	agora := a.clk.Now().UTC()
	if err := storage.EnsureChecksPartitions(ctx, a.pool, agora); err != nil {
		t.Fatal(err)
	}
	dnsMS, tcpMS := int32(4), int32(15)
	err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		if err := q.InsertCheck(ctx, db.InsertCheckParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: tcpID, CheckedAt: agora.Add(-2 * time.Minute),
			Status: "up", LatencyMS: 20,
		}); err != nil {
			return err
		}
		return q.InsertCheck(ctx, db.InsertCheckParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: tcpID, CheckedAt: agora.Add(-1 * time.Minute),
			Status: "up", LatencyMS: 19, DnsMS: &dnsMS, TcpMS: &tcpMS,
		})
	})
	if err != nil {
		t.Fatal(err)
	}

	resp = chamar(t, a, http.MethodGet, rotaNoPadrao(t, a.userID, "/targets/")+tcpID.String()+"/checks?window=1h", tok, nil)
	var serie struct {
		Resolution string `json:"resolution"`
		Items      []struct {
			LatencyMS int32  `json:"latency_ms"`
			DNSMS     *int32 `json:"dns_ms"`
			TCPMS     *int32 `json:"tcp_ms"`
			TLSMS     *int32 `json:"tls_ms"`
			TTFBMS    *int32 `json:"ttfb_ms"`
		} `json:"items"`
	}
	cru = lerCorpo(t, resp, &serie)
	if resp.StatusCode != http.StatusOK || len(serie.Items) != 2 {
		t.Fatalf("GET checks deu %d: %s", resp.StatusCode, cru)
	}
	if serie.Items[0].DNSMS != nil || serie.Items[0].TCPMS != nil || serie.Items[0].TLSMS != nil || serie.Items[0].TTFBMS != nil {
		t.Errorf("check legado deveria ter fases nil: %+v", serie.Items[0])
	}
	if serie.Items[1].DNSMS == nil || *serie.Items[1].DNSMS != 4 || serie.Items[1].TCPMS == nil || *serie.Items[1].TCPMS != 15 ||
		serie.Items[1].TLSMS != nil || serie.Items[1].TTFBMS != nil {
		t.Errorf("check com breakdown inesperado: %+v", serie.Items[1])
	}

	// 4. GET /targets/summary traz o kind correto de cada alvo.
	resp = chamar(t, a, http.MethodGet, rotaNoPadrao(t, a.userID, "/targets/summary"), tok, nil)
	var resumo struct {
		Items []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"items"`
	}
	cru = lerCorpo(t, resp, &resumo)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET summary deu %d: %s", resp.StatusCode, cru)
	}
	porID := map[string]string{}
	for _, it := range resumo.Items {
		porID[it.ID] = it.Kind
	}
	if porID[tcpID.String()] != "tcp" || porID[dnsAlvo["id"].(string)] != "dns" {
		t.Errorf("kinds no resumo = %v", porID)
	}

	// 5. PATCH com kind vazio recusa com 400 validation_failed (kind/invalid).
	resp = chamar(t, a, http.MethodPatch, rotaNoPadrao(t, a.userID, "/targets/")+tcpID.String(), tok, map[string]any{
		"kind": "",
	})
	var erroPatch struct {
		Error struct {
			Code   string `json:"code"`
			Fields []struct {
				Field  string `json:"field"`
				Reason string `json:"reason"`
			} `json:"fields"`
		} `json:"error"`
	}
	cru = lerCorpo(t, resp, &erroPatch)
	if resp.StatusCode != http.StatusBadRequest || erroPatch.Error.Code != "validation_failed" ||
		len(erroPatch.Error.Fields) != 1 || erroPatch.Error.Fields[0].Field != "kind" || erroPatch.Error.Fields[0].Reason != "invalid" {
		t.Errorf("PATCH kind vazio deu %d: %s", resp.StatusCode, cru)
	}
	_ = json.RawMessage{}
}
