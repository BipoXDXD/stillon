package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// APIKeyHandlers servem o CRUD de chaves de API de um projeto. Todas as
// operações exigem sessão humana autenticada (nunca uma própria API Key) e
// papel owner no projeto.
type APIKeyHandlers struct {
	svc *apikeys.Service
}

func NewAPIKeyHandlers(svc *apikeys.Service) *APIKeyHandlers {
	return &APIKeyHandlers{svc: svc}
}

type apiKeyResponse struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      string     `json:"scope"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

type createAPIKeyResponse struct {
	apiKeyResponse
	Token string `json:"token"`
}

func toAPIKeyResponse(k apikeys.APIKey) apiKeyResponse {
	return apiKeyResponse{
		ID:         k.ID.String(),
		ProjectID:  k.ProjectID.String(),
		Name:       k.Name,
		Prefix:     k.Prefix,
		Scope:      string(k.Scope),
		LastUsedAt: k.LastUsedAt,
		CreatedAt:  k.CreatedAt,
	}
}

// List é GET /api/v1/projects/{projectID}/api-keys.
func (h *APIKeyHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	keys, err := h.svc.List(r.Context(), sc)
	if h.falhou(w, r, "listar chaves de API", err) {
		return
	}
	items := make([]apiKeyResponse, 0, len(keys))
	for _, k := range keys {
		items = append(items, toAPIKeyResponse(k))
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Create é POST /api/v1/projects/{projectID}/api-keys com {"name","scope"}.
// Devolve 201 com o token completo em texto claro uma única vez.
func (h *APIKeyHandlers) Create(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	var req struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key, token, err := h.svc.Create(r.Context(), sc, req.Name, req.Scope)
	if h.falhou(w, r, "criar chave de API", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, createAPIKeyResponse{
		apiKeyResponse: toAPIKeyResponse(key),
		Token:          token,
	})
}

// Revoke é DELETE /api/v1/projects/{projectID}/api-keys/{id}.
func (h *APIKeyHandlers) Revoke(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		apierr.WriteError(w, r, apierr.CodeNotFound)
		return
	}
	if h.falhou(w, r, "revogar chave de API", h.svc.Revoke(r.Context(), sc, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *APIKeyHandlers) falhou(w http.ResponseWriter, r *http.Request, op string, err error) bool {
	var verr *apikeys.ValidationError
	switch {
	case err == nil:
		return false
	case errors.As(err, &verr):
		fields := make([]apierr.FieldError, 0, len(verr.Fields))
		for _, f := range verr.Fields {
			fields = append(fields, apierr.FieldError{Field: f.Field, Reason: f.Reason})
		}
		apierr.WriteValidation(w, r, fields)
	case errors.Is(err, apikeys.ErrLimitReached):
		apierr.WriteError(w, r, apierr.CodeAPIKeyLimit)
	case errors.Is(err, apikeys.ErrNotFound),
		errors.Is(err, tenancy.ErrNotMember),
		errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
	default:
		erroInterno(w, r, op, err)
	}
	return true
}
