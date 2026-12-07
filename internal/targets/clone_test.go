package targets_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func TestCloneHTTPTargetCopiesConfigResealsHeadersAndStartsFresh(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	escopo := targets.EscopoDe(t, a.pool, dono)

	limiar := int32(1500)
	original, err := a.svc.Create(ctx, escopo, targets.Input{
		Kind:                targets.KindHTTP,
		Name:                "API Principal",
		URL:                 "https://api.exemplo.com/v1/health",
		Method:              "POST",
		IntervalSec:         600,
		TimeoutMS:           5000,
		ExpectedStatus:      201,
		DegradedThresholdMS: &limiar,
		Enabled:             false,
		TLSWarn:             true,
		SetTLSWarnDays:      true,
		TLSWarnDays:         30,
		Headers:             map[string]string{"Authorization": "Bearer segredo-clone", "X-Env": "prod"},
		Tags:                []string{"prod", "api"},
		ContentRule:         &targets.ContentRule{Mode: targets.ContentJSONEquals, Value: "ok", JSONPointer: "/status"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Semeia estado histórico no original (check, target_health, target_tls e incidente).
	if err := storage.EnsureChecksPartitions(ctx, a.pool, a.clk.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	err = storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		if err := q.InsertCheck(ctx, db.InsertCheckParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: original.ID, CheckedAt: a.clk.Now(),
			Status: "up", LatencyMS: 42,
		}); err != nil {
			return err
		}
		if err := q.SaveTargetTLS(ctx, db.SaveTargetTLSParams{
			TargetID: original.ID, NotAfter: a.clk.Now().Add(60 * 24 * time.Hour), ObservedAt: a.clk.Now(),
		}); err != nil {
			return err
		}
		if err := q.OpenIncident(ctx, db.OpenIncidentParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: original.ID, StartedAt: a.clk.Now(), Cause: "http_status",
		}); err != nil {
			return err
		}
		return q.EnsureTargetHealth(ctx, original.ID)
	})
	if err != nil {
		t.Fatal(err)
	}

	a.clk.Advance(time.Hour)
	copia, err := a.svc.Clone(ctx, escopo, original.ID)
	if err != nil {
		t.Fatalf("Clone falhou: %v", err)
	}
	if copia.ID == uuid.Nil || copia.ID == original.ID {
		t.Fatalf("ID da cópia = %s, queria novo diferente de %s", copia.ID, original.ID)
	}
	if copia.Name != "API Principal (cópia)" {
		t.Errorf("Name = %q", copia.Name)
	}
	if copia.Kind != targets.KindHTTP || copia.URL != original.URL || copia.Method != "POST" ||
		copia.IntervalSec != 600 || copia.TimeoutMS != 5000 || copia.ExpectedStatus != 201 ||
		copia.DegradedThresholdMS == nil || *copia.DegradedThresholdMS != 1500 ||
		copia.Enabled || !copia.TLSWarn || copia.TLSWarnDays != 30 {
		t.Errorf("configuração copiada divergente: %+v", copia)
	}
	if !slices.Equal(copia.HeaderNames, []string{"Authorization", "X-Env"}) {
		t.Errorf("HeaderNames = %v", copia.HeaderNames)
	}
	if !slices.Equal(copia.Tags, []string{"api", "prod"}) {
		t.Errorf("Tags = %v", copia.Tags)
	}
	if !copia.ContentRule.Equal(original.ContentRule) {
		t.Errorf("ContentRule = %+v, queria %+v", copia.ContentRule, original.ContentRule)
	}
	if copia.TLS != nil {
		t.Errorf("TLS da cópia deveria nascer nil, veio %+v", copia.TLS)
	}
	if !copia.CreatedAt.Equal(a.clk.Now()) {
		t.Errorf("CreatedAt = %v, queria %v", copia.CreatedAt, a.clk.Now())
	}

	// Confere no banco: headers re-selados com novo AAD (copia.ID), next_run_at = now, zero estado herdado e auditoria.
	var origEnc, copiaEnc []byte
	var nextRun time.Time
	if err := a.admin.QueryRow(ctx, `SELECT headers_enc FROM targets WHERE id = $1`, original.ID).Scan(&origEnc); err != nil {
		t.Fatal(err)
	}
	if err := a.admin.QueryRow(ctx, `SELECT headers_enc, next_run_at FROM targets WHERE id = $1`, copia.ID).Scan(&copiaEnc, &nextRun); err != nil {
		t.Fatal(err)
	}
	if len(copiaEnc) == 0 || bytes.Equal(origEnc, copiaEnc) || bytes.Contains(copiaEnc, []byte("segredo-clone")) {
		t.Fatalf("headers_enc da cópia suspeito: igual=%v len=%d", bytes.Equal(origEnc, copiaEnc), len(copiaEnc))
	}
	if !nextRun.Equal(a.clk.Now()) {
		t.Errorf("next_run_at = %v, queria %v", nextRun, a.clk.Now())
	}
	box := caixa(t)
	if _, err := targets.OpenHeaders(box, original.ID, copiaEnc); err == nil {
		t.Error("headers_enc da cópia abriu com o ID do original (AAD não foi trocado)")
	}
	abertos, err := targets.OpenHeaders(box, copia.ID, copiaEnc)
	if err != nil {
		t.Fatalf("OpenHeaders com ID da cópia falhou: %v", err)
	}
	if abertos["Authorization"] != "Bearer segredo-clone" || abertos["X-Env"] != "prod" {
		t.Errorf("headers re-selados inesperados: %v", abertos)
	}

	for _, q := range []struct {
		nome, sql string
	}{
		{"checks", `SELECT count(*) FROM checks WHERE target_id = $1`},
		{"target_tls", `SELECT count(*) FROM target_tls WHERE target_id = $1`},
		{"target_health", `SELECT count(*) FROM target_health WHERE target_id = $1`},
		{"incidents", `SELECT count(*) FROM incidents WHERE target_id = $1`},
	} {
		var n int
		if err := a.admin.QueryRow(ctx, q.sql, copia.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("cópia herdou %d linhas em %s", n, q.nome)
		}
	}

	var auditCount int
	if err := a.admin.QueryRow(ctx,
		`SELECT count(*) FROM audit_log WHERE project_id = $1 AND action = 'target.cloned' AND entity = 'target' AND entity_id = $2`,
		escopo.ProjectID, copia.ID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Errorf("audit target.cloned = %d, queria 1", auditCount)
	}
}

func TestCloneTCPAndDNSTargets(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	escopo := targets.EscopoDe(t, a.pool, dono)

	tcpOrig, err := a.svc.Create(ctx, escopo, targets.Input{
		Name: "Postgres", Kind: targets.KindTCP, URL: "tcp://db.exemplo.com:5432",
		IntervalSec: 300, TimeoutMS: 3000, Enabled: true, Tags: []string{"infra"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tcpCopia, err := a.svc.Clone(ctx, escopo, tcpOrig.ID)
	if err != nil {
		t.Fatalf("Clone TCP: %v", err)
	}
	if tcpCopia.Kind != targets.KindTCP || tcpCopia.URL != tcpOrig.URL || tcpCopia.Name != "Postgres (cópia)" ||
		!slices.Equal(tcpCopia.Tags, []string{"infra"}) || tcpCopia.TLSWarn {
		t.Errorf("cópia TCP inesperada: %+v", tcpCopia)
	}

	rec, exp := "TXT", "v=spf1 -all"
	dnsOrig, err := a.svc.Create(ctx, escopo, targets.Input{
		Name: "SPF", Kind: targets.KindDNS, URL: "dns://exemplo.com",
		DNSRecordType: &rec, DNSExpected: &exp,
		IntervalSec: 300, TimeoutMS: 3000, Enabled: true, Tags: []string{"dns"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dnsCopia, err := a.svc.Clone(ctx, escopo, dnsOrig.ID)
	if err != nil {
		t.Fatalf("Clone DNS: %v", err)
	}
	if dnsCopia.Kind != targets.KindDNS || dnsCopia.URL != dnsOrig.URL || dnsCopia.Name != "SPF (cópia)" ||
		dnsCopia.DNSRecordType == nil || *dnsCopia.DNSRecordType != "TXT" ||
		dnsCopia.DNSExpected == nil || *dnsCopia.DNSExpected != "v=spf1 -all" ||
		!slices.Equal(dnsCopia.Tags, []string{"dns"}) || dnsCopia.TLSWarn {
		t.Errorf("cópia DNS inesperada: %+v", dnsCopia)
	}
}

func TestCloneTruncatesLongNameToMaxRunes(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	escopo := targets.EscopoDe(t, a.pool, dono)

	in := entrada()
	in.Name = strings.Repeat("á", 100)
	orig, err := a.svc.Create(ctx, escopo, in)
	if err != nil {
		t.Fatal(err)
	}
	copia, err := a.svc.Clone(ctx, escopo, orig.ID)
	if err != nil {
		t.Fatalf("Clone nome longo: %v", err)
	}
	if utf8.RuneCountInString(copia.Name) != 100 || !strings.HasSuffix(copia.Name, targets.CloneSuffix) {
		t.Fatalf("nome da cópia = %q (%d runas)", copia.Name, utf8.RuneCountInString(copia.Name))
	}
	if _, err := a.svc.Update(ctx, escopo, copia.ID, targets.Patch{Name: &copia.Name}); err != nil {
		t.Fatalf("Update com o nome da cópia falhou: %v", err)
	}
}

func TestCloneEnforcesQuotasAndPlanMinInterval(t *testing.T) {
	t.Run("cota de alvos do titular", func(t *testing.T) {
		a := novoAmbiente(t)
		ctx := context.Background()
		dono := a.usuario(t)
		escopo := targets.EscopoDe(t, a.pool, dono)
		orig, err := a.svc.Create(ctx, escopo, entrada())
		if err != nil {
			t.Fatal(err)
		}
		teto := int(tenancy.LimitesDe(false).Alvos)
		a.encherAte(t, dono, teto-1)

		_, err = a.svc.Clone(ctx, escopo, orig.ID)
		if !errors.Is(err, targets.ErrLimitReached) {
			t.Fatalf("Clone no teto = %v, queria ErrLimitReached", err)
		}
		if n := a.alvosDoProjeto(t, escopo.ProjectID); n != teto {
			t.Errorf("total de alvos = %d, queria %d", n, teto)
		}
	})

	t.Run("teto CONTENT_RULES_PER_HOST", func(t *testing.T) {
		a := novoAmbiente(t)
		ctx := context.Background()
		svc := targets.NewService(a.pool, caixa(t), a.clk, targets.ComTetoDeRegrasPorHost(1))
		dono := a.usuario(t)
		escopo := targets.EscopoDe(t, a.pool, dono)

		in := entrada()
		in.ContentRule = &targets.ContentRule{Mode: targets.ContentContains, Value: "ok"}
		orig, err := svc.Create(ctx, escopo, in)
		if err != nil {
			t.Fatal(err)
		}

		_, err = svc.Clone(ctx, escopo, orig.ID)
		if !errors.Is(err, targets.ErrContentHostLimit) {
			t.Fatalf("Clone acima de CONTENT_RULES_PER_HOST = %v, queria ErrContentHostLimit", err)
		}
		if n := a.alvosDoProjeto(t, escopo.ProjectID); n != 1 {
			t.Errorf("total de alvos = %d, queria 1", n)
		}
	})

	t.Run("intervalo mínimo do plano atual do titular", func(t *testing.T) {
		a := novoAmbiente(t)
		ctx := context.Background()
		dono := a.usuario(t)
		escopo := targets.EscopoDe(t, a.pool, dono)

		// Alvo legado com 60s em conta grátis (mínimo 300s).
		origID := uuid.Must(uuid.NewV7())
		if _, err := a.admin.Exec(ctx,
			`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms, expected_status, next_run_at)
			 VALUES ($1, $2, $3, 'Legado', 'https://exemplo.com/legado', 'GET', 60, 5000, 200, now())`,
			origID, dono, escopo.ProjectID); err != nil {
			t.Fatal(err)
		}

		_, err := a.svc.Clone(ctx, escopo, origID)
		recusaDoIntervalo(t, err, "Clone de alvo abaixo do mínimo do plano")
	})
}

func TestCloneRespectsProjectScopeAndPermissions(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	viewer := a.usuario(t)
	outro := a.usuario(t)
	projDono := testdb.ProjetoPadrao(t, dono)
	projOutro := testdb.ProjetoPadrao(t, outro)
	testdb.Membro(t, projDono, viewer, "viewer")

	orig, err := a.svc.Create(ctx, escopoNo(projDono, dono, tenancy.RoleOwner), entrada())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := a.svc.Clone(ctx, escopoNo(projOutro, outro, tenancy.RoleOwner), orig.ID); !errors.Is(err, targets.ErrNotFound) {
		t.Errorf("Clone cross-project = %v, queria ErrNotFound", err)
	}
	if _, err := a.svc.Clone(ctx, escopoNo(projDono, viewer, tenancy.RoleViewer), orig.ID); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("Clone viewer = %v, queria ErrForbidden", err)
	}
	if n := a.alvosDoProjeto(t, projDono); n != 1 {
		t.Errorf("total de alvos em projDono = %d, queria 1", n)
	}
}
