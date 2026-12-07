package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// O outro lado da allowlist, pelo Routes de verdade: cada listagem segue
// aceitando todos os seus parâmetros juntos, e o repetido não é recusado
// (como no resumo; só a prévia do cron recusa).
func TestListingsAcceptTheirOwnParameters(t *testing.T) {
	a := newAPI(t)
	dono := tokenDe(t, a, a.userID)
	id, _ := criarHB(t, a, a.userID, dono, corpoDePeriodo)
	canalID := criarCanalDiscord(t, a, dono)
	pagina := "limit=5&cursor=" + uuid.NewString()
	for _, rota := range []struct{ caminho, filtros string }{
		{rotaNoPadrao(t, a.userID, "/targets"), ""},
		{rotaNoPadrao(t, a.userID, "/incidents"), "status=open&target_id=" + uuid.NewString() + "&"},
		{rotaNoPadrao(t, a.userID, "/heartbeats"), ""},
		{rotaNoPadrao(t, a.userID, "/heartbeats/") + id + "/events", ""},
		{rotaNoPadrao(t, a.userID, "/heartbeats/") + id + "/incidents", "status=resolved&"},
		{rotaNoPadrao(t, a.userID, "/channels/") + canalID + "/deliveries", "status=sent&event=opened&"},
	} {
		for _, consulta := range []string{rota.filtros + pagina, "limit=5&limit=6"} {
			status, corpo := lerCru(t, a, http.MethodGet, rota.caminho+"?"+consulta, dono, nil)
			if status != http.StatusOK {
				t.Errorf("%s?%s deu %d: %s", rota.caminho, consulta, status, corpo)
			}
		}
	}
}
