package httpapi_test

import (
	"slices"
	"strings"
	"testing"
)

const prefixoDoProjeto = "/api/v1/projects/{projectID}/"

// recursosDeProjeto são os recursos que vivem num projeto. Depois do 7.3,
// nenhuma rota deles pode existir fora de /api/v1/projects/{projectID}/.
var recursosDeProjeto = []string{"targets", "incidents", "heartbeats", "channels", "status-pages", "api-keys"}

// TestNoResourceRouteOutsideAProject lê todas as rotas registradas e falha se
// alguma rota de recurso estiver fora de /api/v1/projects/{projectID}/.
// Sabotagem: registrar de volta uma rota antiga em routes.go.
func TestNoResourceRouteOutsideAProject(t *testing.T) {
	var porProjeto int
	for _, rota := range rotasRegistradas(t) {
		_, caminho, _ := strings.Cut(rota, " ")
		if strings.HasPrefix(caminho, prefixoDoProjeto) {
			porProjeto++
			continue
		}
		resto, ok := strings.CutPrefix(caminho, "/api/v1/")
		if !ok {
			continue
		}
		recurso, _, _ := strings.Cut(resto, "/")
		if slices.Contains(recursosDeProjeto, recurso) {
			t.Errorf("rota de recurso fora de projeto: %s", rota)
		}
	}
	if porProjeto < 30 {
		t.Fatalf("achei só %d rotas sob %s; a enumeração deixou de enxergá-las", porProjeto, prefixoDoProjeto)
	}
}
