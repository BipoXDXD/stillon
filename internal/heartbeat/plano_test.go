package heartbeat_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/heartbeat"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// encherAte grava, por fora da RLS, n heartbeats de dono no Projeto padrão
// dele e devolve o id de um deles (o original das cópias).
func (a ambiente) encherAte(t *testing.T, dono uuid.UUID, n int64) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	admin := testdb.Admin(t)
	projeto := testdb.ProjetoPadrao(t, dono)
	if _, err := admin.Exec(ctx, `
		INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec,
		                        enabled, created_at, deadline_at, description, ping_resumes)
		SELECT gen_random_uuid(), $1, $2, 'hb ' || i, sha256(convert_to(gen_random_uuid()::text, 'UTF8')),
		       3600, 300, true, now(), now() + interval '1 hour', '', false
		  FROM generate_series(1, $3::int) i`, dono, projeto, n); err != nil {
		t.Fatalf("encher heartbeats de %s: %v", dono, err)
	}
	var id uuid.UUID
	if err := admin.QueryRow(ctx, `SELECT id FROM heartbeats WHERE user_id = $1 LIMIT 1`, dono).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func entradaHB() heartbeat.Input {
	return heartbeat.Input{Name: "h", Schedule: hora, Grace: tolerancia, Enabled: true}
}

// Titular grátis: o 20º heartbeat entra; com 20, criar e duplicar dão
// ErrLimitReached.
func TestFreeTitularStopsAtTwentyHeartbeats(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	svc := heartbeat.NewService(a.pool, a.clk)
	teto := tenancy.LimitesDe(false).Heartbeats
	original := a.encherAte(t, a.dono, teto-1)

	if _, _, err := svc.Create(ctx, a.escopo(t), entradaHB()); err != nil {
		t.Fatalf("o %dº heartbeat do titular grátis foi recusado: %v", teto, err)
	}
	if _, _, err := svc.Create(ctx, a.escopo(t), entradaHB()); !errors.Is(err, heartbeat.ErrLimitReached) {
		t.Errorf("Create com %d heartbeats: %v, queria ErrLimitReached", teto, err)
	}
	if _, _, err := svc.Clone(ctx, a.escopo(t), original); !errors.Is(err, heartbeat.ErrLimitReached) {
		t.Errorf("Clone com %d heartbeats: %v, queria ErrLimitReached", teto, err)
	}
	if n := a.contarHeartbeats(t, a.dono); n != teto {
		t.Errorf("%d heartbeats depois das recusas, queria %d", n, teto)
	}
}

// O operador fica com o teto de administração: o 100º entra, o 101º não.
func TestOperatorTitularKeepsHundredHeartbeats(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	svc := heartbeat.NewService(a.pool, a.clk)
	testdb.Operador(t, a.dono)
	teto := tenancy.LimitesDe(true).Heartbeats
	a.encherAte(t, a.dono, teto-1)

	if _, _, err := svc.Create(ctx, a.escopo(t), entradaHB()); err != nil {
		t.Fatalf("o %dº heartbeat do operador foi recusado: %v", teto, err)
	}
	if _, _, err := svc.Create(ctx, a.escopo(t), entradaHB()); !errors.Is(err, heartbeat.ErrLimitReached) {
		t.Errorf("o %dº heartbeat do operador deu %v, queria ErrLimitReached", teto+1, err)
	}
}
