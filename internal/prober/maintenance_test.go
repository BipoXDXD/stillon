package prober

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func TestActiveMaintenanceSuppressesIncidentAndNotificationsWhileRecordingChecks(t *testing.T) {
	srv, client := servidorLiberado(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	b := novaBancada(t, client, MaxInFlight)
	ctx := context.Background()
	projeto := b.escopo(t).ProjectID

	var enfileirados []uuid.UUID
	origAvisos := b.s.avisos
	b.s.avisos = func(ctx context.Context, q *db.Queries, incidente uuid.UUID, evento string, em time.Time) error {
		enfileirados = append(enfileirados, incidente)
		return origAvisos(ctx, q, incidente, evento, em)
	}

	alvoEmManutencao := b.alvo(t, srv.URL, nil)
	alvoFora := b.alvo(t, srv.URL, nil)

	mwSvc := maintenance.NewService(b.pool, b.clk)
	if _, err := mwSvc.Create(ctx, b.escopo(t), maintenance.Input{
		Title:     "Janela ativa",
		StartsAt:  b.clk.Now().Add(-5 * time.Minute),
		EndsAt:    b.clk.Now().Add(30 * time.Minute),
		Scope:     maintenance.ScopeTargets,
		TargetIDs: []uuid.UUID{alvoEmManutencao},
	}); err != nil {
		t.Fatal(err)
	}

	// Dispara 3 falhas consecutivas durante a janela ativa.
	for i := range 3 {
		for _, id := range []uuid.UUID{alvoEmManutencao, alvoFora} {
			b.s.gravar(db.ClaimDueTargetsRow{
				ID:             id,
				ProjectID:      projeto,
				URL:            srv.URL,
				Method:         "GET",
				TimeoutMS:      5000,
				ExpectedStatus: 200,
				IntervalSec:    60,
			}, b.clk.Now().Add(time.Duration(i)*time.Minute), Result{
				Status:     StatusDown,
				StatusCode: 500,
				ErrorKind:  KindHTTPStatus,
			})
		}
	}

	// Os 3 checks de ambos os alvos foram gravados em checks.
	if got := len(b.checks(t, alvoEmManutencao)); got != 3 {
		t.Errorf("checks do alvo em manutenção = %d, queria 3", got)
	}
	if got := len(b.checks(t, alvoFora)); got != 3 {
		t.Errorf("checks do alvo fora da manutenção = %d, queria 3", got)
	}

	// Apenas o alvo fora da manutenção abriu incidente e enfileirou notificação.
	var incEmManutencao, incFora int
	err := storage.InProberTx(ctx, b.pool, func(q *db.Queries) error {
		if _, err := q.GetOpenIncident(ctx, alvoEmManutencao); err == nil {
			incEmManutencao = 1
		}
		if _, err := q.GetOpenIncident(ctx, alvoFora); err == nil {
			incFora = 1
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if incEmManutencao != 0 {
		t.Errorf("alvo em manutenção abriu incidente, deveria ser suprimido")
	}
	if incFora != 1 {
		t.Errorf("alvo fora da manutenção abriu %d incidentes, queria 1", incFora)
	}
	if len(enfileirados) != 1 {
		t.Errorf("notificações enfileiradas = %d, queria 1 (só do alvo fora da manutenção)", len(enfileirados))
	}

	// Após o fim da janela, 3 falhas consecutivas abrem incidente normalmente.
	fim := b.clk.Now().Add(35 * time.Minute)
	for i := range 3 {
		b.s.gravar(db.ClaimDueTargetsRow{
			ID:             alvoEmManutencao,
			ProjectID:      projeto,
			URL:            srv.URL,
			Method:         "GET",
			TimeoutMS:      5000,
			ExpectedStatus: 200,
			IntervalSec:    60,
		}, fim.Add(time.Duration(i)*time.Minute), Result{
			Status:     StatusDown,
			StatusCode: 500,
			ErrorKind:  KindHTTPStatus,
		})
	}
	var abriuDepois bool
	err = storage.InProberTx(ctx, b.pool, func(q *db.Queries) error {
		_, err := q.GetOpenIncident(ctx, alvoEmManutencao)
		abriuDepois = err == nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !abriuDepois {
		t.Error("após o fim da manutenção, 3 falhas não abriram incidente")
	}
	if len(enfileirados) != 2 {
		t.Errorf("notificações após manutenção = %d, queria 2", len(enfileirados))
	}
}
