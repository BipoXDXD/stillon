package maintenance

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateInput(t *testing.T) {
	inicio := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	fim := inicio.Add(time.Hour)
	alvo := uuid.New()

	valido := Input{
		Title:     "  Atualização programada  ",
		Message:   "  Reinício rápido\nsem perda.  ",
		StartsAt:  inicio,
		EndsAt:    fim,
		Scope:     ScopeTargets,
		TargetIDs: []uuid.UUID{alvo, alvo},
	}
	if err := validateInput(&valido); err != nil {
		t.Fatalf("entrada válida recusada: %+v", err.Fields)
	}
	if valido.Title != "Atualização programada" {
		t.Errorf("título não normalizado: %q", valido.Title)
	}
	if valido.Message != "Reinício rápido\nsem perda." {
		t.Errorf("mensagem não normalizada: %q", valido.Message)
	}
	if len(valido.TargetIDs) != 1 || valido.TargetIDs[0] != alvo {
		t.Errorf("target_ids não deduplicado: %v", valido.TargetIDs)
	}

	casos := map[string]struct {
		in    Input
		campo string
		mot   string
	}{
		"título vazio": {
			in:    Input{Title: "   ", StartsAt: inicio, EndsAt: fim, Scope: ScopeAll},
			campo: "title", mot: ReasonRequired,
		},
		"título longo": {
			in:    Input{Title: strings.Repeat("a", maxTitleRunes+1), StartsAt: inicio, EndsAt: fim, Scope: ScopeAll},
			campo: "title", mot: ReasonTooLong,
		},
		"título com bidi invisível": {
			in:    Input{Title: "Oi\u202eabc", StartsAt: inicio, EndsAt: fim, Scope: ScopeAll},
			campo: "title", mot: ReasonInvalid,
		},
		"mensagem longa": {
			in:    Input{Title: "Ok", Message: strings.Repeat("x", maxMessageRunes+1), StartsAt: inicio, EndsAt: fim, Scope: ScopeAll},
			campo: "message", mot: ReasonTooLong,
		},
		"fim igual ao início": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: inicio, Scope: ScopeAll},
			campo: "ends_at", mot: ReasonOutOfRange,
		},
		"fim antes do início": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: inicio.Add(-time.Minute), Scope: ScopeAll},
			campo: "ends_at", mot: ReasonOutOfRange,
		},
		"escopo inválido": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: fim, Scope: "group"},
			campo: "scope", mot: ReasonInvalid,
		},
		"targets sem ids": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: fim, Scope: ScopeTargets},
			campo: "target_ids", mot: ReasonRequired,
		},
		"targets com uuid nil": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: fim, Scope: ScopeTargets, TargetIDs: []uuid.UUID{uuid.Nil}},
			campo: "target_ids", mot: ReasonInvalid,
		},
		"all com target_ids": {
			in:    Input{Title: "Ok", StartsAt: inicio, EndsAt: fim, Scope: ScopeAll, TargetIDs: []uuid.UUID{alvo}},
			campo: "target_ids", mot: ReasonInvalid,
		},
	}

	for nome, c := range casos {
		t.Run(nome, func(t *testing.T) {
			in := c.in
			verr := validateInput(&in)
			if verr == nil || len(verr.Fields) == 0 {
				t.Fatalf("esperava erro de validação em %s", c.campo)
			}
			if verr.Fields[0].Field != c.campo || verr.Fields[0].Reason != c.mot {
				t.Errorf("erro = %+v, queria field=%s reason=%s", verr.Fields, c.campo, c.mot)
			}
		})
	}
}

func TestValidateUpdateInput(t *testing.T) {
	in := UpdateInput{Status: StatusInvestigating, Body: "  Analisando\nlogs  "}
	if verr := validateUpdateInput(&in, incidentStatuses); verr != nil {
		t.Fatalf("update válido recusado: %+v", verr.Fields)
	}
	if in.Body != "Analisando\nlogs" {
		t.Errorf("body não normalizado: %q", in.Body)
	}

	if verr := validateUpdateInput(&UpdateInput{Status: StatusInProgress, Body: "ok"}, incidentStatuses); verr == nil || verr.Fields[0].Field != "status" {
		t.Errorf("status de manutenção deveria ser recusado em incidente: %+v", verr)
	}
	if verr := validateUpdateInput(&UpdateInput{Status: StatusInvestigating, Body: "ok"}, maintenanceStatuses); verr == nil || verr.Fields[0].Field != "status" {
		t.Errorf("status de incidente deveria ser recusado em manutenção: %+v", verr)
	}
	if verr := validateUpdateInput(&UpdateInput{Status: StatusCompleted, Body: "   "}, maintenanceStatuses); verr == nil || verr.Fields[0].Field != "body" || verr.Fields[0].Reason != ReasonRequired {
		t.Errorf("body vazio esperado required: %+v", verr)
	}
}
