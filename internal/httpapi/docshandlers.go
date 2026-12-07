package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/BipoXDXD/stillon/api"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
)

const docsCacheControl = "public, max-age=300"

// docsPublico é a cadeia de /api/docs e /api/openapi.yaml: pública,
// somente leitura, sem sessão/CSRF e com rate limit por IP.
func docsPublico(ctx context.Context, cfg *config.Config, clk clock.Clock, fn http.HandlerFunc) http.Handler {
	var h http.Handler = fn
	h = middleware.RateLimit(ctx, clk, 120, 30, proxiesDe(cfg))(h)
	h = middleware.SecurityHeaders(h)
	h = middleware.Recover(h)
	h = middleware.Deadline(cfg.RequestTimeout)(h)
	h = middleware.RequestID(h)
	return h
}

type DocsHandlers struct{}

func NewDocsHandlers() *DocsHandlers {
	return &DocsHandlers{}
}

// OpenAPI serve GET /api/openapi.yaml com a especificação OpenAPI 3.1 canônica.
func (h *DocsHandlers) OpenAPI(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Content-Type", "application/yaml; charset=utf-8")
	hd.Set("Cache-Control", docsCacheControl)
	hd.Set("Content-Length", strconv.Itoa(len(api.OpenAPIYAML)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(api.OpenAPIYAML)
	}
}

// Docs serve GET /api/docs com HTML estático Cohere Clean sem JavaScript ou CDNs externas.
func (h *DocsHandlers) Docs(w http.ResponseWriter, r *http.Request) {
	doc := docsPageHTML()
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Security-Policy", docsCSP())
	hd.Set("Cache-Control", docsCacheControl)
	hd.Set("Content-Length", strconv.Itoa(len(doc)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(doc)
	}
}

const docsCSS = `
@font-face {
  font-family: "Fraunces";
  src: url("/fonts/fraunces-latin.woff2") format("woff2");
  font-weight: 100 900;
  font-display: swap;
}
@font-face {
  font-family: "Source Sans 3";
  src: url("/fonts/source-sans-3-latin.woff2") format("woff2");
  font-weight: 200 900;
  font-display: swap;
}
:root {
  color-scheme: light dark;
  --bg: oklch(0.975 0.004 135);
  --surface: oklch(1 0 0);
  --panel: oklch(0.945 0.006 135);
  --text: oklch(0.2 0.012 145);
  --muted: oklch(0.45 0.012 145);
  --border: oklch(0.87 0.008 140);
  --primary: oklch(0.39 0.065 156);
  --primary-soft: oklch(0.93 0.024 156);
  --warn: oklch(0.48 0.11 75);
  --warn-soft: oklch(0.94 0.03 75);
  --danger: oklch(0.48 0.14 25);
  --danger-soft: oklch(0.94 0.03 25);
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: oklch(0.175 0.007 150);
    --surface: oklch(0.225 0.008 150);
    --panel: oklch(0.145 0.006 150);
    --text: oklch(0.93 0.006 145);
    --muted: oklch(0.71 0.01 145);
    --border: oklch(0.33 0.01 150);
    --primary: oklch(0.76 0.095 156);
    --primary-soft: oklch(0.27 0.035 156);
    --warn: oklch(0.8 0.1 75);
    --warn-soft: oklch(0.27 0.04 75);
    --danger: oklch(0.78 0.11 25);
    --danger-soft: oklch(0.27 0.04 25);
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  background: var(--bg);
  color: var(--text);
  font-family: "Source Sans 3", system-ui, -apple-system, sans-serif;
  font-variant-numeric: tabular-nums;
  line-height: 1.55;
}
.wrap { max-width: 64rem; margin: 0 auto; padding: 2rem 1rem 4rem; }
header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding-bottom: 1.5rem;
  border-bottom: 1px solid var(--border);
  margin-bottom: 2rem;
}
.brand { display: flex; align-items: center; gap: 0.75rem; }
.badge-dot {
  width: 2.25rem;
  height: 2.25rem;
  border-radius: 9999px;
  background: var(--primary-soft);
  border: 1px solid var(--primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--primary);
  font-weight: 600;
}
h1 {
  margin: 0;
  font-family: "Fraunces", Georgia, serif;
  font-weight: 600;
  font-size: 1.75rem;
  line-height: 1.2;
}
.sub { margin: 0.25rem 0 0; color: var(--muted); font-size: 0.95rem; }
.btn {
  display: inline-flex;
  align-items: center;
  min-height: 44px;
  padding: 0 1rem;
  border-radius: 0.5rem;
  background: var(--primary);
  color: var(--surface);
  text-decoration: none;
  font-weight: 600;
  font-size: 0.95rem;
}
@media (prefers-color-scheme: dark) {
  .btn { color: oklch(0.145 0.006 150); }
}
.btn:focus-visible, a:focus-visible {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
}
.card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 0.5rem;
  padding: 1.25rem;
  margin-bottom: 1.5rem;
}
.card h2 {
  margin: 0 0 0.75rem;
  font-family: "Fraunces", Georgia, serif;
  font-size: 1.25rem;
  font-weight: 600;
}
.toc {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 2rem;
}
.toc a {
  display: inline-flex;
  align-items: center;
  min-height: 44px;
  padding: 0 0.75rem;
  border-radius: 0.5rem;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  text-decoration: none;
  font-size: 0.9rem;
  font-weight: 600;
}
.toc a:hover { border-color: var(--primary); color: var(--primary); }
.group { margin-bottom: 2rem; }
.group-title {
  font-family: "Fraunces", Georgia, serif;
  font-size: 1.3rem;
  font-weight: 600;
  margin: 0 0 0.75rem;
}
.ep-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.75rem; }
.ep {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 0.5rem;
  padding: 1rem 1.125rem;
}
.ep-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 0.75rem;
}
.method {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 4.25rem;
  padding: 0.15rem 0.5rem;
  border-radius: 9999px;
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.03em;
}
.m-get { background: var(--primary-soft); color: var(--primary); }
.m-post { background: var(--primary); color: var(--surface); }
.m-patch { background: var(--warn-soft); color: var(--warn); }
.m-delete { background: var(--danger-soft); color: var(--danger); }
@media (prefers-color-scheme: dark) {
  .m-post { color: oklch(0.145 0.006 150); }
}
code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.875rem;
  word-break: break-word;
}
.ep-summary { margin: 0.5rem 0 0; font-size: 0.95rem; }
.ep-meta {
  margin-top: 0.5rem;
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem 1rem;
  color: var(--muted);
  font-size: 0.85rem;
}
.pill {
  display: inline-block;
  padding: 0.1rem 0.5rem;
  border-radius: 9999px;
  background: var(--panel);
  font-size: 0.8rem;
}
`

var docsCSP = sync.OnceValue(func() string {
	sum := sha256.Sum256([]byte(docsCSS))
	hash := base64.StdEncoding.EncodeToString(sum[:])
	return "default-src 'none'; style-src 'sha256-" + hash + "'; font-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
})

type openAPIDoc struct {
	OpenAPI string `yaml:"openapi"`
	Info    struct {
		Title   string `yaml:"title"`
		Version string `yaml:"version"`
	} `yaml:"info"`
	Tags []struct {
		Name string `yaml:"name"`
	} `yaml:"tags"`
	Paths map[string]map[string]openAPIOp `yaml:"paths"`
}

type openAPIOp struct {
	Tags       []string            `yaml:"tags"`
	Summary    string              `yaml:"summary"`
	Security   []map[string][]any  `yaml:"security"`
	Responses  map[string]any      `yaml:"responses"`
	Parameters []map[string]any    `yaml:"parameters"`
}

type docsEndpoint struct {
	Method    string
	MethodCls string
	Path      string
	Summary   string
	Auth      string
	Statuses  string
}

type docsGroup struct {
	ID        string
	Name      string
	Endpoints []docsEndpoint
}

var docsTmpl = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} — Documentação da API</title>
<style>` + docsCSS + `</style>
</head>
<body>
<div class="wrap">
  <header>
    <div class="brand">
      <span class="badge-dot" aria-hidden="true">S</span>
      <div>
        <h1>{{.Title}} · OpenAPI {{.OpenAPI}}</h1>
        <p class="sub">Versão {{.Version}} · Referência estática dos endpoints</p>
      </div>
    </div>
    <a class="btn" href="/api/openapi.yaml">Baixar openapi.yaml</a>
  </header>

  <section class="card" aria-labelledby="auth-title">
    <h2 id="auth-title">Autenticação e escopos</h2>
    <p>Envie <code>Authorization: Bearer &lt;token&gt;</code>. Chaves de API de projeto usam o prefixo <code>stillon_pk_</code> nos escopos <code>read</code> (somente <code>GET</code>/<code>HEAD</code>) e <code>write</code> (leitura completa dos recursos do projeto e escrita de alvos, manutenções, heartbeats, incidentes e atualizações de status).</p>
    <p class="sub">Endpoints sensíveis de conta e gestão (<code>/me</code>, <code>/sessions</code>, <code>/members</code>, <code>/invitations</code>, <code>/api-keys</code>, <code>/audit-logs</code> e mutações em <code>/channels</code> ou <code>/status-pages</code>) exigem sessão humana JWT.</p>
  </section>

  <nav class="toc" aria-label="Grupos de endpoints">
    {{range .Groups}}<a href="#{{.ID}}">{{.Name}}</a>{{end}}
  </nav>

  <main>
    {{range .Groups}}
    <section class="group" id="{{.ID}}" aria-labelledby="h-{{.ID}}">
      <h2 class="group-title" id="h-{{.ID}}">{{.Name}}</h2>
      <ul class="ep-list">
        {{range .Endpoints}}
        <li class="ep">
          <div class="ep-head">
            <span class="method {{.MethodCls}}">{{.Method}}</span>
            <code>{{.Path}}</code>
          </div>
          {{if .Summary}}<p class="ep-summary">{{.Summary}}</p>{{end}}
          <div class="ep-meta">
            <span class="pill">{{.Auth}}</span>
            {{if .Statuses}}<span>Respostas: {{.Statuses}}</span>{{end}}
          </div>
        </li>
        {{end}}
      </ul>
    </section>
    {{end}}
  </main>
</div>
</body>
</html>
`))

var docsPageHTML = sync.OnceValue(func() []byte {
	var spec openAPIDoc
	if err := yaml.Unmarshal(api.OpenAPIYAML, &spec); err != nil {
		return []byte("<!doctype html><html lang=\"pt-BR\"><title>StillOn API</title><h1>Erro ao carregar OpenAPI</h1></html>")
	}

	groupMap := map[string]*docsGroup{}
	var order []string
	for _, t := range spec.Tags {
		if t.Name == "" {
			continue
		}
		id := slugifyDocsID(t.Name)
		groupMap[t.Name] = &docsGroup{ID: id, Name: t.Name}
		order = append(order, t.Name)
	}

	methodsOrder := []string{"get", "post", "patch", "put", "delete"}
	paths := make([]string, 0, len(spec.Paths))
	for p := range spec.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, path := range paths {
		ops := spec.Paths[path]
		for _, m := range methodsOrder {
			op, ok := ops[m]
			if !ok {
				continue
			}
			tag := "Geral"
			if len(op.Tags) > 0 && op.Tags[0] != "" {
				tag = op.Tags[0]
			}
			grp, exists := groupMap[tag]
			if !exists {
				grp = &docsGroup{ID: slugifyDocsID(tag), Name: tag}
				groupMap[tag] = grp
				order = append(order, tag)
			}
			grp.Endpoints = append(grp.Endpoints, docsEndpoint{
				Method:    strings.ToUpper(m),
				MethodCls: "m-" + m,
				Path:      path,
				Summary:   op.Summary,
				Auth:      formatSecurityLabel(op.Security),
				Statuses:  formatStatuses(op.Responses),
			})
		}
	}

	groups := make([]docsGroup, 0, len(order))
	for _, name := range order {
		if g := groupMap[name]; g != nil && len(g.Endpoints) > 0 {
			groups = append(groups, *g)
		}
	}

	var buf bytes.Buffer
	_ = docsTmpl.Execute(&buf, struct {
		Title   string
		Version string
		OpenAPI string
		Groups  []docsGroup
	}{
		Title:   spec.Info.Title,
		Version: spec.Info.Version,
		OpenAPI: spec.OpenAPI,
		Groups:  groups,
	})
	return buf.Bytes()
})

func slugifyDocsID(s string) string {
	b := strings.Builder{}
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "sec"
	}
	return b.String()
}

func formatSecurityLabel(sec []map[string][]any) string {
	if len(sec) == 0 {
		return "Pública"
	}
	hasJWT := false
	hasKey := false
	for _, item := range sec {
		if _, ok := item["BearerJWT"]; ok {
			hasJWT = true
		}
		if _, ok := item["ProjectAPIKey"]; ok {
			hasKey = true
		}
	}
	switch {
	case hasJWT && hasKey:
		return "JWT ou API Key"
	case hasKey:
		return "API Key"
	case hasJWT:
		return "Sessão JWT"
	default:
		return "Autenticada"
	}
}

func formatStatuses(resps map[string]any) string {
	if len(resps) == 0 {
		return ""
	}
	keys := make([]string, 0, len(resps))
	for k := range resps {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ", ")
}
