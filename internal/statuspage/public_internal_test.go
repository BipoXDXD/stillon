package statuspage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// O dono despublica enquanto uma projeção está no ar. A projeção leu a página
// antes da mudança; sem a geração, ela a gravaria no cache depois do forget, e
// a página seguiria pública por 30 s. O gancho faz a mudança exatamente entre a
// leitura e a gravação no cache.
func TestUnpublishDuringAProjectionIsNotUndoneByTheCache(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := NewService(pool, clock.NewFake(time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)))
	dono := uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		dono, dono.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	// O papel vale pelo lido no banco: o do escopo montado à mão não conta.
	escopo := tenancy.ProjectScope{ProjectID: testdb.ProjetoPadrao(t, dono), UserID: dono, Role: tenancy.RoleOwner}
	p, err := svc.Create(ctx, escopo, Input{Slug: "empresa", Title: "Status", Published: true})
	if err != nil {
		t.Fatal(err)
	}

	nao := false
	svc.depoisDeProjetar = func(string) {
		svc.depoisDeProjetar = nil // uma vez só
		if _, err := svc.Update(ctx, escopo, p.ID, Patch{Published: &nao}); err != nil {
			t.Error(err)
		}
	}
	// Quem estava no voo recebe a página já despublicada: a geração mudou
	// durante o voo, e a consulta é refeita.
	if _, err := svc.Public(ctx, "empresa"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a chamada durante a mudança deu %v; queria ErrNotFound", err)
	}
	// E a projeção velha não ficou no cache.
	if _, err := svc.Public(ctx, "empresa"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a chamada seguinte deu %v; queria ErrNotFound, e não a versão velha em cache", err)
	}
}

// Aquece /p/empresa em cache, limpa com InvalidateSlugs e simula uma corrida
// entre uma projeção em voo e outra invalidação via depoisDeProjetar: o valor
// obsoleto não pode entrar no cache e a releitura reflete o estado novo do banco.
func TestInvalidateSlugsClearsHotCacheAndRacingFlight(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	clk := clock.NewFake(time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC))
	svc := NewService(pool, clk)
	dono := uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		dono, dono.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	escopo := tenancy.ProjectScope{ProjectID: testdb.ProjetoPadrao(t, dono), UserID: dono, Role: tenancy.RoleOwner}
	p, err := svc.Create(ctx, escopo, Input{Slug: "empresa", Title: "Inicial", Published: true})
	if err != nil {
		t.Fatal(err)
	}

	atualizarTituloNoBanco := func(titulo string) {
		t.Helper()
		err := storage.InProjectTx(ctx, pool, dono, escopo.ProjectID, func(q *db.Queries, _ tenancy.ProjectScope) error {
			_, err := q.UpdateStatusPage(ctx, db.UpdateStatusPageParams{
				ProjectID: escopo.ProjectID, ID: p.ID, Slug: "empresa", Title: titulo, Published: true,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Aquece o cache e confirma hit antes do TTL.
	if v, err := svc.Public(ctx, "empresa"); err != nil || v.Title != "Inicial" {
		t.Fatalf("aquecimento = %+v, %v; queria Inicial", v, err)
	}
	atualizarTituloNoBanco("Intermediario")
	clk.Advance(10 * time.Second)
	if v, err := svc.Public(ctx, "empresa"); err != nil || v.Title != "Inicial" {
		t.Fatalf("antes de invalidar veio %q (%v), queria Inicial do cache", v.Title, err)
	}

	// 2. Invalida o cache quente e injeta corrida durante o voo seguinte.
	svc.InvalidateSlugs("", "empresa", "")
	svc.depoisDeProjetar = func(slug string) {
		svc.depoisDeProjetar = nil // uma vez só
		atualizarTituloNoBanco("Final")
		svc.InvalidateSlugs(slug)
	}

	v, err := svc.Public(ctx, "empresa")
	if err != nil || v.Title != "Final" {
		t.Fatalf("durante a corrida veio %+v (%v); queria Final do banco", v, err)
	}
	if _, ok := svc.cache.get("empresa", clk.Now()); ok {
		t.Errorf("cache guardou a projeção obsoleta durante a corrida")
	}
	if v, err := svc.Public(ctx, "empresa"); err != nil || v.Title != "Final" {
		t.Errorf("releitura seguinte veio %+v (%v); queria Final", v, err)
	}
}
