package httpapi

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/incident/history"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/targets"
)

// Allowlist de saída (Secure APIs 4.6.2): cada DTO abaixo tem exatamente estas
// chaves. Um campo novo tem de passar por aqui, de propósito. Os que têm esse
// teste nas integrações (alvo, heartbeat, sessão, resumo) ficam de fora.
func TestDTOsDeSaidaTemExatamenteAsChavesDoContrato(t *testing.T) {
	agora := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	casos := map[string]struct {
		dto    any
		chaves []string
	}{
		"canal": {
			toChannelResponse(notify.Channel{
				ID: uuid.New(), Kind: notify.KindDiscord, Hint: "webhook …6789", Status: notify.StatusFailing,
				Enabled: true, CreatedAt: agora, LastFailureAt: agora, LastError: notify.Reason("x"),
			}),
			[]string{"created_at", "enabled", "hint", "id", "kind", "last_error", "last_failure_at", "routing", "status"},
		},
		"entrega do canal": {
			toChannelDeliveryResponse(notify.Delivery{
				ID: uuid.New(), TargetName: "api", Event: "opened", Status: "sent", Attempts: 1, CreatedAt: agora,
			}),
			[]string{"attempts", "created_at", "event", "id", "incident_id", "last_error", "sent_at", "status", "target_name"},
		},
		"incidente": {
			toIncidentResponse(history.Incident{ID: uuid.New(), TargetID: uuid.New(), TargetName: "api", StartedAt: agora, Cause: "timeout"}),
			[]string{"acknowledged_at", "cause", "id", "resolved_at", "started_at", "target_id", "target_name", "updates"},
		},
		"manutenção": {
			toMaintenanceResponse(maintenance.Maintenance{
				ID: uuid.New(), Title: "Janela", StartsAt: agora, EndsAt: agora.Add(time.Hour),
				Scope: maintenance.ScopeAll, CreatedAt: agora,
			}),
			[]string{"created_at", "ends_at", "id", "message", "scope", "starts_at", "target_ids", "title", "updates"},
		},
		"atualização de status": {
			toStatusUpdateResponse(maintenance.StatusUpdate{
				ID: uuid.New(), IncidentID: new(uuid.New()), Status: maintenance.StatusInvestigating,
				Body: "Analisando", CreatedAt: agora,
			}),
			[]string{"body", "created_at", "id", "incident_id", "status"},
		},
		"página de status": {
			(&StatusPageHandlers{baseURL: "https://exemplo.com", emailEnabled: true}).toResponse(statuspage.Page{
				ID: uuid.New(), Slug: "empresa", Title: "T", Published: true, AllowSubscriptions: true,
				ActiveSubscriberCount: 3, CreatedAt: agora,
				Items: []statuspage.Item{{TargetID: uuid.New(), DisplayName: "API", GroupName: "Core"}},
			}),
			[]string{"active_subscriber_count", "allow_subscriptions", "created_at", "email_enabled", "id", "items", "public_url", "published", "slug", "title"},
		},
		"item da página": {statusPageItemJSON{}, []string{"display_name", "group_name", "target_id"}},
		"conta":          {meResponse{}, []string{"created_at", "email", "email_verified", "id", "totp_enabled"}},
		"check":          {checkResponse{}, []string{"checked_at", "dns_ms", "error_kind", "latency_ms", "status", "status_code", "tcp_ms", "tls_ms", "ttfb_ms"}},
		"hora da série":  {rollupResponse{}, []string{"bucket", "max_ms", "ok", "p50_ms", "p95_ms", "p99_ms", "total"}},
		"token":          {tokenResponse{}, []string{"access_token", "expires_in"}},
		"vínculo Discord": {
			toDiscordStatusResponse(discordlink.Status{Enabled: true, State: discordlink.StateConfirmed, ConfirmedAt: &agora}),
			[]string{"confirmed_at", "display_name", "enabled", "invite_url", "last_result", "retry_at", "state"},
		},
		"início do Discord": {discordStartResponse{}, []string{"authorization_url", "expires_at"}},
		"resumo SLA": {
			toProjectSLASummaryResponse(targets.ProjectSLASummary{}),
			[]string{"open_incidents", "p50_24h_ms", "p95_24h_ms", "targets_total", "targets_up", "uptime_24h", "uptime_30d", "uptime_7d"},
		},
		"auditoria item": {
			auditLogItemResponse{},
			[]string{"action", "actor_email", "actor_type", "api_key_id", "api_key_name", "api_key_prefix", "at", "entity", "entity_id", "id"},
		},
		"auditoria lista": {
			auditLogListResponse{Items: []auditLogItemResponse{}, NextCursor: "c"},
			[]string{"items", "next_cursor"},
		},
	}
	for nome, c := range casos {
		t.Run(nome, func(t *testing.T) {
			cru, err := json.Marshal(c.dto)
			if err != nil {
				t.Fatal(err)
			}
			var campos map[string]json.RawMessage
			if err := json.Unmarshal(cru, &campos); err != nil {
				t.Fatal(err)
			}
			if got := slices.Sorted(maps.Keys(campos)); !slices.Equal(got, c.chaves) {
				t.Errorf("chaves %v, queria %v", got, c.chaves)
			}
		})
	}
}

// Canal que nunca falhou sai com os dois campos em null, e não sem eles: o
// conjunto de chaves é o mesmo nos dois estados.
func TestCanalSemFalhaMantemAsChaves(t *testing.T) {
	cru, err := json.Marshal(toChannelResponse(notify.Channel{ID: uuid.New()}))
	if err != nil {
		t.Fatal(err)
	}
	var campos map[string]json.RawMessage
	if err := json.Unmarshal(cru, &campos); err != nil {
		t.Fatal(err)
	}
	for _, chave := range []string{"last_error", "last_failure_at"} {
		if string(campos[chave]) != "null" {
			t.Errorf("%s = %s, queria null", chave, campos[chave])
		}
	}
}
