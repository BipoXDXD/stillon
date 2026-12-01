package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// projetoDoGUC lê app.project_id na transação (vazio quando nunca foi ligado).
func projetoDoGUC(t *testing.T, tx pgx.Tx) string {
	t.Helper()
	var projeto string
	if err := tx.QueryRow(context.Background(),
		`SELECT coalesce(current_setting('app.project_id', true), '')`).Scan(&projeto); err != nil {
		t.Fatalf("ler app.project_id: %v", err)
	}
	return projeto
}

// pa é de A e tem um alvo; pb e pb2 são de B. Na exclusão da conta de B,
// entrar num projeto alheio é recusado sem tocar no GUC (o alvo de A continua
// invisível); entrar nos dele liga o GUC, e entrar de novo troca de projeto.
func TestEscopoDeExclusaoSoEntraEmProjetoDoUsuario(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := novoUsuario(t, pool)
	pa := testdb.ProjetoPadrao(t, a)
	testdb.Recursos(t, a, pa, 1, 0, 0)
	b := novoUsuario(t, pool)
	pb := testdb.ProjetoPadrao(t, b)
	pb2 := testdb.NovoProjeto(t, b, "segundo de B")

	g := &guardaTx{Beginner: pool}
	err := storage.InAccountDeletionTx(ctx, g, b, func(_ *db.Queries, entrar storage.EntrarNoProjeto) error {
		if err := entrar(ctx, pa); !errors.Is(err, tenancy.ErrNotMember) {
			t.Errorf("entrar no projeto de A deu %v; queria tenancy.ErrNotMember", err)
		}
		if got := projetoDoGUC(t, g.tx); got != "" {
			t.Errorf("depois da recusa, app.project_id = %q; queria ''", got)
		}
		var alvos int
		if err := g.tx.QueryRow(ctx, `SELECT count(*) FROM targets WHERE project_id = $1`, pa).Scan(&alvos); err != nil {
			t.Fatalf("contar os alvos de A: %v", err)
		}
		if alvos != 0 {
			t.Errorf("depois da recusa, B enxerga %d alvo(s) de A; queria 0", alvos)
		}

		if err := entrar(ctx, pb); err != nil {
			t.Errorf("entrar no projeto de B: %v", err)
		}
		if got := projetoDoGUC(t, g.tx); got != pb.String() {
			t.Errorf("depois de entrar em pb, app.project_id = %q; queria %q", got, pb)
		}

		if err := entrar(ctx, pa); !errors.Is(err, tenancy.ErrNotMember) {
			t.Errorf("entrar de novo no projeto de A deu %v; queria tenancy.ErrNotMember", err)
		}
		if got := projetoDoGUC(t, g.tx); got != pb.String() {
			t.Errorf("depois da segunda recusa, app.project_id = %q; queria %q", got, pb)
		}

		if err := entrar(ctx, pb2); err != nil {
			t.Errorf("trocar para o segundo projeto de B: %v", err)
		}
		if got := projetoDoGUC(t, g.tx); got != pb2.String() {
			t.Errorf("depois da troca, app.project_id = %q; queria %q", got, pb2)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A é titular de p, suspensa, e B é member. A exclusão da conta de B ainda
// entra em p (o D4 desliga os canais de B lá), enquanto ActiveMembershipRole,
// o filtro do resto da aplicação, recusa o mesmo par: a diferença é de
// propósito.
func TestEscopoDeExclusaoEntraEmProjetoDeTitularSuspenso(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := novoUsuario(t, pool)
	p := testdb.ProjetoPadrao(t, a)
	b := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, b)
	testdb.Membro(t, p, b, "member")
	testdb.Suspender(t, a)

	err := storage.InAccountDeletionTx(ctx, pool, b, func(q *db.Queries, entrar storage.EntrarNoProjeto) error {
		if err := entrar(ctx, p); err != nil {
			t.Errorf("entrar no projeto da titular suspensa: %v", err)
		}
		if _, err := q.ActiveMembershipRole(ctx, db.ActiveMembershipRoleParams{ProjectID: p, UserID: b}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("ActiveMembershipRole com a titular suspensa deu %v; queria pgx.ErrNoRows", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// uuid.Nil nunca é usuário nem projeto: a transação não abre, e entrar recusa
// sem consultar.
func TestInAccountDeletionTxRecusaNil(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()

	chamou := false
	err := storage.InAccountDeletionTx(ctx, pool, uuid.Nil, func(*db.Queries, storage.EntrarNoProjeto) error {
		chamou = true
		return nil
	})
	if !errors.Is(err, storage.ErrNoUser) {
		t.Errorf("usuário uuid.Nil deu %v; queria storage.ErrNoUser", err)
	}
	if chamou {
		t.Error("fn rodou sem usuário")
	}

	u := novoUsuario(t, pool)
	err = storage.InAccountDeletionTx(ctx, pool, u, func(_ *db.Queries, entrar storage.EntrarNoProjeto) error {
		if err := entrar(ctx, uuid.Nil); !errors.Is(err, storage.ErrNoProject) {
			t.Errorf("entrar em uuid.Nil deu %v; queria storage.ErrNoProject", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
