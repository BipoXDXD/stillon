package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/heartbeat"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type stubAPIKeyAuth struct {
	fn func(ctx context.Context, raw string) (apikeys.AuthenticatedKey, error)
}

func (s stubAPIKeyAuth) Authenticate(ctx context.Context, raw string) (apikeys.AuthenticatedKey, error) {
	return s.fn(ctx, raw)
}

type stubResolver struct{}

func (stubResolver) Scope(_ context.Context, _, _ uuid.UUID) (tenancy.ProjectScope, error) {
	return tenancy.ProjectScope{}, tenancy.ErrProjectNotFound
}

type stubPublicStatus struct {
	view statuspage.View
	err  error
}

func (s stubPublicStatus) Public(_ context.Context, _ string) (statuspage.View, error) {
	return s.view, s.err
}

func TestMiddlewareAPIKeyAuthScopeAndCSRF(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	secret := []byte("segredo-teste-32-bytes-minimos!!")
	projA := uuid.New()
	projB := uuid.New()
	keyID := uuid.New()

	authn := middleware.AuthnWithAPIKeys(secret, clk, stubAPIKeyAuth{
		fn: func(_ context.Context, raw string) (apikeys.AuthenticatedKey, error) {
			if raw == "stillon_pk_valid_read" {
				return apikeys.AuthenticatedKey{ID: keyID, ProjectID: projA, Scope: apikeys.ScopeRead, EmailVerified: true}, nil
			}
			if raw == "stillon_pk_valid_write" {
				return apikeys.AuthenticatedKey{ID: keyID, ProjectID: projA, Scope: apikeys.ScopeWrite, EmailVerified: true}, nil
			}
			return apikeys.AuthenticatedKey{}, apikeys.ErrInvalidToken
		},
	})
	projMW := middleware.ProjetoDoCaminho(stubResolver{})

	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/projects/{projectID}/targets", authn(projMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sc, ok := middleware.Projeto(r.Context())
		if !ok || sc.ProjectID != projA || sc.APIKeyID != keyID {
			t.Fatalf("escopo inesperado: %+v ok=%v", sc, ok)
		}
		w.WriteHeader(http.StatusOK)
	}))))
	mux.Handle("POST /api/v1/projects/{projectID}/targets", middleware.RequireCustomHeader(authn(projMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sc, _ := middleware.Projeto(r.Context())
		if sc.Role != tenancy.RoleMember {
			t.Fatalf("write key esperava RoleMember, veio %q", sc.Role)
		}
		w.WriteHeader(http.StatusCreated)
	})))))

	// Invalid API Key -> 401 unauthorized (never 404).
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projA.String()+"/targets", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_revogada")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token inválido deu %d, queria 401", rec.Code)
	}

	// Cross-project -> 404 not_found.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projB.String()+"/targets", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_read")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("projeto cruzado deu %d, queria 404", rec.Code)
	}

	// Read key on POST (without cookie, so CSRF passes) -> 403 forbidden.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+projA.String()+"/targets", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_read")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read key em POST deu %d, queria 403", rec.Code)
	}

	// Write key on POST without Cookie and without X-Requested-With -> 201.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+projA.String()+"/targets", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_write")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("write key sem cookie nem CSRF header deu %d, queria 201", rec.Code)
	}

	// Write key WITH Cookie and without X-Requested-With -> 403 forbidden.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+projA.String()+"/targets", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_write")
	req.Header.Set("Cookie", "stillon_refresh=abc")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write key com cookie sem CSRF header deu %d, queria 403", rec.Code)
	}

	// HeartbeatHandlers.CronPreview deve aceitar API key via escopo(w, r) e negar outro projeto com 404.
	hb := NewHeartbeatHandlers(heartbeat.NewService(nil, clk), "")
	mux.Handle("GET /api/v1/projects/{projectID}/heartbeats/cron-preview", authn(projMW(http.HandlerFunc(hb.CronPreview))))

	req = httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projA.String()+"/heartbeats/cron-preview?expr=0+3+*+*+*&timezone=UTC", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_read")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cron-preview com API key do projeto deu %d, queria 200: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projB.String()+"/heartbeats/cron-preview?expr=0+3+*+*+*&timezone=UTC", nil)
	req.Header.Set("Authorization", "Bearer stillon_pk_valid_read")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cron-preview em projeto alheio deu %d, queria 404", rec.Code)
	}
}

func TestBadgeHandlerSVGSecurityMetricsAnd404(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clk := clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	cfg := &config.Config{RequestTimeout: 5 * time.Second}

	u1 := 0.9999
	u2 := 0.9997
	view := statuspage.View{
		Title: `<script>alert("xss")</script>`,
		Items: []statuspage.PublicItem{
			{Name: "API", State: statuspage.StateUp, Uptime90: &u1},
			{Name: "Site", State: statuspage.StateUp, Uptime90: &u2},
		},
	}

	t.Run("published status badge headers and XSS escape", func(t *testing.T) {
		h := badgePublico(ctx, cfg, clk, (&BadgeHandlers{svc: stubPublicStatus{view: view}}).Badge)
		req := httptest.NewRequest(http.MethodGet, "/badge/minha-status.svg", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
			t.Fatalf("Cross-Origin-Resource-Policy = %q, want cross-origin", got)
		}
		if got := rec.Header().Get("Content-Type"); got != "image/svg+xml; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60" {
			t.Fatalf("Cache-Control = %q", got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
			t.Fatalf("CSP = %q", got)
		}
		if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
			t.Fatalf("Cross-Origin-Resource-Policy = %q, want cross-origin", got)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "StillOn") || !strings.Contains(body, "No ar") || !strings.Contains(body, badgeCorNoAr) {
			t.Fatalf("SVG inesperado: %s", body)
		}
		if strings.Contains(body, "<script") || strings.Contains(body, "<style") {
			t.Fatalf("SVG contém tag proibida: %s", body)
		}
	})

	t.Run("uptime metric", func(t *testing.T) {
		h := badgePublico(ctx, cfg, clk, (&BadgeHandlers{svc: stubPublicStatus{view: view}}).Badge)
		req := httptest.NewRequest(http.MethodGet, "/badge/minha-status.svg?metric=uptime", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
			t.Fatalf("Cross-Origin-Resource-Policy = %q, want cross-origin", got)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "Uptime 90d") || !strings.Contains(body, "99,98%") {
			t.Fatalf("SVG uptime inesperado: %s", body)
		}
	})

	t.Run("draft or missing returns 404 and missing .svg returns 404", func(t *testing.T) {
		h := badgePublico(ctx, cfg, clk, (&BadgeHandlers{svc: stubPublicStatus{err: statuspage.ErrNotFound}}).Badge)
		for _, path := range []string{"/badge/rascunho.svg", "/badge/sem-extensao"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s deu %d, queria 404", path, rec.Code)
			}
			if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
				t.Errorf("%s Cross-Origin-Resource-Policy = %q, want same-origin", path, got)
			}
		}
	})

	t.Run("escapes dangerous text in SVG", func(t *testing.T) {
		svg := renderBadgeSVG(`A&"<b>`, `<script>1</script>`, badgeCorFora)
		if strings.Contains(svg, "<script>") || strings.Contains(svg, "<b>") {
			t.Fatalf("não escapou HTML/SVG: %s", svg)
		}
	})
}
