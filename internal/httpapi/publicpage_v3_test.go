package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/statuspage"
)

type stubStatusPublicV3 struct {
	view           statuspage.View
	err            error
	subscribeErr   error
	subscribeCalls int
	lastEmail      string
	checkState     statuspage.ConfirmState
	checkTitle     string
	checkErr       error
	confirmCalls   int
	confirmTitle   string
	confirmErr     error
	unsubCalls     int
	unsubErr       error
}

func (s *stubStatusPublicV3) Public(_ context.Context, _ string) (statuspage.View, error) {
	return s.view, s.err
}

func (s *stubStatusPublicV3) Subscribe(_ context.Context, _, email string) error {
	s.subscribeCalls++
	s.lastEmail = email
	return s.subscribeErr
}

func (s *stubStatusPublicV3) CheckConfirmToken(_ context.Context, _, _ string) (statuspage.ConfirmState, string, error) {
	return s.checkState, s.checkTitle, s.checkErr
}

func (s *stubStatusPublicV3) ConfirmSubscription(_ context.Context, _, _ string) (string, error) {
	s.confirmCalls++
	return s.confirmTitle, s.confirmErr
}

func (s *stubStatusPublicV3) Unsubscribe(_ context.Context, _, _ string) error {
	s.unsubCalls++
	return s.unsubErr
}

func renderizarPaginaComSlug(t *testing.T, v statuspage.View, slug string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := renderizarComSlug(&buf, v, slug, "AAAAAAAAAAAAAAAAAAAAAA=="); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestTemplateRendersGroupsAndSubscriptionFormWithoutJS(t *testing.T) {
	agora := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	v := statuspage.View{
		Title:              "Acme Status",
		AllowSubscriptions: true,
		GeneratedAt:        agora,
		Items: []statuspage.PublicItem{
			{Name: "API", GroupName: "Core", State: statuspage.StateUp},
			{Name: "Checkout", GroupName: "Pagamentos", State: statuspage.StateDegraded},
			{Name: "Auth", GroupName: "Core", State: statuspage.StateUp},
		},
	}
	html := renderizarPaginaComSlug(t, v, "acme")
	if strings.Contains(html, "<script") {
		t.Fatal("página pública contém <script>")
	}
	for _, want := range []string{
		`<h2 class=grp>Core</h2>`,
		`<h2 class=grp>Pagamentos</h2>`,
		`<form method=post action="/p/acme/subscribe">`,
		`<input id=sub-email name=email type=email`,
		`<link rel=alternate type=application/atom+xml`,
		`href="/p/acme.atom"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML não contém %q\n%s", want, html)
		}
	}
	if strings.Index(html, `<h2 class=grp>Core</h2>`) > strings.Index(html, `<h2 class=grp>Pagamentos</h2>`) {
		t.Error("ordem dos grupos não respeitou a primeira aparição")
	}
}

func TestAtomAndSummaryEndpointsHeadersAndProjection(t *testing.T) {
	agora := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(agora)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := &stubStatusPublicV3{
		view: statuspage.View{
			Title:       "Acme Status",
			GeneratedAt: agora,
			Items: []statuspage.PublicItem{
				{Name: "API", GroupName: "Core", State: statuspage.StateUp},
			},
			ActiveIncidents: []statuspage.PublicActiveIncident{
				{
					Name:      "API",
					StartedAt: agora.Add(-15 * time.Minute),
					Updates: []statuspage.PublicStatusUpdate{
						{Status: "investigating", Body: "Analisando latência.", CreatedAt: agora.Add(-10 * time.Minute)},
					},
				},
			},
		},
	}
	cfg := &config.Config{
		RequestTimeout: 5 * time.Second,
		IPHashKey:      []byte("0123456789abcdef0123456789abcdef"),
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}
	h := paginaPublica(ctx, cfg, clk, middleware.NovosOrcamentosEmMemoria(ctx, clk),
		NewPublicPageHandlers(svc, "https://stillon.tech"))

	// Atom 200 OK
	req := httptest.NewRequest(http.MethodGet, "/p/acme.atom", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET .atom deu %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/atom+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if corp := rec.Header().Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Errorf("CORP = %q, queria cross-origin", corp)
	}
	var feed struct {
		XMLName xml.Name `xml:"feed"`
		Title   string   `xml:"title"`
		Entries []struct {
			Title   string `xml:"title"`
			Summary string `xml:"summary"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("XML inválido: %v\n%s", err, rec.Body.String())
	}
	if feed.Title != "Acme Status" || len(feed.Entries) != 1 || !strings.Contains(feed.Entries[0].Summary, "Analisando latência.") {
		t.Errorf("feed inesperado: %+v", feed)
	}

	// Summary JSON 200 OK
	req = httptest.NewRequest(http.MethodGet, "/p/acme/summary.json", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET summary.json deu %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if corp := rec.Header().Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Errorf("CORP = %q, queria cross-origin", corp)
	}
	if acao := rec.Header().Get("Access-Control-Allow-Origin"); acao != "*" {
		t.Errorf("ACAOrigin = %q, queria *", acao)
	}
	var sum map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum["title"] != "Acme Status" || sum["slug"] != "acme" || sum["status"] != "up" {
		t.Errorf("summary inesperado: %+v", sum)
	}

	// 404 para rascunho/inexistente mantém CORP same-origin e sem ACAO
	svc.err = statuspage.ErrNotFound
	for _, path := range []string{"/p/rascunho.atom", "/p/rascunho/summary.json"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s deu %d, queria 404", path, rec.Code)
		}
		if corp := rec.Header().Get("Cross-Origin-Resource-Policy"); corp != "same-origin" {
			t.Errorf("%s 404 CORP = %q, queria same-origin", path, corp)
		}
		if acao := rec.Header().Get("Access-Control-Allow-Origin"); acao != "" {
			t.Errorf("%s 404 ACAO = %q, queria vazio", path, acao)
		}
	}
}

func TestPublicSubscriptionFlowNeverConfirmsOnGetAndHandlesLimits(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc := &stubStatusPublicV3{
		checkState:   statuspage.ConfirmPending,
		checkTitle:   "Acme Status",
		confirmTitle: "Acme Status",
	}
	cfg := &config.Config{
		RequestTimeout: 5 * time.Second,
		IPHashKey:      []byte("0123456789abcdef0123456789abcdef"),
	}
	h := paginaPublica(ctx, cfg, clk, middleware.NovosOrcamentosEmMemoria(ctx, clk),
		NewPublicPageHandlers(svc, "https://stillon.tech"))

	// GET /confirm nunca confirma
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p/acme/confirm/tok", nil))
	if rec.Code != http.StatusOK || svc.confirmCalls != 0 {
		t.Fatalf("GET /confirm deu %d e confirmCalls=%d", rec.Code, svc.confirmCalls)
	}
	if !strings.Contains(rec.Body.String(), `<form method="post">`) && !strings.Contains(rec.Body.String(), `<form method=post>`) {
		t.Errorf("GET /confirm sem formulário POST: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "form-action 'self'") {
		t.Errorf("CSP sem form-action 'self': %q", rec.Header().Get("Content-Security-Policy"))
	}

	// POST /confirm efetiva confirmação
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/p/acme/confirm/tok", nil))
	if rec.Code != http.StatusOK || svc.confirmCalls != 1 {
		t.Fatalf("POST /confirm deu %d e confirmCalls=%d", rec.Code, svc.confirmCalls)
	}

	// POST /confirm acima da cota devolve 409
	svc.confirmErr = statuspage.ErrSubscriberLimitReached
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/p/acme/confirm/tok", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /confirm acima da cota deu %d, queria 409", rec.Code)
	}

	// GET e POST /unsubscribe chamam Unsubscribe
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p/acme/unsubscribe/tok", nil))
	if rec.Code != http.StatusOK || svc.unsubCalls != 1 {
		t.Fatalf("GET /unsubscribe deu %d, calls=%d", rec.Code, svc.unsubCalls)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/p/acme/unsubscribe/tok", nil))
	if rec.Code != http.StatusOK || svc.unsubCalls != 2 {
		t.Fatalf("POST /unsubscribe deu %d, calls=%d", rec.Code, svc.unsubCalls)
	}

	// POST /subscribe com teto diário atingido -> 429
	svc.subscribeErr = statuspage.ErrDailySubscribeLimit
	req := httptest.NewRequest(http.MethodPost, "/p/acme/subscribe", strings.NewReader("email=a@exemplo.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("POST /subscribe no teto diário deu %d, queria 429", rec.Code)
	}
}
