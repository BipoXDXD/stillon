package pgstore_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
	"github.com/BipoXDXD/stillon/internal/tenancy/pgstore"
)

func novoUsuario(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		id, id.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	return id
}

// contar lê por fora da RLS, como superusuário.
func contar(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestListForUserShowsOnlyOwnMemberships(t *testing.T) {
	pool := testdb.New(t)
	u := novoUsuario(t, pool)
	v := novoUsuario(t, pool)
	a := testdb.ProjetoPadrao(t, u)
	b := testdb.NovoProjeto(t, v, "B de V")
	testdb.Membro(t, b, u, "viewer")
	testdb.ProjetoPadrao(t, v) // de V, sem U

	lista, err := pgstore.New(pool).ListForUser(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if len(lista) != 2 {
		t.Fatalf("lista = %+v, queria 2 projetos", lista)
	}
	if lista[0].ID != a || !lista[0].IsDefault || lista[0].Role != tenancy.RoleOwner ||
		lista[0].Name != tenancy.DefaultProjectName || lista[0].CreatedAt.IsZero() {
		t.Errorf("primeiro = %+v, queria A padrão como owner", lista[0])
	}
	if lista[1].ID != b || lista[1].IsDefault || lista[1].Role != tenancy.RoleViewer || lista[1].Name != "B de V" {
		t.Errorf("segundo = %+v, queria B como viewer", lista[1])
	}
}

func TestListForUserHidesProjectsOfSuspendedTitular(t *testing.T) {
	pool := testdb.New(t)
	u := novoUsuario(t, pool)
	v := novoUsuario(t, pool)
	a := testdb.ProjetoPadrao(t, u)
	b := testdb.NovoProjeto(t, v, "B de V")
	testdb.Membro(t, b, u, "member")
	testdb.Suspender(t, v)

	lista, err := pgstore.New(pool).ListForUser(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if len(lista) != 1 || lista[0].ID != a {
		t.Errorf("lista = %+v, queria só A (o titular de B está suspenso)", lista)
	}
}
