package httpapi

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/observability"
	"github.com/BipoXDXD/stillon/internal/statuspage"
)

const (
	badgeCachePublico = "public, max-age=60"
	badgeCSP          = "default-src 'none'; sandbox"
	badgeCorEsquerda  = "#1c211e"
	badgeCorNoAr      = "#246348"
	badgeCorDegradado = "#9e6712"
	badgeCorFora      = "#b83b29"
	badgeCorSemDados  = "#57605a"
)

// badgePublico é a cadeia de /badge/{slug}.svg, irmã de /p/{slug}: pública,
// sem sessão/CSRF e com rate limit por IP.
func badgePublico(ctx context.Context, cfg *config.Config, clk clock.Clock, badge http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /badge/{slug}", badge)

	var h http.Handler = mux
	h = middleware.RateLimit(ctx, clk, publicPorMinuto, publicBurst, proxiesDe(cfg))(h)
	h = middleware.SecurityHeaders(h)
	h = middleware.Recover(h)
	h = middleware.Deadline(cfg.RequestTimeout)(h)
	h = middleware.RequestID(h)
	return h
}

type statusPagePublica interface {
	Public(ctx context.Context, slug string) (statuspage.View, error)
}

type BadgeHandlers struct {
	svc statusPagePublica
}

// Badge serve GET /badge/{slug}.svg com ?metric=status (padrão) ou ?metric=uptime.
func (h *BadgeHandlers) Badge(w http.ResponseWriter, r *http.Request) {
	slug, ok := strings.CutSuffix(r.PathValue("slug"), ".svg")
	if !ok || slug == "" {
		pagina(w, http.StatusNotFound, paginaNaoAchada)
		return
	}

	v, err := h.svc.Public(r.Context(), slug)
	switch {
	case errors.Is(err, statuspage.ErrNotFound):
		pagina(w, http.StatusNotFound, paginaNaoAchada)
		return
	case err != nil:
		slog.Error("badge público", "erro", err, "trace_id", observability.TraceID(r.Context()))
		pagina(w, http.StatusServiceUnavailable, paginaIndisponivel)
		return
	}

	label, value, color := badgeMetric(v, r.URL.Query().Get("metric"))
	svg := renderBadgeSVG(label, value, color)

	hd := w.Header()
	hd.Set("Content-Type", "image/svg+xml; charset=utf-8")
	hd.Set("Cache-Control", badgeCachePublico)
	hd.Set("Content-Security-Policy", badgeCSP)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cross-Origin-Resource-Policy", "cross-origin")
	hd.Set("Content-Length", strconv.Itoa(len(svg)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(svg))
	}
}

func badgeMetric(v statuspage.View, metric string) (label, value, color string) {
	if strings.TrimSpace(metric) == "uptime" {
		label = "Uptime 90d"
		var sum float64
		var count int
		for _, it := range v.Items {
			if it.Uptime90 != nil {
				sum += *it.Uptime90
				count++
			}
		}
		if count == 0 {
			return label, "Sem dados", badgeCorSemDados
		}
		avg := sum / float64(count)
		value = porcento(avg)
		switch {
		case avg >= 0.999:
			color = badgeCorNoAr
		case avg >= 0.99:
			color = badgeCorDegradado
		default:
			color = badgeCorFora
		}
		return label, value, color
	}

	label = "StillOn"
	if len(v.Items) == 0 {
		return label, "Sem dados", badgeCorSemDados
	}
	present := make(map[statuspage.State]bool, 4)
	for _, it := range v.Items {
		present[it.State] = true
	}
	for _, s := range gravidade {
		if !present[s] {
			continue
		}
		switch s {
		case statuspage.StateDown:
			return label, "Fora do ar", badgeCorFora
		case statuspage.StateDegraded:
			return label, "Degradado", badgeCorDegradado
		case statuspage.StateUnknown:
			return label, "Sem dados", badgeCorSemDados
		}
	}
	return label, "No ar", badgeCorNoAr
}

func badgeSegmentWidth(text string) int {
	w := utf8.RuneCountInString(text)*7 + 16
	if w < 44 {
		return 44
	}
	return w
}

func renderBadgeSVG(label, value, statusColor string) string {
	lw := badgeSegmentWidth(label)
	rw := badgeSegmentWidth(value)
	total := lw + rw

	escLabel := html.EscapeString(label)
	escValue := html.EscapeString(value)
	aria := html.EscapeString(label + ": " + value)
	escColor := html.EscapeString(statusColor)

	lx := lw / 2
	rx := lw + rw/2

	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" viewBox="0 0 %d 20" role="img" aria-label="%s">`+
			`<title>%s</title>`+
			`<clipPath id="r"><rect width="%d" height="20" rx="4" fill="#fff"/></clipPath>`+
			`<g clip-path="url(#r)">`+
			`<rect width="%d" height="20" fill="%s"/>`+
			`<rect x="%d" width="%d" height="20" fill="%s"/>`+
			`</g>`+
			`<g fill="#ffffff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">`+
			`<text x="%d" y="14">%s</text>`+
			`<text x="%d" y="14" font-weight="600">%s</text>`+
			`</g>`+
			`</svg>`,
		total, total, aria, aria,
		total,
		lw, badgeCorEsquerda,
		lw, rw, escColor,
		lx, escLabel,
		rx, escValue,
	)
}
