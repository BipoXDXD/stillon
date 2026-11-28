package testdb

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// ApagarProjetosDoTitular apaga, como superusuário (Admin), por fora da RLS,
// os projetos de que id é titular. Os recursos deles saem pela cascata do
// project_id. Depois disso, apagar a linha de users passa pelo RESTRICT de
// projects_titular_id_fkey (00054).
func ApagarProjetosDoTitular(t *testing.T, id uuid.UUID) {
	t.Helper()
	if _, err := Admin(t).Exec(context.Background(),
		`DELETE FROM projects WHERE titular_id = $1`, id); err != nil {
		t.Fatalf("apagar os projetos do titular %s: %v", id, err)
	}
}

// ApagarUsuario apaga a conta como os testes faziam antes do RESTRICT do
// titular: primeiro os projetos de que ela é titular, depois a linha de users.
// O que ela criou em projetos alheios fica, com user_id NULL (ON DELETE SET
// NULL da 00054).
func ApagarUsuario(t *testing.T, id uuid.UUID) {
	t.Helper()
	ApagarProjetosDoTitular(t, id)
	if _, err := Admin(t).Exec(context.Background(),
		`DELETE FROM users WHERE id = $1`, id); err != nil {
		t.Fatalf("apagar o usuário %s: %v", id, err)
	}
}
