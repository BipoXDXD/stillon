package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/BipoXDXD/stillon/internal/crypto"
)

func TestResendSendStatusPageUpdateIncludesListUnsubscribeHeaders(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusOK))
	r := &Resend{client: client, endpoint: srv.URL, apiKey: crypto.Secret("chave-teste"), from: "StillOn <avisos@stillon.example>"}

	unsub := "https://stillon.example/p/acme/unsubscribe/tok123"
	if err := r.SendStatusPageUpdate(context.Background(), crypto.Secret("sub@x.com"), "[Acme] Incidente aberto: API", "Serviço: API\nEstado: Incidente aberto", unsub, "sp-delivery/123"); err != nil {
		t.Fatal(err)
	}
	p := receber(t, pedidos)

	if got := p.Cabecalho.Get("Idempotency-Key"); got != "sp-delivery/123" {
		t.Errorf("Idempotency-Key = %q, queria sp-delivery/123", got)
	}
	var corpo resendPayload
	if err := json.Unmarshal(p.Corpo, &corpo); err != nil {
		t.Fatal(err)
	}
	if corpo.Headers["List-Unsubscribe"] != "<"+unsub+">" {
		t.Errorf("List-Unsubscribe = %q, queria <%s>", corpo.Headers["List-Unsubscribe"], unsub)
	}
	if corpo.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Errorf("List-Unsubscribe-Post = %q", corpo.Headers["List-Unsubscribe-Post"])
	}
	if !strings.Contains(corpo.Text, unsub) {
		t.Errorf("corpo sem link de descadastro: %q", corpo.Text)
	}
}

func TestResendSendStatusPageConfirmation(t *testing.T) {
	srv, client, pedidos := provedor(t, status(http.StatusOK))
	r := &Resend{client: client, endpoint: srv.URL, apiKey: crypto.Secret("chave-teste"), from: "StillOn <conta@stillon.example>"}

	link := "https://stillon.example/p/acme/confirm/tokABC"
	if err := r.SendStatusPageConfirmation(context.Background(), crypto.Secret("sub@x.com"), "Acme Status", link); err != nil {
		t.Fatal(err)
	}
	p := receber(t, pedidos)

	var corpo resendPayload
	if err := json.Unmarshal(p.Corpo, &corpo); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(corpo.Subject, "Acme Status") {
		t.Errorf("Subject = %q", corpo.Subject)
	}
	if !strings.Contains(corpo.Text, link) {
		t.Errorf("Text sem link: %q", corpo.Text)
	}
	if len(corpo.Headers) != 0 {
		t.Errorf("confirmação não deve enviar List-Unsubscribe: %+v", corpo.Headers)
	}
}
