package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	openapispec "github.com/BipoXDXD/stillon/api"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/httpapi"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// TestOpenAPICobreTodasAsRotasV1 garante que toda rota /api/v1/... registrada no
// ServeMux consta com o mesmo método HTTP em api/openapi.yaml (anti-drift).
func TestOpenAPICobreTodasAsRotasV1(t *testing.T) {
	var doc struct {
		OpenAPI string                       `yaml:"openapi"`
		Paths   map[string]map[string]any    `yaml:"paths"`
	}
	if err := yaml.Unmarshal(openapispec.OpenAPIYAML, &doc); err != nil {
		t.Fatalf("parsear api/openapi.yaml: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.1.") {
		t.Fatalf("openapi = %q, queria 3.1.x", doc.OpenAPI)
	}

	var noSpec []string
	for path, methods := range doc.Paths {
		if !strings.HasPrefix(path, "/api/v1/") {
			continue
		}
		for method := range methods {
			m := strings.ToUpper(method)
			if slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, m) {
				noSpec = append(noSpec, m+" "+path)
			}
		}
	}
	slices.Sort(noSpec)

	var noRouter []string
	for _, rota := range rotasRegistradas(t) {
		_, caminho, _ := strings.Cut(rota, " ")
		if strings.HasPrefix(caminho, "/api/v1/") {
			noRouter = append(noRouter, rota)
		}
	}
	slices.Sort(noRouter)

	for _, r := range noRouter {
		if !slices.Contains(noSpec, r) {
			t.Errorf("rota %q registrada no router mas ausente em api/openapi.yaml", r)
		}
	}
	for _, r := range noSpec {
		if !slices.Contains(noRouter, r) {
			t.Errorf("rota %q listada em api/openapi.yaml mas ausente no router", r)
		}
	}
}

func TestDocsAndOpenAPIEndpoints(t *testing.T) {
	rotas := rotasSemBanco(t, configSemBanco(5*time.Second), nil)

	reqYAML := httptest.NewRequest(http.MethodGet, "/api/openapi.yaml", nil)
	recYAML := httptest.NewRecorder()
	rotas.ServeHTTP(recYAML, reqYAML)
	if recYAML.Code != http.StatusOK {
		t.Fatalf("GET /api/openapi.yaml deu %d, queria 200", recYAML.Code)
	}
	if ct := recYAML.Header().Get("Content-Type"); !strings.Contains(ct, "yaml") {
		t.Fatalf("Content-Type YAML = %q", ct)
	}
	if !strings.Contains(recYAML.Body.String(), "openapi: 3.1.0") {
		t.Fatalf("YAML sem openapi 3.1.0")
	}

	reqDocs := httptest.NewRequest(http.MethodGet, "/api/docs", nil)
	recDocs := httptest.NewRecorder()
	rotas.ServeHTTP(recDocs, reqDocs)
	if recDocs.Code != http.StatusOK {
		t.Fatalf("GET /api/docs deu %d, queria 200", recDocs.Code)
	}
	if ct := recDocs.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type docs = %q", ct)
	}
	csp := recDocs.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "style-src 'sha256-") {
		t.Fatalf("CSP inesperada em /api/docs: %q", csp)
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("CSP não pode liberar unsafe-inline/unsafe-eval: %q", csp)
	}
	body := recDocs.Body.String()
	if strings.Contains(strings.ToLower(body), "<script") {
		t.Fatalf("/api/docs não pode conter <script>")
	}
	if strings.Contains(body, "https://") || strings.Contains(body, "http://") {
		t.Fatalf("/api/docs não pode depender de CDN externa")
	}
	for _, esperado := range []string{"StillOn API", "/api/openapi.yaml", "/api/v1/projects/{projectID}/audit-logs"} {
		if !strings.Contains(body, esperado) {
			t.Errorf("/api/docs não contém %q", esperado)
		}
	}

	// HEAD deve devolver 200 sem corpo.
	reqHead := httptest.NewRequest(http.MethodHead, "/api/docs", nil)
	recHead := httptest.NewRecorder()
	rotas.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD /api/docs deu %d len=%d", recHead.Code, recHead.Body.Len())
	}
}

type stubAuditReader struct {
	fn func(ctx context.Context, scope tenancy.ProjectScope, f storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error)
}

func (s stubAuditReader) List(ctx context.Context, scope tenancy.ProjectScope, f storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error) {
	return s.fn(ctx, scope, f)
}

type stubProjResolver struct{ role tenancy.Role }

func (s stubProjResolver) Scope(_ context.Context, userID, projectID uuid.UUID) (tenancy.ProjectScope, error) {
	return tenancy.ProjectScope{ProjectID: projectID, UserID: userID, Role: s.role}, nil
}

func TestAuditHandlersValidationAndAuth_Unit(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	secret := []byte("segredo-teste-32-bytes-minimos!!")
	userID := uuid.New()
	projID := uuid.New()
	tok, err := auth.NewAccessToken(secret, userID, uuid.New(), clk.Now())
	if err != nil {
		t.Fatal(err)
	}

	authn := middleware.Authn(secret, clk)
	projMW := middleware.ProjetoDoCaminho(stubProjResolver{role: tenancy.RoleOwner})

	var ultimoFiltro storage.AuditFilter
	ent := "target"
	entID := uuid.New()
	keyID := uuid.New()
	keyName := "Deploy CI"
	keyPrefix := "stillon_pk_abcd"
	h := httpapi.NewAuditHandlers(stubAuditReader{
		fn: func(_ context.Context, _ tenancy.ProjectScope, f storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error) {
			ultimoFiltro = f
			return []storage.ProjectAuditEntry{
				{
					ID:           uuid.New(),
					Action:       "target.created",
					Entity:       &ent,
					EntityID:     &entID,
					ActorType:    "api_key",
					APIKeyID:     &keyID,
					APIKeyName:   &keyName,
					APIKeyPrefix: &keyPrefix,
					At:           clk.Now(),
				},
			}, true, nil
		},
	})
	handler := authn(projMW(http.HandlerFunc(h.List)))

	// Sucesso com filtros e next_cursor.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projID.String()+"/audit-logs?action=target.created&entity=target&limit=10", nil)
	req.SetPathValue("projectID", projID.String())
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET audit-logs deu %d: %s", rec.Code, rec.Body.String())
	}
	if ultimoFiltro.Action == nil || *ultimoFiltro.Action != "target.created" ||
		ultimoFiltro.Entity == nil || *ultimoFiltro.Entity != "target" || ultimoFiltro.Limit != 10 {
		t.Fatalf("filtro inesperado: %+v", ultimoFiltro)
	}
	if strings.Contains(rec.Body.String(), "ip_hash") {
		t.Fatalf("resposta não pode conter ip_hash: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"next_cursor"`) {
		t.Fatalf("esperava next_cursor com hasMore=true: %s", rec.Body.String())
	}

	// Parâmetro desconhecido -> 400.
	reqBadParam := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projID.String()+"/audit-logs?extra=1", nil)
	reqBadParam.SetPathValue("projectID", projID.String())
	reqBadParam.Header.Set("Authorization", "Bearer "+tok)
	recBadParam := httptest.NewRecorder()
	handler.ServeHTTP(recBadParam, reqBadParam)
	if recBadParam.Code != http.StatusBadRequest {
		t.Fatalf("parâmetro extra deu %d, queria 400", recBadParam.Code)
	}

	// Cursor malformado -> 400.
	reqBadCur := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projID.String()+"/audit-logs?cursor=nao-valido", nil)
	reqBadCur.SetPathValue("projectID", projID.String())
	reqBadCur.Header.Set("Authorization", "Bearer "+tok)
	recBadCur := httptest.NewRecorder()
	handler.ServeHTTP(recBadCur, reqBadCur)
	if recBadCur.Code != http.StatusBadRequest {
		t.Fatalf("cursor inválido deu %d, queria 400", recBadCur.Code)
	}

	// Papel forbidden do serviço -> 403.
	hForb := httpapi.NewAuditHandlers(stubAuditReader{
		fn: func(_ context.Context, _ tenancy.ProjectScope, _ storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error) {
			return nil, false, tenancy.ErrForbidden
		},
	})
	reqForb := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projID.String()+"/audit-logs", nil)
	reqForb.SetPathValue("projectID", projID.String())
	reqForb.Header.Set("Authorization", "Bearer "+tok)
	recForb := httptest.NewRecorder()
	authn(projMW(http.HandlerFunc(hForb.List))).ServeHTTP(recForb, reqForb)
	if recForb.Code != http.StatusForbidden {
		t.Fatalf("ErrForbidden deu %d, queria 403", recForb.Code)
	}

	// Erro inesperado -> 500 sem detalhes.
	hErr := httpapi.NewAuditHandlers(stubAuditReader{
		fn: func(_ context.Context, _ tenancy.ProjectScope, _ storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error) {
			return nil, false, errors.New("falha sql")
		},
	})
	reqErr := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+projID.String()+"/audit-logs", nil)
	reqErr.SetPathValue("projectID", projID.String())
	reqErr.Header.Set("Authorization", "Bearer "+tok)
	recErr := httptest.NewRecorder()
	authn(projMW(http.HandlerFunc(hErr.List))).ServeHTTP(recErr, reqErr)
	if recErr.Code != http.StatusInternalServerError || strings.Contains(recErr.Body.String(), "falha sql") {
		t.Fatalf("erro interno vazou ou status errado: %d %s", recErr.Code, recErr.Body.String())
	}
}
