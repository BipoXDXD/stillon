// Package apikeys implementa chaves de API por projeto (escopos read e write).
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/rotulo"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

const (
	TokenPrefix = "stillon_pk_"
	tokenBytes  = 32
	// PrefixLen guarda o prefixo mascarado exibido na listagem ("stillon_pk_" + 4 chars).
	PrefixLen    = len(TokenPrefix) + 4
	maxNameRunes = 100
)

type Scope string

const (
	ScopeRead  Scope = "read"
	ScopeWrite Scope = "write"
)

var (
	ErrNotFound     = errors.New("chave de API não encontrada")
	ErrInvalidToken = errors.New("chave de API inválida")
	ErrLimitReached = errors.New("limite de chaves de API atingido")
)

const (
	ReasonRequired = "required"
	ReasonInvalid  = "invalid"
	ReasonTooLong  = "too_long"
)

type FieldError struct {
	Field  string
	Reason string
}

type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string { return "dados da chave de API inválidos" }

type APIKey struct {
	ID         uuid.UUID
	ProjectID  uuid.UUID
	Name       string
	Prefix     string
	Scope      Scope
	CreatedBy  *uuid.UUID
	LastUsedAt *time.Time
	CreatedAt  time.Time
}

type AuthenticatedKey struct {
	ID            uuid.UUID
	ProjectID     uuid.UUID
	Scope         Scope
	EmailVerified bool
}

type Service struct {
	pool *pgxpool.Pool
	clk  clock.Clock
}

func NewService(pool *pgxpool.Pool, clk clock.Clock) *Service {
	return &Service{pool: pool, clk: clk}
}

func IsAPIKeyToken(raw string) bool {
	return strings.HasPrefix(raw, TokenPrefix)
}

func ParseScope(s string) (Scope, bool) {
	switch Scope(s) {
	case ScopeRead:
		return ScopeRead, true
	case ScopeWrite:
		return ScopeWrite, true
	default:
		return "", false
	}
}

func validateCreate(name string, rawScope string) (string, Scope, *ValidationError) {
	var verr ValidationError
	cleanName := strings.TrimSpace(name)
	switch {
	case cleanName == "":
		verr.Fields = append(verr.Fields, FieldError{Field: "name", Reason: ReasonRequired})
	case utf8.RuneCountInString(cleanName) > maxNameRunes:
		verr.Fields = append(verr.Fields, FieldError{Field: "name", Reason: ReasonTooLong})
	case rotulo.TemInvisivel(cleanName):
		verr.Fields = append(verr.Fields, FieldError{Field: "name", Reason: ReasonInvalid})
	}
	sc, ok := ParseScope(rawScope)
	if !ok {
		reason := ReasonInvalid
		if strings.TrimSpace(rawScope) == "" {
			reason = ReasonRequired
		}
		verr.Fields = append(verr.Fields, FieldError{Field: "scope", Reason: reason})
	}
	if len(verr.Fields) > 0 {
		return "", "", &verr
	}
	return cleanName, sc, nil
}

// Create cria uma nova chave de API no projeto (somente owner) e devolve o
// registro mascarado junto com o token completo em texto claro uma única vez.
func (s *Service) Create(ctx context.Context, scope tenancy.ProjectScope, name, rawScope string) (APIKey, string, error) {
	cleanName, keyScope, verr := validateCreate(name, rawScope)
	if verr != nil {
		return APIKey{}, "", verr
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return APIKey{}, "", fmt.Errorf("gerar token da chave de API: %w", err)
	}
	rawToken := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	prefix := rawToken[:PrefixLen]
	sum := sha256.Sum256([]byte(rawToken))

	id, err := uuid.NewV7()
	if err != nil {
		return APIKey{}, "", fmt.Errorf("gerar id da chave de API: %w", err)
	}

	var out APIKey
	err = storage.InProjectTx(ctx, s.pool, scope.UserID, scope.ProjectID, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermManageMembers); err != nil {
			return err
		}
		if err := q.LockChavesProjeto(ctx, atual.ProjectID); err != nil {
			return fmt.Errorf("travar chaves de API: %w", err)
		}
		plan, err := q.ProjectTitularPlan(ctx, atual.ProjectID)
		if err != nil {
			return fmt.Errorf("ler plano do titular: %w", err)
		}
		limit := tenancy.LimitesDe(plan.TitularIsOperator).APIKeysPorProjeto
		count, err := q.CountChavesProjetoAtivas(ctx, atual.ProjectID)
		if err != nil {
			return fmt.Errorf("contar chaves de API: %w", err)
		}
		if count >= limit {
			return ErrLimitReached
		}
		row, err := q.InsertChaveProjeto(ctx, db.InsertChaveProjetoParams{
			ID:        id,
			ProjectID: atual.ProjectID,
			Name:      cleanName,
			Prefix:    prefix,
			KeyHash:   sum[:],
			Scope:     string(keyScope),
			CreatedBy: atual.UserID,
			CreatedAt: s.clk.Now(),
		})
		if err != nil {
			return fmt.Errorf("gravar chave de API: %w", err)
		}
		if err := storage.RecordProjectAudit(ctx, q, atual, row.CreatedAt, "api_key.created", "api_key", row.ID); err != nil {
			return err
		}
		out = APIKey{
			ID:         row.ID,
			ProjectID:  row.ProjectID,
			Name:       row.Name,
			Prefix:     row.Prefix,
			Scope:      Scope(row.Scope),
			CreatedBy:  row.CreatedBy,
			LastUsedAt: row.LastUsedAt,
			CreatedAt:  row.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return APIKey{}, "", err
	}
	return out, rawToken, nil
}

// List devolve as chaves ativas (não revogadas) do projeto, sempre mascaradas.
func (s *Service) List(ctx context.Context, scope tenancy.ProjectScope) ([]APIKey, error) {
	var out []APIKey
	err := storage.InProjectTx(ctx, s.pool, scope.UserID, scope.ProjectID, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermManageMembers); err != nil {
			return err
		}
		rows, err := q.ListChavesProjeto(ctx, atual.ProjectID)
		if err != nil {
			return fmt.Errorf("listar chaves de API: %w", err)
		}
		out = make([]APIKey, 0, len(rows))
		for _, row := range rows {
			out = append(out, APIKey{
				ID:         row.ID,
				ProjectID:  row.ProjectID,
				Name:       row.Name,
				Prefix:     row.Prefix,
				Scope:      Scope(row.Scope),
				CreatedBy:  row.CreatedBy,
				LastUsedAt: row.LastUsedAt,
				CreatedAt:  row.CreatedAt,
			})
		}
		return nil
	})
	return out, err
}

// Revoke revoga a chave id do projeto (somente owner).
func (s *Service) Revoke(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID) error {
	return storage.InProjectTx(ctx, s.pool, scope.UserID, scope.ProjectID, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermManageMembers); err != nil {
			return err
		}
		n, err := q.RevokeChaveProjeto(ctx, db.RevokeChaveProjetoParams{
			Now:       s.clk.Now(),
			ProjectID: atual.ProjectID,
			ID:        id,
		})
		if err != nil {
			return fmt.Errorf("revogar chave de API: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return storage.RecordProjectAudit(ctx, q, atual, s.clk.Now(), "api_key.revoked", "api_key", id)
	})
}

// Authenticate valida uma API Key bruta, atualiza last_used_at e devolve a
// identidade autenticada para o escopo exclusivo de key.ProjectID.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (AuthenticatedKey, error) {
	encoded, ok := strings.CutPrefix(rawToken, TokenPrefix)
	if !ok || encoded == "" {
		return AuthenticatedKey{}, ErrInvalidToken
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != tokenBytes {
		return AuthenticatedKey{}, ErrInvalidToken
	}
	if s.pool == nil {
		return AuthenticatedKey{}, ErrInvalidToken
	}

	sum := sha256.Sum256([]byte(rawToken))
	var out AuthenticatedKey
	err = storage.InAPIKeyAuthTx(ctx, s.pool, sum[:], func(q *db.Queries) error {
		row, err := q.AutenticarChaveProjeto(ctx, sum[:])
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidToken
		}
		if err != nil {
			return fmt.Errorf("autenticar chave de API: %w", err)
		}
		sc, ok := ParseScope(row.Scope)
		if !ok {
			return fmt.Errorf("escopo desconhecido em project_api_keys: %q", row.Scope)
		}
		if err := q.MarcarUsoChaveProjeto(ctx, db.MarcarUsoChaveProjetoParams{
			Now:     s.clk.Now(),
			KeyHash: sum[:],
		}); err != nil {
			return fmt.Errorf("atualizar last_used_at da chave de API: %w", err)
		}
		out = AuthenticatedKey{
			ID:            row.ID,
			ProjectID:     row.ProjectID,
			Scope:         sc,
			EmailVerified: row.EmailVerified,
		}
		return nil
	})
	if err != nil {
		return AuthenticatedKey{}, err
	}
	return out, nil
}
