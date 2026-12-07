package notify

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func TestValidateRoutingInput(t *testing.T) {
	t1, t2 := uuid.New(), uuid.New()
	h1 := uuid.New()

	t.Run("all limpa filtros e normaliza eventos", func(t *testing.T) {
		got, err := validateRoutingInput(RoutingInput{
			Scope:        RouteScopeAll,
			Events:       []string{RouteEventTLSExpiring, RouteEventOpened, RouteEventOpened},
			Tags:         []string{"Prod"},
			TargetIDs:    []uuid.UUID{t1},
			HeartbeatIDs: []uuid.UUID{h1},
		})
		if err != nil {
			t.Fatalf("erro inesperado: %v", err)
		}
		if got.Scope != RouteScopeAll {
			t.Errorf("Scope = %q, queria all", got.Scope)
		}
		if !slices.Equal(got.Events, []string{RouteEventOpened, RouteEventTLSExpiring}) {
			t.Errorf("Events = %v", got.Events)
		}
		if len(got.Tags) != 0 || len(got.TargetIDs) != 0 || len(got.HeartbeatIDs) != 0 {
			t.Errorf("all deveria limpar filtros, veio %+v", got)
		}
	})

	t.Run("filtered deduplica e normaliza tags e ids", func(t *testing.T) {
		got, err := validateRoutingInput(RoutingInput{
			Scope:        RouteScopeFiltered,
			Events:       []string{RouteEventResolved, RouteEventOpened},
			Tags:         []string{" API ", "prod", "api"},
			TargetIDs:    []uuid.UUID{t1, t2, t1},
			HeartbeatIDs: []uuid.UUID{h1, h1},
		})
		if err != nil {
			t.Fatalf("erro inesperado: %v", err)
		}
		if !slices.Equal(got.Events, []string{RouteEventOpened, RouteEventResolved}) {
			t.Errorf("Events = %v", got.Events)
		}
		if !slices.Equal(got.Tags, []string{"api", "prod"}) {
			t.Errorf("Tags = %v", got.Tags)
		}
		if !slices.Equal(got.TargetIDs, []uuid.UUID{t1, t2}) {
			t.Errorf("TargetIDs = %v", got.TargetIDs)
		}
		if !slices.Equal(got.HeartbeatIDs, []uuid.UUID{h1}) {
			t.Errorf("HeartbeatIDs = %v", got.HeartbeatIDs)
		}
	})

	casosErro := []struct {
		nome   string
		in     RoutingInput
		field  string
		reason string
	}{
		{"scope vazio", RoutingInput{Events: []string{"opened"}}, "scope", ReasonRequired},
		{"scope inválido", RoutingInput{Scope: "none", Events: []string{"opened"}}, "scope", ReasonInvalid},
		{"events vazio", RoutingInput{Scope: "all"}, "events", ReasonRequired},
		{"events inválido", RoutingInput{Scope: "all", Events: []string{"reminder"}}, "events", ReasonInvalid},
		{"tag inválida", RoutingInput{Scope: "filtered", Events: []string{"opened"}, Tags: []string{"a b"}}, "tags", ReasonInvalid},
		{"target_id nulo", RoutingInput{Scope: "filtered", Events: []string{"opened"}, TargetIDs: []uuid.UUID{uuid.Nil}}, "target_ids", ReasonInvalid},
		{"heartbeat_id nulo", RoutingInput{Scope: "filtered", Events: []string{"opened"}, HeartbeatIDs: []uuid.UUID{uuid.Nil}}, "heartbeat_ids", ReasonInvalid},
	}
	for _, c := range casosErro {
		t.Run(c.nome, func(t *testing.T) {
			_, err := validateRoutingInput(c.in)
			var verr *ValidationError
			if !errors.As(err, &verr) || verr.Field != c.field || verr.Reason != c.reason {
				t.Errorf("erro = %v, queria %s/%s", err, c.field, c.reason)
			}
		})
	}
}

func TestListDeliveriesValidation(t *testing.T) {
	svc := NewChannelService(nil, nil, nil, nil, nil, "")
	sc := tenancy.ProjectScope{UserID: uuid.New(), ProjectID: uuid.New(), Role: tenancy.RoleViewer}
	for _, c := range []struct {
		nome   string
		f      DeliveryFilter
		field  string
		reason string
	}{
		{"status inválido", DeliveryFilter{Status: "unknown"}, "status", ReasonInvalid},
		{"event inválido", DeliveryFilter{Event: "created"}, "event", ReasonInvalid},
		{"limit negativo", DeliveryFilter{Limit: -1}, "limit", ReasonOutOfRange},
		{"limit acima", DeliveryFilter{Limit: 101}, "limit", ReasonOutOfRange},
	} {
		t.Run(c.nome, func(t *testing.T) {
			_, err := svc.ListDeliveries(context.Background(), sc, uuid.New(), c.f)
			var verr *ValidationError
			if !errors.As(err, &verr) || verr.Field != c.field || verr.Reason != c.reason {
				t.Errorf("erro = %v, queria %s/%s", err, c.field, c.reason)
			}
		})
	}
}

func TestRoutingFanoutAndDeliveriesInDB(t *testing.T) {
	b := novaBancadaCanais(t, true)
	ctx := context.Background()
	admin := testdb.Admin(t)
	projetoA := testdb.ProjetoPadrao(t, b.dono)
	projetoB := testdb.ProjetoPadrao(t, b.outro)

	chAll := criarCanalDiscordTeste(t, b, b.dono, projetoA, "https://discord.com/api/webhooks/1/a")
	chTag := criarCanalDiscordTeste(t, b, b.dono, projetoA, "https://discord.com/api/webhooks/1/b")
	chTarget := criarCanalDiscordTeste(t, b, b.dono, projetoA, "https://discord.com/api/webhooks/1/c")
	chHB := criarCanalDiscordTeste(t, b, b.dono, projetoA, "https://discord.com/api/webhooks/1/d")

	alvo1 := uuid.Must(uuid.NewV7())
	alvo2 := uuid.Must(uuid.NewV7())
	hb1 := uuid.Must(uuid.NewV7())
	hb2 := uuid.Must(uuid.NewV7())
	alvoB := uuid.Must(uuid.NewV7())
	hbB := uuid.Must(uuid.NewV7())

	agora := b.clk.Now()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms, expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'API Critica', 'https://a.exemplo.com', 'GET', 60, 5000, 200, true, $4, $4)`,
			[]any{alvo1, b.dono, projetoA, agora}},
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms, expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'Site Secundario', 'https://b.exemplo.com', 'GET', 60, 5000, 200, true, $4, $4)`,
			[]any{alvo2, b.dono, projetoA, agora}},
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms, expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'Alvo B', 'https://c.exemplo.com', 'GET', 60, 5000, 200, true, $4, $4)`,
			[]any{alvoB, b.outro, projetoB, agora}},
		{`INSERT INTO target_tags (target_id, tag) VALUES ($1, 'critico')`, []any{alvo1}},
		{`INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec, enabled, created_at, deadline_at, description, ping_resumes)
		  VALUES ($1, $2, $3, 'Cron Pagamentos', $4, 3600, 300, true, $5, $5, '', false)`,
			[]any{hb1, b.dono, projetoA, hashDe("hb1"), agora}},
		{`INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec, enabled, created_at, deadline_at, description, ping_resumes)
		  VALUES ($1, $2, $3, 'Cron Outro', $4, 3600, 300, true, $5, $5, '', false)`,
			[]any{hb2, b.dono, projetoA, hashDe("hb2"), agora}},
		{`INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec, enabled, created_at, deadline_at, description, ping_resumes)
		  VALUES ($1, $2, $3, 'Cron B', $4, 3600, 300, true, $5, $5, '', false)`,
			[]any{hbB, b.outro, projetoB, hashDe("hbB"), agora}},
		{`INSERT INTO heartbeat_tags (heartbeat_id, tag) VALUES ($1, 'critico')`, []any{hb2}},
	} {
		if _, err := admin.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("semear %s: %v", q.sql, err)
		}
	}

	sc := tenancy.ProjectScope{UserID: b.dono, ProjectID: projetoA, Role: tenancy.RoleOwner}

	// Review Focus #1: cross-project target_id / heartbeat_id recusado pelo serviço.
	if _, err := b.svc.UpdateRouting(ctx, sc, chTarget, RoutingInput{
		Scope: RouteScopeFiltered, Events: []string{RouteEventOpened}, TargetIDs: []uuid.UUID{alvoB},
	}); err == nil {
		t.Fatal("esperava erro ao vincular alvo de outro projeto")
	}
	if _, err := b.svc.UpdateRouting(ctx, sc, chHB, RoutingInput{
		Scope: RouteScopeFiltered, Events: []string{RouteEventOpened}, HeartbeatIDs: []uuid.UUID{hbB},
	}); err == nil {
		t.Fatal("esperava erro ao vincular heartbeat de outro projeto")
	}

	if _, err := b.svc.UpdateRouting(ctx, sc, chAll, RoutingInput{
		Scope:  RouteScopeAll,
		Events: []string{RouteEventOpened, RouteEventTLSExpiring},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.UpdateRouting(ctx, sc, chTag, RoutingInput{
		Scope:  RouteScopeFiltered,
		Events: []string{RouteEventOpened, RouteEventResolved, RouteEventTLSExpiring},
		Tags:   []string{"critico"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.UpdateRouting(ctx, sc, chTarget, RoutingInput{
		Scope:     RouteScopeFiltered,
		Events:    []string{RouteEventResolved},
		TargetIDs: []uuid.UUID{alvo2},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.UpdateRouting(ctx, sc, chHB, RoutingInput{
		Scope:        RouteScopeFiltered,
		Events:       []string{RouteEventOpened},
		HeartbeatIDs: []uuid.UUID{hb1},
	}); err != nil {
		t.Fatal(err)
	}

	// Auditoria gravada para UpdateRouting.
	var audits int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = $1 AND entity = $2 AND entity_id = $3`,
		AuditChannelRoutingUpdated, auditEntityChannel, chTag).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Errorf("auditorias = %d, queria 1", audits)
	}

	incTarget1 := uuid.Must(uuid.NewV7())
	incTarget2 := uuid.Must(uuid.NewV7())
	incHB1 := uuid.Must(uuid.NewV7())
	incHB2 := uuid.Must(uuid.NewV7())
	for _, s := range []struct {
		id, tid, hid *uuid.UUID
		cause        string
	}{
		{&incTarget1, &alvo1, nil, "timeout"},
		{&incTarget2, &alvo2, nil, "timeout"},
		{&incHB1, nil, &hb1, "heartbeat_late"},
		{&incHB2, nil, &hb2, "heartbeat_late"},
	} {
		if _, err := admin.Exec(ctx, `INSERT INTO incidents (id, target_id, heartbeat_id, started_at, cause) VALUES ($1, $2, $3, $4, $5)`,
			*s.id, s.tid, s.hid, agora, s.cause); err != nil {
			t.Fatal(err)
		}
	}

	checkIncident := func(incID uuid.UUID, ev string, want []uuid.UUID) {
		t.Helper()
		var got []uuid.UUID
		err := storage.InProberTx(ctx, b.svc.pool, func(q *db.Queries) error {
			var err error
			got, err = q.ListDeliverableChannelsForIncident(ctx, db.ListDeliverableChannelsForIncidentParams{
				IncidentID: incID, Event: ev,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(got, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
		slices.SortFunc(want, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
		if !slices.Equal(got, want) {
			t.Errorf("inc %s ev %s: got %v, want %v", incID, ev, got, want)
		}
	}

	// alvo1 tem tag 'critico': opened -> chAll + chTag; resolved -> chTag.
	checkIncident(incTarget1, incident.EventOpened, []uuid.UUID{chAll, chTag})
	checkIncident(incTarget1, incident.EventResolved, []uuid.UUID{chTag})
	// alvo2 selecionado direto em chTarget (só resolved): opened -> chAll; resolved -> chTarget.
	checkIncident(incTarget2, incident.EventOpened, []uuid.UUID{chAll})
	checkIncident(incTarget2, incident.EventResolved, []uuid.UUID{chTarget})
	// hb1 selecionado direto em chHB (só opened): opened -> chAll + chHB.
	checkIncident(incHB1, incident.EventOpened, []uuid.UUID{chAll, chHB})
	// hb2 tem tag 'critico' (OR via heartbeat_tags): opened -> chAll + chTag.
	checkIncident(incHB2, incident.EventOpened, []uuid.UUID{chAll, chTag})

	// TLS expiring para alvo1: chAll + chTag (ambos têm 'tls_expiring' e casam com alvo1).
	var tlsGot []uuid.UUID
	if err := storage.InProberTx(ctx, b.svc.pool, func(q *db.Queries) error {
		var err error
		tlsGot, err = q.ListDeliverableChannelsForTLS(ctx, alvo1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	wantTLS := []uuid.UUID{chAll, chTag}
	slices.SortFunc(tlsGot, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	slices.SortFunc(wantTLS, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	if !slices.Equal(tlsGot, wantTLS) {
		t.Errorf("TLS alvo1: got %v, want %v", tlsGot, wantTLS)
	}

	// Histórico de entregas: 3 notificações no mesmo canal com desempate por (created_at, id).
	n1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	n2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	n3 := uuid.MustParse("01900000-0000-7000-8000-000000000003")
	tOld := agora.Add(-2 * time.Minute)
	tSame := agora.Add(-time.Minute)
	for _, row := range []struct {
		id     uuid.UUID
		inc    uuid.UUID
		ev, st string
		at     time.Time
	}{
		{n1, incTarget1, "opened", "sent", tOld},
		{n2, incTarget2, "opened", "failed", tSame},
		{n3, incHB1, "resolved", "sent", tSame},
	} {
		if _, err := admin.Exec(ctx, `
			INSERT INTO notifications (id, incident_id, channel_id, event, status, attempts, next_attempt_at, created_at, target_name)
			VALUES ($1, $2, $3, $4, $5, 1, $6, $6, 'Monitor')`,
			row.id, row.inc, chAll, row.ev, row.st, row.at); err != nil {
			t.Fatal(err)
		}
	}

	p1, err := b.svc.ListDeliveries(ctx, sc, chAll, DeliveryFilter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(p1) != 2 || p1[0].ID != n3 || p1[1].ID != n2 {
		t.Fatalf("página 1 = %+v, queria [n3, n2]", p1)
	}
	p2, err := b.svc.ListDeliveries(ctx, sc, chAll, DeliveryFilter{Before: &p1[1].ID, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(p2) != 1 || p2[0].ID != n1 {
		t.Fatalf("página 2 = %+v, queria [n1]", p2)
	}
	filtradas, err := b.svc.ListDeliveries(ctx, sc, chAll, DeliveryFilter{Status: "failed", Event: "opened", Limit: 10})
	if err != nil || len(filtradas) != 1 || filtradas[0].ID != n2 {
		t.Fatalf("filtradas = %+v (err=%v), queria [n2]", filtradas, err)
	}
}

func criarCanalDiscordTeste(t *testing.T, b *bancadaCanais, userID, projectID uuid.UUID, rawURL string) uuid.UUID {
	t.Helper()
	sc := tenancy.ProjectScope{UserID: userID, ProjectID: projectID, Role: tenancy.RoleOwner}
	c, err := b.svc.Create(context.Background(), sc, ChannelInput{Kind: KindDiscord, URL: rawURL})
	if err != nil {
		t.Fatalf("criar canal: %v", err)
	}
	return c.ID
}

func hashDe(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
