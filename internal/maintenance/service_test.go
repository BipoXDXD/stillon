package maintenance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type ambiente struct {
	pool        *pgxpool.Pool
	clk         *clock.Fake
	svc         *maintenance.Service
	targets     *targets.Service
	statusPages *statuspage.Service
	invalidados []string
}

func novoAmbiente(t *testing.T) *ambiente {
	t.Helper()
	pool := testdb.New(t)
	clk := clock.NewFake(time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC))
	box, err := crypto.NewBox([]byte("chave-mestra-de-teste-32-bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	a := &ambiente{
		pool:        pool,
		clk:         clk,
		targets:     targets.NewService(pool, box, clk),
		statusPages: statuspage.NewService(pool, clk),
	}
	a.svc = maintenance.NewService(pool, clk, maintenance.ComAoInvalidarPaginaPublica(func(slugs ...string) {
		a.invalidados = append(a.invalidados, slugs...)
		a.statusPages.InvalidateSlugs(slugs...)
	}))
	return a
}

func (a *ambiente) usuario(t *testing.T, operator bool) (uuid.UUID, tenancy.ProjectScope) {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	if _, err := a.pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash, email_verified_at, is_operator) VALUES ($1, $2, 'x', now(), $3)`,
		id, id.String()+"@exemplo.com", operator); err != nil {
		t.Fatal(err)
	}
	proj := testdb.ProjetoPadrao(t, id)
	return id, tenancy.ProjectScope{ProjectID: proj, UserID: id, Role: tenancy.RoleOwner}
}

func (a *ambiente) alvo(t *testing.T, sc tenancy.ProjectScope, nome string) uuid.UUID {
	t.Helper()
	tg, err := a.targets.Create(context.Background(), sc, targets.Input{
		Name: nome, URL: "https://api.exemplo.com/health", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tg.ID
}

func TestMaintenanceCRUDUpdatesQuotaAndCacheInvalidation(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	_, sc := a.usuario(t, false)
	alvo1 := a.alvo(t, sc, "API")
	_, scOutro := a.usuario(t, false)
	alvoAlheio := a.alvo(t, scOutro, "Outro")

	if _, err := a.statusPages.Create(ctx, sc, statuspage.Input{
		Slug: "empresa", Title: "Empresa", Published: true,
		Items: []statuspage.Item{{TargetID: alvo1, DisplayName: "API"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Alvo de outro projeto é recusado com ValidationError.
	_, err := a.svc.Create(ctx, sc, maintenance.Input{
		Title:     "Alheio",
		StartsAt:  a.clk.Now(),
		EndsAt:    a.clk.Now().Add(time.Hour),
		Scope:     maintenance.ScopeTargets,
		TargetIDs: []uuid.UUID{alvoAlheio},
	})
	var verr *maintenance.ValidationError
	if !errors.As(err, &verr) || verr.Fields[0].Field != "target_ids" {
		t.Fatalf("alvo alheio deu %v, queria ValidationError em target_ids", err)
	}

	// Cria janela ativa cobrindo alvo1.
	mw, err := a.svc.Create(ctx, sc, maintenance.Input{
		Title:     "Manutenção API",
		Message:   "Troca de certificado",
		StartsAt:  a.clk.Now().Add(-10 * time.Minute),
		EndsAt:    a.clk.Now().Add(50 * time.Minute),
		Scope:     maintenance.ScopeTargets,
		TargetIDs: []uuid.UUID{alvo1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.invalidados) != 1 || a.invalidados[0] != "empresa" {
		t.Errorf("invalidados após Create = %v, queria [empresa]", a.invalidados)
	}

	ativo, err := a.svc.ActiveForTarget(ctx, alvo1, a.clk.Now())
	if err != nil || !ativo {
		t.Errorf("ActiveForTarget = %v, %v; queria true", ativo, err)
	}

	// Publica update na manutenção.
	up, err := a.svc.AddMaintenanceUpdate(ctx, sc, mw.ID, maintenance.UpdateInput{
		Status: maintenance.StatusInProgress,
		Body:   "Executando migração.",
	})
	if err != nil || up.Status != maintenance.StatusInProgress {
		t.Fatalf("AddMaintenanceUpdate = %+v, %v", up, err)
	}
	if len(a.invalidados) != 2 {
		t.Errorf("invalidados após AddMaintenanceUpdate = %v", a.invalidados)
	}

	// Cria incidente e publica update manual nele.
	incID := uuid.Must(uuid.NewV7())
	if err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		return q.OpenIncident(ctx, db.OpenIncidentParams{
			ID: incID, TargetID: alvo1, StartedAt: a.clk.Now(), Cause: "timeout",
		})
	}); err != nil {
		t.Fatal(err)
	}
	incUp, err := a.svc.AddIncidentUpdate(ctx, sc, incID, maintenance.UpdateInput{
		Status: maintenance.StatusInvestigating,
		Body:   "Verificando latência.",
	})
	if err != nil || incUp.IncidentID == nil || *incUp.IncidentID != incID {
		t.Fatalf("AddIncidentUpdate = %+v, %v", incUp, err)
	}

	// Listagem retorna alvo e update.
	lista, err := a.svc.List(ctx, sc)
	if err != nil || len(lista) != 1 || len(lista[0].TargetIDs) != 1 || len(lista[0].Updates) != 1 {
		t.Fatalf("List = %+v, %v", lista, err)
	}

	// Viewer não cria, não publica update e não apaga.
	viewer, _ := a.usuario(t, false)
	if _, err := testdb.Admin(t).Exec(ctx,
		`INSERT INTO project_members (project_id, user_id, role, created_at) VALUES ($1, $2, 'viewer', now())`,
		sc.ProjectID, viewer); err != nil {
		t.Fatal(err)
	}
	scViewer := tenancy.ProjectScope{ProjectID: sc.ProjectID, UserID: viewer, Role: tenancy.RoleViewer}
	if _, err := a.svc.Create(ctx, scViewer, maintenance.Input{
		Title: "Bloqueado", StartsAt: a.clk.Now(), EndsAt: a.clk.Now().Add(time.Hour), Scope: maintenance.ScopeAll,
	}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("viewer Create = %v, queria ErrForbidden", err)
	}
	if err := a.svc.Delete(ctx, scViewer, mw.ID); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("viewer Delete = %v, queria ErrForbidden", err)
	}
	if listaViewer, err := a.svc.List(ctx, scViewer); err != nil || len(listaViewer) != 1 {
		t.Errorf("viewer List = %+v, %v", listaViewer, err)
	}

	// Remove manutenção.
	if err := a.svc.Delete(ctx, sc, mw.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.Delete(ctx, sc, mw.ID); !errors.Is(err, maintenance.ErrNotFound) {
		t.Errorf("segundo Delete = %v, queria ErrNotFound", err)
	}

	// Cota do plano grátis: 10 ativas/futuras; uma janela já encerrada não conta.
	if _, err := a.svc.Create(ctx, sc, maintenance.Input{
		Title:    "Passada",
		StartsAt: a.clk.Now().Add(-2 * time.Hour),
		EndsAt:   a.clk.Now().Add(-time.Hour),
		Scope:    maintenance.ScopeAll,
	}); err != nil {
		t.Fatal(err)
	}
	for range tenancy.LimitesDe(false).ManutencoesAtivasPorProjeto {
		if _, err := a.svc.Create(ctx, sc, maintenance.Input{
			Title:    "Futura",
			StartsAt: a.clk.Now().Add(time.Hour),
			EndsAt:   a.clk.Now().Add(2 * time.Hour),
			Scope:    maintenance.ScopeAll,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.svc.Create(ctx, sc, maintenance.Input{
		Title:    "Acima",
		StartsAt: a.clk.Now().Add(time.Hour),
		EndsAt:   a.clk.Now().Add(2 * time.Hour),
		Scope:    maintenance.ScopeAll,
	}); !errors.Is(err, maintenance.ErrLimitReached) {
		t.Errorf("11ª manutenção ativa deu %v, queria ErrLimitReached", err)
	}
}
