package maintenance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// Service gerencia janelas de manutenção e updates manuais no escopo de projeto.
type Service struct {
	pool              *pgxpool.Pool
	clk               clock.Clock
	aoInvalidarPagina func(...string)
}

// Opcao ajusta o Service na criação.
type Opcao func(*Service)

// ComAoInvalidarPaginaPublica registra o callback chamado após o commit quando
// uma escrita pode alterar a página pública publicada do projeto.
func ComAoInvalidarPaginaPublica(fn func(...string)) Opcao {
	return func(s *Service) { s.aoInvalidarPagina = fn }
}

func NewService(pool *pgxpool.Pool, clk clock.Clock, opcoes ...Opcao) *Service {
	s := &Service{pool: pool, clk: clk}
	for _, o := range opcoes {
		o(s)
	}
	return s
}

// List (PermRead) lista as janelas de manutenção do projeto com seus alvos e
// atualizações manuais.
func (s *Service) List(ctx context.Context, scope tenancy.ProjectScope) ([]Maintenance, error) {
	var out []Maintenance
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		rows, err := q.ListMaintenanceWindows(ctx, db.ListMaintenanceWindowsParams{
			ProjectID: atual.ProjectID,
			MaxRows:   maxListRows,
		})
		if err != nil {
			return fmt.Errorf("listar manutenções: %w", err)
		}
		out = make([]Maintenance, 0, len(rows))
		if len(rows) == 0 {
			return nil
		}

		ids := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}

		alvosPorManutencao := make(map[uuid.UUID][]uuid.UUID, len(rows))
		targetRows, err := q.ListMaintenanceWindowTargets(ctx, db.ListMaintenanceWindowTargetsParams{
			ProjectID:      atual.ProjectID,
			MaintenanceIds: ids,
		})
		if err != nil {
			return fmt.Errorf("listar alvos das manutenções: %w", err)
		}
		for _, tr := range targetRows {
			alvosPorManutencao[tr.MaintenanceID] = append(alvosPorManutencao[tr.MaintenanceID], tr.TargetID)
		}

		updatesPorManutencao := make(map[uuid.UUID][]StatusUpdate, len(rows))
		updateRows, err := q.ListStatusUpdatesByMaintenances(ctx, db.ListStatusUpdatesByMaintenancesParams{
			ProjectID:      atual.ProjectID,
			MaintenanceIds: ids,
		})
		if err != nil {
			return fmt.Errorf("listar atualizações das manutenções: %w", err)
		}
		for _, ur := range updateRows {
			if ur.MaintenanceID == nil {
				continue
			}
			updatesPorManutencao[*ur.MaintenanceID] = append(updatesPorManutencao[*ur.MaintenanceID], toStatusUpdate(ur))
		}

		for _, r := range rows {
			targetIDs := alvosPorManutencao[r.ID]
			if targetIDs == nil {
				targetIDs = []uuid.UUID{}
			}
			updates := updatesPorManutencao[r.ID]
			if updates == nil {
				updates = []StatusUpdate{}
			}
			out = append(out, Maintenance{
				ID:        r.ID,
				Title:     r.Title,
				Message:   r.Message,
				StartsAt:  r.StartsAt,
				EndsAt:    r.EndsAt,
				Scope:     r.Scope,
				TargetIDs: targetIDs,
				Updates:   updates,
				CreatedAt: r.CreatedAt,
			})
		}
		return nil
	})
	return out, err
}

// Create (PermEditMonitors) cria uma janela de manutenção respeitando a cota de
// janelas ativas/futuras do projeto e invalida a página pública publicada.
func (s *Service) Create(ctx context.Context, scope tenancy.ProjectScope, in Input) (Maintenance, error) {
	if verr := validateInput(&in); verr != nil {
		return Maintenance{}, verr
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Maintenance{}, fmt.Errorf("gerar id de manutenção: %w", err)
	}
	now := s.clk.Now()
	var out Maintenance
	var slug string
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if err := q.LockProjectMaintenances(ctx, atual.ProjectID); err != nil {
			return fmt.Errorf("travar manutenções do projeto: %w", err)
		}
		titular, err := q.ProjectTitularPlan(ctx, atual.ProjectID)
		if err != nil {
			return fmt.Errorf("ler o titular do projeto: %w", err)
		}
		ativas, err := q.CountActiveOrUpcomingMaintenances(ctx, db.CountActiveOrUpcomingMaintenancesParams{
			ProjectID: atual.ProjectID,
			Now:       now,
		})
		if err != nil {
			return fmt.Errorf("contar manutenções ativas: %w", err)
		}
		if ativas >= tenancy.LimitesDe(titular.TitularIsOperator).ManutencoesAtivasPorProjeto {
			return ErrLimitReached
		}

		if in.Scope == ScopeTargets {
			if err := conferirAlvosDoProjeto(ctx, q, atual.ProjectID, in.TargetIDs); err != nil {
				return err
			}
		}

		if err := q.InsertMaintenanceWindow(ctx, db.InsertMaintenanceWindowParams{
			ID:        id,
			ProjectID: atual.ProjectID,
			Title:     in.Title,
			Message:   in.Message,
			StartsAt:  in.StartsAt,
			EndsAt:    in.EndsAt,
			Scope:     in.Scope,
			CreatedBy: atual.UserID,
			CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("gravar manutenção: %w", err)
		}
		for _, targetID := range in.TargetIDs {
			if err := q.InsertMaintenanceWindowTarget(ctx, db.InsertMaintenanceWindowTargetParams{
				MaintenanceID: id,
				TargetID:      targetID,
			}); err != nil {
				return fmt.Errorf("vincular alvo à manutenção: %w", err)
			}
		}
		if s.aoInvalidarPagina != nil {
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		if err := storage.RecordProjectAudit(ctx, q, atual, now, "maintenance.created", "maintenance_window", id); err != nil {
			return err
		}
		targetIDs := append([]uuid.UUID(nil), in.TargetIDs...)
		if targetIDs == nil {
			targetIDs = []uuid.UUID{}
		}
		out = Maintenance{
			ID:        id,
			Title:     in.Title,
			Message:   in.Message,
			StartsAt:  in.StartsAt,
			EndsAt:    in.EndsAt,
			Scope:     in.Scope,
			TargetIDs: targetIDs,
			Updates:   []StatusUpdate{},
			CreatedAt: now,
		}
		return nil
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return out, err
}

// Delete (PermEditMonitors) remove uma janela de manutenção do projeto.
func (s *Service) Delete(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID) error {
	var slug string
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if s.aoInvalidarPagina != nil {
			var err error
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		n, err := q.DeleteMaintenanceWindow(ctx, db.DeleteMaintenanceWindowParams{
			ProjectID: atual.ProjectID,
			ID:        id,
		})
		if err != nil {
			return fmt.Errorf("apagar manutenção: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return storage.RecordProjectAudit(ctx, q, atual, s.clk.Now(), "maintenance.deleted", "maintenance_window", id)
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return err
}

// AddMaintenanceUpdate (PermEditMonitors) publica uma atualização manual na
// timeline da janela de manutenção e invalida a status page publicada.
func (s *Service) AddMaintenanceUpdate(ctx context.Context, scope tenancy.ProjectScope, maintenanceID uuid.UUID, in UpdateInput) (StatusUpdate, error) {
	if verr := validateUpdateInput(&in, maintenanceStatuses); verr != nil {
		return StatusUpdate{}, verr
	}
	id, err := uuid.NewV7()
	if err != nil {
		return StatusUpdate{}, fmt.Errorf("gerar id de atualização: %w", err)
	}
	now := s.clk.Now()
	var out StatusUpdate
	var slug string
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if _, err := q.GetMaintenanceWindow(ctx, db.GetMaintenanceWindowParams{
			ProjectID: atual.ProjectID,
			ID:        maintenanceID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("buscar manutenção: %w", err)
		}
		row, err := q.InsertStatusUpdate(ctx, db.InsertStatusUpdateParams{
			ID:            id,
			ProjectID:     atual.ProjectID,
			MaintenanceID: &maintenanceID,
			Status:        in.Status,
			Body:          in.Body,
			CreatedBy:     atual.UserID,
			CreatedAt:     now,
		})
		if err != nil {
			return fmt.Errorf("gravar atualização da manutenção: %w", err)
		}
		if err := q.EnqueueSubscriberMaintenanceUpdateDeliveries(ctx, db.EnqueueSubscriberMaintenanceUpdateDeliveriesParams{
			StatusLabel:    rotuloDoStatus(in.Status),
			Now:            now,
			StatusUpdateID: row.ID,
			ProjectID:      atual.ProjectID,
		}); err != nil {
			return fmt.Errorf("enfileirar atualização da manutenção para assinantes: %w", err)
		}
		if s.aoInvalidarPagina != nil {
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		if err := storage.RecordProjectAudit(ctx, q, atual, now, "status_update.created", "status_update", id); err != nil {
			return err
		}
		out = toStatusUpdate(row)
		return nil
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return out, err
}

// AddIncidentUpdate (PermEditMonitors) publica uma atualização manual na
// timeline do incidente e invalida a status page publicada.
func (s *Service) AddIncidentUpdate(ctx context.Context, scope tenancy.ProjectScope, incidentID uuid.UUID, in UpdateInput) (StatusUpdate, error) {
	if verr := validateUpdateInput(&in, incidentStatuses); verr != nil {
		return StatusUpdate{}, verr
	}
	id, err := uuid.NewV7()
	if err != nil {
		return StatusUpdate{}, fmt.Errorf("gerar id de atualização: %w", err)
	}
	now := s.clk.Now()
	var out StatusUpdate
	var slug string
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if _, err := q.GetIncidentInProject(ctx, db.GetIncidentInProjectParams{
			ProjectID: atual.ProjectID,
			ID:        incidentID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("buscar incidente: %w", err)
		}
		row, err := q.InsertStatusUpdate(ctx, db.InsertStatusUpdateParams{
			ID:         id,
			ProjectID:  atual.ProjectID,
			IncidentID: &incidentID,
			Status:     in.Status,
			Body:       in.Body,
			CreatedBy:  atual.UserID,
			CreatedAt:  now,
		})
		if err != nil {
			return fmt.Errorf("gravar atualização do incidente: %w", err)
		}
		if err := q.EnqueueSubscriberIncidentUpdateDeliveries(ctx, db.EnqueueSubscriberIncidentUpdateDeliveriesParams{
			StatusLabel:    rotuloDoStatus(in.Status),
			Now:            now,
			StatusUpdateID: row.ID,
			ProjectID:      atual.ProjectID,
		}); err != nil {
			return fmt.Errorf("enfileirar atualização do incidente para assinantes: %w", err)
		}
		if s.aoInvalidarPagina != nil {
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		if err := storage.RecordProjectAudit(ctx, q, atual, now, "status_update.created", "status_update", id); err != nil {
			return err
		}
		out = toStatusUpdate(row)
		return nil
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return out, err
}

// ActiveForTarget informa se há janela de manutenção ativa cobrindo targetID em
// at, sob o escopo do sondador.
func (s *Service) ActiveForTarget(ctx context.Context, targetID uuid.UUID, at time.Time) (bool, error) {
	var active bool
	err := storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
		var err error
		active, err = q.HasActiveMaintenanceForTarget(ctx, db.HasActiveMaintenanceForTargetParams{
			TargetID: targetID,
			At:       at,
		})
		return err
	})
	return active, err
}

func conferirAlvosDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID, targetIDs []uuid.UUID) error {
	meus, err := q.OwnTargetIDs(ctx, db.OwnTargetIDsParams{ProjectID: projectID, Ids: targetIDs})
	if err != nil {
		return fmt.Errorf("conferir alvos da manutenção: %w", err)
	}
	dono := make(map[uuid.UUID]bool, len(meus))
	for _, id := range meus {
		dono[id] = true
	}
	for _, id := range targetIDs {
		if !dono[id] {
			return &ValidationError{Fields: []FieldError{{Field: "target_ids", Reason: ReasonInvalid}}}
		}
	}
	return nil
}

func slugPublicadaDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) (string, error) {
	page, err := q.GetStatusPage(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("consultar status page para invalidar cache: %w", err)
	}
	if !page.Published {
		return "", nil
	}
	return page.Slug, nil
}

func toStatusUpdate(r db.StatusUpdate) StatusUpdate {
	return StatusUpdate{
		ID:            r.ID,
		IncidentID:    r.IncidentID,
		MaintenanceID: r.MaintenanceID,
		Status:        r.Status,
		Body:          r.Body,
		CreatedAt:     r.CreatedAt,
	}
}

func rotuloDoStatus(s string) string {
	switch s {
	case StatusInvestigating:
		return "Investigando"
	case StatusIdentified:
		return "Identificado"
	case StatusMonitoring:
		return "Monitorando"
	case StatusResolved:
		return "Resolvido"
	case StatusScheduled:
		return "Agendada"
	case StatusInProgress:
		return "Em andamento"
	case StatusCompleted:
		return "Concluída"
	default:
		return s
	}
}
