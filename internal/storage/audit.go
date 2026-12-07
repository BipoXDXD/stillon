package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

const (
	DefaultAuditPageSize = 50
	MaxAuditPageSize     = 100
)

// AuditFilter define os filtros e o cursor de paginação de ListProjectAuditLogs.
type AuditFilter struct {
	Action   *string
	Entity   *string
	CursorAt *time.Time
	CursorID *uuid.UUID
	Limit    int32
}

// ProjectAuditEntry representa uma entrada da trilha de auditoria do projeto
// (sem ip_hash).
type ProjectAuditEntry struct {
	ID           uuid.UUID
	Action       string
	Entity       *string
	EntityID     *uuid.UUID
	ActorType    string // "user" | "api_key" | "system"
	ActorEmail   *string
	APIKeyID     *uuid.UUID
	APIKeyName   *string
	APIKeyPrefix *string
	At           time.Time
}

// AuditReader encapsula a leitura paginada de auditoria por projeto.
type AuditReader struct {
	pool *pgxpool.Pool
}

// NewAuditReader cria um leitor de auditoria sobre pool.
func NewAuditReader(pool *pgxpool.Pool) *AuditReader {
	return &AuditReader{pool: pool}
}

// List delega para ListProjectAuditLogs.
func (r *AuditReader) List(ctx context.Context, scope tenancy.ProjectScope, f AuditFilter) ([]ProjectAuditEntry, bool, error) {
	return ListProjectAuditLogs(ctx, r.pool, scope, f)
}

// RecordProjectAudit grava um evento na trilha de auditoria do projeto dentro
// da transação corrente de InProjectTx / InProjectScopeTx.
func RecordProjectAudit(ctx context.Context, q *db.Queries, scope tenancy.ProjectScope, at time.Time, action, entity string, entityID uuid.UUID) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id de auditoria: %w", err)
	}
	var userID *uuid.UUID
	if scope.UserID != uuid.Nil {
		u := scope.UserID
		userID = &u
	}
	var apiKeyID *uuid.UUID
	if scope.APIKeyID != uuid.Nil {
		k := scope.APIKeyID
		apiKeyID = &k
	}
	projID := scope.ProjectID
	var ent *string
	if entity != "" {
		ent = &entity
	}
	var entID *uuid.UUID
	if entityID != uuid.Nil {
		e := entityID
		entID = &e
	}
	if err := q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
		ID:        id,
		UserID:    userID,
		ProjectID: &projID,
		ApiKeyID:  apiKeyID,
		Action:    action,
		Entity:    ent,
		EntityID:  entID,
		At:        at,
	}); err != nil {
		return fmt.Errorf("auditar %s: %w", action, err)
	}
	return nil
}

// ListProjectAuditLogs lista a auditoria do projeto para owner e manager em
// sessão humana, paginada por cursor (at DESC, id DESC).
func ListProjectAuditLogs(ctx context.Context, pool *pgxpool.Pool, scope tenancy.ProjectScope, f AuditFilter) ([]ProjectAuditEntry, bool, error) {
	if scope.APIKeyID != uuid.Nil {
		return nil, false, tenancy.ErrForbidden
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultAuditPageSize
	}
	if limit > MaxAuditPageSize {
		limit = MaxAuditPageSize
	}
	var out []ProjectAuditEntry
	var hasMore bool
	err := InProjectTx(ctx, pool, scope.UserID, scope.ProjectID, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermViewAudit); err != nil {
			return err
		}
		rows, err := q.ListProjectAuditLogs(ctx, db.ListProjectAuditLogsParams{
			ProjectID: atual.ProjectID,
			Action:    f.Action,
			Entity:    f.Entity,
			CursorAt:  f.CursorAt,
			CursorID:  f.CursorID,
			MaxRows:   limit + 1,
		})
		if err != nil {
			return fmt.Errorf("listar auditoria do projeto: %w", err)
		}
		if len(rows) > int(limit) {
			hasMore = true
			rows = rows[:limit]
		}
		out = make([]ProjectAuditEntry, 0, len(rows))
		for _, r := range rows {
			out = append(out, ProjectAuditEntryFromRow(r))
		}
		return nil
	})
	return out, hasMore, err
}

// ProjectAuditEntryFromRow converte uma linha de ListProjectAuditLogs resolvendo
// actor_type e actor_email (nunca expõe ip_hash).
func ProjectAuditEntryFromRow(r db.ListProjectAuditLogsRow) ProjectAuditEntry {
	actorType := "system"
	var actorEmail *string
	switch {
	case r.ApiKeyID != nil:
		actorType = "api_key"
	case r.UserID != nil:
		actorType = "user"
		if r.ActorEmail != "" {
			em := r.ActorEmail
			actorEmail = &em
		}
	}
	return ProjectAuditEntry{
		ID:           r.ID,
		Action:       r.Action,
		Entity:       r.Entity,
		EntityID:     r.EntityID,
		ActorType:    actorType,
		ActorEmail:   actorEmail,
		APIKeyID:     r.ApiKeyID,
		APIKeyName:   r.ApiKeyName,
		APIKeyPrefix: r.ApiKeyPrefix,
		At:           r.At,
	}
}
