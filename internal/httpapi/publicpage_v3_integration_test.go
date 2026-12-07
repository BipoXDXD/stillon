package httpapi_test

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/httpapi"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type entregaAssinanteGravada struct {
	to, subject, body, unsubURL, idempotencyKey string
}

type assinaturasMailerFalso struct {
	mu           sync.Mutex
	confirmLinks []string
	confirmPages []string
	confirmTos   []string
	confirmErr   error
	updates      []entregaAssinanteGravada
}

func (m *assinaturasMailerFalso) SendStatusPageConfirmation(_ context.Context, to crypto.Secret, pageTitle, confirmLink string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.confirmErr != nil {
		return m.confirmErr
	}
	m.confirmTos = append(m.confirmTos, string(to.Reveal()))
	m.confirmPages = append(m.confirmPages, pageTitle)
	m.confirmLinks = append(m.confirmLinks, confirmLink)
	return nil
}

func (m *assinaturasMailerFalso) SendStatusPageUpdate(_ context.Context, to crypto.Secret, subject, body, unsubURL, idempotencyKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updates = append(m.updates, entregaAssinanteGravada{
		to:             string(to.Reveal()),
		subject:        subject,
		body:           body,
		unsubURL:       unsubURL,
		idempotencyKey: idempotencyKey,
	})
	return nil
}

func (m *assinaturasMailerFalso) lastConfirmLink() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.confirmLinks) == 0 {
		return ""
	}
	return m.confirmLinks[len(m.confirmLinks)-1]
}

func (m *assinaturasMailerFalso) confirmCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.confirmLinks)
}

func (m *assinaturasMailerFalso) allUpdates() []entregaAssinanteGravada {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]entregaAssinanteGravada, len(m.updates))
	copy(out, m.updates)
	return out
}

func novaAPIComAssinaturas(t *testing.T, tetoDiario int32) (*api, *assinaturasMailerFalso, *crypto.Box) {
	t.Helper()
	mailer := &assinaturasMailerFalso{}
	box, err := crypto.NewBox(testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	a := montarAPI(t, func(c *config.Config) {
		c.PublicBaseURL = "https://status.exemplo.com"
	}, func(d *httpapi.Deps, pool *pgxpool.Pool, clk *clock.Fake) {
		opts := []statuspage.Opcao{
			statuspage.ComCriptografia(box, testMasterKey),
			statuspage.ComEnvioAssinatura(mailer, "https://status.exemplo.com"),
		}
		if tetoDiario > 0 {
			opts = append(opts, statuspage.ComTetoDiarioAssinatura(tetoDiario))
		}
		sp := statuspage.NewService(pool, clk, opts...)
		d.StatusPages = sp
		d.Targets = targets.NewService(pool, box, clk, targets.ComAoInvalidarPaginaPublica(sp.InvalidateSlugs))
		d.Maintenances = maintenance.NewService(pool, clk, maintenance.ComAoInvalidarPaginaPublica(sp.InvalidateSlugs))
	})
	return a, mailer, box
}

func postForm(t *testing.T, urlStr string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, urlStr, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestPublicPageV3GroupsAtomAndSummaryJSON(t *testing.T) {
	a, _, _ := novaAPIComAssinaturas(t, 0)
	tok := tokenDe(t, a, a.userID)
	proj := testdb.ProjetoPadrao(t, a.userID)
	base := "/api/v1/projects/" + proj.String()

	var alvo1, alvo2 alvoJSON
	lerCorpo(t, chamar(t, a, http.MethodPost, base+"/targets", tok, map[string]any{
		"name": "api-core", "url": "https://core.exemplo.com/health", "interval_sec": 300,
	}), &alvo1)
	lerCorpo(t, chamar(t, a, http.MethodPost, base+"/targets", tok, map[string]any{
		"name": "docs", "url": "https://docs.exemplo.com/health", "interval_sec": 300,
	}), &alvo2)

	var pagina struct {
		ID                 string `json:"id"`
		Slug               string `json:"slug"`
		AllowSubscriptions bool   `json:"allow_subscriptions"`
		Items              []struct {
			TargetID    string `json:"target_id"`
			DisplayName string `json:"display_name"`
			GroupName   string `json:"group_name"`
		} `json:"items"`
	}
	resp := chamar(t, a, http.MethodPost, base+"/status-pages", tok, map[string]any{
		"slug":                "acme",
		"title":               "Acme Status",
		"published":           true,
		"allow_subscriptions": true,
		"items": []map[string]any{
			{"target_id": alvo1.ID, "display_name": "API Core", "group_name": "Core"},
			{"target_id": alvo2.ID, "display_name": "Portal Docs", "group_name": ""},
		},
	})
	lerCorpo(t, resp, &pagina)
	if resp.StatusCode != http.StatusCreated || !pagina.AllowSubscriptions || len(pagina.Items) != 2 || pagina.Items[0].GroupName != "Core" {
		t.Fatalf("status page criada inesperada (%d): %+v", resp.StatusCode, pagina)
	}

	// Cria manutenção com atualização para alimentar .atom e summary.json.
	var manut struct {
		ID string `json:"id"`
	}
	lerCorpo(t, chamar(t, a, http.MethodPost, base+"/maintenances", tok, map[string]any{
		"title":      "Troca de certificado",
		"message":    "Sem indisponibilidade prevista.",
		"starts_at":  a.clk.Now().Add(time.Hour).Format(time.RFC3339),
		"ends_at":    a.clk.Now().Add(2 * time.Hour).Format(time.RFC3339),
		"scope":      "all",
		"target_ids": []string{},
	}), &manut)

	// HTML público agrupado, 100% sem JS e com form POST de assinatura.
	rHTML, html := getPublico(t, a, "/p/acme")
	if rHTML.StatusCode != http.StatusOK {
		t.Fatalf("GET /p/acme = %d", rHTML.StatusCode)
	}
	if strings.Contains(html, "<script") {
		t.Fatal("página pública contém <script>")
	}
	for _, want := range []string{
		`<h2 class=grp>Core</h2>`,
		`<h2 class=grp>Outros</h2>`,
		`<form method=post action="/p/acme/subscribe">`,
		`<link rel=alternate type=application/atom+xml`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML não contém %q", want)
		}
	}

	// Atom 200 OK com CORP cross-origin e cache público.
	rAtom, atomBody := getPublico(t, a, "/p/acme.atom")
	if rAtom.StatusCode != http.StatusOK {
		t.Fatalf("GET /p/acme.atom = %d: %s", rAtom.StatusCode, atomBody)
	}
	if ct := rAtom.Header.Get("Content-Type"); ct != "application/atom+xml; charset=utf-8" {
		t.Errorf("Atom Content-Type = %q", ct)
	}
	if cc := rAtom.Header.Get("Cache-Control"); cc != "public, max-age=60" {
		t.Errorf("Atom Cache-Control = %q", cc)
	}
	if corp := rAtom.Header.Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Errorf("Atom CORP = %q, queria cross-origin", corp)
	}
	var feed struct {
		Title string `xml:"title"`
	}
	if err := xml.Unmarshal([]byte(atomBody), &feed); err != nil || !strings.Contains(feed.Title, "Acme Status") {
		t.Errorf("Atom XML inválido (%v): %s", err, atomBody)
	}

	// summary.json 200 OK com CORP cross-origin + CORS * e projeção pública limpa.
	rJSON, jsonBody := getPublico(t, a, "/p/acme/summary.json")
	if rJSON.StatusCode != http.StatusOK {
		t.Fatalf("GET /p/acme/summary.json = %d: %s", rJSON.StatusCode, jsonBody)
	}
	if ct := rJSON.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("summary.json Content-Type = %q", ct)
	}
	if corp := rJSON.Header.Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Errorf("summary.json CORP = %q, queria cross-origin", corp)
	}
	if acao := rJSON.Header.Get("Access-Control-Allow-Origin"); acao != "*" {
		t.Errorf("summary.json ACAO = %q, queria *", acao)
	}
	if strings.Contains(jsonBody, alvo1.ID) || strings.Contains(jsonBody, "core.exemplo.com") {
		t.Errorf("summary.json vazou ID ou URL interna: %s", jsonBody)
	}
	var sum struct {
		Title        string `json:"title"`
		Slug         string `json:"slug"`
		Status       string `json:"status"`
		Groups       []struct {
			Name string `json:"name"`
		} `json:"groups"`
		Maintenances []struct {
			Title string `json:"title"`
		} `json:"maintenances"`
	}
	if err := json.Unmarshal([]byte(jsonBody), &sum); err != nil {
		t.Fatalf("summary.json inválido: %v", err)
	}
	if sum.Title != "Acme Status" || sum.Slug != "acme" || len(sum.Groups) != 2 || len(sum.Maintenances) != 1 {
		t.Errorf("summary.json inesperado: %+v", sum)
	}

	// Inexistente / rascunho mantém CORP same-origin e no-store.
	for _, path := range []string{"/p/inexistente.atom", "/p/inexistente/summary.json"} {
		r404, _ := getPublico(t, a, path)
		if r404.StatusCode != http.StatusNotFound {
			t.Errorf("%s = %d, queria 404", path, r404.StatusCode)
		}
		if corp := r404.Header.Get("Cross-Origin-Resource-Policy"); corp != "same-origin" {
			t.Errorf("%s CORP = %q, queria same-origin", path, corp)
		}
		if cc := r404.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control = %q, queria no-store", path, cc)
		}
	}
}

func TestPublicPageSubscriptionDoubleOptInQuotaAndDelivery(t *testing.T) {
	a, mailer, box := novaAPIComAssinaturas(t, 15)
	tok := tokenDe(t, a, a.userID)
	proj := testdb.ProjetoPadrao(t, a.userID)
	base := "/api/v1/projects/" + proj.String()

	var alvo alvoJSON
	lerCorpo(t, chamar(t, a, http.MethodPost, base+"/targets", tok, map[string]any{
		"name": "api", "url": "https://api.exemplo.com/health", "interval_sec": 300,
	}), &alvo)

	var pag struct {
		ID string `json:"id"`
	}
	respPag := chamar(t, a, http.MethodPost, base+"/status-pages", tok, map[string]any{
		"slug":                "subpage",
		"title":               "Status Sub",
		"published":           true,
		"allow_subscriptions": true,
		"items":               []map[string]any{{"target_id": alvo.ID, "display_name": "API"}},
	})
	lerCorpo(t, respPag, &pag)
	if respPag.StatusCode != http.StatusCreated {
		t.Fatalf("criar status page = %d", respPag.StatusCode)
	}

	// Subscribe + resposta neutra duplicada.
	rSub1, bodySub1 := postForm(t, a.srv.URL+"/p/subpage/subscribe", url.Values{"email": {"leitor@exemplo.com"}})
	rSub2, bodySub2 := postForm(t, a.srv.URL+"/p/subpage/subscribe", url.Values{"email": {"leitor@exemplo.com"}})
	if rSub1.StatusCode != http.StatusOK || rSub2.StatusCode != http.StatusOK {
		t.Fatalf("subscribe statuses = %d / %d", rSub1.StatusCode, rSub2.StatusCode)
	}
	if !strings.Contains(bodySub1, "Se o endereço puder receber mensagens") || !strings.Contains(bodySub2, "Se o endereço puder receber mensagens") {
		t.Errorf("resposta não neutra: %q / %q", bodySub1, bodySub2)
	}

	u1, err := url.Parse(mailer.lastConfirmLink())
	if err != nil || u1.Path == "" {
		t.Fatalf("link de confirmação inválido: %q (%v)", mailer.lastConfirmLink(), err)
	}

	// GET /confirm/{token} NUNCA confirma: apenas exibe formulário POST.
	rGetConfirm, bodyGetConfirm := getPublico(t, a, u1.Path)
	if rGetConfirm.StatusCode != http.StatusOK || !strings.Contains(bodyGetConfirm, `<form method="post"`) {
		t.Fatalf("GET %s = %d, queria formulário POST: %s", u1.Path, rGetConfirm.StatusCode, bodyGetConfirm)
	}
	var countAfterGet int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM status_page_subscribers WHERE status_page_id = $1 AND confirmed_at IS NOT NULL`, pag.ID).Scan(&countAfterGet); err != nil {
		t.Fatal(err)
	}
	if countAfterGet != 0 {
		t.Fatalf("GET /confirm confirmou assinante indevidamente: count=%d", countAfterGet)
	}

	// POST /confirm/{token} efetiva a confirmação.
	rPostConfirm, bodyPostConfirm := postForm(t, a.srv.URL+u1.Path, nil)
	if rPostConfirm.StatusCode != http.StatusOK || !strings.Contains(bodyPostConfirm, "Assinatura confirmada") {
		t.Fatalf("POST %s = %d: %s", u1.Path, rPostConfirm.StatusCode, bodyPostConfirm)
	}

	// Confirma que active_subscriber_count aparece na API privada.
	var listResp struct {
		Items []struct {
			ActiveSubscriberCount int64 `json:"active_subscriber_count"`
		} `json:"items"`
	}
	lerCorpo(t, chamar(t, a, http.MethodGet, base+"/status-pages", tok, nil), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ActiveSubscriberCount != 1 {
		t.Fatalf("active_subscriber_count = %+v, queria 1", listResp.Items)
	}

	// Enfileira aviso via status_update de manutenção e despacha outbox com List-Unsubscribe.
	var manut struct {
		ID string `json:"id"`
	}
	lerCorpo(t, chamar(t, a, http.MethodPost, base+"/maintenances", tok, map[string]any{
		"title":      "Janela de teste",
		"message":    "",
		"starts_at":  a.clk.Now().Add(time.Hour).Format(time.RFC3339),
		"ends_at":    a.clk.Now().Add(2 * time.Hour).Format(time.RFC3339),
		"scope":      "all",
		"target_ids": []string{},
	}), &manut)
	rUpd := chamar(t, a, http.MethodPost, base+"/maintenances/"+manut.ID+"/updates", tok, map[string]any{
		"status": "in_progress",
		"body":   "Aplicando patch agora.",
	})
	rUpd.Body.Close()
	if rUpd.StatusCode != http.StatusCreated {
		t.Fatalf("criar update manutenção = %d", rUpd.StatusCode)
	}

	disp := notify.NewSubscriberDispatcher(a.pool, box, a.clk, mailer, "https://status.exemplo.com")
	nSent, err := disp.Dispatch(context.Background())
	if err != nil || nSent != 1 {
		t.Fatalf("Dispatch = (%d, %v), queria (1, nil)", nSent, err)
	}
	updates := mailer.allUpdates()
	if len(updates) != 1 || updates[0].to != "leitor@exemplo.com" || !strings.Contains(updates[0].unsubURL, "/p/subpage/unsubscribe/") {
		t.Fatalf("entrega inesperada: %+v", updates)
	}

	// Token expirado não confirma.
	_, _ = postForm(t, a.srv.URL+"/p/subpage/subscribe", url.Values{"email": {"expira@exemplo.com"}})
	uExp, _ := url.Parse(mailer.lastConfirmLink())
	a.clk.Advance(25 * time.Hour)
	rExp, _ := postForm(t, a.srv.URL+uExp.Path, nil)
	if rExp.StatusCode != http.StatusNotFound {
		t.Errorf("confirm token expirado = %d, queria 404", rExp.StatusCode)
	}

	// Rate limit 429 por IP em rajada (> 5).
	got429 := false
	for i := range 8 {
		rBurst, _ := postForm(t, a.srv.URL+"/p/subpage/subscribe", url.Values{"email": {"rajada+" + string(rune('a'+i)) + "@exemplo.com"}})
		if rBurst.StatusCode == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Error("esperava 429 Too Many Requests em rajada no /subscribe")
	}

	// One-click unsubscribe cancela assinatura.
	uUnsub, _ := url.Parse(updates[0].unsubURL)
	rUnsub, bodyUnsub := postForm(t, a.srv.URL+uUnsub.Path, nil)
	if rUnsub.StatusCode != http.StatusOK || !strings.Contains(bodyUnsub, "Assinatura cancelada") {
		t.Fatalf("POST unsubscribe = %d: %s", rUnsub.StatusCode, bodyUnsub)
	}

	// Cota de assinantes ativos no plano grátis (50) bloqueia confirmação do 51º.
	limites := tenancy.LimitesDe(false)
	_, _ = testdb.Admin(t).Exec(context.Background(), `DELETE FROM status_page_subscribers WHERE status_page_id = $1`, pag.ID)
	for i := int64(0); i < limites.AssinantesPorStatusPage; i++ {
		subID := uuid.New()
		em := "seed-" + subID.String() + "@exemplo.com"
		enc, _ := box.Seal([]byte(em), crypto.AAD("status_page_subscribers", "email_enc", subID))
		uTok := uuid.NewString()
		uEnc, _ := box.Seal([]byte(uTok), crypto.AAD("status_page_subscribers", "unsub_token_enc", subID))
		hEmail := crypto.HashToken(em)
		_, err := testdb.Admin(t).Exec(context.Background(), `
			INSERT INTO status_page_subscribers (id, status_page_id, email_enc, email_hash, confirmed_at, unsub_token_hash, unsub_token_enc, created_at)
			VALUES ($1, $2, $3, $4, now(), $5, $6, now())`,
			subID, pag.ID, enc, hEmail, crypto.HashToken(uTok), uEnc)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Resetar rajada do IP avançando 2 minutos.
	a.clk.Advance(2 * time.Minute)
	beforeCount := mailer.confirmCount()
	_, _ = postForm(t, a.srv.URL+"/p/subpage/subscribe", url.Values{"email": {"cota51@exemplo.com"}})
	if mailer.confirmCount() == beforeCount {
		t.Fatal("esperava envio de confirmação para testar cota no confirm")
	}
	u51, _ := url.Parse(mailer.lastConfirmLink())
	r51, _ := postForm(t, a.srv.URL+u51.Path, nil)
	if r51.StatusCode != http.StatusConflict {
		t.Errorf("confirmação do 51º assinante = %d, queria 409 Conflict", r51.StatusCode)
	}
}

func TestPublicPageSubscribeDailyCapReturns429(t *testing.T) {
	a, _, _ := novaAPIComAssinaturas(t, 2)
	tok := tokenDe(t, a, a.userID)
	proj := testdb.ProjetoPadrao(t, a.userID)
	base := "/api/v1/projects/" + proj.String()

	resp := chamar(t, a, http.MethodPost, base+"/status-pages", tok, map[string]any{
		"slug":                "tetodiario",
		"title":               "Teto Diário",
		"published":           true,
		"allow_subscriptions": true,
		"items":               []map[string]any{},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página = %d", resp.StatusCode)
	}

	for i := range 2 {
		r, _ := postForm(t, a.srv.URL+"/p/tetodiario/subscribe", url.Values{"email": {"u" + string(rune('1'+i)) + "@exemplo.com"}})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("pedido %d = %d, queria 200", i+1, r.StatusCode)
		}
	}
	r3, body3 := postForm(t, a.srv.URL+"/p/tetodiario/subscribe", url.Values{"email": {"u3@exemplo.com"}})
	if r3.StatusCode != http.StatusTooManyRequests || !strings.Contains(body3, "Limite diário atingido") {
		t.Errorf("3º pedido no dia = %d (%s), queria 429 Limite diário atingido", r3.StatusCode, body3)
	}
}

func TestPublicPageSubscribeMailerFailureIsNeutralAndRefundsDailyQuota(t *testing.T) {
	a, mailer, _ := novaAPIComAssinaturas(t, 1)
	tok := tokenDe(t, a, a.userID)
	proj := testdb.ProjetoPadrao(t, a.userID)
	base := "/api/v1/projects/" + proj.String()

	// Listagem vazia já informa email_enabled para a tela de criação.
	var lista struct {
		Items        []any `json:"items"`
		EmailEnabled bool  `json:"email_enabled"`
	}
	lerCorpo(t, chamar(t, a, http.MethodGet, base+"/status-pages", tok, nil), &lista)
	if len(lista.Items) != 0 || lista.EmailEnabled {
		t.Fatalf("listagem vazia inesperada: %+v (em teste, Resend inicia desligado)", lista)
	}

	resp := chamar(t, a, http.MethodPost, base+"/status-pages", tok, map[string]any{
		"slug":                "neutro",
		"title":               "Neutro",
		"published":           true,
		"allow_subscriptions": true,
		"items":               []map[string]any{},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página = %d", resp.StatusCode)
	}

	// Falha no mailer retorna 200 neutro (sem oráculo 503) e devolve a vaga do teto diário (1).
	mailer.mu.Lock()
	mailer.confirmErr = &notify.SendError{Reason: notify.ReasonUnavailable}
	mailer.mu.Unlock()

	rFail, bodyFail := postForm(t, a.srv.URL+"/p/neutro/subscribe", url.Values{"email": {"falhou@exemplo.com"}})
	if rFail.StatusCode != http.StatusOK || !strings.Contains(bodyFail, "Se o endereço puder receber mensagens") {
		t.Fatalf("falha no mailer devolveu %d (%s), queria 200 neutro", rFail.StatusCode, bodyFail)
	}

	// Recuperado o mailer, a única vaga diária (teto=1) ainda está disponível.
	mailer.mu.Lock()
	mailer.confirmErr = nil
	mailer.mu.Unlock()

	rOK, bodyOK := postForm(t, a.srv.URL+"/p/neutro/subscribe", url.Values{"email": {"passou@exemplo.com"}})
	if rOK.StatusCode != http.StatusOK || !strings.Contains(bodyOK, "Se o endereço puder receber mensagens") {
		t.Fatalf("2º pedido após compensação devolveu %d (%s), queria 200", rOK.StatusCode, bodyOK)
	}
	if mailer.confirmCount() != 1 {
		t.Errorf("confirmCount = %d, queria 1", mailer.confirmCount())
	}
}
