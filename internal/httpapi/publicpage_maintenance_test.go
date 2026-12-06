package httpapi

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/statuspage"
)

func TestPublicPageRendersMaintenancesAndManualUpdatesWithoutScript(t *testing.T) {
	agora := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	v := statuspage.View{
		Title:       "Status da Empresa",
		GeneratedAt: agora,
		Maintenances: []statuspage.PublicMaintenance{
			{
				Title:       "Migração de banco",
				Message:     "Janela rápida de manutenção.",
				StartsAt:    agora.Add(-15 * time.Minute),
				EndsAt:      agora.Add(45 * time.Minute),
				InProgress:  true,
				AllServices: false,
				Services:    []string{"API", "Auth"},
				Updates: []statuspage.PublicStatusUpdate{
					{Status: "in_progress", Body: "Aplicando migração.", CreatedAt: agora.Add(-10 * time.Minute)},
				},
			},
			{
				Title:       "Troca de certificado",
				StartsAt:    agora.Add(24 * time.Hour),
				EndsAt:      agora.Add(25 * time.Hour),
				InProgress:  false,
				AllServices: true,
			},
		},
		ActiveIncidents: []statuspage.PublicActiveIncident{
			{
				Name:      "API",
				StartedAt: agora.Add(-20 * time.Minute),
				Updates: []statuspage.PublicStatusUpdate{
					{Status: "identified", Body: "Causa identificada no balanceador.", CreatedAt: agora.Add(-5 * time.Minute)},
				},
			},
		},
		Incidents: []statuspage.PublicIncident{
			{
				Name:       "Site",
				StartedAt:  agora.Add(-3 * time.Hour),
				ResolvedAt: agora.Add(-2 * time.Hour),
				Updates: []statuspage.PublicStatusUpdate{
					{Status: "resolved", Body: "Tráfego normalizado.", CreatedAt: agora.Add(-2 * time.Hour)},
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := RenderizarPaginaPublica(&buf, v, "nonce-teste"); err != nil {
		t.Fatal(err)
	}
	html := buf.String()

	if strings.Contains(strings.ToLower(html), "<script") {
		t.Error("status page pública contém <script>")
	}
	if strings.Contains(html, "border-left") {
		t.Error("status page pública contém border-left")
	}
	for _, trecho := range []string{
		"<h2>Manutenções</h2>",
		"Migração de banco",
		"Em andamento",
		"Serviços afetados: API, Auth",
		"Aplicando migração.",
		"Troca de certificado",
		"Agendada",
		"Todos os serviços",
		"<h2>Incidentes em andamento</h2>",
		"Identificado",
		"Causa identificada no balanceador.",
		"Resolvido",
		"Tráfego normalizado.",
	} {
		if !strings.Contains(html, trecho) {
			t.Errorf("HTML sem %q", trecho)
		}
	}
}
