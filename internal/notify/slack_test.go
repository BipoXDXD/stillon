package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

const slackWebhookDeTeste = "https://hooks.slack.com/services/T01234567/B89ABCDEF/secretToken1234567890"

func slackDoProvedor(t *testing.T, endereco string, client *http.Client) *Slack {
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
	return &Slack{client: &copia}
}

func TestValidateSlackURL(t *testing.T) {
	cases := []struct {
		nome string
		url  string
		ok   bool
	}{
		{"padrao valido", slackWebhookDeTeste, true},
		{"tamanhos minimos", "https://hooks.slack.com/services/T/B/abcdefghijklmnop", true},
		{"tamanhos maximos", "https://hooks.slack.com/services/" + strings.Repeat("T", 32) + "/" + strings.Repeat("B", 32) + "/" + strings.Repeat("a", 128), true},
		{"host case-insensitive", "https://Hooks.Slack.Com/services/T1/B2/abcdefghijklmnop", true},
		{"vazia", "", false},
		{"sem TLS", "http://hooks.slack.com/services/T1/B2/abcdefghijklmnop", false},
		{"sufixo de host", "https://hooks.slack.com.evil.io/services/T1/B2/abcdefghijklmnop", false},
		{"outro host", "https://evil.test/services/T1/B2/abcdefghijklmnop", false},
		{"ip literal", "https://127.0.0.1/services/T1/B2/abcdefghijklmnop", false},
		{"porta 443 explicita", "https://hooks.slack.com:443/services/T1/B2/abcdefghijklmnop", false},
		{"porta 8443", "https://hooks.slack.com:8443/services/T1/B2/abcdefghijklmnop", false},
		{"credenciais", "https://user:pw@hooks.slack.com/services/T1/B2/abcdefghijklmnop", false},
		{"query", "https://hooks.slack.com/services/T1/B2/abcdefghijklmnop?x=1", false},
		{"fragmento", "https://hooks.slack.com/services/T1/B2/abcdefghijklmnop#frag", false},
		{"token curto 15 chars", "https://hooks.slack.com/services/T1/B2/abcdefghijklmno", false},
		{"token longo 129 chars", "https://hooks.slack.com/services/T1/B2/" + strings.Repeat("a", 129), false},
		{"team > 32", "https://hooks.slack.com/services/" + strings.Repeat("T", 33) + "/B2/abcdefghijklmnop", false},
		{"bot > 32", "https://hooks.slack.com/services/T1/" + strings.Repeat("B", 33) + "/abcdefghijklmnop", false},
		{"token com hifen", "https://hooks.slack.com/services/T1/B2/abcd-efgh-ijkl-1234", false},
		{"segmento extra", "https://hooks.slack.com/services/T1/B2/abcdefghijklmnop/extra", false},
		{"path traversal", "https://hooks.slack.com/services/T1/B2/../abcdefghijklmnop", false},
		{"prefixo errado", "https://hooks.slack.com/webhooks/T1/B2/abcdefghijklmnop", false},
		{"espacos nas pontas", " https://hooks.slack.com/services/T1/B2/abcdefghijklmnop ", false},
		{"controle na url", "https://hooks.slack.com/services/T1/B2/abcdefghijklmnop\n", false},
		{"acima de maxSlackURL", "https://hooks.slack.com/services/T1/B2/" + strings.Repeat("a", 500), false},
	}
	for _, c := range cases {
		t.Run(c.nome, func(t *testing.T) {
			err := ValidateSlackURL(c.url)
			if c.ok && err != nil {
				t.Errorf("ValidateSlackURL(%q) = %v, queria ok", c.url, err)
			}
			if !c.ok && !errors.Is(err, ErrSlackURL) {
				t.Errorf("ValidateSlackURL(%q) = %v, queria ErrSlackURL", c.url, err)
			}
		})
	}
}

func TestSlackSendsToCanonicalOrigin(t *testing.T) {
	const caminho = "/services/T1/B2/abcdefghijklmnop"
	var enviado string
	s := NewSlack()
	s.client.Transport = transporteFunc(func(r *http.Request) (*http.Response, error) {
		enviado = r.URL.String()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	dest := crypto.Secret("https://HOOKS.SLACK.COM" + caminho)
	if err := s.SendTest(context.Background(), dest); err != nil {
		t.Fatal(err)
	}
	if want := "https://hooks.slack.com" + caminho; enviado != want {
		t.Errorf("URL enviada = %q, queria %q", enviado, want)
	}
}

func TestSlackSendTestPayload(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusOK))
	s := slackDoProvedor(t, srv.URL, client)

	if s.Kind() != KindSlack {
		t.Fatalf("Kind() = %q, queria %q", s.Kind(), KindSlack)
	}
	if err := s.SendTest(context.Background(), crypto.Secret(slackWebhookDeTeste)); err != nil {
		t.Fatal(err)
	}
	p := receber(t, pedidos)
	if p.Metodo != http.MethodPost || p.Caminho != "/services/T01234567/B89ABCDEF/secretToken1234567890" {
		t.Errorf("pedido = %s %s", p.Metodo, p.Caminho)
	}
	if p.Cabecalho.Get("Content-Type") != "application/json" || p.Cabecalho.Get("User-Agent") != userAgent {
		t.Errorf("cabecalhos = %v", p.Cabecalho)
	}
	if !strings.Contains(string(p.Corpo), `"unfurl_links":false`) || !strings.Contains(string(p.Corpo), `"unfurl_media":false`) {
		t.Errorf("payload deve desabilitar unfurl explicitamente: %s", p.Corpo)
	}
	var corpo slackPayload
	if err := json.Unmarshal(p.Corpo, &corpo); err != nil {
		t.Fatal(err)
	}
	if corpo.Text != "✅ StillOn conectado. Os alertas de incidente vão chegar neste canal." {
		t.Errorf("text = %q", corpo.Text)
	}
}

func TestSlackEscapesMrkdwnAndDisablesUnfurl(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusOK))
	s := slackDoProvedor(t, srv.URL, client)

	ev := Event{
		NotificationID: uuid.MustParse("01920000-0000-7000-8000-000000000002"),
		Kind:           incident.EventOpened,
		TargetName:     "<!channel> <!here> <!everyone> <!subteam^S123> <https://evil.test|clique> & <tag>",
		StartedAt:      time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC),
		Cause:          "timeout",
	}
	if err := s.Send(context.Background(), crypto.Secret(slackWebhookDeTeste), ev); err != nil {
		t.Fatal(err)
	}
	p := receber(t, pedidos)
	var corpo slackPayload
	if err := json.Unmarshal(p.Corpo, &corpo); err != nil {
		t.Fatal(err)
	}
	if corpo.UnfurlLinks || corpo.UnfurlMedia {
		t.Errorf("unfurl deveria estar false: %+v", corpo)
	}
	if !strings.HasPrefix(corpo.Text, "🔴 ") {
		t.Errorf("abertura deveria iniciar com 🔴: %q", corpo.Text)
	}
	for _, proibido := range []string{"<", ">"} {
		if strings.Contains(corpo.Text, proibido) {
			t.Errorf("texto não escapou %q: %q", proibido, corpo.Text)
		}
	}
	for _, esperado := range []string{
		"&lt;!channel&gt;",
		"&lt;!here&gt;",
		"&lt;!everyone&gt;",
		"&lt;!subteam^S123&gt;",
		"&lt;https://evil.test|clique&gt;",
		"&amp;",
		"&lt;tag&gt;",
	} {
		if !strings.Contains(corpo.Text, esperado) {
			t.Errorf("texto sem %q: %q", esperado, corpo.Text)
		}
	}

	evRes := ev
	evRes.Kind = incident.EventResolved
	evRes.ResolvedAt = ev.StartedAt.Add(10 * time.Minute)
	if err := s.Send(context.Background(), crypto.Secret(slackWebhookDeTeste), evRes); err != nil {
		t.Fatal(err)
	}
	var corpoRes slackPayload
	if err := json.Unmarshal(receber(t, pedidos).Corpo, &corpoRes); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(corpoRes.Text, "🟢 ") {
		t.Errorf("resolução deveria iniciar com 🟢: %q", corpoRes.Text)
	}
}

func TestSlackClassifiesResponsesAndRedirects(t *testing.T) {
	cases := []struct {
		nome      string
		responder func(http.ResponseWriter)
		reason    Reason
		permanent bool
		retry     time.Duration
	}{
		{"200 é entregue", status(http.StatusOK), "", false, 0},
		{"429 pede espera", func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
		}, ReasonRateLimited, false, 3 * time.Second},
		{"500 é transitório", status(http.StatusInternalServerError), ReasonServerError, false, 0},
		{"404 é webhook apagado", status(http.StatusNotFound), ReasonRejected, true, 0},
		{"403 é recusado", status(http.StatusForbidden), ReasonRejected, true, 0},
		{"302 redirect é permanente", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://evil.test/steal")
			w.WriteHeader(http.StatusFound)
		}, ReasonInvalidChannel, true, 0},
	}
	for _, c := range cases {
		t.Run(c.nome, func(t *testing.T) {
			srv, client, _ := provedor(t, c.responder)
			s := slackDoProvedor(t, srv.URL, client)
			err := s.Send(context.Background(), crypto.Secret(slackWebhookDeTeste), evAberto)
			if c.reason == "" {
				if err != nil {
					t.Fatalf("erro = %v, queria nil", err)
				}
				return
			}
			se := comoSendError(t, err)
			if se.Reason != c.reason || se.Permanent != c.permanent || se.RetryAfter != c.retry {
				t.Errorf("SendError = %+v, queria %s permanente=%v retry=%v", se, c.reason, c.permanent, c.retry)
			}
		})
	}
}

func TestSlackRevalidatesURLAndNeverLeaksToken(t *testing.T) {
	var chegou atomic.Int32
	srv, client, _ := provedor(t, func(w http.ResponseWriter) { chegou.Add(1); w.WriteHeader(http.StatusOK) })
	s := &Slack{client: client}

	err := s.Send(context.Background(), crypto.Secret(srv.URL+"/services/T1/B2/secretToken123456"), evAberto)
	se := comoSendError(t, err)
	if se.Reason != ReasonInvalidChannel || !se.Permanent {
		t.Errorf("SendError = %+v, queria invalid_channel permanente", se)
	}
	if chegou.Load() != 0 {
		t.Error("o pedido chegou ao servidor sem revalidar URL")
	}

	sBlocked := slackDoProvedor(t, "http://127.0.0.1:1", safedial.NewClient(0))
	err = sBlocked.Send(context.Background(), crypto.Secret("https://hooks.slack.com/services/T1/B2/tokenSecreto123456"), evAberto)
	if err == nil || strings.Contains(err.Error(), "tokenSecreto123456") {
		t.Errorf("erro = %v; não pode ser nil nem conter o token", err)
	}
	if se := comoSendError(t, err); se.Reason != ReasonInvalidChannel || !se.Permanent {
		t.Errorf("safedial bloqueado deu %+v, queria invalid_channel permanente", se)
	}
}

func TestSlackHintAndExport(t *testing.T) {
	if got := hint(KindSlack, crypto.Secret(slackWebhookDeTeste)); got != "slack …CDEF" {
		t.Errorf("hint = %q, queria %q", got, "slack …CDEF")
	}
	if got := hint(KindSlack, crypto.Secret("https://hooks.slack.com/services/T1/B2/abcdefghijklmnop")); got != "slack …B2" {
		t.Errorf("hint curto = %q, queria %q", got, "slack …B2")
	}
	if got := hint(KindSlack, crypto.Secret("https://hooks.slack.com/")); got != "webhook Slack" {
		t.Errorf("hint fallback = %q, queria %q", got, "webhook Slack")
	}

	box, err := crypto.NewBox(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	sealed, err := sealConfig(box, id, slackWebhookDeTeste)
	if err != nil {
		t.Fatal(err)
	}
	dica, email, err := DestinoExportavel(box, id, string(KindSlack), sealed)
	if err != nil {
		t.Fatal(err)
	}
	if dica != "slack …CDEF" || email != "" {
		t.Errorf("DestinoExportavel = (%q, %q), queria (%q, %q)", dica, email, "slack …CDEF", "")
	}
}

func TestSlackIsKnownAndInPolicy(t *testing.T) {
	if !slices.Contains(kindsConhecidos, KindSlack) {
		t.Errorf("kindsConhecidos = %v, faltou KindSlack", kindsConhecidos)
	}
	if !DefaultPolicy().knows(KindSlack) {
		t.Error("DefaultPolicy().knows(KindSlack) = false")
	}
}

type slackSenderFalso struct {
	mu      sync.Mutex
	dests   []string
	eventos []Event
}

func (*slackSenderFalso) Kind() Kind { return KindSlack }
func (s *slackSenderFalso) Send(_ context.Context, dest crypto.Secret, ev Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dests = append(s.dests, string(dest.Reveal()))
	s.eventos = append(s.eventos, ev)
	return nil
}

func TestDispatchSlackSendsNotification(t *testing.T) {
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
	testdb.ProjetoPadrao(t, dono)
	canalID := uuid.Must(uuid.NewV7())
	sealedDest, err := sealConfig(box, canalID, slackWebhookDeTeste)
	if err != nil {
		t.Fatal(err)
	}

	slSender := &slackSenderFalso{}
	d := NewDispatcher(pool, box, clk, prometheus.NewRegistry(), slSender)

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
			ID: canalID, UserID: dono, ProjectID: p, Kind: string(KindSlack),
			ConfigEnc: sealedDest, VerifiedAt: &agora, CreatedAt: agora,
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
	if len(slSender.eventos) != 1 || slSender.dests[0] != slackWebhookDeTeste {
		t.Fatalf("envio inesperado: dests=%v eventos=%v", slSender.dests, slSender.eventos)
	}
}
