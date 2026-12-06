package httpapi_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

func getPublico(t *testing.T, a *api, caminho string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(a.srv.URL + caminho)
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

var nonceNoStyle = regexp.MustCompile(`<style nonce="([^"]+)">`)

// Spec §5.6 e §10: a página pública sai sem autenticação, só com o que a
// tabela da §5.6 permite, e com a CSP estrita autorizando o CSS pelo nonce.
func TestPublicPageRendersWithoutLeaking(t *testing.T) {
	a := newAPI(t)
	ctx := context.Background()
	tok := tokenDe(t, a, a.userID)
	if err := storage.EnsureChecksPartitions(ctx, a.pool, a.clk.Now()); err != nil {
		t.Fatal(err)
	}
	alvoSecreto := map[string]any{
		"name": "db-primario-interno", "url": "https://interno.exemplo.com/saude-secreta", "interval_sec": 300,
		"headers": map[string]string{"Authorization": "Bearer token-do-cliente"},
	}
	var alvo alvoJSON
	lerCorpo(t, chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, alvoSecreto), &alvo)
	kind := "conn_refused"
	err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		code := int32(503)
		return q.InsertCheck(ctx, db.InsertCheckParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: uuid.MustParse(alvo.ID), CheckedAt: a.clk.Now().Add(-time.Minute),
			Status: "down", LatencyMS: 12, StatusCode: &code, ErrorKind: &kind,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var pagina paginaJSON
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/status-pages"), tok, map[string]any{
		"slug": "empresa", "title": "Status <da> Empresa", "published": true,
		"items": []map[string]any{{"target_id": alvo.ID, "display_name": "Banco <script>alert(1)</script>"}},
	})
	lerCorpo(t, resp, &pagina)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página deu %d", resp.StatusCode)
	}

	resp, corpo := getPublico(t, a, "/p/empresa")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /p/empresa deu %d %s: %s", resp.StatusCode, resp.Header.Get("Content-Type"), corpo)
	}
	for _, quer := range []string{"Fora do ar", "1 serviço fora do ar.", "Banco &lt;script&gt;", "Status &lt;da&gt; Empresa"} {
		if !strings.Contains(corpo, quer) {
			t.Errorf("a página não tem %q:\n%s", quer, corpo)
		}
	}
	for _, vazou := range []string{
		"interno.exemplo.com", "saude-secreta", "db-primario-interno", "token-do-cliente", "Authorization",
		alvo.ID, pagina.ID, a.userID.String(), "503", "conn_refused", "<script>",
	} {
		if strings.Contains(corpo, vazou) {
			t.Errorf("a página pública contém %q", vazou)
		}
	}

	csp := resp.Header.Get("Content-Security-Policy")
	m := nonceNoStyle.FindStringSubmatch(corpo)
	if m == nil || !strings.Contains(csp, "style-src 'nonce-"+m[1]+"'") || strings.Contains(csp, "unsafe-inline") ||
		!strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "font-src 'self'") ||
		!strings.Contains(csp, "img-src 'self'") || strings.Contains(corpo, "<script") {
		t.Errorf("CSP %q não autoriza só o <style> da página (nonce %v)", csp, m)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "public, max-age=30" {
		t.Errorf("Cache-Control = %q, queria public, max-age=30 (spec §10.1)", cc)
	}

	// O nonce é por resposta.
	_, outro := getPublico(t, a, "/p/empresa")
	if m2 := nonceNoStyle.FindStringSubmatch(outro); m2 == nil || m2[1] == m[1] {
		t.Errorf("o nonce se repetiu entre respostas: %v", m2)
	}
}

// Rascunho e inexistente dão a mesma resposta, byte a byte: o público não
// descobre quais slugs existem. E o 404 não fica em cache.
func TestPublicPage404IsTheSameForDraftAndMissing(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/status-pages"), tok, map[string]any{"slug": "rascunho", "title": "T"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página deu %d", resp.StatusCode)
	}

	r1, rascunho := getPublico(t, a, "/p/rascunho")
	r2, inexistente := getPublico(t, a, "/p/nao-existe")
	r3, malformado := getPublico(t, a, "/p/NAO_EXISTE")
	for _, r := range []*http.Response{r1, r2, r3} {
		if r.StatusCode != http.StatusNotFound || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("404 deu %d com Cache-Control %q", r.StatusCode, r.Header.Get("Cache-Control"))
		}
	}
	if rascunho != inexistente || inexistente != malformado {
		t.Errorf("os 404 diferem:\n%s\n%s\n%s", rascunho, inexistente, malformado)
	}
}

// A página é só GET. E ela é pública de verdade: não pede token nem o
// cabeçalho anti-CSRF da API.
func TestPublicPageIsGetOnly(t *testing.T) {
	a := newAPI(t)
	resp, err := http.Post(a.srv.URL+"/p/empresa", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /p/empresa deu %d, queria 405", resp.StatusCode)
	}
}

// A página sai em gzip para quem aceita (spec §10.1, os 10 KB), e em texto
// puro para quem não aceita. O Vary separa as duas no cache público.
func TestPublicPageIsCompressedWhenTheClientAccepts(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/status-pages"), tok, map[string]any{"slug": "comprimida", "title": "T", "published": true})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página deu %d", resp.StatusCode)
	}
	pedir := func(aceita string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, a.srv.URL+"/p/comprimida", nil)
		if err != nil {
			t.Fatal(err)
		}
		// Com o cabeçalho posto à mão, o Transport não descomprime sozinho.
		req.Header.Set("Accept-Encoding", aceita)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return r, b
	}

	r, b := pedir("gzip, br")
	if r.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(r.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Content-Encoding %q e Vary %q, queria gzip e Accept-Encoding", r.Header.Get("Content-Encoding"), r.Header.Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	html, err := io.ReadAll(zr)
	if err != nil || !strings.Contains(string(html), "Nenhum serviço nesta página.") {
		t.Errorf("corpo comprimido ilegível (%v):\n%s", err, html)
	}

	r, b = pedir("identity")
	if r.Header.Get("Content-Encoding") != "" || !strings.Contains(string(b), "Nenhum serviço nesta página.") {
		t.Errorf("sem gzip, Content-Encoding %q e corpo:\n%s", r.Header.Get("Content-Encoding"), b)
	}
	// A versão sem gzip também diz que depende do Accept-Encoding: sem isso,
	// um cache compartilhado serviria o texto puro a quem pediu gzip, ou o
	// contrário, conforme quem chegou primeiro.
	if v := r.Header.Get("Vary"); !strings.Contains(v, "Accept-Encoding") {
		t.Errorf("sem gzip, Vary %q, queria Accept-Encoding", v)
	}

	// O HEAD passa pela mesma cadeia (GET /p/{slug} também atende HEAD) e
	// declara o tamanho do GET sem gzip: o nonce tem tamanho fixo, então o
	// texto puro tem o mesmo número de bytes em toda resposta.
	req, err := http.NewRequest(http.MethodHead, a.srv.URL+"/p/comprimida", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "identity")
	head, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	head.Body.Close()
	if head.StatusCode != http.StatusOK || head.Header.Get("Content-Length") != strconv.Itoa(len(b)) {
		t.Errorf("HEAD deu %d com Content-Length %q; o GET sem gzip tem %d bytes", head.StatusCode, head.Header.Get("Content-Length"), len(b))
	}
}

// Pausar ou apagar um alvo invalida imediatamente o cache quente de /p/{slug}
// nesta instância, sem esperar o TTL de 30s.
func TestPublicPageReflectsPausedAndDeletedTargetImmediately(t *testing.T) {
	a := newAPI(t)
	ctx := context.Background()
	tok := tokenDe(t, a, a.userID)
	if err := storage.EnsureChecksPartitions(ctx, a.pool, a.clk.Now()); err != nil {
		t.Fatal(err)
	}

	var alvo alvoJSON
	resp := chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/targets"), tok, map[string]any{
		"name": "api-principal", "url": "https://api.exemplo.com/health", "interval_sec": 300, "enabled": true,
	})
	lerCorpo(t, resp, &alvo)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar alvo deu %d", resp.StatusCode)
	}
	err := storage.InProberTx(ctx, a.pool, func(q *db.Queries) error {
		code := int32(200)
		return q.InsertCheck(ctx, db.InsertCheckParams{
			ID: uuid.Must(uuid.NewV7()), TargetID: uuid.MustParse(alvo.ID),
			CheckedAt: a.clk.Now().Add(-time.Minute), Status: "up", LatencyMS: 25, StatusCode: &code,
		})
	})
	if err != nil {
		t.Fatal(err)
	}

	resp = chamar(t, a, http.MethodPost, rotaNoPadrao(t, a.userID, "/status-pages"), tok, map[string]any{
		"slug": "empresa", "title": "Empresa", "published": true,
		"items": []map[string]any{{"target_id": alvo.ID, "display_name": "API Principal"}},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("criar página deu %d", resp.StatusCode)
	}

	// Aquece o cache em memória dentro da janela de 30s.
	resp, corpo := getPublico(t, a, "/p/empresa")
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Todos os sistemas funcionando.") || !strings.Contains(corpo, "API Principal") {
		t.Fatalf("GET inicial deu %d:\n%s", resp.StatusCode, corpo)
	}

	a.clk.Advance(5 * time.Second)

	// Pausar o alvo deve refletir imediatamente como Sem dados (unknown).
	resp = chamar(t, a, http.MethodPatch, rotaNoPadrao(t, a.userID, "/targets/")+alvo.ID, tok, map[string]any{"enabled": false})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pausar alvo deu %d", resp.StatusCode)
	}
	resp, corpo = getPublico(t, a, "/p/empresa")
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Sem dados recentes de 1 serviço.") ||
		!strings.Contains(corpo, "<span class=unknown>Sem dados</span>") || strings.Contains(corpo, "Todos os sistemas funcionando.") {
		t.Errorf("após pausar alvo (ainda dentro de 30s), página não refletiu unknown na hora:\n%s", corpo)
	}

	a.clk.Advance(5 * time.Second)

	// Apagar o alvo deve removê-lo imediatamente da página pública.
	resp = chamar(t, a, http.MethodDelete, rotaNoPadrao(t, a.userID, "/targets/")+alvo.ID, tok, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apagar alvo deu %d", resp.StatusCode)
	}
	resp, corpo = getPublico(t, a, "/p/empresa")
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Nenhum serviço nesta página.") || strings.Contains(corpo, "API Principal") {
		t.Errorf("após apagar alvo (ainda dentro de 30s), página não removeu item na hora:\n%s", corpo)
	}
}
