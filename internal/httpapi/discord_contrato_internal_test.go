package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/discordlink"
)

// O acordo entre discordStatusResponse e o painel, no molde de
// membros_contrato_internal_test.go: o JSON real, de toDiscordStatusResponse e
// apierr.WriteJSON, tem de continuar igual a testdata/contrato-discord.json,
// com um caso por estado. Mudou o DTO de propósito? Regrave com
// STILLON_REGRAVAR_CONTRATO=1. O painel (Task 8) lê este arquivo.
const arquivoDoContratoDiscord = "contrato-discord.json"

func TestDiscordStatusKeepsThePanelContract(t *testing.T) {
	var casos []casoDoContrato
	for _, c := range estadosDoContrato() {
		rec := httptest.NewRecorder()
		apierr.WriteJSON(rec, http.StatusOK, toDiscordStatusResponse(c.status))
		if rec.Code != http.StatusOK {
			t.Fatalf("WriteJSON deu %d", rec.Code)
		}
		casos = append(casos, casoDoContrato{Caso: c.nome, Resposta: bytes.TrimSpace(rec.Body.Bytes())})
	}
	gerado, err := json.MarshalIndent(casos, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	gerado = append(gerado, '\n')

	caminho := filepath.Join("testdata", arquivoDoContratoDiscord)
	if os.Getenv(regravarContrato) != "" {
		if err := os.WriteFile(caminho, gerado, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	gravado, err := os.ReadFile(caminho)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gerado, gravado) {
		t.Errorf("a resposta do vínculo Discord mudou; se foi de propósito, regrave com %s=1 e confira o git diff de %s",
			regravarContrato, caminho)
	}
}

// estadosDoContrato é a entrada do domínio, um caso por State. As datas vêm
// fora de UTC para provar a conversão.
func estadosDoContrato() []struct {
	nome   string
	status discordlink.Status
} {
	sp := time.FixedZone("BRT", -3*60*60)
	confirmado := time.Date(2026, 11, 28, 9, 30, 15, 123000000, sp)
	retentar := time.Date(2026, 11, 28, 10, 0, 0, 0, sp)
	convite := "https://discord.gg/stillon"
	ligado := func(st discordlink.State) discordlink.Status {
		return discordlink.Status{Enabled: true, State: st, DisplayName: "Fulano", InviteURL: convite}
	}
	comData := func(s discordlink.Status, confirmadoEm, retentarEm *time.Time) discordlink.Status {
		s.ConfirmedAt, s.RetryAt = confirmadoEm, retentarEm
		return s
	}
	return []struct {
		nome   string
		status discordlink.Status
	}{
		{"unavailable", discordlink.Status{State: discordlink.StateUnavailable}},
		{"unlinked", discordlink.Status{Enabled: true, State: discordlink.StateUnlinked,
			LastResult: discordlink.LastResultExpired, InviteURL: convite}},
		{"awaiting_member", ligado(discordlink.StateAwaitingMember)},
		{"awaiting_screening", ligado(discordlink.StateAwaitingScreening)},
		{"role_pending", func() discordlink.Status {
			s := comData(ligado(discordlink.StateRolePending), nil, &retentar)
			s.LastResult = discordlink.LastResultLinked
			return s
		}()},
		{"confirmed", comData(ligado(discordlink.StateConfirmed), &confirmado, nil)},
		{"removal_pending", comData(ligado(discordlink.StateRemovalPending), &confirmado, &retentar)},
		{"paused", comData(ligado(discordlink.StatePaused), nil, nil)},
	}
}
