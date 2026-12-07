package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type ChannelHandlers struct {
	svc *notify.ChannelService
}

func NewChannelHandlers(svc *notify.ChannelService) *ChannelHandlers {
	return &ChannelHandlers{svc: svc}
}

type channelRequest struct {
	Kind  string `json:"kind"`
	URL   string `json:"url"`
	Email string `json:"email"`
}

type channelRoutingResponse struct {
	Scope        string   `json:"scope"`
	Events       []string `json:"events"`
	Tags         []string `json:"tags"`
	TargetIDs    []string `json:"target_ids"`
	HeartbeatIDs []string `json:"heartbeat_ids"`
}

// channelResponse não tem campo para o destino: só o hint. Nenhuma mudança
// no domínio faz a URL do webhook ou o endereço aparecerem aqui.
type channelResponse struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Hint      string    `json:"hint"`
	Status    string    `json:"status"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	// A última falha definitiva de envio, null se nunca houve. Continua
	// aqui depois que o canal volta a entregar: o status diz o presente, e
	// estes dois, o que aconteceu.
	LastError     *string                `json:"last_error"`
	LastFailureAt *time.Time             `json:"last_failure_at"`
	Routing       channelRoutingResponse `json:"routing"`
}

// channelCreatedResponse inclui o segredo de assinatura em claro apenas uma
// única vez na resposta da criação de um canal webhook.
type channelCreatedResponse struct {
	channelResponse
	SigningSecret string `json:"signing_secret"`
}

type channelRoutingRequest struct {
	Scope        string      `json:"scope"`
	Events       []string    `json:"events"`
	Tags         []string    `json:"tags"`
	TargetIDs    []uuid.UUID `json:"target_ids"`
	HeartbeatIDs []uuid.UUID `json:"heartbeat_ids"`
}

type channelDeliveryResponse struct {
	ID         string     `json:"id"`
	IncidentID *string    `json:"incident_id"`
	TargetName string     `json:"target_name"`
	Event      string     `json:"event"`
	Status     string     `json:"status"`
	Attempts   int32      `json:"attempts"`
	LastError  *string    `json:"last_error"`
	CreatedAt  time.Time  `json:"created_at"`
	SentAt     *time.Time `json:"sent_at"`
}

type channelDeliveryListResponse struct {
	Items      []channelDeliveryResponse `json:"items"`
	NextCursor string                    `json:"next_cursor,omitempty"`
}

func toChannelRoutingResponse(r notify.ChannelRouting) channelRoutingResponse {
	scope := r.Scope
	if scope == "" {
		scope = notify.RouteScopeAll
	}
	events := slices.Clone(r.Events)
	if len(events) == 0 {
		events = notify.DefaultRouting().Events
	}
	tags := slices.Clone(r.Tags)
	if tags == nil {
		tags = []string{}
	}
	targetIDs := make([]string, 0, len(r.TargetIDs))
	for _, id := range r.TargetIDs {
		targetIDs = append(targetIDs, id.String())
	}
	heartbeatIDs := make([]string, 0, len(r.HeartbeatIDs))
	for _, id := range r.HeartbeatIDs {
		heartbeatIDs = append(heartbeatIDs, id.String())
	}
	return channelRoutingResponse{
		Scope:        scope,
		Events:       events,
		Tags:         tags,
		TargetIDs:    targetIDs,
		HeartbeatIDs: heartbeatIDs,
	}
}

func toChannelResponse(c notify.Channel) channelResponse {
	r := channelResponse{
		ID: c.ID.String(), Kind: string(c.Kind), Hint: c.Hint, Status: string(c.Status),
		Enabled: c.Enabled, CreatedAt: c.CreatedAt,
		Routing: toChannelRoutingResponse(c.Routing),
	}
	if !c.LastFailureAt.IsZero() {
		motivo, em := string(c.LastError), c.LastFailureAt
		r.LastError, r.LastFailureAt = &motivo, &em
	}
	return r
}

func toChannelDeliveryResponse(d notify.Delivery) channelDeliveryResponse {
	var incID *string
	if d.IncidentID != nil {
		s := d.IncidentID.String()
		incID = &s
	}
	return channelDeliveryResponse{
		ID:         d.ID.String(),
		IncidentID: incID,
		TargetName: d.TargetName,
		Event:      d.Event,
		Status:     d.Status,
		Attempts:   d.Attempts,
		LastError:  d.LastError,
		CreatedAt:  d.CreatedAt,
		SentAt:     d.SentAt,
	}
}

func (h *ChannelHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	cs, err := h.svc.List(r.Context(), sc)
	if h.falhou(w, r, "listar canais", err) {
		return
	}
	items := make([]channelResponse, 0, len(cs))
	for _, c := range cs {
		items = append(items, toChannelResponse(c))
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *ChannelHandlers) Create(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	var req channelRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	c, err := h.svc.Create(r.Context(), sc, notify.ChannelInput{
		Kind: notify.Kind(req.Kind), URL: req.URL, Email: req.Email,
	})
	if h.falhou(w, r, "criar canal", err) {
		return
	}
	if len(c.SigningSecret) > 0 {
		apierr.WriteJSON(w, http.StatusCreated, channelCreatedResponse{
			channelResponse: toChannelResponse(c),
			SigningSecret:   string(c.SigningSecret.Reveal()),
		})
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toChannelResponse(c))
}

func (h *ChannelHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	if h.falhou(w, r, "apagar canal", h.svc.Delete(r.Context(), sc, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetEnabled é PATCH /channels/{id} com {"enabled": bool}: pausa ou retoma o
// canal e devolve o canal no formato de um item de GET /channels.
//
// O corpo é estrito como o dos outros PATCH: campo desconhecido é 400 (sem
// fields, porque o nome do campo vem do cliente e não ecoa: vocabulário
// fechado). Sem enabled é required; enabled que não é booleano, null inclusive,
// é invalid. Um null aceito viraria false e pausaria o canal por engano.
func (h *ChannelHandlers) SetEnabled(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled json.RawMessage `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Enabled) == 0 {
		campoInvalido(w, r, "enabled", notify.ReasonRequired)
		return
	}
	var enabled *bool
	if err := json.Unmarshal(req.Enabled, &enabled); err != nil || enabled == nil {
		campoInvalido(w, r, "enabled", notify.ReasonInvalid)
		return
	}
	c, err := h.svc.SetEnabled(r.Context(), sc, id, *enabled)
	if h.falhou(w, r, "pausar canal", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toChannelResponse(c))
}

func (h *ChannelHandlers) Resend(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	if h.falhou(w, r, "reenviar verificação", h.svc.ResendVerification(r.Context(), sc, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdateRouting é PATCH /channels/{id}/routing.
func (h *ChannelHandlers) UpdateRouting(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req channelRoutingRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	c, err := h.svc.UpdateRouting(r.Context(), sc, id, notify.RoutingInput{
		Scope:        req.Scope,
		Events:       req.Events,
		Tags:         req.Tags,
		TargetIDs:    req.TargetIDs,
		HeartbeatIDs: req.HeartbeatIDs,
	})
	if h.falhou(w, r, "atualizar roteamento do canal", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toChannelResponse(c))
}

var (
	parametrosDasEntregasDoCanal = []string{"status", "event", "cursor", "limit"}
	statusPermitidosDeEntrega    = []string{"pending", "sent", "failed", "cancelled"}
	eventosPermitidosDeEntrega   = []string{"opened", "resolved", "reminder", "tls_expiring"}
)

// Deliveries é GET /channels/{id}/deliveries?status=&event=&cursor=&limit=.
func (h *ChannelHandlers) Deliveries(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	q, ok := consultaPermitida(w, r, parametrosDasEntregasDoCanal)
	if !ok {
		return
	}
	limite, cursor, ok := paginaDe(w, r, q, notify.DefaultDeliveryPageSize, notify.MaxDeliveryPageSize)
	if !ok {
		return
	}
	status := q.Get("status")
	if status != "" && !slices.Contains(statusPermitidosDeEntrega, status) {
		campoInvalido(w, r, "status", notify.ReasonInvalid)
		return
	}
	event := q.Get("event")
	if event != "" && !slices.Contains(eventosPermitidosDeEntrega, event) {
		campoInvalido(w, r, "event", notify.ReasonInvalid)
		return
	}
	items, err := h.svc.ListDeliveries(r.Context(), sc, id, notify.DeliveryFilter{
		Status: status,
		Event:  event,
		Before: cursor,
		Limit:  limite,
	})
	if h.falhou(w, r, "listar entregas do canal", err) {
		return
	}
	resp := channelDeliveryListResponse{
		Items:      make([]channelDeliveryResponse, 0, len(items)),
		NextCursor: proximoCursor(items, limite, func(d notify.Delivery) uuid.UUID { return d.ID }),
	}
	for _, d := range items {
		resp.Items = append(resp.Items, toChannelDeliveryResponse(d))
	}
	apierr.WriteJSON(w, http.StatusOK, resp)
}

// falhou traduz o erro do serviço. Projeto sem pertença (ErrProjectNotFound,
// da transação) é o mesmo 404 de canal inexistente; papel sem a permissão é
// 403.
func (h *ChannelHandlers) falhou(w http.ResponseWriter, r *http.Request, op string, err error) bool {
	if err == nil {
		return false
	}
	var verr *notify.ValidationError
	switch {
	case errors.As(err, &verr):
		campoInvalido(w, r, verr.Field, verr.Reason)
	case errors.Is(err, notify.ErrNotFound), errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
	case errors.Is(err, notify.ErrLimitReached):
		apierr.WriteError(w, r, apierr.CodeChannelLimit)
	case errors.Is(err, notify.ErrNotPending):
		apierr.WriteError(w, r, apierr.CodeChannelNotPending)
	case errors.Is(err, notify.ErrDeliveryFailed):
		apierr.WriteError(w, r, apierr.CodeDeliveryFailed)
	default:
		erroInterno(w, r, op, err)
	}
	return true
}
