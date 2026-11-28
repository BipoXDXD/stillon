package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/discordapi"
	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/observability"
)

const (
	// caminhoDoCallbackDiscord é a rota de retorno do OAuth e o Path do
	// cookie de ponte: o cookie só acompanha o callback.
	caminhoDoCallbackDiscord = "/api/v1/oauth/discord/callback"
	// cookieDePonteDiscord leva o verifier do PKCE do início ao callback.
	cookieDePonteDiscord = "stillon_discord_oauth"
	// validadeDoCookieDePonte é a validade da tentativa (5 min).
	validadeDoCookieDePonte = 300
	// retornoDoCallbackDiscord é fixo e sem query: o painel lê o desfecho em
	// GET /api/v1/me/discord, e nada do code, do state ou do erro vai para
	// a URL, o histórico ou o Referer.
	retornoDoCallbackDiscord = "/settings"
)

// DiscordRedirectURL é o redirect_uri do OAuth, derivado só de
// PUBLIC_BASE_URL: nunca do Host do pedido, que o cliente escolhe.
func DiscordRedirectURL(publicBaseURL string) string {
	return strings.TrimRight(publicBaseURL, "/") + caminhoDoCallbackDiscord
}

// DiscordHandlers serve a vinculação com o Discord: o estado, o início do
// OAuth, o callback, a reconferência e o desvínculo. Nenhuma rota lê o
// corpo: a conta é sempre a do token.
type DiscordHandlers struct {
	svc          *discordlink.LinkService
	proxies      middleware.Proxies
	secureCookie bool
}

func NewDiscordHandlers(svc *discordlink.LinkService, proxies middleware.Proxies, secureCookie bool) *DiscordHandlers {
	return &DiscordHandlers{svc: svc, proxies: proxies, secureCookie: secureCookie}
}

// discordStatusResponse é o estado para o painel. Todas as chaves saem
// sempre, com "" e null no lugar do ausente.
type discordStatusResponse struct {
	Enabled     bool       `json:"enabled"`
	State       string     `json:"state"`
	DisplayName string     `json:"display_name"`
	LastResult  string     `json:"last_result"`
	ConfirmedAt *time.Time `json:"confirmed_at"`
	RetryAt     *time.Time `json:"retry_at"`
	InviteURL   string     `json:"invite_url"`
}

// discordStartResponse é o início do OAuth. O verifier sai só no cookie.
type discordStartResponse struct {
	AuthorizationURL string    `json:"authorization_url"`
	ExpiresAt        time.Time `json:"expires_at"`
}

func toDiscordStatusResponse(st discordlink.Status) discordStatusResponse {
	return discordStatusResponse{
		Enabled: st.Enabled, State: string(st.State), DisplayName: st.DisplayName,
		LastResult: string(st.LastResult), ConfirmedAt: emUTC(st.ConfirmedAt), RetryAt: emUTC(st.RetryAt),
		InviteURL: st.InviteURL,
	}
}

func emUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// principal é a conta e a família do token, com os metadados do pedido.
func (h *DiscordHandlers) principal(w http.ResponseWriter, r *http.Request) (discordlink.Principal, bool) {
	userID, okU := middleware.UserID(r.Context())
	familyID, okF := middleware.FamilyID(r.Context())
	if !okU || !okF {
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
		return discordlink.Principal{}, false
	}
	return discordlink.Principal{UserID: userID, FamilyID: familyID, Meta: h.meta(r)}, true
}

func (h *DiscordHandlers) meta(r *http.Request) auth.Meta {
	return auth.Meta{IP: middleware.ClientIP(r, h.proxies), UserAgent: r.UserAgent()}
}

// Get é GET /api/v1/me/discord.
func (h *DiscordHandlers) Get(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	st, err := h.svc.Get(r.Context(), p)
	if err != nil {
		h.erro(w, r, "ler o vínculo Discord", err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toDiscordStatusResponse(st))
}

// Authorize é POST /api/v1/me/discord/authorize: abre a tentativa e devolve a
// URL de autorização, com o verifier no cookie de ponte.
func (h *DiscordHandlers) Authorize(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	start, err := h.svc.Begin(r.Context(), p)
	if err != nil {
		h.erro(w, r, "iniciar o vínculo Discord", err)
		return
	}
	h.gravarCookieDePonte(w, start.Verifier, validadeDoCookieDePonte)
	apierr.WriteJSON(w, http.StatusOK, discordStartResponse{
		AuthorizationURL: start.AuthorizationURL, ExpiresAt: start.ExpiresAt.UTC(),
	})
}

// Callback é GET /api/v1/oauth/discord/callback, aberto pelo navegador na volta
// do Discord. A credencial é a prova dupla: o state da query e o verifier do
// cookie. Qualquer desfecho apaga o cookie e volta para /settings sem query;
// o painel lê o resultado em GET /me/discord (o callback não tem sessão, e
// nunca presume o vínculo). Nada da query nem do cookie vai para o log.
func (h *DiscordHandlers) Callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c := discordlink.Callback{
		State: q.Get("state"), Code: q.Get("code"), ProviderError: q.Get("error"), Meta: h.meta(r),
	}
	if ck, err := r.Cookie(cookieDePonteDiscord); err == nil {
		c.Verifier = ck.Value
	}
	if err := h.svc.Complete(r.Context(), c); err != nil {
		registrarFalhaDoCallback(r, err)
	}
	h.gravarCookieDePonte(w, "", -1)
	http.Redirect(w, r, retornoDoCallbackDiscord, http.StatusSeeOther)
}

// registrarFalhaDoCallback loga só o motivo, de vocabulário fechado. O erro do
// Discord é a categoria (discordapi.Failure); os do serviço são sentinelas. O
// resto é falha interna (banco), logada inteira: nenhum deles carrega a query
// nem o cookie.
func registrarFalhaDoCallback(r *http.Request, err error) {
	traceID := observability.TraceID(r.Context())
	var falha *discordapi.Failure
	switch {
	case errors.Is(err, discordlink.ErrUnavailable):
	case errors.Is(err, discordlink.ErrInvalidAttempt):
		slog.Info("callback do Discord recusado", "motivo", "tentativa_invalida", "trace_id", traceID)
	case errors.Is(err, discordlink.ErrSessionGone):
		slog.Info("callback do Discord recusado", "motivo", "sessao_encerrada", "trace_id", traceID)
	case errors.Is(err, discordlink.ErrIdentityInUse):
		slog.Info("callback do Discord recusado", "motivo", "identidade_em_uso", "trace_id", traceID)
	case errors.As(err, &falha):
		slog.Warn("callback do Discord: a troca do code falhou", "falha", string(falha.Kind), "trace_id", traceID)
	default:
		slog.Error("callback do Discord", "erro", err, "trace_id", traceID)
	}
}

// Check é POST /api/v1/me/discord/check: reconfere a participação.
func (h *DiscordHandlers) Check(w http.ResponseWriter, r *http.Request) {
	h.mutacao(w, r, "reconferir o vínculo Discord", h.svc.Check)
}

// Unlink é DELETE /api/v1/me/discord: pede a remoção do vínculo e do cargo.
func (h *DiscordHandlers) Unlink(w http.ResponseWriter, r *http.Request) {
	h.mutacao(w, r, "desvincular o Discord", h.svc.Unlink)
}

// mutacao roda Check ou Unlink para o principal do token e devolve o estado.
func (h *DiscordHandlers) mutacao(w http.ResponseWriter, r *http.Request, op string,
	fn func(context.Context, discordlink.Principal) (discordlink.Status, error)) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	st, err := fn(r.Context(), p)
	if err != nil {
		h.erro(w, r, op, err)
		return
	}
	codigo := http.StatusOK
	if st.Pending() {
		// Há trabalho do worker agendado: aceito, sem anunciar efeito externo.
		codigo = http.StatusAccepted
	}
	apierr.WriteJSON(w, codigo, toDiscordStatusResponse(st))
}

// erro traduz os erros do serviço; o resto é erro interno.
func (h *DiscordHandlers) erro(w http.ResponseWriter, r *http.Request, op string, err error) {
	switch {
	case errors.Is(err, discordlink.ErrUnavailable):
		apierr.WriteError(w, r, apierr.CodeUnavailable)
	case errors.Is(err, discordlink.ErrAlreadyLinked):
		apierr.WriteError(w, r, apierr.CodeDiscordAlreadyLinked)
	case errors.Is(err, discordlink.ErrSessionGone):
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
	default:
		erroInterno(w, r, op, err)
	}
}

// gravarCookieDePonte grava (maxAge > 0) ou apaga (maxAge < 0, Max-Age=0) o
// cookie do verifier, sempre com os mesmos atributos.
func (h *DiscordHandlers) gravarCookieDePonte(w http.ResponseWriter, valor string, maxAge int) {
	// #nosec G124 -- falso positivo: Secure é derivado de PUBLIC_BASE_URL (secureCookie, routes.go) para permitir desenvolvimento local sem TLS; em produção a URL é https e o cookie sai Secure, com HttpOnly e SameSite=Lax fixos.
	http.SetCookie(w, &http.Cookie{
		Name:  cookieDePonteDiscord,
		Value: valor,
		// Lax, e não Strict: o callback é uma navegação de topo vinda do
		// Discord, e o Strict não mandaria o cookie.
		Path:     caminhoDoCallbackDiscord,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.secureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}
