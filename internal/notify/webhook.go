package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

var ErrWebhookURL = errors.New("URL de webhook inválida")

const (
	maxWebhookURL       = 2048
	webhookUserAgent    = "StillOn-Webhook/1.0"
	webhookSecretBytes  = 32
	webhookSecretPrefix = "whsec_"
	webhookEventTest    = "webhook.test"
)

// ValidateWebhookURL aceita URLs http(s) públicas para entrega de webhook:
// sem credenciais, sem fragmento, sem caracteres de controle e sem endereço
// interno explícito. Quando requireHTTPS é true (produção / PUBLIC_BASE_URL
// https), apenas https é aceito. A guarda definitiva de DNS/redirect é o
// safedial no momento da conexão.
func ValidateWebhookURL(raw string, requireHTTPS bool) error {
	if raw == "" || len(raw) > maxWebhookURL || strings.TrimSpace(raw) != raw {
		return ErrWebhookURL
	}
	if strings.Contains(raw, "#") {
		return ErrWebhookURL
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return ErrWebhookURL
		}
	}
	u, err := safedial.ValidateURL(raw)
	if err != nil || u.Opaque != "" {
		return ErrWebhookURL
	}
	if requireHTTPS && u.Scheme != "https" {
		return ErrWebhookURL
	}
	if safedial.HostInstavelNoIDNA(raw) {
		return ErrWebhookURL
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return ErrWebhookURL
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if safedial.AllowIP(ip) != nil {
			return ErrWebhookURL
		}
		return nil
	}
	if terminaEmNumero(host) || host == "localhost" || strings.HasSuffix(host, ".localhost") || safedial.IsSingleLabel(host) {
		return ErrWebhookURL
	}
	return nil
}

func terminaEmNumero(host string) bool {
	rotulo := host[strings.LastIndexByte(host, '.')+1:]
	if hexa, ok := strings.CutPrefix(rotulo, "0x"); ok {
		return strings.Trim(hexa, "0123456789abcdef") == ""
	}
	return rotulo != "" && strings.Trim(rotulo, "0123456789") == ""
}

// newWebhookSecret gera um segredo de assinatura de 32 bytes no formato
// whsec_<base64url>.
func newWebhookSecret() (crypto.Secret, error) {
	b := make([]byte, webhookSecretBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("gerar segredo do webhook: %w", err)
	}
	return crypto.Secret(webhookSecretPrefix + base64.RawURLEncoding.EncodeToString(b)), nil
}

// WebhookOption configura um Webhook na criação.
type WebhookOption func(*Webhook)

// WithWebhookHTTPS exige HTTPS nas URLs de webhook entregues.
func WithWebhookHTTPS(require bool) WebhookOption {
	return func(w *Webhook) { w.requireHTTPS = require }
}

// WithWebhookClock define o relógio usado para o timestamp dos envios.
func WithWebhookClock(clk clock.Clock) WebhookOption {
	return func(w *Webhook) { w.clk = clk }
}

// Webhook entrega notificações em JSON assinadas com HMAC-SHA256.
type Webhook struct {
	client       *http.Client
	clk          clock.Clock
	requireHTTPS bool
}

// NewWebhook usa safedial.NewClient(0), que bloqueia loopback, IPs privados e
// link-local na resolução DNS e em redirecionamentos.
func NewWebhook(opts ...WebhookOption) *Webhook {
	w := &Webhook{
		client: safedial.NewClient(0),
		clk:    clock.Real{},
	}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

func (*Webhook) Kind() Kind { return KindWebhook }

// Send recusa envio sem segredo de assinatura; use SendSigned.
func (*Webhook) Send(context.Context, crypto.Secret, Event) error {
	return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
}

type webhookPayload struct {
	Event          string                  `json:"event"`
	NotificationID string                  `json:"notification_id,omitempty"`
	Timestamp      time.Time               `json:"timestamp"`
	Incident       *webhookIncidentPayload `json:"incident,omitempty"`
	Message        string                  `json:"message,omitempty"`
}

type webhookIncidentPayload struct {
	ID             string     `json:"id,omitempty"`
	TargetName     string     `json:"target_name"`
	Cause          string     `json:"cause"`
	StartedAt      time.Time  `json:"started_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	ClosedByResume bool       `json:"closed_by_resume,omitempty"`
}

// SendSigned envia um evento de incidente em JSON assinado com HMAC-SHA256.
func (w *Webhook) SendSigned(ctx context.Context, dest, signingSecret crypto.Secret, ev Event) error {
	eventName, ok := webhookEventName(ev.Kind)
	if !ok {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	ts := w.agora()
	inc := &webhookIncidentPayload{
		TargetName:     ev.TargetName,
		Cause:          ev.Cause,
		StartedAt:      ev.StartedAt.UTC(),
		ClosedByResume: ev.ClosedByResume,
	}
	if ev.IncidentID != uuid.Nil {
		inc.ID = ev.IncidentID.String()
	}
	if !ev.ResolvedAt.IsZero() {
		resolved := ev.ResolvedAt.UTC()
		inc.ResolvedAt = &resolved
	}
	payload := webhookPayload{
		Event:          eventName,
		NotificationID: ev.NotificationID.String(),
		Timestamp:      ts,
		Incident:       inc,
	}
	return w.post(ctx, dest, signingSecret, eventName, ts, payload)
}

// SendTest envia o ping assinado de verificação no cadastro do canal.
func (w *Webhook) SendTest(ctx context.Context, dest, signingSecret crypto.Secret) error {
	ts := w.agora()
	payload := webhookPayload{
		Event:     webhookEventTest,
		Timestamp: ts,
		Message:   "StillOn webhook conectado.",
	}
	return w.post(ctx, dest, signingSecret, webhookEventTest, ts, payload)
}

func (w *Webhook) agora() time.Time {
	if w.clk != nil {
		return w.clk.Now().UTC()
	}
	return time.Now().UTC()
}

func webhookEventName(kind string) (string, bool) {
	switch kind {
	case incident.EventOpened:
		return "incident.opened", true
	case incident.EventResolved:
		return "incident.resolved", true
	case incident.EventReminder:
		return "incident.reminder", true
	default:
		return "", false
	}
}

func signWebhookPayload(secret []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (w *Webhook) post(ctx context.Context, dest, signingSecret crypto.Secret, eventName string, ts time.Time, payload webhookPayload) error {
	rawURL := string(dest.Reveal())
	if err := ValidateWebhookURL(rawURL, w.requireHTTPS); err != nil {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	sec := signingSecret.Reveal()
	if len(sec) == 0 {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return &SendError{Reason: ReasonUnknown, Permanent: true}
	}
	tsStr := strconv.FormatInt(ts.Unix(), 10)
	sig := signWebhookPayload(sec, tsStr, body)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", webhookUserAgent)
	req.Header.Set("X-StillOn-Event", eventName)
	req.Header.Set("X-StillOn-Timestamp", tsStr)
	req.Header.Set("X-StillOn-Signature", sig)

	resp, err := semSeguirRedirect(w.client).Do(req)
	if err != nil {
		return classificarErro(err)
	}
	defer drenar(resp)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return &SendError{Reason: ReasonInvalidChannel, Permanent: true}
	}
	return classificarResposta(resp)
}
