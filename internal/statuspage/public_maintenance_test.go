package statuspage_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func TestPublicViewIncludesMaintenancesAndManualUpdates(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	ctx := context.Background()
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	fora := a.alvo(t, dono, "fora")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API pública"})

	sc := a.escopo(t, dono)
	mwSvc := maintenance.NewService(a.pool, a.clk, maintenance.ComAoInvalidarPaginaPublica(a.svc.InvalidateSlugs))

	// Janela em andamento para o alvo da página.
	emCurso, err := mwSvc.Create(ctx, sc, maintenance.Input{
		Title:     "Migração de banco",
		Message:   "Pode haver lentidão.",
		StartsAt:  agora.Add(-15 * time.Minute),
		EndsAt:    agora.Add(45 * time.Minute),
		Scope:     maintenance.ScopeTargets,
		TargetIDs: []uuid.UUID{api},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mwSvc.AddMaintenanceUpdate(ctx, sc, emCurso.ID, maintenance.UpdateInput{
		Status: maintenance.StatusInProgress,
		Body:   "Executando passo 2.",
	}); err != nil {
		t.Fatal(err)
	}

	// Janela futura dentro dos próximos 7 dias (scope all).
	if _, err := mwSvc.Create(ctx, sc, maintenance.Input{
		Title:    "Atualização semanal",
		StartsAt: agora.Add(3 * 24 * time.Hour),
		EndsAt:   agora.Add(3*24*time.Hour + time.Hour),
		Scope:    maintenance.ScopeAll,
	}); err != nil {
		t.Fatal(err)
	}

	// Janela além de 7 dias não deve aparecer.
	if _, err := mwSvc.Create(ctx, sc, maintenance.Input{
		Title:    "Distante",
		StartsAt: agora.Add(8 * 24 * time.Hour),
		EndsAt:   agora.Add(8*24*time.Hour + time.Hour),
		Scope:    maintenance.ScopeAll,
	}); err != nil {
		t.Fatal(err)
	}

	// Janela só de alvo fora da página não deve aparecer.
	if _, err := mwSvc.Create(ctx, sc, maintenance.Input{
		Title:     "Só fora",
		StartsAt:  agora,
		EndsAt:    agora.Add(time.Hour),
		Scope:     maintenance.ScopeTargets,
		TargetIDs: []uuid.UUID{fora},
	}); err != nil {
		t.Fatal(err)
	}

	// Incidente aberto com update manual aparece em ActiveIncidents.
	incAberto := uuid.Must(uuid.NewV7())
	if _, err := adm.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		incAberto, api, agora.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := mwSvc.AddIncidentUpdate(ctx, sc, incAberto, maintenance.UpdateInput{
		Status: maintenance.StatusInvestigating,
		Body:   "Analisando erro 502.",
	}); err != nil {
		t.Fatal(err)
	}

	// Incidente resolvido com update manual aparece em Incidents com seus updates.
	incResolvido := uuid.Must(uuid.NewV7())
	if _, err := adm.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, resolved_at, cause) VALUES ($1, $2, $3, $4, 'timeout')`,
		incResolvido, api, agora.Add(-2*time.Hour), agora.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := mwSvc.AddIncidentUpdate(ctx, sc, incResolvido, maintenance.UpdateInput{
		Status: maintenance.StatusResolved,
		Body:   "Serviço estabilizado.",
	}); err != nil {
		t.Fatal(err)
	}

	// Incidente de alvo fora da página não aparece nem com update.
	incFora := uuid.Must(uuid.NewV7())
	if _, err := adm.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		incFora, fora, agora.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := mwSvc.AddIncidentUpdate(ctx, sc, incFora, maintenance.UpdateInput{
		Status: maintenance.StatusInvestigating,
		Body:   "Segredo.",
	}); err != nil {
		t.Fatal(err)
	}
	_ = storage.InProberTx(ctx, a.pool, func(*db.Queries) error { return nil })

	v, err := a.svc.Public(ctx, "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Maintenances) != 2 {
		t.Fatalf("Maintenances = %+v, queria 2", v.Maintenances)
	}
	if !v.Maintenances[0].InProgress || v.Maintenances[0].Title != "Migração de banco" ||
		len(v.Maintenances[0].Services) != 1 || v.Maintenances[0].Services[0] != "API pública" ||
		len(v.Maintenances[0].Updates) != 1 || v.Maintenances[0].Updates[0].Body != "Executando passo 2." {
		t.Errorf("primeira manutenção = %+v", v.Maintenances[0])
	}
	if v.Maintenances[1].InProgress || !v.Maintenances[1].AllServices || v.Maintenances[1].Title != "Atualização semanal" {
		t.Errorf("segunda manutenção = %+v", v.Maintenances[1])
	}
	if len(v.ActiveIncidents) != 1 || v.ActiveIncidents[0].Name != "API pública" ||
		len(v.ActiveIncidents[0].Updates) != 1 || v.ActiveIncidents[0].Updates[0].Body != "Analisando erro 502." {
		t.Errorf("ActiveIncidents = %+v", v.ActiveIncidents)
	}
	if len(v.Incidents) != 1 || len(v.Incidents[0].Updates) != 1 || v.Incidents[0].Updates[0].Body != "Serviço estabilizado." {
		t.Errorf("Incidents = %+v", v.Incidents)
	}
}
