package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// StatusPageHandlers servem o cadastro do dono (spec §9). A API é no
// plural, como a §9, mas cada projeto tem uma página só (00046): GET devolve
// uma lista de zero ou um item.
type StatusPageHandlers struct {
	svc          *statuspage.Service
	baseURL      string
	emailEnabled bool
}

func NewStatusPageHandlers(svc *statuspage.Service, publicBaseURL string, emailEnabled bool) *StatusPageHandlers {
	return &StatusPageHandlers{svc: svc, baseURL: strings.TrimSuffix(publicBaseURL, "/"), emailEnabled: emailEnabled}
}

type statusPageItemJSON struct {
	TargetID    uuid.UUID `json:"target_id"`
	DisplayName string    `json:"display_name"`
	GroupName   string    `json:"group_name"`
}

type statusPageRequest struct {
	Slug               string               `json:"slug"`
	Title              string               `json:"title"`
	Published          bool                 `json:"published"`
	AllowSubscriptions bool                 `json:"allow_subscriptions"`
	Items              []statusPageItemJSON `json:"items"`
}

type statusPagePatchRequest struct {
	Slug               optional[string]               `json:"slug"`
	Title              optional[string]               `json:"title"`
	Published          optional[bool]                 `json:"published"`
	AllowSubscriptions optional[bool]                 `json:"allow_subscriptions"`
	Items              optional[[]statusPageItemJSON] `json:"items"`
}

type statusPageResponse struct {
	ID                    string               `json:"id"`
	Slug                  string               `json:"slug"`
	Title                 string               `json:"title"`
	Published             bool                 `json:"published"`
	AllowSubscriptions    bool                 `json:"allow_subscriptions"`
	ActiveSubscriberCount int64                `json:"active_subscriber_count"`
	EmailEnabled          bool                 `json:"email_enabled"`
	Items                 []statusPageItemJSON `json:"items"`
	// PublicURL é o link que o painel mostra (spec §11.3). Existe mesmo em
	// rascunho: o dono vê o endereço antes de publicar, e ele dá 404 até lá.
	PublicURL string    `json:"public_url"`
	CreatedAt time.Time `json:"created_at"`
}

func (h *StatusPageHandlers) toResponse(p statuspage.Page) statusPageResponse {
	items := make([]statusPageItemJSON, 0, len(p.Items))
	for _, it := range p.Items {
		items = append(items, statusPageItemJSON{
			TargetID: it.TargetID, DisplayName: it.DisplayName, GroupName: it.GroupName,
		})
	}
	return statusPageResponse{
		ID: p.ID.String(), Slug: p.Slug, Title: p.Title, Published: p.Published,
		AllowSubscriptions: p.AllowSubscriptions, ActiveSubscriberCount: p.ActiveSubscriberCount,
		EmailEnabled: h.emailEnabled, Items: items,
		PublicURL: h.baseURL + "/p/" + p.Slug, CreatedAt: p.CreatedAt,
	}
}

func paraItens(in []statusPageItemJSON) []statuspage.Item {
	out := make([]statuspage.Item, 0, len(in))
	for _, it := range in {
		out = append(out, statuspage.Item{
			TargetID: it.TargetID, DisplayName: it.DisplayName, GroupName: it.GroupName,
		})
	}
	return out
}

func (h *StatusPageHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	items := []statusPageResponse{}
	p, err := h.svc.Get(r.Context(), sc)
	switch {
	case errors.Is(err, statuspage.ErrNotFound):
	case h.falhou(w, r, "buscar status page", err):
		return
	default:
		items = append(items, h.toResponse(p))
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "email_enabled": h.emailEnabled})
}

func (h *StatusPageHandlers) Create(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	var req statusPageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := h.svc.Create(r.Context(), sc, statuspage.Input{
		Slug: req.Slug, Title: req.Title, Published: req.Published,
		AllowSubscriptions: req.AllowSubscriptions, Items: paraItens(req.Items),
	})
	if h.falhou(w, r, "criar status page", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, h.toResponse(p))
}

func (h *StatusPageHandlers) Update(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req statusPagePatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if recusouNulo(w, r, []campoDoPatch{
		{"slug", req.Slug.Null}, {"title", req.Title.Null},
		{"published", req.Published.Null}, {"allow_subscriptions", req.AllowSubscriptions.Null},
		{"items", req.Items.Null},
	}) {
		return
	}
	patch := statuspage.Patch{
		Slug:               req.Slug.ponteiro(),
		Title:              req.Title.ponteiro(),
		Published:          req.Published.ponteiro(),
		AllowSubscriptions: req.AllowSubscriptions.ponteiro(),
	}
	if req.Items.Set {
		itens := paraItens(req.Items.Value)
		patch.Items = &itens
	}
	p, err := h.svc.Update(r.Context(), sc, id, patch)
	if h.falhou(w, r, "atualizar status page", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, h.toResponse(p))
}

// falhou traduz o erro do domínio. Os campos de validação são vocabulário
// fechado; "items[3].display_name" leva só a posição, nunca o conteúdo.
// Projeto sem pertença (ErrProjectNotFound, da transação) é o mesmo 404 de
// página inexistente; papel sem a permissão é 403.
func (h *StatusPageHandlers) falhou(w http.ResponseWriter, r *http.Request, op string, err error) bool {
	if err == nil {
		return false
	}
	var verr *statuspage.ValidationError
	switch {
	case errors.As(err, &verr):
		campos := make([]apierr.FieldError, 0, len(verr.Fields))
		for _, f := range verr.Fields {
			campos = append(campos, apierr.FieldError{Field: f.Field, Reason: f.Reason})
		}
		apierr.WriteValidation(w, r, campos)
	case errors.Is(err, statuspage.ErrNotFound), errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
	case errors.Is(err, statuspage.ErrExists):
		apierr.WriteError(w, r, apierr.CodeStatusPageExists)
	case errors.Is(err, statuspage.ErrSlugTaken):
		apierr.WriteError(w, r, apierr.CodeSlugTaken)
	default:
		erroInterno(w, r, op, err)
	}
	return true
}
