package notify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/BipoXDXD/stillon/internal/rotulo"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

const (
	RouteScopeAll      = "all"
	RouteScopeFiltered = "filtered"

	RouteEventOpened      = "opened"
	RouteEventResolved    = "resolved"
	RouteEventTLSExpiring = "tls_expiring"

	// AuditChannelRoutingUpdated é a ação gravada em audit_log ao alterar o
	// roteamento de um canal.
	AuditChannelRoutingUpdated = "channel.routing_updated"
	auditEntityChannel         = "notif_channel"

	DefaultDeliveryPageSize int32 = 50
	MaxDeliveryPageSize     int32 = 100

	MaxRoutingTags       = 50
	MaxRoutingTargets    = 100
	MaxRoutingHeartbeats = 100
)

var (
	allRouteEvents      = []string{RouteEventOpened, RouteEventResolved, RouteEventTLSExpiring}
	validDeliveryStatus = []string{"pending", "sent", "failed", "cancelled"}
	validDeliveryEvents = []string{"opened", "resolved", "reminder", "tls_expiring"}
)

// ChannelRouting define quais monitores e eventos disparam o canal.
type ChannelRouting struct {
	Scope        string
	Events       []string
	Tags         []string
	TargetIDs    []uuid.UUID
	HeartbeatIDs []uuid.UUID
}

// DefaultRouting devolve o roteamento padrão de um canal novo: todos os
// monitores e todos os eventos.
func DefaultRouting() ChannelRouting {
	return ChannelRouting{
		Scope:        RouteScopeAll,
		Events:       slices.Clone(allRouteEvents),
		Tags:         []string{},
		TargetIDs:    []uuid.UUID{},
		HeartbeatIDs: []uuid.UUID{},
	}
}

// RoutingInput é a entrada de PATCH /channels/{id}/routing.
type RoutingInput struct {
	Scope        string
	Events       []string
	Tags         []string
	TargetIDs    []uuid.UUID
	HeartbeatIDs []uuid.UUID
}

// DeliveryFilter filtra GET /channels/{id}/deliveries.
type DeliveryFilter struct {
	Status string
	Event  string
	Before *uuid.UUID
	Limit  int32
}

// Delivery é um item do histórico de entregas do canal (apenas metadados).
type Delivery struct {
	ID         uuid.UUID
	IncidentID *uuid.UUID
	TargetName string
	Event      string
	Status     string
	Attempts   int32
	LastError  *string
	CreatedAt  time.Time
	SentAt     *time.Time
}

func validateRoutingInput(in RoutingInput) (ChannelRouting, error) {
	switch in.Scope {
	case "":
		return ChannelRouting{}, &ValidationError{"scope", ReasonRequired}
	case RouteScopeAll, RouteScopeFiltered:
	default:
		return ChannelRouting{}, &ValidationError{"scope", ReasonInvalid}
	}

	if len(in.Events) == 0 {
		return ChannelRouting{}, &ValidationError{"events", ReasonRequired}
	}
	seenEvents := make(map[string]bool, len(in.Events))
	for _, ev := range in.Events {
		if !slices.Contains(allRouteEvents, ev) {
			return ChannelRouting{}, &ValidationError{"events", ReasonInvalid}
		}
		seenEvents[ev] = true
	}
	events := make([]string, 0, len(seenEvents))
	for _, ev := range allRouteEvents {
		if seenEvents[ev] {
			events = append(events, ev)
		}
	}

	tags := make([]string, 0, len(in.Tags))
	for _, raw := range in.Tags {
		tag, motivo := rotulo.ParseTag(raw)
		if motivo != "" {
			return ChannelRouting{}, &ValidationError{"tags", motivo}
		}
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	tags = slices.Compact(tags)
	if len(tags) > MaxRoutingTags {
		return ChannelRouting{}, &ValidationError{"tags", ReasonOutOfRange}
	}

	targetIDs, err := normalizeUUIDs("target_ids", in.TargetIDs, MaxRoutingTargets)
	if err != nil {
		return ChannelRouting{}, err
	}
	heartbeatIDs, err := normalizeUUIDs("heartbeat_ids", in.HeartbeatIDs, MaxRoutingHeartbeats)
	if err != nil {
		return ChannelRouting{}, err
	}

	if in.Scope == RouteScopeAll {
		tags = []string{}
		targetIDs = []uuid.UUID{}
		heartbeatIDs = []uuid.UUID{}
	}

	return ChannelRouting{
		Scope:        in.Scope,
		Events:       events,
		Tags:         tags,
		TargetIDs:    targetIDs,
		HeartbeatIDs: heartbeatIDs,
	}, nil
}

func normalizeUUIDs(field string, ids []uuid.UUID, maxLen int) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return []uuid.UUID{}, nil
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, &ValidationError{field, ReasonInvalid}
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) > maxLen {
		return nil, &ValidationError{field, ReasonOutOfRange}
	}
	return out, nil
}

func normalizeRouting(scope string, events, tags []string, targetIDs, heartbeatIDs []uuid.UUID) ChannelRouting {
	if scope != RouteScopeAll && scope != RouteScopeFiltered {
		scope = RouteScopeAll
	}
	evSet := make(map[string]bool, len(events))
	for _, ev := range events {
		if slices.Contains(allRouteEvents, ev) {
			evSet[ev] = true
		}
	}
	normEvents := make([]string, 0, len(evSet))
	for _, ev := range allRouteEvents {
		if evSet[ev] {
			normEvents = append(normEvents, ev)
		}
	}
	if len(normEvents) == 0 {
		normEvents = slices.Clone(allRouteEvents)
	}
	if tags == nil {
		tags = []string{}
	}
	if targetIDs == nil {
		targetIDs = []uuid.UUID{}
	}
	if heartbeatIDs == nil {
		heartbeatIDs = []uuid.UUID{}
	}
	return ChannelRouting{
		Scope:        scope,
		Events:       normEvents,
		Tags:         tags,
		TargetIDs:    targetIDs,
		HeartbeatIDs: heartbeatIDs,
	}
}

// UpdateRouting (PermManageChannels) atualiza o roteamento seletivo do canal
// (escopo, eventos, tags, alvos e heartbeats), valida pertencimento ao projeto
// e registra auditoria na mesma transação.
func (s *ChannelService) UpdateRouting(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID, in RoutingInput) (Channel, error) {
	routing, err := validateRoutingInput(in)
	if err != nil {
		return Channel{}, err
	}
	auditID, err := uuid.NewV7()
	if err != nil {
		return Channel{}, fmt.Errorf("gerar id de auditoria: %w", err)
	}
	entity := auditEntityChannel

	var out Channel
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermManageChannels); err != nil {
			return err
		}
		if _, err := q.GetChannel(ctx, db.GetChannelParams{ProjectID: atual.ProjectID, ID: id}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("buscar canal: %w", err)
		}

		if len(routing.TargetIDs) > 0 {
			if err := conferirAlvosDoProjeto(ctx, q, atual.ProjectID, routing.TargetIDs); err != nil {
				return err
			}
		}
		if len(routing.HeartbeatIDs) > 0 {
			if err := conferirHeartbeatsDoProjeto(ctx, q, atual.ProjectID, routing.HeartbeatIDs); err != nil {
				return err
			}
		}

		if _, err := q.UpdateChannelRouting(ctx, db.UpdateChannelRoutingParams{
			ProjectID:   atual.ProjectID,
			ID:          id,
			RouteScope:  routing.Scope,
			RouteEvents: routing.Events,
		}); err != nil {
			return fmt.Errorf("atualizar roteamento do canal: %w", err)
		}

		if err := substituirFiltrosDoCanal(ctx, q, atual.ProjectID, id, routing); err != nil {
			return err
		}

		var auditUserID *uuid.UUID
		if atual.UserID != uuid.Nil {
			auditUserID = &atual.UserID
		}
		if err := q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID:       auditID,
			UserID:   auditUserID,
			Action:   AuditChannelRoutingUpdated,
			Entity:   &entity,
			EntityID: &id,
			At:       s.clk.Now(),
		}); err != nil {
			return fmt.Errorf("auditar %s: %w", AuditChannelRoutingUpdated, err)
		}

		r, err := q.GetChannelView(ctx, db.GetChannelViewParams{ProjectID: atual.ProjectID, ID: id})
		if err != nil {
			return fmt.Errorf("ler canal atualizado: %w", err)
		}
		// Relê os filtros efetivamente persistidos (INSERT ... JOIN omite alvos/
		// heartbeats removidos concorrentemente) para evitar eco defasado.
		gravado, err := s.lerRoteamentoDoCanal(ctx, q, atual.ProjectID, id, r.RouteScope, r.RouteEvents)
		if err != nil {
			return err
		}
		out = s.toChannel(db.ListChannelsRow(r), gravado)
		return nil
	})
	return out, err
}

func substituirFiltrosDoCanal(ctx context.Context, q *db.Queries, projectID, channelID uuid.UUID, routing ChannelRouting) error {
	if err := q.DeleteChannelTags(ctx, db.DeleteChannelTagsParams{ProjectID: projectID, ChannelID: channelID}); err != nil {
		return fmt.Errorf("limpar tags do canal: %w", err)
	}
	if len(routing.Tags) > 0 {
		if err := q.InsertChannelTags(ctx, db.InsertChannelTagsParams{
			ProjectID: projectID, ChannelID: channelID, Tags: routing.Tags,
		}); err != nil {
			return fmt.Errorf("gravar tags do canal: %w", err)
		}
	}

	if err := q.DeleteChannelTargets(ctx, db.DeleteChannelTargetsParams{ProjectID: projectID, ChannelID: channelID}); err != nil {
		return fmt.Errorf("limpar alvos do canal: %w", err)
	}
	if len(routing.TargetIDs) > 0 {
		if err := q.InsertChannelTargets(ctx, db.InsertChannelTargetsParams{
			ProjectID: projectID, ChannelID: channelID, TargetIds: routing.TargetIDs,
		}); err != nil {
			return fmt.Errorf("gravar alvos do canal: %w", err)
		}
	}

	if err := q.DeleteChannelHeartbeats(ctx, db.DeleteChannelHeartbeatsParams{ProjectID: projectID, ChannelID: channelID}); err != nil {
		return fmt.Errorf("limpar heartbeats do canal: %w", err)
	}
	if len(routing.HeartbeatIDs) > 0 {
		if err := q.InsertChannelHeartbeats(ctx, db.InsertChannelHeartbeatsParams{
			ProjectID: projectID, ChannelID: channelID, HeartbeatIds: routing.HeartbeatIDs,
		}); err != nil {
			return fmt.Errorf("gravar heartbeats do canal: %w", err)
		}
	}
	return nil
}

func conferirAlvosDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID, ids []uuid.UUID) error {
	meus, err := q.OwnTargetIDs(ctx, db.OwnTargetIDsParams{ProjectID: projectID, Ids: ids})
	if err != nil {
		return fmt.Errorf("conferir alvos do roteamento: %w", err)
	}
	dono := make(map[uuid.UUID]bool, len(meus))
	for _, id := range meus {
		dono[id] = true
	}
	for _, id := range ids {
		if !dono[id] {
			return &ValidationError{"target_ids", ReasonInvalid}
		}
	}
	return nil
}

func conferirHeartbeatsDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID, ids []uuid.UUID) error {
	meus, err := q.OwnHeartbeatIDs(ctx, db.OwnHeartbeatIDsParams{ProjectID: projectID, Ids: ids})
	if err != nil {
		return fmt.Errorf("conferir heartbeats do roteamento: %w", err)
	}
	dono := make(map[uuid.UUID]bool, len(meus))
	for _, id := range meus {
		dono[id] = true
	}
	for _, id := range ids {
		if !dono[id] {
			return &ValidationError{"heartbeat_ids", ReasonInvalid}
		}
	}
	return nil
}

// ListDeliveries (PermRead) lista o histórico recente de entregas do canal,
// paginado por cursor (created_at, id), com filtros opcionais status e event.
func (s *ChannelService) ListDeliveries(ctx context.Context, scope tenancy.ProjectScope, channelID uuid.UUID, f DeliveryFilter) ([]Delivery, error) {
	if f.Status != "" && !slices.Contains(validDeliveryStatus, f.Status) {
		return nil, &ValidationError{"status", ReasonInvalid}
	}
	if f.Event != "" && !slices.Contains(validDeliveryEvents, f.Event) {
		return nil, &ValidationError{"event", ReasonInvalid}
	}
	limit := f.Limit
	if limit == 0 {
		limit = DefaultDeliveryPageSize
	}
	if limit < 1 || limit > MaxDeliveryPageSize {
		return nil, &ValidationError{"limit", ReasonOutOfRange}
	}

	var statusParam, eventParam *string
	if f.Status != "" {
		statusParam = &f.Status
	}
	if f.Event != "" {
		eventParam = &f.Event
	}

	var out []Delivery
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		if _, err := q.GetChannel(ctx, db.GetChannelParams{ProjectID: atual.ProjectID, ID: channelID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("buscar canal: %w", err)
		}

		var beforeCreatedAt *time.Time
		if f.Before != nil {
			ts, err := q.GetChannelDeliveryCursor(ctx, db.GetChannelDeliveryCursorParams{
				ProjectID: atual.ProjectID, ChannelID: channelID, ID: *f.Before,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				out = []Delivery{}
				return nil
			}
			if err != nil {
				return fmt.Errorf("ler cursor de entregas: %w", err)
			}
			beforeCreatedAt = &ts
		}

		rows, err := q.ListChannelDeliveries(ctx, db.ListChannelDeliveriesParams{
			ProjectID:       atual.ProjectID,
			ChannelID:       channelID,
			Status:          statusParam,
			Event:           eventParam,
			BeforeCreatedAt: beforeCreatedAt,
			BeforeID:        f.Before,
			MaxRows:         limit,
		})
		if err != nil {
			return fmt.Errorf("listar entregas do canal: %w", err)
		}
		out = make([]Delivery, 0, len(rows))
		for _, r := range rows {
			var incID *uuid.UUID
			if r.IncidentID != uuid.Nil {
				id := r.IncidentID
				incID = &id
			}
			out = append(out, Delivery{
				ID:         r.ID,
				IncidentID: incID,
				TargetName: r.TargetName,
				Event:      r.Event,
				Status:     r.Status,
				Attempts:   r.Attempts,
				LastError:  r.LastError,
				CreatedAt:  r.CreatedAt,
				SentAt:     r.SentAt,
			})
		}
		return nil
	})
	return out, err
}

func (s *ChannelService) lerRoteamentoDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) (
	tags map[uuid.UUID][]string,
	targets map[uuid.UUID][]uuid.UUID,
	heartbeats map[uuid.UUID][]uuid.UUID,
	err error,
) {
	tagRows, err := q.ListProjectChannelTags(ctx, projectID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listar tags dos canais: %w", err)
	}
	tags = make(map[uuid.UUID][]string, len(tagRows))
	for _, r := range tagRows {
		tags[r.ChannelID] = append(tags[r.ChannelID], r.Tag)
	}

	targetRows, err := q.ListProjectChannelTargets(ctx, projectID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listar alvos dos canais: %w", err)
	}
	targets = make(map[uuid.UUID][]uuid.UUID, len(targetRows))
	for _, r := range targetRows {
		targets[r.ChannelID] = append(targets[r.ChannelID], r.TargetID)
	}

	hbRows, err := q.ListProjectChannelHeartbeats(ctx, projectID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listar heartbeats dos canais: %w", err)
	}
	heartbeats = make(map[uuid.UUID][]uuid.UUID, len(hbRows))
	for _, r := range hbRows {
		heartbeats[r.ChannelID] = append(heartbeats[r.ChannelID], r.HeartbeatID)
	}
	return tags, targets, heartbeats, nil
}

func (s *ChannelService) lerRoteamentoDoCanal(ctx context.Context, q *db.Queries, projectID, channelID uuid.UUID, scope string, events []string) (ChannelRouting, error) {
	tags, err := q.ListChannelTags(ctx, db.ListChannelTagsParams{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		return ChannelRouting{}, fmt.Errorf("ler tags do canal: %w", err)
	}
	targetIDs, err := q.ListChannelTargets(ctx, db.ListChannelTargetsParams{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		return ChannelRouting{}, fmt.Errorf("ler alvos do canal: %w", err)
	}
	heartbeatIDs, err := q.ListChannelHeartbeats(ctx, db.ListChannelHeartbeatsParams{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		return ChannelRouting{}, fmt.Errorf("ler heartbeats do canal: %w", err)
	}
	return normalizeRouting(scope, events, tags, targetIDs, heartbeatIDs), nil
}
