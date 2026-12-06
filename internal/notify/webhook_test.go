package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func webhookDoProvedor(t *testing.T, endereco string, client *http.Client, clk clock.Clock, requireHTTPS bool) *Webhook {
	t.Helper()
	destino, err := url.Parse(endereco)
	if err != nil {
		t.Fatal(err)
	}
	transporte := client.Transport
	copia := *client
	copia.Transport = transporteFunc(func(r *http.Request) (*http.Response, error) {
		pedido := r.Clone(r.Context())
		pedido.URL.Scheme = destino.Scheme
		pedido.URL.Host = destino.Host
		pedido.Host = destino.Host
		return transporte.RoundTrip(pedido)
	})
	return &Webhook{client: &copia, clk: clk, requireHTTPS: requireHTTPS}
}

func assinaturaEsperada(secret, ts string, corpo []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(corpo)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestValidateWebhookURL(t *testing.T) {
	casos := []struct {
		nome         string
		url          string
		requireHTTPS bool
		ok           bool
	}{
		{"https publica", "https://hooks.exemplo.com/stillon", true, true},
		{"https com porta e query", "https://hooks.exemplo.com:8443/in?v=1", true, true},
		{"http bloqueado quando https obrigatorio", "http://hooks.exemplo.com/stillon", true, false},
		{"http aceito em dev sem https obrigatorio", "http://hooks.exemplo.com/stillon", false, true},
		{"vazia", "", true, false},
		{"espacos nas pontas", " https://hooks.exemplo.com/stillon ", true, false},
		{"fragmento", "https://hooks.exemplo.com/stillon#frag", true, false},
		{"credenciais na url", "https://user:pass@hooks.exemplo.com/stillon", true, false},
		{"caractere de controle", "https://hooks.exemplo.com/stillon\n", true, false},
		{"muito longa", "https://hooks.exemplo.com/" + strings.Repeat("a", 2048), true, false},
		{"localhost", "https://localhost/stillon", true, false},
		{"subdominio localhost", "https://api.localhost/stillon", true, false},
		{"rotulo unico", "https://intranet/stillon", true, false},
		{"loopback ipv4", "https://127.0.0.1/stillon", true, false},
		{"loopback ipv6", "https://[::1]/stillon", true, false},
		{"rede privada 10", "https://10.0.0.5/stillon", true, false},
		{"rede privada 192.168", "https://192.168.1.10/stillon", true, false},
		{"link-local metadata", "https://169.254.169.254/latest/meta-data", true, false},
		{"link-local ipv6", "https://[fe80::1]/stillon", true, false},
		{"tld numerico", "https://2130706433/stillon", true, false},
		{"tld hex", "https://0x7f000001/stillon", true, false},
		{"esquema ftp", "ftp://hooks.exemplo.com/stillon", false, false},
	}
	for _, tc := range casos {
		t.Run(tc.nome, func(t *testing.T) {
			err := ValidateWebhookURL(tc.url, tc.requireHTTPS)
			if tc.ok && err != nil {
				t.Fatalf("esperava ok para %q, veio %v", tc.url, err)
			}
			if !tc.ok && !errors.Is(err, ErrWebhookURL) {
				t.Fatalf("esperava ErrWebhookURL para %q, veio %v", tc.url, err)
			}
		})
	}
}

func TestWebhookSendTestSignsPayloadAndHeaders(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusNoContent))
	agora := time.Date(2026, 9, 24, 15, 30, 45, 0, time.UTC)
	clk := clock.NewFake(agora)
	w := webhookDoProvedor(t, srv.URL, client, clk, true)

	dest := crypto.Secret("https://hooks.exemplo.com/v1/notify?token=oculto")
	sec := crypto.Secret("whsec_segredo_de_teste_para_hmac")

	if err := w.SendTest(context.Background(), dest, sec); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	req := receber(t, pedidos)
	if req.Metodo != http.MethodPost {
		t.Fatalf("metodo = %q, esperava POST", req.Metodo)
	}
	if req.Caminho != "/v1/notify" || req.Query != "token=oculto" {
		t.Fatalf("destino inesperado: %s?%s", req.Caminho, req.Query)
	}
	if got := req.Cabecalho.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := req.Cabecalho.Get("User-Agent"); got != webhookUserAgent {
		t.Fatalf("User-Agent = %q", got)
	}
	if got := req.Cabecalho.Get("X-StillOn-Event"); got != webhookEventTest {
		t.Fatalf("X-StillOn-Event = %q", got)
	}
	tsHeader := req.Cabecalho.Get("X-StillOn-Timestamp")
	if tsHeader != "1790263845" {
		t.Fatalf("X-StillOn-Timestamp = %q, esperava 1790263845", tsHeader)
	}
	sigHeader := req.Cabecalho.Get("X-StillOn-Signature")
	wantSig := assinaturaEsperada("whsec_segredo_de_teste_para_hmac", tsHeader, req.Corpo)
	if sigHeader != wantSig {
		t.Fatalf("X-StillOn-Signature = %q, esperava %q", sigHeader, wantSig)
	}

	var payload struct {
		Event     string    `json:"event"`
		Timestamp time.Time `json:"timestamp"`
		Message   string    `json:"message"`
	}
	if err := json.Unmarshal(req.Corpo, &payload); err != nil {
		t.Fatalf("json inválido: %v", err)
	}
	if payload.Event != "webhook.test" || !payload.Timestamp.Equal(agora) || payload.Message == "" {
		t.Fatalf("payload inesperado: %+v", payload)
	}
}

func TestWebhookSendSignedEvents(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusOK))
	agora := time.Date(2026, 9, 24, 16, 0, 0, 0, time.UTC)
	clk := clock.NewFake(agora)
	w := webhookDoProvedor(t, srv.URL, client, clk, true)
	dest := crypto.Secret("https://hooks.exemplo.com/eventos")
	sec := crypto.Secret("whsec_evento")

	t.Run("incident.opened", func(t *testing.T) {
		ev := Event{
			NotificationID: uuid.MustParse("018f0000-0000-7000-8000-000000000001"),
			IncidentID:     uuid.MustParse("018f0000-0000-7000-8000-000000000002"),
			Kind:           incident.EventOpened,
			TargetName:     "API Principal",
			Cause:          "status_mismatch",
			StartedAt:      agora.Add(-2 * time.Minute),
		}
		if err := w.SendSigned(context.Background(), dest, sec, ev); err != nil {
			t.Fatalf("SendSigned opened: %v", err)
		}
		req := receber(t, pedidos)
		if req.Cabecalho.Get("X-StillOn-Event") != "incident.opened" {
			t.Fatalf("evento = %q", req.Cabecalho.Get("X-StillOn-Event"))
		}
		wantSig := assinaturaEsperada("whsec_evento", req.Cabecalho.Get("X-StillOn-Timestamp"), req.Corpo)
		if req.Cabecalho.Get("X-StillOn-Signature") != wantSig {
			t.Fatalf("assinatura invalida")
		}
		var body map[string]any
		if err := json.Unmarshal(req.Corpo, &body); err != nil {
			t.Fatal(err)
		}
		if body["event"] != "incident.opened" || body["notification_id"] != ev.NotificationID.String() {
			t.Fatalf("body = %#v", body)
		}
		inc := body["incident"].(map[string]any)
		if inc["target_name"] != "API Principal" || inc["cause"] != "status_mismatch" {
			t.Fatalf("incident = %#v", inc)
		}
		if _, temResolved := inc["resolved_at"]; temResolved {
			t.Fatalf("opened nao deve incluir resolved_at")
		}
	})

	t.Run("incident.resolved", func(t *testing.T) {
		ev := Event{
			NotificationID: uuid.MustParse("018f0000-0000-7000-8000-000000000003"),
			IncidentID:     uuid.MustParse("018f0000-0000-7000-8000-000000000002"),
			Kind:           incident.EventResolved,
			TargetName:     "API Principal",
			Cause:          "status_mismatch",
			StartedAt:      agora.Add(-5 * time.Minute),
			ResolvedAt:     agora,
			ClosedByResume: true,
		}
		if err := w.SendSigned(context.Background(), dest, sec, ev); err != nil {
			t.Fatalf("SendSigned resolved: %v", err)
		}
		req := receber(t, pedidos)
		if req.Cabecalho.Get("X-StillOn-Event") != "incident.resolved" {
			t.Fatalf("evento = %q", req.Cabecalho.Get("X-StillOn-Event"))
		}
		var body map[string]any
		if err := json.Unmarshal(req.Corpo, &body); err != nil {
			t.Fatal(err)
		}
		inc := body["incident"].(map[string]any)
		if inc["closed_by_resume"] != true || inc["resolved_at"] == "" {
			t.Fatalf("incident resolved = %#v", inc)
		}
	})
}

func TestWebhookRejects3xxEmptySecretAndClassifiesStatuses(t *testing.T) {
	t.Run("3xx nao seguido vira permanente", func(t *testing.T) {
		chamadas := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			chamadas++
			w.Header().Set("Location", "https://outro.exemplo.com/hook")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()
		w := webhookDoProvedor(t, srv.URL, srv.Client(), clock.NewFake(time.Now()), true)
		err := w.SendTest(context.Background(), crypto.Secret("https://hooks.exemplo.com/h"), crypto.Secret("whsec_x"))
		se := comoSendError(t, err)
		if !se.Permanent || se.Reason != ReasonInvalidChannel {
			t.Fatalf("SendError = %+v", se)
		}
		if chamadas != 1 {
			t.Fatalf("redirect foi seguido (%d chamadas)", chamadas)
		}
	})

	t.Run("Send sem segredo falha permanente", func(t *testing.T) {
		w := NewWebhook()
		se := comoSendError(t, w.Send(context.Background(), crypto.Secret("https://hooks.exemplo.com/h"), evAberto))
		if !se.Permanent || se.Reason != ReasonInvalidChannel {
			t.Fatalf("SendError = %+v", se)
		}
	})

	t.Run("SendTest sem segredo falha permanente", func(t *testing.T) {
		w := NewWebhook()
		se := comoSendError(t, w.SendTest(context.Background(), crypto.Secret("https://hooks.exemplo.com/h"), nil))
		if !se.Permanent || se.Reason != ReasonInvalidChannel {
			t.Fatalf("SendError = %+v", se)
		}
	})

	t.Run("safedial bloqueia loopback", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		w := NewWebhook()
		se := comoSendError(t, w.SendTest(context.Background(), crypto.Secret(srv.URL), crypto.Secret("whsec_x")))
		if !se.Permanent || se.Reason != ReasonInvalidChannel {
			t.Fatalf("SendError = %+v", se)
		}
	})

	t.Run("classificacao de status", func(t *testing.T) {
		for _, tc := range []struct {
			code      int
			permanent bool
		}{
			{http.StatusBadRequest, true},
			{http.StatusNotFound, true},
			{http.StatusGone, true},
			{http.StatusTooManyRequests, false},
			{http.StatusServiceUnavailable, false},
		} {
			srv, client, _ := provedor(t, status(tc.code))
			w := webhookDoProvedor(t, srv.URL, client, clock.NewFake(time.Now()), true)
			se := comoSendError(t, w.SendTest(context.Background(), crypto.Secret("https://hooks.exemplo.com/h"), crypto.Secret("whsec_x")))
			if se.Permanent != tc.permanent {
				t.Fatalf("status %d: Permanent=%v, esperava %v", tc.code, se.Permanent, tc.permanent)
			}
		}
	})
}

func TestWebhookHintMasksPathAndQuery(t *testing.T) {
	if got := hint(KindWebhook, crypto.Secret("https://hooks.exemplo.com/a/b?token=segredo")); got != "hooks.exemplo.com/…" {
		t.Fatalf("hint com caminho = %q", got)
	}
	if got := hint(KindWebhook, crypto.Secret("https://hooks.exemplo.com?token=segredo")); got != "hooks.exemplo.com/…" {
		t.Fatalf("hint com query = %q", got)
	}
	if got := hint(KindWebhook, crypto.Secret("https://hooks.exemplo.com")); got != "hooks.exemplo.com" {
		t.Fatalf("hint sem caminho = %q", got)
	}
	if got := hint(KindWebhook, crypto.Secret("https://hooks.exemplo.com/")); got != "hooks.exemplo.com" {
		t.Fatalf("hint barra raiz = %q", got)
	}
}

type webhookTesterFalso struct {
	mu      sync.Mutex
	err     error
	envios  int
	dests   []string
	secrets []string
}

func (f *webhookTesterFalso) SendTest(_ context.Context, dest, signingSecret crypto.Secret) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.envios++
	f.dests = append(f.dests, string(dest.Reveal()))
	f.secrets = append(f.secrets, string(signingSecret.Reveal()))
	return f.err
}

func TestCreateWebhookSendsPingReturnsSecretOnceAndSealsWithAAD(t *testing.T) {
	b := novaBancadaCanais(t, false)
	fake := &webhookTesterFalso{}
	b.svc.WithWebhook(fake)

	ch, err := b.svc.Create(context.Background(), b.escopo(t, b.dono), ChannelInput{
		Kind: KindWebhook,
		URL:  "https://hooks.exemplo.com/stillon?token=secreto",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ch.Kind != KindWebhook || ch.Status != StatusVerified || ch.Hint != "hooks.exemplo.com/…" {
		t.Fatalf("Channel = %+v", ch)
	}
	sec := string(ch.SigningSecret.Reveal())
	if !strings.HasPrefix(sec, webhookSecretPrefix) || len(sec) < len(webhookSecretPrefix)+40 {
		t.Fatalf("SigningSecret fora do formato esperado: %q", sec)
	}
	if fake.envios != 1 || fake.secrets[0] != sec {
		t.Fatalf("SendTest nao recebeu o mesmo segredo: envios=%d", fake.envios)
	}

	// Listagem nunca devolve o segredo em claro.
	lista := b.listar(t, b.dono)
	if len(lista) != 1 || len(lista[0].SigningSecret) != 0 {
		t.Fatalf("List vazou segredo ou errou contagem: %+v", lista)
	}

	// Falha no ping nao grava nada no banco.
	fake.err = &SendError{Reason: ReasonRejected, Permanent: true}
	_, err = b.svc.Create(context.Background(), b.escopo(t, b.dono), ChannelInput{
		Kind: KindWebhook,
		URL:  "https://hooks.exemplo.com/falha",
	})
	if !errors.Is(err, ErrDeliveryFailed) {
		t.Fatalf("esperava ErrDeliveryFailed, veio %v", err)
	}
	if len(b.listar(t, b.dono)) != 1 {
		t.Fatalf("Create com falha gravou canal no banco")
	}
}

type webhookSenderFalso struct {
	mu      sync.Mutex
	dests   []string
	secrets []string
	eventos []Event
}

func (*webhookSenderFalso) Kind() Kind { return KindWebhook }
func (*webhookSenderFalso) Send(context.Context, crypto.Secret, Event) error {
	return errors.New("Send nao deve ser chamado para webhook")
}
func (s *webhookSenderFalso) SendSigned(_ context.Context, dest, signingSecret crypto.Secret, ev Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dests = append(s.dests, string(dest.Reveal()))
	s.secrets = append(s.secrets, string(signingSecret.Reveal()))
	s.eventos = append(s.eventos, ev)
	return nil
}

func TestDispatchWebhookSendsSignedNotification(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	clk := clock.NewFake(time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC))
	box, err := crypto.NewBox(chaveDeTeste)
	if err != nil {
		t.Fatal(err)
	}
	dono := uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		dono, dono.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	projeto := testdb.ProjetoPadrao(t, dono)
	canalID := uuid.Must(uuid.NewV7())
	destURL := "https://hooks.exemplo.com/alerta"
	segredo := "whsec_despacho_teste"

	sealedDest, err := sealConfig(box, canalID, destURL)
	if err != nil {
		t.Fatal(err)
	}
	sealedSec, err := sealSigningSecret(box, projeto, canalID, crypto.Secret(segredo))
	if err != nil {
		t.Fatal(err)
	}

	whSender := &webhookSenderFalso{}
	d := NewDispatcher(pool, box, clk, prometheus.NewRegistry(), whSender)

	alvo := uuid.Must(uuid.NewV7())
	agora := clk.Now()
	if err := testdb.NoProjetoPadrao(t, pool, dono, func(q *db.Queries, p uuid.UUID) error {
		if err := q.InsertTarget(ctx, db.InsertTargetParams{
			ID: alvo, UserID: dono, ProjectID: p, Name: "API", URL: "https://exemplo.com", Method: "GET",
			IntervalSec: 60, TimeoutMS: 5000, ExpectedStatus: 200, Enabled: true, NextRunAt: agora, CreatedAt: agora,
		}); err != nil {
			return err
		}
		return q.InsertChannel(ctx, db.InsertChannelParams{
			ID: canalID, UserID: dono, ProjectID: p, Kind: string(KindWebhook),
			ConfigEnc: sealedDest, SigningSecretEnc: sealedSec, VerifiedAt: &agora, CreatedAt: agora,
		})
	}); err != nil {
		t.Fatal(err)
	}

	incidente := uuid.Must(uuid.NewV7())
	if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
		incidente, alvo, agora.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	notifID := uuid.Must(uuid.NewV7())
	if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO notifications (id, incident_id, channel_id, event, status, next_attempt_at, created_at) VALUES ($1, $2, $3, $4, 'pending', $5, $5)`,
		notifID, incidente, canalID, incident.EventOpened, agora); err != nil {
		t.Fatal(err)
	}

	n, err := d.Dispatch(ctx)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if n != 1 {
		t.Fatalf("Dispatch enviou %d, esperava 1", n)
	}
	if len(whSender.eventos) != 1 || whSender.dests[0] != destURL || whSender.secrets[0] != segredo {
		t.Fatalf("envio inesperado: dests=%v secrets=%v eventos=%v", whSender.dests, whSender.secrets, whSender.eventos)
	}
}
