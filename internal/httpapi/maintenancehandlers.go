package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type MaintenanceHandlers struct {
	svc *maintenance.Service
}

func NewMaintenanceHandlers(svc *maintenance.Service) *MaintenanceHandlers {
	return &MaintenanceHandlers{svc: svc}
}

type createMaintenanceRequest struct {
	Title     string      `json:"title"`
	Message   string      `json:"message"`
	StartsAt  time.Time   `json:"starts_at"`
	EndsAt    time.Time   `json:"ends_at"`
	Scope     string      `json:"scope"`
	TargetIDs []uuid.UUID `json:"target_ids"`
}

type statusUpdateRequest struct {
	Status string `json:"status"`
	Body   string `json:"body"`
}

type statusUpdateResponse struct {
	ID            string    `json:"id"`
	IncidentID    *string   `json:"incident_id,omitempty"`
	MaintenanceID *string   `json:"maintenance_id,omitempty"`
	Status        string    `json:"status"`
	Body          string    `json:"body"`
	CreatedAt     time.Time `json:"created_at"`
}

type maintenanceResponse struct {
	ID        string                 `json:"id"`
	Title     string                 `json:"title"`
	Message   string                 `json:"message"`
	StartsAt  time.Time              `json:"starts_at"`
	EndsAt    time.Time              `json:"ends_at"`
	Scope     string                 `json:"scope"`
	TargetIDs []string               `json:"target_ids"`
	Updates   []statusUpdateResponse `json:"updates"`
	CreatedAt time.Time              `json:"created_at"`
}

func toStatusUpdateResponse(u maintenance.StatusUpdate) statusUpdateResponse {
	resp := statusUpdateResponse{
		ID:        u.ID.String(),
		Status:    u.Status,
		Body:      u.Body,
		CreatedAt: u.CreatedAt,
	}
	if u.IncidentID != nil {
		s := u.IncidentID.String()
		resp.IncidentID = &s
	}
	if u.MaintenanceID != nil {
		s := u.MaintenanceID.String()
		resp.MaintenanceID = &s
	}
	return resp
}

func toMaintenanceResponse(m maintenance.Maintenance) maintenanceResponse {
	targetIDs := make([]string, 0, len(m.TargetIDs))
	for _, id := range m.TargetIDs {
		targetIDs = append(targetIDs, id.String())
	}
	updates := make([]statusUpdateResponse, 0, len(m.Updates))
	for _, u := range m.Updates {
		updates = append(updates, toStatusUpdateResponse(u))
	}
	return maintenanceResponse{
		ID:        m.ID.String(),
		Title:     m.Title,
		Message:   m.Message,
		StartsAt:  m.StartsAt,
		EndsAt:    m.EndsAt,
		Scope:     m.Scope,
		TargetIDs: targetIDs,
		Updates:   updates,
		CreatedAt: m.CreatedAt,
	}
}

func (h *MaintenanceHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	items, err := h.svc.List(r.Context(), sc)
	if h.falhou(w, r, "listar manutenções", err) {
		return
	}
	resp := make([]maintenanceResponse, 0, len(items))
	for _, m := range items {
		resp = append(resp, toMaintenanceResponse(m))
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": resp})
}

func (h *MaintenanceHandlers) Create(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	var req createMaintenanceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	m, err := h.svc.Create(r.Context(), sc, maintenance.Input{
		Title:     req.Title,
		Message:   req.Message,
		StartsAt:  req.StartsAt,
		EndsAt:    req.EndsAt,
		Scope:     req.Scope,
		TargetIDs: req.TargetIDs,
	})
	if h.falhou(w, r, "criar manutenção", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toMaintenanceResponse(m))
}

func (h *MaintenanceHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), sc, id); h.falhou(w, r, "apagar manutenção", err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *MaintenanceHandlers) AddMaintenanceUpdate(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req statusUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := h.svc.AddMaintenanceUpdate(r.Context(), sc, id, maintenance.UpdateInput{
		Status: req.Status,
		Body:   req.Body,
	})
	if h.falhou(w, r, "publicar atualização da manutenção", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toStatusUpdateResponse(u))
}

func (h *MaintenanceHandlers) AddIncidentUpdate(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req statusUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := h.svc.AddIncidentUpdate(r.Context(), sc, id, maintenance.UpdateInput{
		Status: req.Status,
		Body:   req.Body,
	})
	if h.falhou(w, r, "publicar atualização do incidente", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toStatusUpdateResponse(u))
}

func (h *MaintenanceHandlers) falhou(w http.ResponseWriter, r *http.Request, op string, err error) bool {
	if err == nil {
		return false
	}
	var verr *maintenance.ValidationError
	switch {
	case errors.As(err, &verr):
		campos := make([]apierr.FieldError, 0, len(verr.Fields))
		for _, f := range verr.Fields {
			campos = append(campos, apierr.FieldError{Field: f.Field, Reason: f.Reason})
		}
		apierr.WriteValidation(w, r, campos)
	case errors.Is(err, maintenance.ErrNotFound), errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
	case errors.Is(err, maintenance.ErrLimitReached):
		apierr.WriteError(w, r, apierr.CodeMaintenanceLimit)
	default:
		erroInterno(w, r, op, err)
	}
	return true
}
