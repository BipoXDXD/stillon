package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func TestMaintenanceAndStatusUpdatesRLSIsolation(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	alvoA := novoAlvo(t, pool, a, agora)
	alvoB := novoAlvo(t, pool, b, agora)
	projA := testdb.ProjetoPadrao(t, a)
	projB := testdb.ProjetoPadrao(t, b)
	mwID := novoID()

	if err := emProjetoTx(t, pool, a, func(q *db.Queries) error {
		if err := q.InsertMaintenanceWindow(ctx, db.InsertMaintenanceWindowParams{
			ID: mwID, ProjectID: projA, Title: "Manutenção A",
			StartsAt: agora, EndsAt: agora.Add(time.Hour), Scope: "targets",
			CreatedBy: a, CreatedAt: agora,
		}); err != nil {
			return err
		}
		return q.InsertMaintenanceWindowTarget(ctx, db.InsertMaintenanceWindowTargetParams{
			MaintenanceID: mwID, TargetID: alvoA,
		})
	}); err != nil {
		t.Fatal(err)
	}

	// B não vê manutenção de A.
	if err := emProjetoTx(t, pool, b, func(q *db.Queries) error {
		rows, err := q.ListMaintenanceWindows(ctx, db.ListMaintenanceWindowsParams{ProjectID: projB, MaxRows: 10})
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Errorf("B viu %d manutenções de A", len(rows))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// A não pode vincular alvo de B na manutenção de A (RLS WITH CHECK).
	err := emProjetoTx(t, pool, a, func(q *db.Queries) error {
		return q.InsertMaintenanceWindowTarget(ctx, db.InsertMaintenanceWindowTargetParams{
			MaintenanceID: mwID, TargetID: alvoB,
		})
	})
	if codigoPG(err) != "42501" {
		t.Errorf("A vinculando alvo de B deu %v, queria 42501", err)
	}

	// B não pode gravar status_update em manutenção de A.
	incA := novoIncidente(t, pool, alvoA)
	err = emProjetoTx(t, pool, b, func(q *db.Queries) error {
		_, err := q.InsertStatusUpdate(ctx, db.InsertStatusUpdateParams{
			ID: uuid.Must(uuid.NewV7()), ProjectID: projB, IncidentID: &incA,
			Status: "investigating", Body: "invasão", CreatedBy: b, CreatedAt: agora,
		})
		return err
	})
	if codigoPG(err) != "42501" {
		t.Errorf("B gravando status_update em incidente de A deu %v, queria 42501", err)
	}
	_ = storage.InProberTx
}
