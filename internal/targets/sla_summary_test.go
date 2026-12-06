package targets_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func TestSLASummaryEmptyProjectReturnsZerosAndNulls(t *testing.T) {
	a := novoAmbiente(t)
	dono := a.usuario(t)

	got, err := a.svc.SLASummary(context.Background(), targets.EscopoDe(t, a.pool, dono))
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetsTotal != 0 || got.TargetsUp != 0 || got.OpenIncidents != 0 {
		t.Fatalf("contagens inesperadas: %+v", got)
	}
	if got.Uptime24h != nil || got.Uptime7d != nil || got.Uptime30d != nil || got.P50_24hMS != nil || got.P95_24hMS != nil {
		t.Fatalf("métricas sem leituras deveriam ser nil: %+v", got)
	}
}

func TestSLASummaryAggregatesWindowsLatenciesAndIsolatesProjects(t *testing.T) {
	a := novoAmbiente(t)
	a.clk.Advance(time.Date(2026, 9, 22, 12, 20, 0, 0, time.UTC).Sub(a.clk.Now()))
	agora := a.clk.Now()
	h := agora.UTC().Truncate(time.Hour)

	dono := a.usuario(t)
	scDono := targets.EscopoDe(t, a.pool, dono)
	intruso := a.usuario(t)

	// Alvos ativos no projeto: up recente e down recente; e um alvo pausado que
	// não pode entrar em nenhum total nem média.
	upAlvo := a.alvo(t, dono)
	downAlvo := a.alvo(t, dono)
	pausado := a.alvo(t, dono)
	if _, err := a.svc.Update(context.Background(), scDono, pausado, targets.Patch{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	alheio := a.alvo(t, intruso)

	// Rollups fora de 24h (5d e 20d) e dentro de 24h (3h atrás).
	a.gravarRollup(t, upAlvo, h.Add(-20*24*time.Hour), 100, 90, ptr(int32(50)))
	a.gravarRollup(t, upAlvo, h.Add(-5*24*time.Hour), 100, 100, ptr(int32(60)))
	a.gravarRollup(t, upAlvo, h.Add(-3*time.Hour), 10, 10, ptr(int32(100)))
	// Rollup de alvo pausado e de projeto alheio: devem ser ignorados.
	a.gravarRollup(t, pausado, h.Add(-3*time.Hour), 100, 0, nil)
	a.gravarRollup(t, alheio, h.Add(-3*time.Hour), 100, 0, nil)

	// Checks na hora corrente (não consolidada): 2 up (100ms, 200ms) no upAlvo e 1 down (9000ms) no downAlvo.
	a.gravarCheck(t, upAlvo, agora.Add(-2*time.Minute), "up", 100)
	a.gravarCheck(t, upAlvo, agora.Add(-time.Minute), "up", 200)
	a.gravarCheck(t, downAlvo, agora.Add(-time.Minute), "down", 9000)
	a.gravarCheck(t, pausado, agora.Add(-time.Minute), "down", 9000)
	a.gravarCheck(t, alheio, agora.Add(-time.Minute), "down", 9000)

	// Um incidente aberto no projeto, um resolvido no projeto e um aberto alheio.
	if _, err := a.admin.Exec(context.Background(),
		`INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		uuid.Must(uuid.NewV7()), downAlvo, agora.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.admin.Exec(context.Background(),
		`INSERT INTO incidents (id, target_id, started_at, resolved_at, cause) VALUES ($1, $2, $3, $4, 'timeout')`,
		uuid.Must(uuid.NewV7()), upAlvo, agora.Add(-2*time.Hour), agora.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.admin.Exec(context.Background(),
		`INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		uuid.Must(uuid.NewV7()), alheio, agora.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}

	got, err := a.svc.SLASummary(context.Background(), scDono)
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetsTotal != 2 || got.TargetsUp != 1 || got.OpenIncidents != 1 {
		t.Fatalf("contagens = %+v, queria total=2 up=1 open_incidents=1", got)
	}
	// 24h: rollup(10/10) + checks(2/3) = 12/13
	if got.Uptime24h == nil || *got.Uptime24h != 12.0/13.0 {
		t.Errorf("uptime_24h = %v, queria %v", got.Uptime24h, 12.0/13.0)
	}
	// 7d: 5d(100/100) + 24h(12/13) = 112/113
	if got.Uptime7d == nil || *got.Uptime7d != 112.0/113.0 {
		t.Errorf("uptime_7d = %v, queria %v", got.Uptime7d, 112.0/113.0)
	}
	// 30d: 20d(90/100) + 7d(112/113) = 202/213
	if got.Uptime30d == nil || *got.Uptime30d != 202.0/213.0 {
		t.Errorf("uptime_30d = %v, queria %v", got.Uptime30d, 202.0/213.0)
	}
	// P50 / P95 (24h): hora -3h tem ok=10 p50=100 p95=100; hora corrente tem ok=2 p50=100 p95=200.
	// Média ponderada: p50 = (100*10 + 100*2)/12 = 100; p95 = round((100*10 + 200*2)/12) = 117.
	if got.P50_24hMS == nil || *got.P50_24hMS != 100 {
		t.Errorf("p50_24h_ms = %v, queria 100", got.P50_24hMS)
	}
	if got.P95_24hMS == nil || *got.P95_24hMS != 117 {
		t.Errorf("p95_24h_ms = %v, queria 117", got.P95_24hMS)
	}

	// Isolamento entre dois projetos do mesmo usuário (sem vazar do projeto A para o B).
	outroProj := testdb.NovoProjeto(t, dono, "Segundo")
	gotB, err := a.svc.SLASummary(context.Background(), escopoNo(outroProj, dono, tenancy.RoleOwner))
	if err != nil {
		t.Fatal(err)
	}
	if gotB.TargetsTotal != 0 || gotB.OpenIncidents != 0 || gotB.Uptime30d != nil {
		t.Errorf("projeto B vazio recebeu dados de A: %+v", gotB)
	}
}
