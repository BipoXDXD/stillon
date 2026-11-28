package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
)

// A migration que sobe ao mínimo do plano os intervalos legados (D2 = a),
// achada pelo nome: o número é provisório até o merge.
const sufixoIntervaloMinimo = "intervalo_minimo_do_plano"

// alvoNoIntervalo grava, por fora da RLS, um alvo do dono no projeto com o
// intervalo e o next_run_at dados.
func alvoNoIntervalo(t *testing.T, admin *pgxpool.Pool, dono, projeto uuid.UUID, intervalo int32, proximo time.Time) uuid.UUID {
	t.Helper()
	id := novoID()
	if _, err := admin.Exec(context.Background(), `
		INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms,
		                     expected_status, enabled, next_run_at, created_at)
		VALUES ($1, $2, $3, 'alvo', 'https://exemplo.com', 'GET', $4, 5000, 200, true, $5, $6)`,
		id, dono, projeto, intervalo, proximo, agora); err != nil {
		t.Fatalf("criar alvo de %d s: %v", intervalo, err)
	}
	return id
}

// Alvos de titular grátis abaixo de 300 s sobem a 300; os de 600 ficam, e os
// de titular operador também. next_run_at não muda em nenhum.
func TestLegacyIntervalsRaisedForFreeTitulars(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, sufixoIntervaloMinimo)
	pool, admin, dsn := bancoNaVersao(t, versao-1)

	u := novoUsuario(t, pool)
	o := novoUsuario(t, pool)
	if _, err := admin.Exec(ctx, `UPDATE users SET is_operator = true WHERE id = $1`, o); err != nil {
		t.Fatal(err)
	}
	pu, po := projetoPadraoDe(t, pool, u), projetoPadraoDe(t, pool, o)
	proximo := agora.Add(42 * time.Second)
	casos := []struct {
		nome  string
		alvo  uuid.UUID
		quero int32
	}{
		{"grátis com 30 s", alvoNoIntervalo(t, admin, u, pu, 30, proximo), 300},
		{"grátis com 600 s", alvoNoIntervalo(t, admin, u, pu, 600, proximo), 600},
		{"operador com 30 s", alvoNoIntervalo(t, admin, o, po, 30, proximo), 30},
	}

	if err := storage.MigrateUpTo(ctx, dsn, versao); err != nil {
		t.Fatalf("subir a %d: %v", versao, err)
	}
	for _, k := range casos {
		var intervalo int32
		var prox time.Time
		if err := admin.QueryRow(ctx, `SELECT interval_sec, next_run_at FROM targets WHERE id = $1`, k.alvo).
			Scan(&intervalo, &prox); err != nil {
			t.Fatal(err)
		}
		if intervalo != k.quero {
			t.Errorf("%s: intervalo = %d, queria %d", k.nome, intervalo, k.quero)
		}
		if !prox.Equal(proximo) {
			t.Errorf("%s: next_run_at = %s, queria %s", k.nome, prox, proximo)
		}
	}
}

// O Down não desfaz nada (o intervalo anterior não foi guardado), mas desce e
// deixa subir de novo.
func TestLegacyIntervalsMigrationDownUp(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, sufixoIntervaloMinimo)
	_, _, dsn := bancoNaVersao(t, versao)
	if err := storage.MigrateDownTo(ctx, dsn, versao-1); err != nil {
		t.Fatalf("down da %d: %v", versao, err)
	}
	if err := storage.MigrateUpTo(ctx, dsn, versao); err != nil {
		t.Fatalf("subir a %d de novo: %v", versao, err)
	}
}
