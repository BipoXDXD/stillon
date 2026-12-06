// Package maintenance gerencia as janelas de manutenção programada e as
// atualizações manuais de status de incidentes e manutenções.
package maintenance

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/rotulo"
)

var (
	ErrNotFound     = errors.New("manutenção ou incidente não encontrado")
	ErrLimitReached = errors.New("limite de manutenções ativas ou agendadas atingido")
)

const (
	ReasonRequired   = "required"
	ReasonInvalid    = "invalid"
	ReasonTooLong    = "too_long"
	ReasonOutOfRange = "out_of_range"
)

const (
	ScopeAll     = "all"
	ScopeTargets = "targets"

	StatusInvestigating = "investigating"
	StatusIdentified    = "identified"
	StatusMonitoring    = "monitoring"
	StatusResolved      = "resolved"
	StatusScheduled     = "scheduled"
	StatusInProgress    = "in_progress"
	StatusCompleted     = "completed"

	maxTitleRunes   = 200
	maxMessageRunes = 2000
	maxBodyRunes    = 2000
	maxListRows     = 100
)

var (
	incidentStatuses    = []string{StatusInvestigating, StatusIdentified, StatusMonitoring, StatusResolved}
	maintenanceStatuses = []string{StatusScheduled, StatusInProgress, StatusCompleted}
)

type StatusUpdate struct {
	ID            uuid.UUID
	IncidentID    *uuid.UUID
	MaintenanceID *uuid.UUID
	Status        string
	Body          string
	CreatedAt     time.Time
}

type Maintenance struct {
	ID        uuid.UUID
	Title     string
	Message   string
	StartsAt  time.Time
	EndsAt    time.Time
	Scope     string
	TargetIDs []uuid.UUID
	Updates   []StatusUpdate
	CreatedAt time.Time
}

type Input struct {
	Title     string
	Message   string
	StartsAt  time.Time
	EndsAt    time.Time
	Scope     string
	TargetIDs []uuid.UUID
}

type UpdateInput struct {
	Status string
	Body   string
}

type FieldError struct {
	Field  string
	Reason string
}

type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string { return "dados da manutenção inválidos" }

func (e *ValidationError) add(field, reason string) {
	e.Fields = append(e.Fields, FieldError{Field: field, Reason: reason})
}

func validateInput(in *Input) *ValidationError {
	var v ValidationError
	in.Title = strings.TrimSpace(in.Title)
	switch {
	case in.Title == "":
		v.add("title", ReasonRequired)
	case utf8.RuneCountInString(in.Title) > maxTitleRunes:
		v.add("title", ReasonTooLong)
	case rotulo.TemInvisivel(in.Title):
		v.add("title", ReasonInvalid)
	}

	msg, msgReason := validateMultiline(in.Message, maxMessageRunes)
	if msgReason != "" {
		v.add("message", msgReason)
	} else {
		in.Message = msg
	}

	if in.StartsAt.IsZero() {
		v.add("starts_at", ReasonRequired)
	}
	if in.EndsAt.IsZero() {
		v.add("ends_at", ReasonRequired)
	} else if !in.StartsAt.IsZero() && !in.EndsAt.After(in.StartsAt) {
		v.add("ends_at", ReasonOutOfRange)
	}

	switch in.Scope {
	case "":
		v.add("scope", ReasonRequired)
	case ScopeAll:
		if len(in.TargetIDs) > 0 {
			v.add("target_ids", ReasonInvalid)
		}
		in.TargetIDs = nil
	case ScopeTargets:
		if len(in.TargetIDs) == 0 {
			v.add("target_ids", ReasonRequired)
		} else {
			unicos := make([]uuid.UUID, 0, len(in.TargetIDs))
			vistos := make(map[uuid.UUID]bool, len(in.TargetIDs))
			invalido := false
			for _, id := range in.TargetIDs {
				if id == uuid.Nil {
					invalido = true
					continue
				}
				if !vistos[id] {
					vistos[id] = true
					unicos = append(unicos, id)
				}
			}
			if invalido {
				v.add("target_ids", ReasonInvalid)
			}
			in.TargetIDs = unicos
		}
	default:
		v.add("scope", ReasonInvalid)
	}

	if len(v.Fields) > 0 {
		return &v
	}
	return nil
}

func validateUpdateInput(in *UpdateInput, permitidos []string) *ValidationError {
	var v ValidationError
	switch {
	case in.Status == "":
		v.add("status", ReasonRequired)
	case !slices.Contains(permitidos, in.Status):
		v.add("status", ReasonInvalid)
	}

	body, bodyReason := validateMultiline(in.Body, maxBodyRunes)
	switch {
	case bodyReason != "":
		v.add("body", bodyReason)
	case body == "":
		v.add("body", ReasonRequired)
	default:
		in.Body = body
	}

	if len(v.Fields) > 0 {
		return &v
	}
	return nil
}

func validateMultiline(s string, maxRunes int) (string, string) {
	limpa := strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if utf8.RuneCountInString(limpa) > maxRunes {
		return "", ReasonTooLong
	}
	for linha := range strings.Lines(strings.ReplaceAll(limpa, "\t", " ")) {
		if rotulo.TemInvisivel(strings.TrimSuffix(linha, "\n")) {
			return "", ReasonInvalid
		}
	}
	return limpa, ""
}
