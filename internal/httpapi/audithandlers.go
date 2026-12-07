package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	pkgrotulo "github.com/BipoXDXD/stillon/internal/rotulo"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// AuditReader lê a trilha de auditoria do projeto.
type AuditReader interface {
	List(ctx context.Context, scope tenancy.ProjectScope, f storage.AuditFilter) ([]storage.ProjectAuditEntry, bool, error)
}

type AuditHandlers struct {
	svc AuditReader
}

func NewAuditHandlers(svc AuditReader) *AuditHandlers {
	return &AuditHandlers{svc: svc}
}

type auditLogItemResponse struct {
	ID           string    `json:"id"`
	Action       string    `json:"action"`
	Entity       *string   `json:"entity"`
	EntityID     *string   `json:"entity_id"`
	ActorType    string    `json:"actor_type"`
	ActorEmail   *string   `json:"actor_email"`
	APIKeyID     *string   `json:"api_key_id"`
	APIKeyName   *string   `json:"api_key_name"`
	APIKeyPrefix *string   `json:"api_key_prefix"`
	At           time.Time `json:"at"`
}

type auditLogListResponse struct {
	Items      []auditLogItemResponse `json:"items"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

var parametrosDaAuditoria = []string{"action", "entity", "cursor", "limit"}

// List é GET /api/v1/projects/{projectID}/audit-logs?action=&entity=&cursor=&limit=.
// Restrito a owner e manager em sessão humana (nunca API Key).
func (h *AuditHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	if sc.APIKeyID != uuid.Nil {
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
		return
	}
	q, ok := consultaPermitida(w, r, parametrosDaAuditoria)
	if !ok {
		return
	}

	limit := int32(storage.DefaultAuditPageSize)
	if s := q.Get("limit"); s != "" {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			campoInvalido(w, r, "limit", targets.ReasonInvalid)
			return
		}
		if n < 1 || n > int64(storage.MaxAuditPageSize) {
			campoInvalido(w, r, "limit", targets.ReasonOutOfRange)
			return
		}
		limit = int32(n)
	}

	f := storage.AuditFilter{Limit: limit}
	if raw := q.Get("cursor"); raw != "" {
		at, id, valid := decodeAuditCursor(raw)
		if !valid {
			campoInvalido(w, r, "cursor", targets.ReasonInvalid)
			return
		}
		f.CursorAt = &at
		f.CursorID = &id
	}
	if action := strings.TrimSpace(q.Get("action")); action != "" {
		if utf8.RuneCountInString(action) > 100 || pkgrotulo.TemInvisivel(action) {
			campoInvalido(w, r, "action", targets.ReasonInvalid)
			return
		}
		f.Action = &action
	}
	if entity := strings.TrimSpace(q.Get("entity")); entity != "" {
		if utf8.RuneCountInString(entity) > 64 || pkgrotulo.TemInvisivel(entity) {
			campoInvalido(w, r, "entity", targets.ReasonInvalid)
			return
		}
		f.Entity = &entity
	}

	items, hasMore, err := h.svc.List(r.Context(), sc, f)
	switch {
	case errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
		return
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
		return
	case err != nil:
		erroInterno(w, r, "listar auditoria do projeto", err)
		return
	}

	resp := auditLogListResponse{Items: make([]auditLogItemResponse, 0, len(items))}
	for _, item := range items {
		row := auditLogItemResponse{
			ID:           item.ID.String(),
			Action:       item.Action,
			Entity:       item.Entity,
			ActorType:    item.ActorType,
			ActorEmail:   item.ActorEmail,
			APIKeyName:   item.APIKeyName,
			APIKeyPrefix: item.APIKeyPrefix,
			At:           item.At.UTC(),
		}
		if item.EntityID != nil {
			s := item.EntityID.String()
			row.EntityID = &s
		}
		if item.APIKeyID != nil {
			s := item.APIKeyID.String()
			row.APIKeyID = &s
		}
		resp.Items = append(resp.Items, row)
	}
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		resp.NextCursor = encodeAuditCursor(last.At, last.ID)
	}
	apierr.WriteJSON(w, http.StatusOK, resp)
}

func encodeAuditCursor(at time.Time, id uuid.UUID) string {
	raw := fmt.Sprintf("%d_%s", at.UTC().UnixMicro(), id.String())
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAuditCursor(raw string) (time.Time, uuid.UUID, bool) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, uuid.Nil, false
	}
	usStr, idStr, ok := strings.Cut(string(b), "_")
	if !ok || usStr == "" || idStr == "" {
		return time.Time{}, uuid.Nil, false
	}
	us, err := strconv.ParseInt(usStr, 10, 64)
	if err != nil {
		return time.Time{}, uuid.Nil, false
	}
	id, err := uuid.Parse(idStr)
	if err != nil || id == uuid.Nil || id.String() != idStr {
		return time.Time{}, uuid.Nil, false
	}
	return time.UnixMicro(us).UTC(), id, true
}
