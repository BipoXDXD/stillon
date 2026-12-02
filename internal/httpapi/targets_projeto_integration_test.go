package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// Mesmo usuário, dois projetos: o alvo de B, pedido pelo caminho de A, é o
// mesmo 404 de um id que não existe.
func TestTargetOfOtherProjectIsNotFoundOnProjectRoutes(t *testing.T) {
	a := newAPI(t)
	_, token := entrar(t, a)
	projetoA := testdb.ProjetoPadrao(t, a.userID)
	projetoB := testdb.NovoProjeto(t, a.userID, "B")

	var deB alvoJSON
	resp := chamar(t, a, http.MethodPost, "/api/v1/projects/"+projetoB.String()+"/targets", token, alvoValido)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST no projeto B deu %d, queria 201: %s", resp.StatusCode, lerCorpo(t, resp, nil))
	}
	lerCorpo(t, resp, &deB)

	emA := "/api/v1/projects/" + projetoA.String() + "/targets/"
	statusB, corpoB := lerCru(t, a, http.MethodGet, emA+deB.ID, token, nil)
	statusX, corpoX := lerCru(t, a, http.MethodGet, emA+uuid.NewString(), token, nil)

	if statusB != http.StatusNotFound || statusX != http.StatusNotFound {
		t.Fatalf("alvo de B pelo caminho de A deu %d e id aleatório deu %d, queria 404 nos dois", statusB, statusX)
	}
	if semTrace(t, corpoB) != semTrace(t, corpoX) {
		t.Errorf("os 404 divergem:\nalvo de B: %s\naleatório: %s", corpoB, corpoX)
	}
	if status, _ := lerCru(t, a, http.MethodGet, "/api/v1/projects/"+projetoB.String()+"/targets/"+deB.ID, token, nil); status != http.StatusOK {
		t.Errorf("o alvo de B pelo caminho de B deu %d, queria 200", status)
	}
}
