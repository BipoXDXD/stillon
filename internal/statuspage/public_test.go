package statuspage_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// admin enxerga o banco como superusuário: grava rollups e incidentes em
// qualquer data, sem depender do job de manutenção.
func admin(t *testing.T) *pgxpool.Pool {
	t.Helper()
	p, err := storage.NewPool(context.Background(), testdb.AdminDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func (a ambiente) check(t *testing.T, alvo uuid.UUID, em time.Time, status string) {
	t.Helper()
	ctx := context.Background()
	if err := storage.EnsureChecksPartitions(ctx, a.pool, em); err != nil {
		t.Fatal(err)
	}
	p := db.InsertCheckParams{ID: uuid.Must(uuid.NewV7()), TargetID: alvo, CheckedAt: em, Status: status, LatencyMS: 50}
	if status == "down" {
		kind := "timeout"
		p.ErrorKind = &kind
	}
	err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error { return q.InsertCheck(ctx, p) })
	if err != nil {
		t.Fatal(err)
	}
}

func rollup(t *testing.T, adm *pgxpool.Pool, alvo uuid.UUID, hora time.Time, total, ok int, p50 *int) {
	t.Helper()
	if _, err := adm.Exec(context.Background(), `INSERT INTO check_rollup_1h (target_id, bucket, total, ok, p50, p95, p99, max)
		VALUES ($1, $2, $3, $4, $5, $5, $5, $5)`, alvo, hora, total, ok, p50); err != nil {
		t.Fatal(err)
	}
}

func incidenteResolvido(t *testing.T, adm *pgxpool.Pool, alvo uuid.UUID, inicio, fim time.Time) {
	t.Helper()
	if _, err := adm.Exec(context.Background(), `INSERT INTO incidents (id, target_id, started_at, resolved_at, cause)
		VALUES ($1, $2, $3, $4, 'timeout')`, uuid.Must(uuid.NewV7()), alvo, inicio, fim); err != nil {
		t.Fatal(err)
	}
}

func (a ambiente) publicar(t *testing.T, dono uuid.UUID, slug string, publicada bool, itens ...statuspage.Item) statuspage.Page {
	t.Helper()
	p, err := a.svc.Create(context.Background(), a.escopo(t, dono), statuspage.Input{Slug: slug, Title: "Status", Published: publicada, Items: itens})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Spec §10: rascunho, slug inexistente e slug malformado são o mesmo 404.
func TestPublicFindsOnlyPublishedPages(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	a.publicar(t, a.usuario(t), "rascunho", false)
	for _, slug := range []string{"rascunho", "nao-existe", "Maiuscula", "../etc", ""} {
		if _, err := a.svc.Public(ctx, slug); !errors.Is(err, statuspage.ErrNotFound) {
			t.Errorf("Public(%q) = %v, queria ErrNotFound", slug, err)
		}
	}
}

func TestPublicProjection(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	ctx := context.Background()
	dono := a.usuario(t)
	api, site, velho, desligado, fora := a.alvo(t, dono, "api"), a.alvo(t, dono, "site"),
		a.alvo(t, dono, "velho"), a.alvo(t, dono, "desligado"), a.alvo(t, dono, "fora da página")
	nunca := a.alvo(t, dono, "nunca sondado")
	if _, err := adm.Exec(ctx, `UPDATE targets SET enabled = false WHERE id = $1`, desligado); err != nil {
		t.Fatal(err)
	}
	a.publicar(t, dono, "empresa", true,
		statuspage.Item{TargetID: site, DisplayName: "Site"}, statuspage.Item{TargetID: api, DisplayName: "API"},
		statuspage.Item{TargetID: velho, DisplayName: "Velho"}, statuspage.Item{TargetID: desligado, DisplayName: "Desligado"},
		statuspage.Item{TargetID: nunca, DisplayName: "Nunca"})

	agora := a.clk.Now() // 2026-09-24 12:00 UTC; intervalo dos alvos: 60s
	a.check(t, api, agora.Add(-time.Minute), "down")
	a.check(t, site, agora.Add(-3*time.Minute), "degraded") // exatamente 3 intervalos: ainda recente
	a.check(t, velho, agora.Add(-3*time.Minute-time.Second), "up")
	a.check(t, desligado, agora.Add(-time.Minute), "up")
	a.check(t, fora, agora.Add(-time.Minute), "up")

	hoje := agora.Truncate(24 * time.Hour)
	primeiro := hoje.AddDate(0, 0, -(statuspage.Days - 1))
	p50a, p50b := 100, 300
	rollup(t, adm, api, hoje.Add(8*time.Hour), 60, 60, &p50a)    // hoje: 60 de 60
	rollup(t, adm, api, hoje.Add(9*time.Hour), 60, 30, &p50b)    // hoje: +30 de 60
	rollup(t, adm, api, primeiro.Add(time.Hour), 10, 0, nil)     // 1º dia: 0 de 10
	rollup(t, adm, api, primeiro.Add(-time.Hour), 10, 10, &p50a) // antes da barra: fora
	rollup(t, adm, fora, hoje.Add(8*time.Hour), 60, 0, nil)      // fora da página

	incidenteResolvido(t, adm, api, agora.Add(-48*time.Hour), agora.Add(-47*time.Hour))
	incidenteResolvido(t, adm, api, agora.Add(-2*time.Hour), agora.Add(-time.Hour-50*time.Minute))
	incidenteResolvido(t, adm, fora, agora.Add(-time.Hour), agora.Add(-30*time.Minute))
	incidenteResolvido(t, adm, api, primeiro.Add(-time.Hour), primeiro.Add(-30*time.Minute)) // antes dos 90 dias
	if _, err := adm.Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		uuid.Must(uuid.NewV7()), site, agora.Add(-time.Minute)); err != nil { // aberto: não entra
		t.Fatal(err)
	}

	v, err := a.svc.Public(ctx, "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if v.Title != "Status" || len(v.Items) != 5 {
		t.Fatalf("página = %q com %d itens, queria os 5 da página", v.Title, len(v.Items))
	}
	nomes := []string{}
	estados := map[string]statuspage.State{}
	for _, it := range v.Items {
		nomes = append(nomes, it.Name)
		estados[it.Name] = it.State
	}
	if strings.Join(nomes, ",") != "Site,API,Velho,Desligado,Nunca" {
		t.Errorf("ordem = %v, queria a da página", nomes)
	}
	for nome, quer := range map[string]statuspage.State{
		"Site": statuspage.StateDegraded, "API": statuspage.StateDown, "Velho": statuspage.StateUnknown,
		"Desligado": statuspage.StateUnknown, "Nunca": statuspage.StateUnknown,
	} {
		if estados[nome] != quer {
			t.Errorf("estado de %s = %q, queria %q", nome, estados[nome], quer)
		}
	}

	apiItem := v.Items[1]
	if !apiItem.Days[0].Date.Equal(primeiro) || !apiItem.Days[statuspage.Days-1].Date.Equal(hoje) {
		t.Errorf("barra de %v a %v, queria de %v a %v", apiItem.Days[0].Date, apiItem.Days[statuspage.Days-1].Date, primeiro, hoje)
	}
	// Rollups até 09:00 (90 de 120) e, depois do corte das 10:00, o check
	// bruto das 11:59, down: 90 de 121.
	if u := apiItem.Days[statuspage.Days-1].Uptime; u == nil || *u != 90.0/121.0 {
		t.Errorf("uptime de hoje = %s, queria 90/121", texto(u))
	}
	if u := apiItem.Days[0].Uptime; u == nil || *u != 0 {
		t.Errorf("uptime do 1º dia = %s, queria 0", texto(u))
	}
	if apiItem.Days[1].Uptime != nil {
		t.Errorf("dia sem check tem uptime %v, queria nil", *apiItem.Days[1].Uptime)
	}
	if u := apiItem.Uptime90; u == nil || *u != 90.0/131.0 {
		t.Errorf("uptime de 90 dias = %s, queria 90/131", texto(u))
	}
	// Mediana ponderada pelos sucessos: (100×60 + 300×30) / 90 = 166,67,
	// arredondada (sum de bigint é numeric, e o ::int arredonda). O check
	// bruto da API foi down e não entra.
	if l := apiItem.LatencyMS; l == nil || *l != 167 {
		t.Errorf("latência = %s, queria 167", texto(l))
	}
	// O Site não tem rollup: o uptime e a latência vêm só do check bruto
	// degraded (sucesso, 50 ms).
	if s := v.Items[0]; s.Uptime90 == nil || *s.Uptime90 != 1 || s.LatencyMS == nil || *s.LatencyMS != 50 {
		t.Errorf("Site: uptime %s, latência %s; queria 1 e 50", texto(s.Uptime90), texto(s.LatencyMS))
	}
	if n := v.Items[4]; n.Uptime90 != nil || n.LatencyMS != nil {
		t.Errorf("item sem check tem uptime/latência: %+v", n)
	}

	if len(v.Incidents) != 2 || v.Incidents[0].Name != "API" ||
		!v.Incidents[0].StartedAt.Equal(agora.Add(-2*time.Hour)) || v.Incidents[0].Duration() != 10*time.Minute ||
		!v.Incidents[1].StartedAt.Equal(agora.Add(-48*time.Hour)) {
		t.Errorf("incidentes = %+v; queria os 2 resolvidos da API nos 90 dias, o mais recente primeiro", v.Incidents)
	}
}

func TestPublicIncidentsAreCapped(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	alvo := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: alvo, DisplayName: "API"})
	for i := range statuspage.MaxIncidents + 5 {
		inicio := a.clk.Now().Add(-time.Duration(i+1) * time.Hour)
		incidenteResolvido(t, adm, alvo, inicio, inicio.Add(time.Minute))
	}
	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil || len(v.Incidents) != statuspage.MaxIncidents {
		t.Errorf("%d incidentes (%v), queria %d", len(v.Incidents), err, statuspage.MaxIncidents)
	}
}

// A página completa os rollups com os checks brutos depois da marca d'água,
// como o dashboard: uma queda que a manutenção ainda não consolidou aparece
// na barra de hoje, no uptime de 90 dias e na latência.
//
// Relógio em 12:00. Rollup só até 09:00 (60 de 60, p50 100): o corte é
// 10:00. O check das 09:30 já está no rollup e não conta de novo; os das
// 10:30 (up, 50 ms) e 11:59 (down) vêm dos brutos. Hoje: 61 ok de 62.
// Latência: (100×60 + 50×1) / 61 = 99,18, arredondada para 99.
func TestPublicSeesChecksNotYetConsolidated(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	hoje := agora.Truncate(24 * time.Hour)
	p50 := 100
	rollup(t, adm, api, hoje.Add(9*time.Hour), 60, 60, &p50)
	a.check(t, api, hoje.Add(9*time.Hour+30*time.Minute), "up")
	a.check(t, api, hoje.Add(10*time.Hour+30*time.Minute), "up")
	a.check(t, api, hoje.Add(11*time.Hour+59*time.Minute), "down")

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	it := v.Items[0]
	if it.State != statuspage.StateDown {
		t.Errorf("estado = %q, queria down", it.State)
	}
	if u := it.Days[statuspage.Days-1].Uptime; u == nil || *u != 61.0/62.0 {
		t.Errorf("uptime de hoje = %s, queria 61/62", texto(u))
	}
	if u := it.Uptime90; u == nil || *u != 61.0/62.0 {
		t.Errorf("uptime de 90 dias = %s, queria 61/62", texto(u))
	}
	if l := it.LatencyMS; l == nil || *l != 99 {
		t.Errorf("latência = %s, queria 99", texto(l))
	}
}

// Um rollup gravado no futuro (relógio adiantado) não vira a marca d'água da
// página: com ele, as horas fechadas e ainda não consolidadas sumiriam.
//
// Relógio em 12:00; rollups às 09:00 (60 de 60, p50 100) e às 14:00
// (futuro, 60 de 60, p50 300). O check das 10:30 foi down: hoje fica 60 ok
// de 61, e a latência é só a do rollup das 09:00.
func TestPublicIgnoresRollupsFromTheFuture(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	hoje := agora.Truncate(24 * time.Hour)
	p50, p50Futuro := 100, 300
	rollup(t, adm, api, hoje.Add(9*time.Hour), 60, 60, &p50)
	rollup(t, adm, api, hoje.Add(14*time.Hour), 60, 60, &p50Futuro)
	a.check(t, api, hoje.Add(10*time.Hour+30*time.Minute), "down")

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	it := v.Items[0]
	if u := it.Days[statuspage.Days-1].Uptime; u == nil || *u != 60.0/61.0 {
		t.Errorf("uptime de hoje = %s, queria 60/61", texto(u))
	}
	if l := it.LatencyMS; l == nil || *l != 100 {
		t.Errorf("latência = %s, queria 100", texto(l))
	}
}

// Com a manutenção parada, a página não lê mais que rollupcut.MaxRawWindow de
// checks brutos por requisição anônima: o check down de 3 dias atrás, nunca
// consolidado, fica fora; o das 11:00 entra. Sem o teto, o corte voltava ao
// início dos 90 dias e o uptime seria 1/2.
func TestPublicCapsTheRawWindow(t *testing.T) {
	a := novoAmbiente(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	a.check(t, api, agora.Add(-72*time.Hour), "down")
	a.check(t, api, agora.Add(-time.Hour), "up")

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if u := v.Items[0].Uptime90; u == nil || *u != 1 {
		t.Errorf("uptime de 90 dias = %s, queria 1 (só o check dentro do teto)", texto(u))
	}
}

// texto mostra o valor apontado, e não o endereço, na mensagem de falha.
func texto[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

// Um incidente entra no histórico se a queda tocou a janela de 90 dias, e não
// só se começou dentro dela: a barra pinta o dia de vermelho, e a lista
// precisa explicá-lo.
func TestPublicIncidentsOverlappingTheWindowStart(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	primeiro := agora.Truncate(24*time.Hour).AddDate(0, 0, -(statuspage.Days - 1))
	inicio, fim := primeiro.Add(-24*time.Hour), primeiro.Add(48*time.Hour)
	incidenteResolvido(t, adm, api, inicio, fim)

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Incidents) != 1 || !v.Incidents[0].StartedAt.Equal(inicio) || !v.Incidents[0].ResolvedAt.Equal(fim) {
		t.Errorf("incidentes = %+v; queria a queda de %v a %v, que atravessa o início da janela", v.Incidents, inicio, fim)
	}
}

// O alvo apagado some também da página pública, com o histórico de
// incidentes dele (apagar o alvo leva o histórico).
func TestDeletedTargetLeavesThePublicPage(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	ctx := context.Background()
	dono := a.usuario(t)
	testdb.ProjetoPadrao(t, dono)
	api, site := a.alvo(t, dono, "api"), a.alvo(t, dono, "site")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"}, statuspage.Item{TargetID: site, DisplayName: "Site"})
	incidenteResolvido(t, adm, api, a.clk.Now().Add(-2*time.Hour), a.clk.Now().Add(-time.Hour))
	err := testdb.NoProjetoPadrao(t, a.pool, dono, func(q *db.Queries, projeto uuid.UUID) error {
		_, err := q.DeleteTarget(ctx, db.DeleteTargetParams{ProjectID: projeto, ID: api})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.svc.Public(ctx, "empresa")
	if err != nil || len(v.Items) != 1 || v.Items[0].Name != "Site" || len(v.Incidents) != 0 {
		t.Errorf("depois de apagar o alvo: %+v, %v; queria só o Site, sem incidentes", v, err)
	}
}

// A projeção fica 30s em cache: mil visitantes não viram mil agregações. A
// mudança aqui não passa pelo serviço (é outro processo, ou o sondador), e
// por isso só aparece quando o cache vence. A página recém-publicada aparece
// na hora: o 404 não é guardado.
func TestPublicViewIsCachedForThirtySeconds(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	p := a.publicar(t, dono, "empresa", false)
	if _, err := a.svc.Public(ctx, "empresa"); !errors.Is(err, statuspage.ErrNotFound) {
		t.Fatalf("rascunho = %v", err)
	}
	sim := true
	if _, err := a.svc.Update(ctx, a.escopo(t, dono), p.ID, statuspage.Patch{Published: &sim}); err != nil {
		t.Fatal(err)
	}
	v, err := a.svc.Public(ctx, "empresa")
	if err != nil || v.Title != "Status" {
		t.Fatalf("recém-publicada = %+v, %v; queria visível na hora", v, err)
	}

	// Outro processo muda o título, sem passar por este serviço.
	err = testdb.NoProjetoPadrao(t, a.pool, dono, func(q *db.Queries, projeto uuid.UUID) error {
		_, err := q.UpdateStatusPage(ctx, db.UpdateStatusPageParams{ProjectID: projeto, ID: p.ID, Slug: "empresa", Title: "Título novo", Published: true})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	a.clk.Advance(29 * time.Second)
	if v, _ := a.svc.Public(ctx, "empresa"); v.Title != "Status" {
		t.Errorf("antes de 30s veio %q, queria a versão em cache", v.Title)
	}
	a.clk.Advance(time.Second)
	if v, _ := a.svc.Public(ctx, "empresa"); v.Title != "Título novo" {
		t.Errorf("depois de 30s veio %q, queria a versão nova", v.Title)
	}
}

// Mudança feita por este serviço tira o slug do cache na hora: A renomeia
// "acme" e B toma o slug logo em seguida; /p/acme mostra B, e não a página de A
// em cache. Despublicar também vale na hora.
func TestOwnerChangesInvalidateTheCache(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	donoA, donoB := a.usuario(t), a.usuario(t)
	pa, err := a.svc.Create(ctx, a.escopo(t, donoA), statuspage.Input{Slug: "acme", Title: "Página de A", Published: true})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := a.svc.Public(ctx, "acme"); err != nil || v.Title != "Página de A" {
		t.Fatalf("antes: %+v, %v", v, err)
	}

	novo := "acme2"
	if _, err := a.svc.Update(ctx, a.escopo(t, donoA), pa.ID, statuspage.Patch{Slug: &novo}); err != nil {
		t.Fatal(err)
	}
	// O endereço abandonado deixa de mostrar A na hora.
	if _, err := a.svc.Public(ctx, "acme"); !errors.Is(err, statuspage.ErrNotFound) {
		t.Errorf("/p/acme depois do rename = %v; queria ErrNotFound na hora", err)
	}
	if _, err := a.svc.Create(ctx, a.escopo(t, donoB), statuspage.Input{Slug: "acme", Title: "Página de B", Published: true}); err != nil {
		t.Fatal(err)
	}
	if v, err := a.svc.Public(ctx, "acme"); err != nil || v.Title != "Página de B" {
		t.Errorf("/p/acme depois da troca = %q, %v; queria a página de B na hora", v.Title, err)
	}

	// Com acme2 em cache, despublicar tem de tirá-la na hora.
	if v, err := a.svc.Public(ctx, "acme2"); err != nil || v.Title != "Página de A" {
		t.Fatalf("/p/acme2 = %q, %v", v.Title, err)
	}
	nao := false
	if _, err := a.svc.Update(ctx, a.escopo(t, donoA), pa.ID, statuspage.Patch{Published: &nao}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Public(ctx, "acme2"); !errors.Is(err, statuspage.ErrNotFound) {
		t.Errorf("despublicada = %v; queria ErrNotFound na hora", err)
	}
}

// Com várias instâncias da API, o slug pode ser liberado em OUTRA instância,
// e esta ainda guarda a página velha nele. Quem toma o slug por esta
// instância, por Create ou por Update, tira do cache daqui a versão velha.
func TestTakingASlugFreedElsewhereInvalidatesTheCache(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	donoA, donoB, donoC := a.usuario(t), a.usuario(t), a.usuario(t)
	liberarEmOutraInstancia := func(dono uuid.UUID, p statuspage.Page, novoSlug string) {
		t.Helper()
		err := testdb.NoProjetoPadrao(t, a.pool, dono, func(q *db.Queries, projeto uuid.UUID) error {
			_, err := q.UpdateStatusPage(ctx, db.UpdateStatusPageParams{ProjectID: projeto, ID: p.ID, Slug: novoSlug, Title: p.Title, Published: true})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	pa, err := a.svc.Create(ctx, a.escopo(t, donoA), statuspage.Input{Slug: "acme", Title: "Página de A", Published: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Public(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	liberarEmOutraInstancia(donoA, pa, "acme-velha")
	if _, err := a.svc.Create(ctx, a.escopo(t, donoB), statuspage.Input{Slug: "acme", Title: "Página de B", Published: true}); err != nil {
		t.Fatal(err)
	}
	if v, err := a.svc.Public(ctx, "acme"); err != nil || v.Title != "Página de B" {
		t.Errorf("Create no slug liberado: /p/acme = %q, %v; queria B na hora", v.Title, err)
	}

	pb, err := a.svc.Get(ctx, a.escopo(t, donoB))
	if err != nil {
		t.Fatal(err)
	}
	liberarEmOutraInstancia(donoB, pb, "acme-b")
	pc, err := a.svc.Create(ctx, a.escopo(t, donoC), statuspage.Input{Slug: "zeta", Title: "Página de C", Published: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Public(ctx, "acme"); err != nil {
		t.Fatal(err) // ainda B, no cache desta instância
	}
	tomado := "acme"
	if _, err := a.svc.Update(ctx, a.escopo(t, donoC), pc.ID, statuspage.Patch{Slug: &tomado}); err != nil {
		t.Fatal(err)
	}
	if v, err := a.svc.Public(ctx, "acme"); err != nil || v.Title != "Página de C" {
		t.Errorf("Update para o slug liberado: /p/acme = %q, %v; queria C na hora", v.Title, err)
	}
}

// Spec §5.6: a projeção pública não tem onde guardar id, URL, código de
// status ou causa. O teste percorre os tipos; um campo novo com um desses
// tipos ou nomes quebra aqui antes de chegar ao template.
func TestPublicViewHasNoInternalFields(t *testing.T) {
	// Pedaços de nome em CamelCase: "ID" pega TargetID, e não Incidents.
	proibidos := []string{"ID", "URL", "Cause", "Code", "Header", "User", "Error", "Target", "Slug"}
	vistos := map[reflect.Type]bool{}
	var andar func(tp reflect.Type, caminho string)
	andar = func(tp reflect.Type, caminho string) {
		for tp.Kind() == reflect.Pointer || tp.Kind() == reflect.Slice || tp.Kind() == reflect.Array {
			tp = tp.Elem()
		}
		if tp.Kind() != reflect.Struct || vistos[tp] || tp == reflect.TypeOf(time.Time{}) {
			return
		}
		vistos[tp] = true
		if tp == reflect.TypeOf(uuid.UUID{}) {
			t.Errorf("%s é um uuid", caminho)
		}
		for i := range tp.NumField() {
			f := tp.Field(i)
			for _, p := range proibidos {
				if strings.Contains(f.Name, p) {
					t.Errorf("%s.%s: nome proibido na projeção pública", caminho, f.Name)
				}
			}
			if f.Type == reflect.TypeOf(uuid.UUID{}) {
				t.Errorf("%s.%s é um uuid", caminho, f.Name)
			}
			andar(f.Type, caminho+"."+f.Name)
		}
	}
	andar(reflect.TypeOf(statuspage.View{}), "View")
}

// Borda do corte, lado dos rollups: com um rollup gravado na própria hora
// corrente (relógio adiantado), o corte fica em H (a marca d'água ou o limite
// de rollupcut.At o levam até lá) e o intervalo dos rollups é [desde, H),
// exclusivo no fim. O rollup das 12:00 fica de fora, e as 12:00 vêm só dos
// checks brutos: com o fim inclusivo, a hora corrente contaria duas vezes.
//
// Relógio em 12:00. Rollups às 11:00 (60 de 60) e às 12:00 (10 de 10, que não
// pode entrar); check bruto das 12:30 (down). Hoje: 60 ok de 61.
func TestPublicCutEdgeIgnoresARollupAtTheCurrentHour(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	hoje := agora.Truncate(24 * time.Hour)
	p50 := 100
	rollup(t, adm, api, hoje.Add(11*time.Hour), 60, 60, &p50)
	rollup(t, adm, api, hoje.Add(12*time.Hour), 10, 10, &p50)
	a.check(t, api, hoje.Add(12*time.Hour+30*time.Minute), "down")

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if u := v.Items[0].Days[statuspage.Days-1].Uptime; u == nil || *u != 60.0/61.0 {
		t.Errorf("uptime de hoje = %s, queria 60/61", texto(u))
	}
}

// Borda do corte, lado dos brutos: [início, corte) nos rollups e [corte,
// fim da hora corrente) nos brutos, com o fim exclusivo. Um check às
// 10:59:59.999 é da hora consolidada e não conta de novo; o das 11:00:00 exato
// é a primeira hora bruta, e não some; o das 12:59:59.999 ainda é da hora
// corrente; o das 13:00:00 exato é futuro e fica de fora.
//
// Relógio em 12:00; rollup só às 10:00 (60 de 60), corte às 11:00. Hoje: 61
// ok de 62.
func TestPublicCutEdgeSplitsRollupsAndRawAtTheExactInstant(t *testing.T) {
	a := novoAmbiente(t)
	adm := admin(t)
	dono := a.usuario(t)
	api := a.alvo(t, dono, "api")
	a.publicar(t, dono, "empresa", true, statuspage.Item{TargetID: api, DisplayName: "API"})
	hoje := agora.Truncate(24 * time.Hour)
	p50 := 100
	rollup(t, adm, api, hoje.Add(10*time.Hour), 60, 60, &p50)
	a.check(t, api, hoje.Add(11*time.Hour-time.Millisecond), "down")
	a.check(t, api, hoje.Add(11*time.Hour), "up")
	a.check(t, api, hoje.Add(13*time.Hour-time.Millisecond), "down")
	a.check(t, api, hoje.Add(13*time.Hour), "down")

	v, err := a.svc.Public(context.Background(), "empresa")
	if err != nil {
		t.Fatal(err)
	}
	if u := v.Items[0].Days[statuspage.Days-1].Uptime; u == nil || *u != 61.0/62.0 {
		t.Errorf("uptime de hoje = %s, queria 61/62", texto(u))
	}
}

// InvalidateSlugs limpa imediatamente o cache quente dos slugs informados e
// ignora strings vazias, permitindo que alterações em alvos apareçam na hora.
func TestInvalidateSlugsClearsHotCache(t *testing.T) {
	a := novoAmbiente(t)
	ctx := context.Background()
	dono := a.usuario(t)
	p := a.publicar(t, dono, "empresa", true)

	v, err := a.svc.Public(ctx, "empresa")
	if err != nil || v.Title != "Status" {
		t.Fatalf("aquecimento = %+v, %v; queria título Status", v, err)
	}

	// Simula mudança externa (outro serviço/processo) antes de o cache vencer.
	err = testdb.NoProjetoPadrao(t, a.pool, dono, func(q *db.Queries, projeto uuid.UUID) error {
		_, err := q.UpdateStatusPage(ctx, db.UpdateStatusPageParams{
			ProjectID: projeto, ID: p.ID, Slug: "empresa", Title: "Status Atualizado", Published: true,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	a.clk.Advance(10 * time.Second)
	if v, err := a.svc.Public(ctx, "empresa"); err != nil || v.Title != "Status" {
		t.Fatalf("antes de invalidar veio %q (%v), queria versão em cache", v.Title, err)
	}

	a.svc.InvalidateSlugs("", "empresa", "")
	if v, err := a.svc.Public(ctx, "empresa"); err != nil || v.Title != "Status Atualizado" {
		t.Errorf("depois de InvalidateSlugs veio %q (%v), queria Status Atualizado", v.Title, err)
	}
}
