package targets_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// comIntervalo é entrada() com o intervalo pedido.
func comIntervalo(sec int32) targets.Input {
	in := entrada()
	in.IntervalSec = sec
	return in
}

// intervaloGravado lê, por fora da RLS, o intervalo gravado do alvo.
func (a ambiente) intervaloGravado(t *testing.T, id uuid.UUID) int32 {
	t.Helper()
	var sec int32
	if err := a.admin.QueryRow(context.Background(), `SELECT interval_sec FROM targets WHERE id = $1`, id).Scan(&sec); err != nil {
		t.Fatal(err)
	}
	return sec
}

// recusaDoIntervalo confere que err é o ValidationError de interval_sec com
// out_of_range.
func recusaDoIntervalo(t *testing.T, err error, contexto string) {
	t.Helper()
	var verr *targets.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("%s: %v, queria ValidationError", contexto, err)
	}
	if len(verr.Fields) != 1 || verr.Fields[0] != (targets.FieldError{Field: "interval_sec", Reason: targets.ReasonOutOfRange}) {
		t.Fatalf("%s: campos %+v, queria só interval_sec/out_of_range", contexto, verr.Fields)
	}
}

// O operador fica com o teto de administração: o 100º alvo entra, o 101º não.
func TestOperatorTitularKeepsHundredTargets(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	o := a.usuario(t)
	testdb.Operador(t, o)
	teto := tenancy.LimitesDe(true).Alvos
	a.encherAte(t, o, int(teto)-1)

	if _, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, o), entrada()); err != nil {
		t.Fatalf("o %dº alvo do operador foi recusado: %v", teto, err)
	}
	if _, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, o), entrada()); !errors.Is(err, targets.ErrLimitReached) {
		t.Fatalf("o %dº alvo do operador deu %v, queria ErrLimitReached", teto+1, err)
	}
}

// Titular grátis: 299 s é out_of_range (400), 300 s entra.
func TestFreePlanRefusesIntervalBelowMinimum(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	u := a.usuario(t)

	_, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, u), comIntervalo(299))
	recusaDoIntervalo(t, err, "Create de titular grátis com 299 s")

	alvo, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, u), comIntervalo(300))
	if err != nil {
		t.Fatalf("Create de titular grátis com 300 s: %v", err)
	}
	if got := a.intervaloGravado(t, alvo.ID); got != 300 {
		t.Errorf("intervalo gravado = %d, queria 300", got)
	}
}

// Sem intervalo no corpo, vale o padrão do plano: 300 s para o titular grátis
// e 60 s para o operador. O que sai de Create é o que foi gravado.
func TestCreateWithoutIntervalUsesPlanDefault(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	u, o := a.usuario(t), a.usuario(t)
	testdb.Operador(t, o)

	for _, c := range []struct {
		nome   string
		dono   uuid.UUID
		queria int32
	}{
		{"grátis", u, 300},
		{"operador", o, 60},
	} {
		alvo, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, c.dono), entrada())
		if err != nil {
			t.Fatalf("Create sem intervalo (%s): %v", c.nome, err)
		}
		if got := a.intervaloGravado(t, alvo.ID); got != c.queria {
			t.Errorf("intervalo gravado (%s) = %d, queria %d", c.nome, got, c.queria)
		}
		if alvo.IntervalSec != c.queria {
			t.Errorf("intervalo devolvido (%s) = %d, queria %d", c.nome, alvo.IntervalSec, c.queria)
		}
	}
}

// PATCH que baixa o intervalo abaixo do mínimo do plano é 400 e não grava.
func TestPatchIntervalBelowMinimumRefused(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	u := a.usuario(t)
	alvo, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, u), comIntervalo(300))
	if err != nil {
		t.Fatal(err)
	}

	_, err = a.svc.Update(ctx, targets.EscopoDe(t, a.pool, u), alvo.ID, targets.Patch{IntervalSec: ptr(int32(120))})
	recusaDoIntervalo(t, err, "PATCH de titular grátis para 120 s")
	if got := a.intervaloGravado(t, alvo.ID); got != 300 {
		t.Errorf("intervalo depois da recusa = %d, queria 300", got)
	}
}

// Alvo legado (60 s, gravado antes do plano): PATCH de outro campo passa, e o
// PATCH que reenvia o mesmo intervalo (o cliente que manda o objeto inteiro)
// também (ruling R3: só confere quando o intervalo muda).
func TestPatchOtherFieldKeepsLegacyInterval(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	u := a.usuario(t)
	a.encherAte(t, u, 1) // grava com 60 s, por fora do Create
	var id uuid.UUID
	if err := a.admin.QueryRow(ctx, `SELECT id FROM targets WHERE user_id = $1`, u).Scan(&id); err != nil {
		t.Fatal(err)
	}

	if _, err := a.svc.Update(ctx, targets.EscopoDe(t, a.pool, u), id, targets.Patch{Name: ptr("outro nome")}); err != nil {
		t.Errorf("PATCH só do nome num alvo legado de 60 s: %v", err)
	}
	if _, err := a.svc.Update(ctx, targets.EscopoDe(t, a.pool, u), id, targets.Patch{Name: ptr("mais um"), IntervalSec: ptr(int32(60))}); err != nil {
		t.Errorf("PATCH reenviando o mesmo intervalo de 60 s: %v", err)
	}
	if got := a.intervaloGravado(t, id); got != 60 {
		t.Errorf("intervalo depois dos PATCH = %d, queria 60", got)
	}
}

// O plano é o do titular do projeto, não o de quem age: o member grátis cria
// alvo de 30 s no projeto do operador, e o member operador não cria no
// projeto do titular grátis.
func TestMemberUsesTitularPlanNotOwn(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	o, u := a.usuario(t), a.usuario(t)
	testdb.Operador(t, o)
	m := a.usuario(t) // grátis
	mo := a.usuario(t)
	testdb.Operador(t, mo)
	po, pu := testdb.ProjetoPadrao(t, o), testdb.ProjetoPadrao(t, u)
	testdb.Membro(t, po, m, "member")
	testdb.Membro(t, pu, mo, "member")

	if _, err := a.svc.Create(ctx, escopoNoProjeto(t, a, m, po), comIntervalo(30)); err != nil {
		t.Errorf("member grátis no projeto do operador, 30 s: %v", err)
	}
	_, err := a.svc.Create(ctx, escopoNoProjeto(t, a, mo, pu), comIntervalo(30))
	recusaDoIntervalo(t, err, "member operador no projeto do titular grátis, 30 s")
}

// D1, sem retroatividade: a conta acima da cota nova edita e apaga, só não
// cria.
func TestOverQuotaAccountStillEditsAndDeletes(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	u := a.usuario(t)
	a.encherAte(t, u, 25)
	rows, err := a.admin.Query(ctx, `SELECT id FROM targets WHERE user_id = $1 ORDER BY id LIMIT 2`, u)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 2 {
		t.Fatalf("leu %d alvos, queria 2", len(ids))
	}

	if _, err := a.svc.Update(ctx, targets.EscopoDe(t, a.pool, u), ids[0], targets.Patch{Name: ptr("renomeado")}); err != nil {
		t.Errorf("PATCH do nome com 25 alvos: %v", err)
	}
	if err := a.svc.Delete(ctx, targets.EscopoDe(t, a.pool, u), ids[1]); err != nil {
		t.Errorf("Delete com 25 alvos: %v", err)
	}
	if _, err := a.svc.Create(ctx, targets.EscopoDe(t, a.pool, u), entrada()); !errors.Is(err, targets.ErrLimitReached) {
		t.Errorf("Create com 24 alvos e teto 20 deu %v, queria ErrLimitReached", err)
	}
}
