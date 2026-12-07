package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/observability"
	"github.com/BipoXDXD/stillon/internal/statuspage"
	"github.com/BipoXDXD/stillon/internal/webui"
)

// A status page pública (spec §10): HTML renderizado aqui, sem JavaScript,
// com o CSS inline autorizado por nonce e as fontes do próprio host
// (/fonts/). É a página que se abre quando algo quebrou; ela não pode
// depender de bundle, hidratação nem API.

//go:embed templates/status.html
var templatesFS embed.FS

var statusTemplate = template.Must(template.ParseFS(templatesFS, "templates/status.html"))

var feedbackTemplate = template.Must(template.New("feedback").Parse(
	`<!doctype html><html lang=pt-BR><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1">` +
		`<title>{{.Title}}</title><link rel=icon type=image/svg+xml href=/favicon-stillon.svg>` +
		`<style nonce="{{.Nonce}}">` +
		`:root{color-scheme:light dark;--fundo:oklch(.975 .004 135);--superficie:oklch(1 0 0);--texto:oklch(.2 .012 145);--suave:oklch(.44 .012 145);--borda:oklch(.895 .008 135);--primaria:oklch(.39 .065 156);--primaria-texto:oklch(.99 .004 145)}` +
		`@media(prefers-color-scheme:dark){:root{--fundo:oklch(.175 .007 150);--superficie:oklch(.225 .008 150);--texto:oklch(.935 .006 135);--suave:oklch(.75 .01 140);--borda:oklch(.31 .009 150);--primaria:oklch(.76 .095 156);--primaria-texto:oklch(.18 .025 156)}}` +
		`body{margin:0 auto;max-width:34rem;padding:48px 16px;font:16px/1.5 ui-sans-serif,system-ui,sans-serif;color:var(--texto);background:var(--fundo)}` +
		`.card{padding:24px;border:1px solid var(--borda);border-radius:8px;background:var(--superficie)}` +
		`h1{margin:0 0 12px;font-size:24px;line-height:1.25}p{margin:0 0 16px;color:var(--suave)}` +
		`button{min-height:44px;padding:10px 20px;border:0;border-radius:8px;font:inherit;font-weight:600;color:var(--primaria-texto);background:var(--primaria);cursor:pointer}` +
		`a{display:inline-flex;align-items:center;min-height:44px;color:var(--primaria);font-weight:600;text-decoration:underline}` +
		`button:focus-visible,a:focus-visible{outline:2px solid var(--primaria);outline-offset:2px}` +
		`</style><main class=card><h1>{{.Heading}}</h1><p>{{.Message}}</p>` +
		`{{if .ShowConfirmForm}}<form method="post"><button type="submit">Confirmar assinatura</button></form>{{end}}` +
		`{{if .BackURL}}<p><a href="{{.BackURL}}">Voltar para a status page</a></p>{{end}}</main></html>`))

// RenderizarPaginaPublica escreve em w o HTML da status page de v. O nonce
// autoriza o CSS inline e precisa ir também na CSP da resposta. Além do
// handler, usa-a o gerador do exemplo das capturas (cmd/exemplo-pagina-publica).
func RenderizarPaginaPublica(w io.Writer, v statuspage.View, nonce string) error {
	return renderizarComSlug(w, v, "", nonce)
}

func renderizarComSlug(w io.Writer, v statuspage.View, slug, nonce string) error {
	return statusTemplate.Execute(w, apresentar(v, slug, nonce))
}

const (
	// A resposta é pública e a mesma para todos: 30s no cache do navegador
	// e de qualquer proxy (spec §10.1), igual ao cache da projeção.
	cachePublico     = "public, max-age=30"
	cacheFeedPublico = "public, max-age=60"
	// O limite por IP é folgado: o visitante de uma página em incidente
	// recarrega. Com TRUSTED_PROXIES vazio atrás de um proxy reverso confiável,
	// todos os visitantes dividem um balde, e a página cai no pior momento (ver
	// a configuração de TRUSTED_PROXIES).
	publicPorMinuto    = 120
	publicBurst        = 60
	subscribeBodyBytes = 4 << 10
)

// paginaPublica é a cadeia de /p/{slug} e endpoints irmãos (.atom, summary.json,
// subscribe, confirm, unsubscribe): pública, sem sessão/CSRF e com rate limit por IP.
func paginaPublica(ctx context.Context, cfg *config.Config, clk clock.Clock, limitesIP middleware.Orcamentos, handlers *PublicPageHandlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{slug}", handlers.PageOrAtom)
	mux.HandleFunc("GET /p/{slug}/summary.json", handlers.SummaryJSON)
	limiteSubscribe := middleware.RateLimitIPCompartilhado(limitesIP,
		middleware.BaldeIP{Nome: "sp_subscribe", PorMinuto: 5, Rajada: 5}, proxiesDe(cfg), cfg.IPHashKey)
	mux.Handle("POST /p/{slug}/subscribe", limiteSubscribe(http.HandlerFunc(handlers.Subscribe)))
	mux.HandleFunc("GET /p/{slug}/confirm/{token}", handlers.ConfirmPage)
	mux.HandleFunc("POST /p/{slug}/confirm/{token}", handlers.ConfirmSubmit)
	mux.HandleFunc("GET /p/{slug}/unsubscribe/{token}", handlers.Unsubscribe)
	mux.HandleFunc("POST /p/{slug}/unsubscribe/{token}", handlers.Unsubscribe)

	var h http.Handler = mux
	h = middleware.RateLimit(ctx, clk, publicPorMinuto, publicBurst, proxiesDe(cfg))(h)
	h = middleware.SecurityHeaders(h)
	h = middleware.Recover(h)
	h = middleware.Deadline(cfg.RequestTimeout)(h)
	h = middleware.RequestID(h)
	return h
}

type statusPagePublicSvc interface {
	Public(ctx context.Context, slug string) (statuspage.View, error)
	Subscribe(ctx context.Context, slug, rawEmail string) error
	CheckConfirmToken(ctx context.Context, slug, token string) (statuspage.ConfirmState, string, error)
	ConfirmSubscription(ctx context.Context, slug, token string) (string, error)
	Unsubscribe(ctx context.Context, slug, token string) error
}

type PublicPageHandlers struct {
	svc     statusPagePublicSvc
	baseURL string
}

func NewPublicPageHandlers(svc statusPagePublicSvc, publicBaseURL string) *PublicPageHandlers {
	return &PublicPageHandlers{svc: svc, baseURL: strings.TrimSuffix(publicBaseURL, "/")}
}

// PageOrAtom atende GET /p/{slug} e GET /p/{slug}.atom (pois o ServeMux não
// aceita sufixo literal após o curinga no mesmo segmento).
func (h *PublicPageHandlers) PageOrAtom(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("slug")
	if slug, ok := strings.CutSuffix(raw, ".atom"); ok {
		h.atom(w, r, slug)
		return
	}
	h.Page(w, r)
}

func (h *PublicPageHandlers) Page(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	v, err := h.svc.Public(r.Context(), slug)
	switch {
	case errors.Is(err, statuspage.ErrNotFound):
		// Inexistente e rascunho são a mesma resposta, byte a byte.
		pagina(w, http.StatusNotFound, paginaNaoAchada)
		return
	case err != nil:
		slog.Error("status page pública", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}

	nonce, err := crypto.NewCSPNonce()
	if err != nil {
		slog.Error("nonce da status page", "erro", err)
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}
	var buf bytes.Buffer
	if err := renderizarComSlug(&buf, v, slug, nonce); err != nil {
		slog.Error("renderizar status page", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}
	entregarComForm(w, r, buf.Bytes(), nonce, v.AllowSubscriptions)
}

// entregar escreve a página renderizada: os cabeçalhos dela, com o tamanho
// do que vai no fio, e o corpo, em gzip para quem aceita. O HEAD (que a rota
// GET também atende) leva os mesmos cabeçalhos e nenhum corpo, como o painel
// em webui.servirArquivo.
func entregar(w http.ResponseWriter, r *http.Request, corpo []byte, nonce string) {
	entregarComForm(w, r, corpo, nonce, false)
}

func entregarComForm(w http.ResponseWriter, r *http.Request, corpo []byte, nonce string, allowForm bool) {
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	if allowForm {
		hd.Set("Content-Security-Policy", politicaDaPaginaComForm(nonce))
	} else {
		hd.Set("Content-Security-Policy", politicaDaPagina(nonce))
	}
	hd.Set("Cache-Control", cachePublico)
	// O pior caso passa de 10 KB em texto puro; comprimido, fica perto de
	// 2 KB (spec §10.1). Vary: o cache público guarda as duas versões.
	hd.Add("Vary", "Accept-Encoding")
	if webui.AceitaGzip(r.Header.Get("Accept-Encoding")) {
		hd.Set("Content-Encoding", "gzip")
		corpo = comprimida(corpo)
	}
	hd.Set("Content-Length", strconv.Itoa(len(corpo)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(corpo)
	}
}

func (h *PublicPageHandlers) atom(w http.ResponseWriter, r *http.Request, slug string) {
	if slug == "" {
		pagina(w, http.StatusNotFound, paginaNaoAchada)
		return
	}
	v, err := h.svc.Public(r.Context(), slug)
	switch {
	case errors.Is(err, statuspage.ErrNotFound):
		pagina(w, http.StatusNotFound, paginaNaoAchada)
		return
	case err != nil:
		slog.Error("feed atom público", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}

	payload, err := renderAtomFeed(v, h.baseURL, slug)
	if err != nil {
		slog.Error("gerar feed atom", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/atom+xml; charset=utf-8")
	hd.Set("Cache-Control", cacheFeedPublico)
	hd.Set("Cross-Origin-Resource-Policy", "cross-origin")
	hd.Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(payload) // #nosec G705 -- feed Atom serializado com encoding/xml e Content-Type application/atom+xml
	}
}

type summaryItemJSON struct {
	Name      string   `json:"name"`
	GroupName string   `json:"group_name"`
	State     string   `json:"state"`
	Uptime90  *float64 `json:"uptime_90d"`
	LatencyMS *int32   `json:"latency_ms"`
}

type summaryGroupJSON struct {
	Name  string            `json:"name"`
	Items []summaryItemJSON `json:"items"`
}

type summaryUpdateJSON struct {
	Status    string    `json:"status"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type summaryMaintenanceJSON struct {
	Title       string              `json:"title"`
	Message     string              `json:"message"`
	StartsAt    time.Time           `json:"starts_at"`
	EndsAt      time.Time           `json:"ends_at"`
	InProgress  bool                `json:"in_progress"`
	AllServices bool                `json:"all_services"`
	Services    []string            `json:"services"`
	Updates     []summaryUpdateJSON `json:"updates"`
}

type summaryActiveIncidentJSON struct {
	Name      string              `json:"name"`
	StartedAt time.Time           `json:"started_at"`
	Updates   []summaryUpdateJSON `json:"updates"`
}

type summaryIncidentJSON struct {
	Name       string              `json:"name"`
	StartedAt  time.Time           `json:"started_at"`
	ResolvedAt time.Time           `json:"resolved_at"`
	Updates    []summaryUpdateJSON `json:"updates"`
}

type summaryResponseJSON struct {
	Title           string                      `json:"title"`
	Slug            string                      `json:"slug"`
	Status          string                      `json:"status"`
	GeneratedAt     time.Time                   `json:"generated_at"`
	Groups          []summaryGroupJSON          `json:"groups"`
	Items           []summaryItemJSON           `json:"items"`
	Maintenances    []summaryMaintenanceJSON    `json:"maintenances"`
	ActiveIncidents []summaryActiveIncidentJSON `json:"active_incidents"`
	Incidents       []summaryIncidentJSON       `json:"incidents"`
}

func (h *PublicPageHandlers) SummaryJSON(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	v, err := h.svc.Public(r.Context(), slug)
	switch {
	case errors.Is(err, statuspage.ErrNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
		return
	case err != nil:
		slog.Error("summary.json público", "erro", err, "trace_id", observability.TraceID(r.Context()))
		apierr.WriteError(w, r, apierr.CodeUnavailable)
		return
	}

	out := buildSummaryJSON(v, slug)
	payload, err := json.Marshal(out)
	if err != nil {
		slog.Error("serializar summary.json", "erro", err, "trace_id", observability.TraceID(r.Context()))
		apierr.WriteError(w, r, apierr.CodeInternal)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/json; charset=utf-8")
	hd.Set("Cache-Control", cacheFeedPublico)
	hd.Set("Cross-Origin-Resource-Policy", "cross-origin")
	hd.Set("Access-Control-Allow-Origin", "*")
	hd.Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(payload)
	}
}

func buildSummaryJSON(v statuspage.View, slug string) summaryResponseJSON {
	band := faixa(v.Items)
	items := make([]summaryItemJSON, 0, len(v.Items))
	for _, it := range v.Items {
		items = append(items, toSummaryItem(it))
	}
	rawGroups := v.GroupedItems()
	groups := make([]summaryGroupJSON, 0, len(rawGroups))
	for _, g := range rawGroups {
		gi := make([]summaryItemJSON, 0, len(g.Items))
		for _, it := range g.Items {
			gi = append(gi, toSummaryItem(it))
		}
		groups = append(groups, summaryGroupJSON{Name: g.Name, Items: gi})
	}
	maints := make([]summaryMaintenanceJSON, 0, len(v.Maintenances))
	for _, mw := range v.Maintenances {
		svcs := mw.Services
		if svcs == nil {
			svcs = []string{}
		}
		maints = append(maints, summaryMaintenanceJSON{
			Title:       mw.Title,
			Message:     mw.Message,
			StartsAt:    mw.StartsAt.UTC(),
			EndsAt:      mw.EndsAt.UTC(),
			InProgress:  mw.InProgress,
			AllServices: mw.AllServices,
			Services:    svcs,
			Updates:     toSummaryUpdates(mw.Updates),
		})
	}
	actives := make([]summaryActiveIncidentJSON, 0, len(v.ActiveIncidents))
	for _, ai := range v.ActiveIncidents {
		actives = append(actives, summaryActiveIncidentJSON{
			Name:      ai.Name,
			StartedAt: ai.StartedAt.UTC(),
			Updates:   toSummaryUpdates(ai.Updates),
		})
	}
	incs := make([]summaryIncidentJSON, 0, len(v.Incidents))
	for _, inc := range v.Incidents {
		incs = append(incs, summaryIncidentJSON{
			Name:       inc.Name,
			StartedAt:  inc.StartedAt.UTC(),
			ResolvedAt: inc.ResolvedAt.UTC(),
			Updates:    toSummaryUpdates(inc.Updates),
		})
	}
	return summaryResponseJSON{
		Title:           v.Title,
		Slug:            slug,
		Status:          band.State,
		GeneratedAt:     v.GeneratedAt.UTC(),
		Groups:          groups,
		Items:           items,
		Maintenances:    maints,
		ActiveIncidents: actives,
		Incidents:       incs,
	}
}

func toSummaryItem(it statuspage.PublicItem) summaryItemJSON {
	return summaryItemJSON{
		Name:      it.Name,
		GroupName: it.GroupName,
		State:     string(it.State),
		Uptime90:  it.Uptime90,
		LatencyMS: it.LatencyMS,
	}
}

func toSummaryUpdates(ups []statuspage.PublicStatusUpdate) []summaryUpdateJSON {
	out := make([]summaryUpdateJSON, 0, len(ups))
	for _, u := range ups {
		out = append(out, summaryUpdateJSON{
			Status:    u.Status,
			Body:      u.Body,
			CreatedAt: u.CreatedAt.UTC(),
		})
	}
	return out
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr,omitempty"`
}

type atomEntry struct {
	Title     string     `xml:"title"`
	ID        string     `xml:"id"`
	Updated   string     `xml:"updated"`
	Published string     `xml:"published,omitempty"`
	Links     []atomLink `xml:"link"`
	Summary   atomText   `xml:"summary"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

func renderAtomFeed(v statuspage.View, baseURL, slug string) ([]byte, error) {
	pageURL := "/p/" + slug
	if baseURL != "" {
		pageURL = baseURL + pageURL
	}
	feedURL := pageURL + ".atom"

	type entryItem struct {
		entry atomEntry
		at    time.Time
	}
	var lista []entryItem
	entryID := func(kind, title string, t time.Time) string {
		h := sha256.Sum256([]byte(slug + "|" + kind + "|" + title + "|" + strconv.FormatInt(t.UTC().UnixNano(), 10)))
		return "urn:stillon:entry:" + hex.EncodeToString(h[:16])
	}

	for _, ai := range v.ActiveIncidents {
		upd := ai.StartedAt.UTC()
		if len(ai.Updates) > 0 && ai.Updates[0].CreatedAt.After(upd) {
			upd = ai.Updates[0].CreatedAt.UTC()
		}
		var sb strings.Builder
		sb.WriteString("Incidente em andamento desde " + ai.StartedAt.UTC().Format("02/01/2006 15:04") + " UTC.")
		for _, u := range ai.Updates {
			sb.WriteString("\n" + rotuloDoUpdate(u.Status) + " (" + u.CreatedAt.UTC().Format("02/01/2006 15:04") + " UTC): " + u.Body)
		}
		lista = append(lista, entryItem{
			at: upd,
			entry: atomEntry{
				Title:     "[Em andamento] " + ai.Name,
				ID:        entryID("active", ai.Name, ai.StartedAt),
				Updated:   upd.Format(time.RFC3339),
				Published: ai.StartedAt.UTC().Format(time.RFC3339),
				Links:     []atomLink{{Href: pageURL, Rel: "alternate"}},
				Summary:   atomText{Type: "text", Body: sb.String()},
			},
		})
	}
	for _, inc := range v.Incidents {
		upd := inc.ResolvedAt.UTC()
		if len(inc.Updates) > 0 && inc.Updates[0].CreatedAt.After(upd) {
			upd = inc.Updates[0].CreatedAt.UTC()
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Incidente de %s a %s UTC (%s).",
			inc.StartedAt.UTC().Format("02/01/2006 15:04"), inc.ResolvedAt.UTC().Format("02/01 15:04"), duracao(inc.Duration())))
		for _, u := range inc.Updates {
			sb.WriteString("\n" + rotuloDoUpdate(u.Status) + " (" + u.CreatedAt.UTC().Format("02/01/2006 15:04") + " UTC): " + u.Body)
		}
		lista = append(lista, entryItem{
			at: upd,
			entry: atomEntry{
				Title:     "[Resolvido] " + inc.Name,
				ID:        entryID("resolved", inc.Name, inc.StartedAt),
				Updated:   upd.Format(time.RFC3339),
				Published: inc.StartedAt.UTC().Format(time.RFC3339),
				Links:     []atomLink{{Href: pageURL, Rel: "alternate"}},
				Summary:   atomText{Type: "text", Body: sb.String()},
			},
		})
	}
	for _, mw := range v.Maintenances {
		upd := mw.StartsAt.UTC()
		if len(mw.Updates) > 0 && mw.Updates[0].CreatedAt.After(upd) {
			upd = mw.Updates[0].CreatedAt.UTC()
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Janela: %s a %s UTC.", mw.StartsAt.UTC().Format("02/01/2006 15:04"), mw.EndsAt.UTC().Format("02/01 15:04")))
		if mw.Message != "" {
			sb.WriteString("\n" + mw.Message)
		}
		for _, u := range mw.Updates {
			sb.WriteString("\n" + rotuloDoUpdate(u.Status) + " (" + u.CreatedAt.UTC().Format("02/01/2006 15:04") + " UTC): " + u.Body)
		}
		lista = append(lista, entryItem{
			at: upd,
			entry: atomEntry{
				Title:     "[Manutenção] " + mw.Title,
				ID:        entryID("maintenance", mw.Title, mw.StartsAt),
				Updated:   upd.Format(time.RFC3339),
				Published: mw.StartsAt.UTC().Format(time.RFC3339),
				Links:     []atomLink{{Href: pageURL, Rel: "alternate"}},
				Summary:   atomText{Type: "text", Body: sb.String()},
			},
		})
	}

	slices.SortFunc(lista, func(a, b entryItem) int { return b.at.Compare(a.at) })
	const maxFeedEntries = 50
	if len(lista) > maxFeedEntries {
		lista = lista[:maxFeedEntries]
	}
	feedUpdated := v.GeneratedAt.UTC()
	if len(lista) > 0 && lista[0].at.After(feedUpdated) {
		feedUpdated = lista[0].at
	}
	entries := make([]atomEntry, len(lista))
	for i, it := range lista {
		entries[i] = it.entry
	}
	feed := atomFeed{
		Title:   v.Title,
		ID:      feedURL,
		Updated: feedUpdated.Format(time.RFC3339),
		Links:   []atomLink{{Href: pageURL, Rel: "alternate"}, {Href: feedURL, Rel: "self"}},
		Entries: entries,
	}
	raw, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), raw...), nil
}

func (h *PublicPageHandlers) Subscribe(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	r.Body = http.MaxBytesReader(w, r.Body, subscribeBodyBytes)
	if err := r.ParseForm(); err != nil {
		h.renderFeedback(w, statusCorpoRecusado(err), "Pedido inválido", "Não foi possível ler o formulário.", "/p/"+slug, false)
		return
	}
	email := r.PostFormValue("email")
	err := h.svc.Subscribe(r.Context(), slug, email)
	switch {
	case err == nil:
		h.renderFeedback(w, http.StatusOK, "Verifique sua caixa de entrada",
			"Se o endereço puder receber mensagens, enviamos um link para confirmar sua assinatura.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrNotFound):
		pagina(w, http.StatusNotFound, paginaNaoAchada)
	case errors.Is(err, statuspage.ErrInvalidEmail):
		h.renderFeedback(w, http.StatusBadRequest, "E-mail inválido",
			"Informe um endereço de e-mail válido para continuar.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrDailySubscribeLimit):
		h.renderFeedback(w, http.StatusTooManyRequests, "Limite diário atingido",
			"Esta página atingiu o limite diário de solicitações. Tente novamente amanhã.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrEmailUnavailable), errors.Is(err, statuspage.ErrDeliveryFailed):
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
	default:
		slog.Error("assinar status page", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, statusErroVerificacao(r.Context()), paginaIndisponivel)
	}
}

func (h *PublicPageHandlers) ConfirmPage(w http.ResponseWriter, r *http.Request) {
	slug, token := r.PathValue("slug"), r.PathValue("token")
	estado, title, err := h.svc.CheckConfirmToken(r.Context(), slug, token)
	if err != nil {
		slog.Error("consultar confirmação de assinatura", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, statusErroVerificacao(r.Context()), paginaIndisponivel)
		return
	}
	switch estado {
	case statuspage.ConfirmPending:
		h.renderFeedback(w, http.StatusOK, "Confirmar assinatura",
			"Confirme que deseja receber atualizações de status de "+title+" por e-mail.", "/p/"+slug, true)
	case statuspage.ConfirmDone:
		h.renderFeedback(w, http.StatusOK, "Assinatura confirmada",
			"Você já está inscrito para receber atualizações de "+title+".", "/p/"+slug, false)
	default:
		h.renderFeedback(w, http.StatusNotFound, "Link inválido ou expirado",
			"Solicite uma nova assinatura diretamente na status page.", "/p/"+slug, false)
	}
}

func (h *PublicPageHandlers) ConfirmSubmit(w http.ResponseWriter, r *http.Request) {
	if _, err := io.Copy(io.Discard, io.LimitReader(r.Body, verifyBodyBytes)); err != nil {
		pagina(w, statusCorpoRecusado(err), paginaIndisponivel)
		return
	}
	slug, token := r.PathValue("slug"), r.PathValue("token")
	title, err := h.svc.ConfirmSubscription(r.Context(), slug, token)
	switch {
	case err == nil:
		h.renderFeedback(w, http.StatusOK, "Assinatura confirmada",
			"Você passará a receber atualizações de "+title+" por e-mail.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrSubscriberLimitReached):
		h.renderFeedback(w, http.StatusConflict, "Limite de assinantes atingido",
			"Esta status page atingiu o limite de assinantes ativos no momento.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrInvalidSubscriberToken):
		h.renderFeedback(w, http.StatusNotFound, "Link inválido ou expirado",
			"Solicite uma nova assinatura diretamente na status page.", "/p/"+slug, false)
	default:
		slog.Error("confirmar assinatura", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, statusErroVerificacao(r.Context()), paginaIndisponivel)
	}
}

func (h *PublicPageHandlers) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if _, err := io.Copy(io.Discard, io.LimitReader(r.Body, verifyBodyBytes)); err != nil {
			pagina(w, statusCorpoRecusado(err), paginaIndisponivel)
			return
		}
	}
	slug, token := r.PathValue("slug"), r.PathValue("token")
	err := h.svc.Unsubscribe(r.Context(), slug, token)
	switch {
	case err == nil:
		h.renderFeedback(w, http.StatusOK, "Assinatura cancelada",
			"Você não receberá mais notificações desta status page.", "/p/"+slug, false)
	case errors.Is(err, statuspage.ErrInvalidSubscriberToken):
		h.renderFeedback(w, http.StatusNotFound, "Link inválido ou assinatura já cancelada",
			"Se ainda receber e-mails, tente novamente pelo link da mensagem mais recente.", "/p/"+slug, false)
	default:
		slog.Error("cancelar assinatura", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, statusErroVerificacao(r.Context()), paginaIndisponivel)
	}
}

func (h *PublicPageHandlers) renderFeedback(w http.ResponseWriter, status int, heading, message, backURL string, showConfirmForm bool) {
	nonce, err := crypto.NewCSPNonce()
	if err != nil {
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}
	var buf bytes.Buffer
	err = feedbackTemplate.Execute(&buf, struct {
		Nonce, Title, Heading, Message, BackURL string
		ShowConfirmForm                         bool
	}{
		Nonce: nonce, Title: "StillOn — " + heading, Heading: heading, Message: message,
		BackURL: backURL, ShowConfirmForm: showConfirmForm,
	})
	if err != nil {
		pagina(w, http.StatusInternalServerError, paginaIndisponivel)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", politicaDaPaginaComForm(nonce))
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// comprimida devolve o corpo em gzip. O nonce muda a cada resposta, então
// não há o que guardar: comprime a cada vez, no nível rápido.
func comprimida(b []byte) []byte {
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed) // nível válido: não falha
	_, _ = zw.Write(b)                                 // bytes.Buffer não falha
	_ = zw.Close()
	return out.Bytes()
}

// politicaDaPagina é a CSP da página pública: o <style> com o nonce desta
// resposta e as fontes (/fonts/) e o favicon (/favicon-stillon.svg) do
// próprio host. Nada de script nem conexão.
func politicaDaPagina(nonce string) string {
	return "default-src 'none'; style-src 'nonce-" + nonce + "'; font-src 'self'; " +
		"img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
}

func politicaDaPaginaComForm(nonce string) string {
	return "default-src 'none'; style-src 'nonce-" + nonce + "'; font-src 'self'; " +
		"img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}

// As páginas de erro são texto fixo e saem com a CSP de /verify/ (sem
// estilo) e o no-store de SecurityHeaders: uma página recém-publicada não
// pode ficar presa num 404 em cache.
const (
	paginaNaoAchada = `<!doctype html><html lang="pt-BR"><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width"><title>Página não encontrada</title>` +
		`<h1>Página não encontrada</h1><p>Confira o endereço com quem o enviou.</p></html>`
	paginaIndisponivel = `<!doctype html><html lang="pt-BR"><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width"><title>Indisponível</title>` +
		`<h1>Status indisponível</h1><p>Tente de novo em instantes.</p></html>`
)

// O modelo de apresentação: só strings prontas. O template não formata,
// não decide e não tem acesso a nada além disto.
type paginaModelo struct {
	Nonce, Slug, Title, Generated string
	AllowSubscriptions, HasItems  bool
	Band                          bandModelo
	Groups                        []grupoModelo
	Maintenances                  []manutencaoModelo
	ActiveIncidents               []incidenteAtivoModelo
	Incidents                     []incidenteModelo
}

type grupoModelo struct {
	Title string
	Items []itemModelo
}

type updateModelo struct {
	Status, Body, At string
}

type manutencaoModelo struct {
	Title, Message, Window, Scope, StateClass, StateLabel string
	Updates                                               []updateModelo
}

type incidenteAtivoModelo struct {
	Name, Started string
	Updates       []updateModelo
}

type incidenteModelo struct {
	Summary string
	Updates []updateModelo
}

// bandModelo é a faixa de estado do topo (spec do redesign, Telas 6): a
// frase, o detalhe com os nomes por estado e a classe da cor (o estado).
type bandModelo struct{ State, Text, Detail string }

type itemModelo struct {
	Name, State, Label, Uptime, Latency string
	// Bar é a classe da maioria dos dias, na <ol>; Days tem a classe só dos
	// dias diferentes dela, e "" nos outros. Um dia sem atributo custa 4
	// bytes, e com atributo, 14: codificar pela maioria mantém o texto puro
	// abaixo do teto de 16 KB e o comprimido bem abaixo dos 10 KB (spec
	// §10.1). "" em Bar é verde.
	Bar  string
	Days [statuspage.Days]string
}

func apresentar(v statuspage.View, slug, nonce string) paginaModelo {
	m := paginaModelo{
		Nonce:              nonce,
		Slug:               slug,
		Title:              v.Title,
		AllowSubscriptions: v.AllowSubscriptions,
		HasItems:           len(v.Items) > 0,
		Band:               faixa(v.Items),
		Generated:          v.GeneratedAt.UTC().Format("02/01/2006 15:04"),
		Maintenances:       make([]manutencaoModelo, 0, len(v.Maintenances)),
		ActiveIncidents:    make([]incidenteAtivoModelo, 0, len(v.ActiveIncidents)),
		Incidents:          make([]incidenteModelo, 0, len(v.Incidents)),
	}
	grupos := v.GroupedItems()
	mostrarTitulos := len(grupos) > 1 || (len(grupos) == 1 && grupos[0].Name != "")
	m.Groups = make([]grupoModelo, 0, len(grupos))
	for _, g := range grupos {
		titulo := ""
		if mostrarTitulos {
			titulo = g.Name
			if titulo == "" {
				titulo = "Outros"
			}
		}
		gm := grupoModelo{Title: titulo, Items: make([]itemModelo, 0, len(g.Items))}
		for _, it := range g.Items {
			im := itemModelo{Name: it.Name, State: string(it.State), Label: rotulo(it.State), Uptime: "Sem dados nos últimos 90 dias"}
			if it.Uptime90 != nil {
				im.Uptime = porcento(*it.Uptime90) + " no ar em 90 dias"
			}
			if it.LatencyMS != nil {
				im.Latency = fmt.Sprintf("latência típica %d ms", *it.LatencyMS)
			}
			im.Bar, im.Days = barra(it.Days)
			gm.Items = append(gm.Items, im)
		}
		m.Groups = append(m.Groups, gm)
	}
	for _, mw := range v.Maintenances {
		sc, sl := "sched", "Agendada"
		if mw.InProgress {
			sc, sl = "prog", "Em andamento"
		}
		escopo := "Todos os serviços"
		if !mw.AllServices {
			escopo = "Serviços afetados: " + strings.Join(mw.Services, ", ")
		}
		m.Maintenances = append(m.Maintenances, manutencaoModelo{
			Title:      mw.Title,
			Message:    mw.Message,
			Window:     fmt.Sprintf("%s a %s (UTC)", mw.StartsAt.Format("02/01/2006 15:04"), mw.EndsAt.Format("02/01 15:04")),
			Scope:      escopo,
			StateClass: sc,
			StateLabel: sl,
			Updates:    apresentarUpdates(mw.Updates),
		})
	}
	for _, ai := range v.ActiveIncidents {
		m.ActiveIncidents = append(m.ActiveIncidents, incidenteAtivoModelo{
			Name:    ai.Name,
			Started: ai.StartedAt.Format("02/01/2006 15:04"),
			Updates: apresentarUpdates(ai.Updates),
		})
	}
	for _, x := range v.Incidents {
		m.Incidents = append(m.Incidents, incidenteModelo{
			Summary: fmt.Sprintf("%s: %s a %s (%s)", x.Name,
				x.StartedAt.Format("02/01/2006 15:04"), x.ResolvedAt.Format("02/01 15:04"), duracao(x.Duration())),
			Updates: apresentarUpdates(x.Updates),
		})
	}
	return m
}

func apresentarUpdates(ups []statuspage.PublicStatusUpdate) []updateModelo {
	out := make([]updateModelo, 0, len(ups))
	for _, u := range ups {
		out = append(out, updateModelo{
			Status: rotuloDoUpdate(u.Status),
			Body:   u.Body,
			At:     u.CreatedAt.Format("02/01/2006 15:04"),
		})
	}
	return out
}

func rotuloDoUpdate(s string) string {
	switch s {
	case "investigating":
		return "Investigando"
	case "identified":
		return "Identificado"
	case "monitoring":
		return "Monitorando"
	case "resolved":
		return "Resolvido"
	case "scheduled":
		return "Agendada"
	case "in_progress":
		return "Em andamento"
	case "completed":
		return "Concluída"
	default:
		return s
	}
}

// gravidade é a ordem da faixa: o primeiro estado presente dá a frase.
var gravidade = []statuspage.State{statuspage.StateDown, statuspage.StateDegraded, statuspage.StateUnknown}

// faixa diz o estado da página numa frase, pelo pior estado presente, e
// lista os nomes por estado, do pior ao melhor, na ordem da página. Os casos
// ficam em testdata/faixa.json, que a prévia do painel também lê.
func faixa(items []statuspage.PublicItem) bandModelo {
	if len(items) == 0 {
		return bandModelo{State: string(statuspage.StateUnknown), Text: "Nenhum serviço nesta página."}
	}
	nomes := map[statuspage.State][]string{}
	for _, it := range items {
		nomes[it.State] = append(nomes[it.State], it.Name)
	}
	b := bandModelo{State: string(statuspage.StateUp), Text: "Todos os sistemas funcionando."}
	var partes []string
	for _, s := range gravidade {
		n := nomes[s]
		if len(n) == 0 {
			continue
		}
		if len(partes) == 0 {
			b.State, b.Text = string(s), fraseDaFaixa(s, len(n))
		}
		partes = append(partes, rotulo(s)+": "+strings.Join(n, ", ")+".")
	}
	b.Detail = strings.Join(partes, " ")
	return b
}

func fraseDaFaixa(s statuspage.State, n int) string {
	servicos := "1 serviço"
	if n != 1 {
		servicos = fmt.Sprintf("%d serviços", n)
	}
	switch s {
	case statuspage.StateDown:
		return servicos + " fora do ar."
	case statuspage.StateDegraded:
		return "Instabilidade em " + servicos + "."
	}
	return "Sem dados recentes de " + servicos + "."
}

func rotulo(s statuspage.State) string {
	switch s {
	case statuspage.StateUp:
		return "No ar"
	case statuspage.StateDegraded:
		return "Lento"
	case statuspage.StateDown:
		return "Fora do ar"
	}
	return "Sem dados"
}

// classeDia: no ar (sem classe, altura cheia) a partir de 99,9%, instável
// ("d", dois terços da altura) a partir de 99%, fora do ar ("f", um terço)
// abaixo, e sem dados ("n") sem check: um traço baixo no celular, onde o dia
// é estreito demais para um contorno, e só o contorno na tela larga. Com
// checks de minuto em minuto, 99,9% de um dia é 1,4 check: uma sonda perdida
// não pinta o dia.
func classeDia(u *float64) string {
	switch {
	case u == nil:
		return "n"
	case *u >= 0.999:
		return ""
	case *u >= 0.99:
		return "d"
	}
	return "f"
}

// barra codifica os dias pela classe mais comum (ver itemModelo). Com a
// maioria verde, a <ol> fica sem classe e os verdes, sem atributo; com
// outra maioria, um dia verde precisa de "g" explícito.
func barra(dias [statuspage.Days]statuspage.Day) (string, [statuspage.Days]string) {
	var classes [statuspage.Days]string
	conta := map[string]int{}
	for i, d := range dias {
		classes[i] = classeDia(d.Uptime)
		conta[classes[i]]++
	}
	maioria := ""
	for _, c := range []string{"n", "d", "f"} { // empate: verde fica
		if conta[c] > conta[maioria] {
			maioria = c
		}
	}
	var out [statuspage.Days]string
	for i, c := range classes {
		switch {
		case c == maioria:
		case c == "":
			out[i] = "g"
		default:
			out[i] = c
		}
	}
	return maioria, out
}

// porcento trunca em duas casas: 99,999% não pode virar "100,00%" num dia
// com falha.
func porcento(u float64) string {
	v := math.Floor(u*10000) / 100
	return strings.Replace(fmt.Sprintf("%.2f%%", v), ".", ",", 1)
}

func duracao(d time.Duration) string {
	d = d.Round(time.Minute)
	switch {
	case d < time.Minute:
		return "menos de 1 min"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
}
