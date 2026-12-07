package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/statuspage"
)

type stubPrazoPublicSvc struct {
	fn func(ctx context.Context)
}

func (s stubPrazoPublicSvc) Public(ctx context.Context, _ string) (statuspage.View, error) {
	s.fn(ctx)
	return statuspage.View{}, statuspage.ErrNotFound
}
func (stubPrazoPublicSvc) Subscribe(context.Context, string, string) error { return nil }
func (stubPrazoPublicSvc) CheckConfirmToken(context.Context, string, string) (statuspage.ConfirmState, string, error) {
	return statuspage.ConfirmInvalid, "", nil
}
func (stubPrazoPublicSvc) ConfirmSubscription(context.Context, string, string) (string, error) {
	return "", nil
}
func (stubPrazoPublicSvc) Unsubscribe(context.Context, string, string) error { return nil }

// A consulta da página pública se desliga do contexto do visitante (o voo é
// de todos) e tem o próprio teto de 5 s, então um banco preso não mostra o
// prazo da cadeia de fora. O teste olha o contexto que a página recebe: ele
// tem de vencer com o prazo da configuração, e não com 15 s fixos.
func TestPaginaPublicaAplicaOPrazoDaConfiguracao(t *testing.T) {
	const prazo = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var restante time.Duration
	clk := clock.NewFake(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC))
	cfg := &config.Config{
		RequestTimeout: prazo,
		IPHashKey:      []byte("0123456789abcdef0123456789abcdef"),
	}
	cadeia := paginaPublica(ctx, cfg, clk, middleware.NovosOrcamentosEmMemoria(ctx, clk),
		NewPublicPageHandlers(stubPrazoPublicSvc{fn: func(c context.Context) {
			deadline, ok := c.Deadline()
			if !ok {
				t.Error("página sem prazo")
			}
			restante = time.Until(deadline)
		}}, ""))
	w := httptest.NewRecorder()
	cadeia.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/p/prazo-da-configuracao", nil))
	if w.Code != http.StatusNotFound || restante <= 0 || restante > prazo {
		t.Fatalf("status=%d restante=%v, queria até %v", w.Code, restante, prazo)
	}
}
