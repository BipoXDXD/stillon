package pgstore_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
	"github.com/BipoXDXD/stillon/internal/tenancy/pgstore"
)

// segurarTravaDosMembros toma, numa conexão do Admin, a trava de sessão
// stillon.members do projeto, e devolve a função que a solta (idempotente,
// também chamada no cleanup, para a exclusão não esperar para sempre se o
// teste morrer com a trava segura).
func segurarTravaDosMembros(t *testing.T, projeto uuid.UUID) (soltar func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := testdb.Admin(t).Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	chave := `hashtextextended('stillon.members:' || $1::uuid::text, 0)`
	var umaVez sync.Once
	soltar = func() {
		umaVez.Do(func() {
			if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(`+chave+`)`, projeto); err != nil {
				t.Error(err)
			}
			conn.Release()
		})
	}
	t.Cleanup(soltar)
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(`+chave+`)`, projeto); err != nil {
		t.Fatal(err)
	}
	return soltar
}

func excluirAoFundo(st *pgstore.Store, ator, projeto uuid.UUID, nome string) chan error {
	fim := make(chan error, 1)
	go func() {
		fim <- st.Delete(context.Background(), ator, projeto, nome, time.Now())
	}()
	return fim
}

func esperarExclusao(t *testing.T, fim chan error) error {
	t.Helper()
	select {
	case err := <-fim:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("a exclusão não terminou depois de soltar a trava")
		return nil
	}
}

// O papel de quem exclui vale o de depois da trava: o owner que passou pela
// conferência de pertença e espera a trava enquanto é rebaixado a member é
// recusado com o papel novo.
func TestExcluirProjetoRelePapelSobATrava(t *testing.T) {
	pool := testdb.New(t)
	a, o := novoUsuario(t, pool), novoUsuario(t, pool)
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, o, "owner")
	st := pgstore.New(pool)

	soltar := segurarTravaDosMembros(t, p)
	fim := excluirAoFundo(st, o, p, "Equipe")
	if !testdb.EsperarBloqueados(t, pool, 1, fim) {
		t.Fatalf("a exclusão terminou sem esperar a trava dos membros: %v", <-fim)
	}
	if _, err := testdb.Admin(t).Exec(context.Background(),
		`UPDATE project_members SET role = 'member' WHERE project_id = $1 AND user_id = $2`, p, o); err != nil {
		t.Fatal(err)
	}
	soltar()

	if err := esperarExclusao(t, fim); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("o owner rebaixado excluiu com o papel antigo: %v, queria ErrForbidden", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, p); n != 1 {
		t.Error("o projeto sumiu: a exclusão do rebaixado passou")
	}
}

// Duas exclusões simultâneas do mesmo projeto: uma exclui, a outra, que
// esperava a trava, encontra o projeto já apagado e recebe ErrProjectNotFound
// (e não ErrNotMember, que a releitura do papel devolveria).
func TestExcluirProjetoSimultaneoUmSo(t *testing.T) {
	pool := testdb.New(t)
	a, o := novoUsuario(t, pool), novoUsuario(t, pool)
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, o, "owner")
	st := pgstore.New(pool)

	soltar := segurarTravaDosMembros(t, p)
	// As duas escrevem no mesmo canal: EsperarBloqueados vê qualquer uma que
	// termine antes da hora.
	fim := make(chan error, 2)
	for _, ator := range []uuid.UUID{a, o} {
		go func() { fim <- st.Delete(context.Background(), ator, p, "Equipe", time.Now()) }()
	}
	if !testdb.EsperarBloqueados(t, pool, 2, fim) {
		t.Fatalf("uma exclusão terminou sem esperar a trava dos membros: %v", <-fim)
	}
	soltar()

	errA, errO := esperarExclusao(t, fim), esperarExclusao(t, fim)
	ok, naoAchou := 0, 0
	for _, err := range []error{errA, errO} {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, tenancy.ErrProjectNotFound):
			naoAchou++
		}
	}
	if ok != 1 || naoAchou != 1 {
		t.Errorf("exclusões simultâneas = (%v, %v), queria uma nil e outra ErrProjectNotFound", errA, errO)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, p); n != 0 {
		t.Error("o projeto continua depois das duas exclusões")
	}
}

// Quem não é membro não descobre o projeto: ErrProjectNotFound antes de
// qualquer conferência de papel, e o projeto fica.
func TestExcluirProjetoNaoMembroNaoAcha(t *testing.T) {
	pool := testdb.New(t)
	a, c := novoUsuario(t, pool), novoUsuario(t, pool)
	p := testdb.NovoProjeto(t, a, "Equipe")

	err := pgstore.New(pool).Delete(context.Background(), c, p, "Equipe", time.Now())
	if !errors.Is(err, tenancy.ErrProjectNotFound) {
		t.Errorf("Delete de quem não é membro = %v, queria ErrProjectNotFound", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, p); n != 1 {
		t.Error("o projeto sumiu pela mão de quem não é membro")
	}
}
