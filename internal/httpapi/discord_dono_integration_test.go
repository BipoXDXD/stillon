package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// vincularPorFora grava o vínculo confirmado e sem agenda da conta, com o nome
// dado, por fora da RLS.
func vincularPorFora(t *testing.T, a *api, u uuid.UUID, discordID, nome string) {
	t.Helper()
	confirmado := a.clk.Now().Add(-time.Hour)
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, observed,
		                           confirmed_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, '600000000000000001', '700000000000000001', 'present', 'present', $5, $5, $5)`,
		uuid.New(), discordID, u, nome, confirmado); err != nil {
		t.Fatal(err)
	}
}

// linhaCrua é o vínculo da conta como texto, coluna a coluna, por fora da RLS.
func linhaCrua(t *testing.T, u uuid.UUID) string {
	t.Helper()
	var s string
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT row_to_json(l)::text FROM discord_links l WHERE user_id = $1`, u).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func estadoDoCorpo(t *testing.T, corpo string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(corpo), &m); err != nil {
		t.Fatalf("corpo não é JSON: %s", corpo)
	}
	return m
}

// B não vê nem altera o vínculo de A: o GET dá unlinked sem o nome de A, e o
// check e o DELETE de B deixam a linha de A igual, byte a byte.
func TestDiscordDeOutroUsuarioNaoEhVisivelNemAlteravel(t *testing.T) {
	a, _ := apiComDiscord(t)
	canario := "CANARIO-" + uuid.NewString()[:8]
	vincularPorFora(t, a, a.userID, "500000000000000007", canario)
	antes := linhaCrua(t, a.userID)

	b := outroUsuario(t, a)
	tokenB := tokenDe(t, a, b)
	for _, rota := range []struct{ metodo, caminho string }{
		{http.MethodGet, "/api/v1/me/discord"},
		{http.MethodPost, "/api/v1/me/discord/check"},
		{http.MethodDelete, "/api/v1/me/discord"},
	} {
		a.clk.Advance(time.Minute)
		resp := pedidoCru(t, a, rota.metodo, rota.caminho, tokenB, nil, nil)
		corpo := corpoDe(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s de B: %d %s", rota.metodo, rota.caminho, resp.StatusCode, corpo)
			continue
		}
		if st := estadoDoCorpo(t, corpo)["state"]; st != "unlinked" {
			t.Errorf("%s %s de B: state %v, queria unlinked", rota.metodo, rota.caminho, st)
		}
		if strings.Contains(corpo, canario) {
			t.Errorf("%s %s de B mostra o nome de A: %s", rota.metodo, rota.caminho, corpo)
		}
	}
	if depois := linhaCrua(t, a.userID); depois != antes {
		t.Errorf("a linha de A mudou:\nantes  %s\ndepois %s", antes, depois)
	}
}

// Check e DELETE dão 202 com o estado pendente quando há trabalho agendado,
// sem anunciar efeito externo concluído; sem trabalho, 200.
func TestCheckEDesvinculoPelaRota(t *testing.T) {
	a, _ := apiComDiscord(t)
	token := tokenDe(t, a, a.userID)

	// Sem vínculo não há trabalho: 200 com unlinked.
	resp := pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/check", token, nil, nil)
	corpo := corpoDe(t, resp)
	if resp.StatusCode != http.StatusOK || estadoDoCorpo(t, corpo)["state"] != "unlinked" {
		t.Errorf("check sem vínculo: %d %s, queria 200 unlinked", resp.StatusCode, corpo)
	}

	vincularPorFora(t, a, a.userID, "500000000000000008", "Fulano")
	esperarVagaNoBaldeDoDiscord(a)
	// O check agenda a reconferência: 202, e o corpo já não anuncia o cargo.
	resp = pedidoCru(t, a, http.MethodPost, "/api/v1/me/discord/check", token, nil, nil)
	corpo = corpoDe(t, resp)
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("check: %d %s, queria 202", resp.StatusCode, corpo)
	}
	if m := estadoDoCorpo(t, corpo); m["state"] != "role_pending" || m["retry_at"] != nil {
		t.Errorf("check: %s, queria role_pending sem retry_at", corpo)
	}

	resp = pedidoCru(t, a, http.MethodDelete, "/api/v1/me/discord", token, nil, nil)
	corpo = corpoDe(t, resp)
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("DELETE: %d %s, queria 202", resp.StatusCode, corpo)
	}
	if st := estadoDoCorpo(t, corpo)["state"]; st != "removal_pending" {
		t.Errorf("DELETE: state %v, queria removal_pending", st)
	}
	if n := vinculosDe(t, a.userID); n != 1 {
		t.Errorf("%d vínculos depois do DELETE, queria 1 (o worker apaga)", n)
	}
}
