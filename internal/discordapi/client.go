package discordapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/BipoXDXD/stillon/internal/crypto"
)

const (
	// prazoPorChamada vale para cada requisição HTTP, não para a operação.
	prazoPorChamada = 5 * time.Second
	limiteDoCorpo   = 64 << 10
	tetoRetryAfter  = 24 * time.Hour
	maxNomeExibicao = 100
	// userAgent segue o formato que o Discord exige dos bots.
	userAgent = "DiscordBot (https://github.com/BipoXDXD/stillon, 1)"

	codigoUnknownGuild  = 10004
	codigoUnknownMember = 10007
	codigoUnknownRole   = 10011
)

// snowflake é o formato canônico de um ID do Discord, o mesmo dos CHECKs de
// discord_links.
var snowflake = regexp.MustCompile(`^[1-9][0-9]{16,19}$`)

// HTTPClient é o cliente real. Não segue redirects: um 307 reenviaria o
// token do bot ou o client secret a outro endereço.
type HTTPClient struct {
	clientID     string
	clientSecret crypto.Secret
	botToken     crypto.Secret
	origem       string
	hc           *http.Client
}

// NewClient fala com a origem fixa do binário (https://discord.com no build
// comum).
func NewClient(clientID string, clientSecret, botToken crypto.Secret) *HTTPClient {
	origem := origemDiscord()
	return newClient(clientID, clientSecret, botToken, origem, clienteHTTP(origem))
}

// newClient copia hc, desliga os redirects e limita o prazo a 5 s por
// chamada (um prazo menor, dos testes, é mantido).
func newClient(clientID string, clientSecret, botToken crypto.Secret, origem string, hc *http.Client) *HTTPClient {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.Timeout <= 0 || c.Timeout > prazoPorChamada {
		c.Timeout = prazoPorChamada
	}
	return &HTTPClient{
		clientID:     clientID,
		clientSecret: clientSecret,
		botToken:     botToken,
		origem:       strings.TrimRight(origem, "/"),
		hc:           &c,
	}
}

func falha(k FailureKind) *Failure { return &Failure{Kind: k} }

// IdentityFromCode troca o code (com o verifier do PKCE) por um token de
// acesso, lê /users/@me e descarta o token.
func (c *HTTPClient) IdentityFromCode(ctx context.Context, code, verifier, redirectURL string) (Identity, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURL},
		"code_verifier": {verifier},
	}
	req, err := c.novaRequisicao(ctx, http.MethodPost, "/api/v10/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(c.clientID, string(c.clientSecret.Reveal()))

	var tok struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := c.enviarJSON(req, &tok); err != nil {
		return Identity{}, err
	}
	if !strings.EqualFold(tok.TokenType, "Bearer") || !tokenImprimivel(tok.AccessToken) {
		return Identity{}, falha(FailureInvalidResponse)
	}

	req, err = c.novaRequisicao(ctx, http.MethodGet, "/api/v10/users/@me", nil)
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	var eu struct {
		ID         string  `json:"id"`
		Username   string  `json:"username"`
		GlobalName *string `json:"global_name"`
	}
	if err := c.enviarJSON(req, &eu); err != nil {
		return Identity{}, err
	}
	if !snowflake.MatchString(eu.ID) {
		return Identity{}, falha(FailureInvalidResponse)
	}
	nome := ""
	if eu.GlobalName != nil {
		nome = normalizarNome(*eu.GlobalName)
	}
	if nome == "" {
		nome = normalizarNome(eu.Username)
	}
	if nome == "" {
		return Identity{}, falha(FailureInvalidResponse)
	}
	return Identity{ID: eu.ID, DisplayName: nome}, nil
}

// Member lê o membro. O 404 com 10007 é membro ausente, sem erro.
func (c *HTTPClient) Member(ctx context.Context, guildID, userID string) (Member, error) {
	if !snowflake.MatchString(guildID) || !snowflake.MatchString(userID) {
		return Member{}, falha(FailureConfig)
	}
	req, err := c.requisicaoDeBot(ctx, http.MethodGet, "/api/v10/guilds/"+guildID+"/members/"+userID)
	if err != nil {
		return Member{}, err
	}
	var m struct {
		Roles   []string `json:"roles"`
		Pending bool     `json:"pending"`
	}
	if err := c.enviarJSON(req, &m); err != nil {
		var f *Failure
		if errors.As(err, &f) && f.Kind == FailureNotFound {
			return Member{Exists: false}, nil
		}
		return Member{}, err
	}
	return Member{Exists: true, Pending: m.Pending, Roles: m.Roles}, nil
}

// AddRole põe um cargo (PUT do cargo único, nunca PATCH do array do membro).
func (c *HTTPClient) AddRole(ctx context.Context, guildID, userID, roleID string) error {
	return c.cargo(ctx, http.MethodPut, guildID, userID, roleID)
}

// RemoveRole tira um cargo (DELETE do cargo único).
func (c *HTTPClient) RemoveRole(ctx context.Context, guildID, userID, roleID string) error {
	return c.cargo(ctx, http.MethodDelete, guildID, userID, roleID)
}

func (c *HTTPClient) cargo(ctx context.Context, metodo, guildID, userID, roleID string) error {
	if !snowflake.MatchString(guildID) || !snowflake.MatchString(userID) || !snowflake.MatchString(roleID) {
		return falha(FailureConfig)
	}
	req, err := c.requisicaoDeBot(ctx, metodo, "/api/v10/guilds/"+guildID+"/members/"+userID+"/roles/"+roleID)
	if err != nil {
		return err
	}
	_, err = c.enviar(req)
	return err
}

func (c *HTTPClient) novaRequisicao(ctx context.Context, metodo, caminho string, corpo io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, metodo, c.origem+caminho, corpo)
	if err != nil {
		// Só uma origem malformada chega aqui; o erro do net/http traria a URL.
		return nil, falha(FailureConfig)
	}
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}

func (c *HTTPClient) requisicaoDeBot(ctx context.Context, metodo, caminho string) (*http.Request, error) {
	req, err := c.novaRequisicao(ctx, metodo, caminho, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+string(c.botToken.Reveal()))
	return req, nil
}

// enviar faz a chamada e devolve o corpo de uma resposta 2xx. Qualquer outro
// desfecho vira *Failure, sem o erro original (que traria a URL).
func (c *HTTPClient) enviar(req *http.Request) ([]byte, error) {
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, falhaDeTransporte(err)
	}
	defer func() { _ = resp.Body.Close() }()
	corpo, err := io.ReadAll(io.LimitReader(resp.Body, limiteDoCorpo+1))
	if err != nil {
		return nil, falhaDeTransporte(err)
	}
	if len(corpo) > limiteDoCorpo {
		return nil, falha(FailureInvalidResponse)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, falhaDoStatus(resp.StatusCode, resp.Header, corpo)
	}
	return corpo, nil
}

func (c *HTTPClient) enviarJSON(req *http.Request, destino any) error {
	corpo, err := c.enviar(req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(corpo, destino); err != nil {
		return falha(FailureInvalidResponse)
	}
	return nil
}

func falhaDeTransporte(err error) *Failure {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return falha(FailureTimeout)
	}
	// Conexão recusada, DNS, TLS: o provedor está inalcançável, transitório.
	return falha(FailureServer)
}

// falhaDoStatus classifica uma resposta fora de 2xx. Redirect (3xx) e
// qualquer status sem categoria própria são resposta inválida.
func falhaDoStatus(status int, h http.Header, corpo []byte) *Failure {
	switch {
	case status == http.StatusTooManyRequests:
		return &Failure{Kind: FailureRateLimited, RetryAfter: retryAfter(h, corpo)}
	case status == http.StatusUnauthorized:
		return falha(FailureUnauthorized)
	case status == http.StatusForbidden:
		return falha(FailureForbidden)
	case status == http.StatusNotFound:
		var e struct {
			Code *int `json:"code"`
		}
		if json.Unmarshal(corpo, &e) != nil || e.Code == nil {
			return falha(FailureInvalidResponse)
		}
		switch *e.Code {
		case codigoUnknownMember:
			return falha(FailureNotFound)
		case codigoUnknownGuild, codigoUnknownRole:
			return falha(FailureConfig)
		}
		return falha(FailureInvalidResponse)
	case status >= 500 && status <= 599:
		return falha(FailureServer)
	}
	return falha(FailureInvalidResponse)
}

// retryAfter usa o maior entre o cabeçalho Retry-After e o retry_after do
// corpo (fracionário), arredondado para cima ao segundo, com teto de 24 h.
func retryAfter(h http.Header, corpo []byte) time.Duration {
	segundos := 0.0
	if v, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Retry-After")), 64); err == nil {
		segundos = maiorValido(segundos, v)
	}
	var b struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(corpo, &b) == nil {
		segundos = maiorValido(segundos, b.RetryAfter)
	}
	if segundos >= tetoRetryAfter.Seconds() {
		return tetoRetryAfter
	}
	return time.Duration(math.Ceil(segundos)) * time.Second
}

// maiorValido ignora NaN e negativos; +Inf passa e cai no teto.
func maiorValido(atual, v float64) float64 {
	if v > atual {
		return v
	}
	return atual
}

// normalizarNome tira caracteres de controle e UTF-8 inválido, apara os
// espaços e corta em 100 caracteres, como o CHECK de discord_links.
func normalizarNome(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxNomeExibicao {
		s = strings.TrimSpace(string(r[:maxNomeExibicao]))
	}
	return s
}

// tokenImprimivel recusa token vazio ou com byte que não caiba num cabeçalho.
func tokenImprimivel(t string) bool {
	if t == "" {
		return false
	}
	for i := 0; i < len(t); i++ {
		if t[i] < 0x21 || t[i] > 0x7e {
			return false
		}
	}
	return true
}
