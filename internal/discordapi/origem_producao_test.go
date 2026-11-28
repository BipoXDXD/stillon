//go:build !e2e

package discordapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

// O binário comum fala só com o Discord de verdade: a origem é constante e
// não vem de variável de ambiente.
func TestOrigemDoBinarioComumEFixa(t *testing.T) {
	if got := origemDiscord(); got != "https://discord.com" {
		t.Errorf("origemDiscord() = %q, queria https://discord.com", got)
	}
}

// O cliente do binário comum passa pelo safedial: um endereço de loopback é
// recusado antes da conexão. Pelo NewClient não daria para ver, porque o
// enviar transforma o erro em FailureServer.
func TestClienteDoBinarioComumRecusaLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	resp, err := clienteHTTP("").Get(srv.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("err = %v, queria safedial.ErrBlocked", err)
	}
}
