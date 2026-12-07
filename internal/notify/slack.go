package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

var ErrSlackURL = errors.New("URL de webhook do Slack inválida")

// /services/{workspace}/{bot}/{token}
var slackPath = regexp.MustCompile(`^/services/[A-Za-z0-9]{1,32}/[A-Za-z0-9]{1,32}/[A-Za-z0-9]{16,128}$`)

const maxSlackURL = 512

var slackTextReplacer = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
)

// ValidateSlackURL aceita só URLs de Incoming Webhook do Slack: https, host
// exato hooks.slack.com, sem porta, sem credencial, sem query nem fragmento.
func ValidateSlackURL(raw string) error {
	_, err := urlWebhookSlack(raw)
	return err
}

func urlWebhookSlack(raw string) (string, error) {
	if raw == "" || len(raw) > maxSlackURL || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "?#") {
		return "", ErrSlackURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Opaque != "" {
		return "", ErrSlackURL
	}
	if !strings.EqualFold(u.Host, "hooks.slack.com") {
		return "", ErrSlackURL
	}
	caminho := u.EscapedPath()
	if !slackPath.MatchString(caminho) {
		return "", ErrSlackURL
	}
	// Origem literal para não depender da normalização do host recebido.
	return "https://hooks.slack.com" + caminho, nil
}

// escaparTextoSlack neutraliza menções (<!channel>, <!here>, <!everyone>,
// <!subteam^...>) e links (<url|label>) no mrkdwn do Slack antes da serialização
// JSON.
func escaparTextoSlack(s string) string {
	return slackTextReplacer.Replace(s)
}

type slackPayload struct {
	Text        string `json:"text"`
	UnfurlLinks bool   `json:"unfurl_links"`
	UnfurlMedia bool   `json:"unfurl_media"`
}

// Slack entrega notificações via Incoming Webhook do Slack.
type Slack struct {
	client *http.Client
}

// NewSlack usa o cliente do safedial: a URL veio do usuário.
func NewSlack() *Slack {
	return &Slack{client: safedial.NewClient(0)}
}

func (*Slack) Kind() Kind { return KindSlack }

func (s *Slack) Send(ctx context.Context, dest crypto.Secret, ev Event) error {
	_, corpo := mensagem(ev)
	emoji := "🔴 "
	if ev.Kind == incident.EventResolved {
		emoji = "🟢 "
	}
	return s.post(ctx, dest, emoji+escaparTextoSlack(corpo))
}

// SendTest é a verificação do canal no cadastro: só um 2xx cria o canal.
func (s *Slack) SendTest(ctx context.Context, dest crypto.Secret) error {
	return s.post(ctx, dest, "✅ StillOn conectado. Os alertas de incidente vão chegar neste canal.")
}

func (s *Slack) post(ctx context.Context, dest crypto.Secret, conteudo string) error {
	alvo, err := urlWebhookSlack(string(dest.Reveal()))
	if err != nil {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	corpo, err := json.Marshal(slackPayload{
		Text:        conteudo,
		UnfurlLinks: false,
		UnfurlMedia: false,
	})
	if err != nil {
		return &SendError{Reason: ReasonUnknown, Permanent: true}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, alvo, bytes.NewReader(corpo))
	if err != nil {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := semSeguirRedirect(s.client).Do(req)
	if err != nil {
		return classificarErro(err)
	}
	defer drenar(resp)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	return classificarResposta(resp)
}
