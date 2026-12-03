package prober

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

// mudo aceita o TCP e nunca responde ao ClientHello, nem fecha. Conta as
// conexões que o cliente ainda mantém abertas: cada uma sai da conta quando
// o Read do lado do servidor vê o cliente fechar.
type mudo struct {
	l                  net.Listener
	abertas            atomic.Int64
	fecharListenerOnce sync.Once
	aceitarFim         chan struct{}
	connsWg            sync.WaitGroup
	mu                 sync.Mutex
	conns              []net.Conn
}

func novoMudo(t *testing.T) *mudo {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &mudo{l: l, aceitarFim: make(chan struct{})}
	go m.aceitar()
	t.Cleanup(m.fechar)
	return m
}

func (m *mudo) aceitar() {
	defer close(m.aceitarFim)
	for {
		c, err := m.l.Accept()
		if err != nil {
			return
		}
		m.abertas.Add(1)
		m.mu.Lock()
		m.conns = append(m.conns, c)
		m.mu.Unlock()
		m.connsWg.Go(func() {
			defer func() {
				// O cliente fechou: fechar aqui libera o descritor do lado do
				// alvo, que no teste de HTTP/2 recebe milhares de conexões. O
				// alvo continua mudo; só nunca responde. Linger 0 fecha com RST,
				// e o socket do cliente não fica em TIME_WAIT: milhares por
				// segundo esgotariam as portas efêmeras e derrubariam a sonda
				// saudável por falta de porta, não pelo defeito testado.
				fecharSemTimeWait(c)
				m.abertas.Add(-1)
			}()
			buf := make([]byte, 4096)
			for {
				if _, err := c.Read(buf); err != nil {
					return
				}
			}
		})
	}
}

func fecharSemTimeWait(c net.Conn) {
	if tcp, ok := c.(*net.TCPConn); ok {
		// Sem linger, Close ainda fecha; o erro só tiraria o RST.
		_ = tcp.SetLinger(0)
	}
	c.Close()
}

func (m *mudo) fecharListener() {
	m.fecharListenerOnce.Do(func() {
		m.l.Close()
	})
}

func (m *mudo) fechar() {
	m.fecharListener()
	<-m.aceitarFim
	m.mu.Lock()
	for _, c := range m.conns {
		c.Close()
	}
	m.mu.Unlock()
	m.connsWg.Wait()
}

// esperarFechamento encerra o listener para drenar novas aceitações sem disputa
// no WaitGroup e aguarda as conexões já aceitas fecharem dentro do prazo.
func (m *mudo) esperarFechamento(ctx context.Context) bool {
	m.fecharListener()
	select {
	case <-m.aceitarFim:
	case <-ctx.Done():
		return false
	}
	done := make(chan struct{})
	go func() {
		m.connsWg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// Um alvo https que aceita o TCP e fica mudo no handshake não pode prender,
// depois de a sonda desistir, nem o socket nem a goroutine do dial.
func TestProbeLiberaConexaoDeHandshakeMudo(t *testing.T) {
	const sondas = 20
	m := novoMudo(t)
	ap := netip.MustParseAddrPort(m.l.Addr().String())
	client := safedial.NewClientAllowing(0, ap)
	t.Cleanup(client.CloseIdleConnections)

	s := especificacao("https://" + ap.String() + "/")
	s.Timeout = 100 * time.Millisecond

	var wg sync.WaitGroup
	for range sondas {
		wg.Go(func() {
			if res := Probe(t.Context(), client, s); res.Status != StatusDown {
				t.Errorf("res = %+v, queria down", res)
			}
		})
	}
	wg.Wait()

	ctx, cancelar := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelar()
	if !m.esperarFechamento(ctx) {
		t.Errorf("depois de %d sondas, %d conexões seguem abertas no alvo", sondas, m.abertas.Load())
	}

	// Em rede em memória dentro da bolha do synctest, qualquer goroutine de
	// dial/handshake que não encerrar após o retorno de Probe acusa na hora.
	t.Run("libera goroutines de dial e handshake sem vazamento", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client := safedial.NewClientAllowing(0)
			tr, ok := client.Transport.(*http.Transport)
			if !ok {
				t.Fatalf("transporte = %T, queria *http.Transport", client.Transport)
			}
			var srvConns []net.Conn
			var srvMu sync.Mutex
			var srvWg sync.WaitGroup
			var abertas atomic.Int64
			tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
				cli, srv := net.Pipe()
				abertas.Add(1)
				srvMu.Lock()
				srvConns = append(srvConns, srv)
				srvMu.Unlock()
				srvWg.Go(func() {
					defer abertas.Add(-1)
					defer srv.Close()
					buf := make([]byte, 4096)
					for {
						if _, err := srv.Read(buf); err != nil {
							return
						}
					}
				})
				return cli, nil
			}
			defer func() {
				srvMu.Lock()
				for _, c := range srvConns {
					_ = c.Close()
				}
				srvMu.Unlock()
				srvWg.Wait()
			}()

			s := especificacao("https://exemplo.com/")
			s.Timeout = 100 * time.Millisecond
			var wg sync.WaitGroup
			for range sondas {
				wg.Go(func() {
					if res := Probe(t.Context(), client, s); res.Status != StatusDown {
						t.Errorf("res = %+v, queria down", res)
					}
				})
			}
			wg.Wait()
			synctest.Wait()
			if got := abertas.Load(); got != 0 {
				t.Fatalf("depois do prazo da sonda, %d conexões seguem abertas no handshake", got)
			}
			srvWg.Wait()
		})
	})
}

// Um alvo mudo não pode atrapalhar a sonda de outro alvo. Um transporte
// compartilhado com CloseIdleConnections a cada falha fechava a conexão
// HTTP/2 que outra sonda acabara de abrir e ainda não usara (o net/http a
// põe no pool antes do primeiro stream): a sonda saudável discava de novo,
// com latência dobrada. Cada sonda saudável deve abrir exatamente uma conexão.
func TestProbeMudoNaoAtrapalhaSondaHTTP2Saudavel(t *testing.T) {
	const sondasSaudaveis = 600
	const sondadoresDoMudo = 16

	var conexoes atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("servidor recebeu HTTP/%d, queria HTTP/2", r.ProtoMajor)
		}
		w.WriteHeader(http.StatusOK)
	}))
	srv.EnableHTTP2 = true
	srv.Config.ConnState = func(_ net.Conn, estado http.ConnState) {
		if estado == http.StateNew {
			conexoes.Add(1)
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	m := novoMudo(t)
	mudo := netip.MustParseAddrPort(m.l.Addr().String())
	client := safedial.NewClientAllowing(0, enderecoDe(t, srv), mudo)
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transporte de produção = %T, queria *http.Transport", client.Transport)
	}
	raizes := x509.NewCertPool()
	raizes.AddCert(srv.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: raizes}
	t.Cleanup(transport.CloseIdleConnections)

	especMudo := especificacao("https://" + mudo.String() + "/")
	especMudo.Timeout = 5 * time.Millisecond
	parar := make(chan struct{})
	var wg sync.WaitGroup
	for range sondadoresDoMudo {
		wg.Go(func() {
			for {
				select {
				case <-parar:
					return
				default:
					Probe(t.Context(), client, especMudo)
				}
			}
		})
	}

	for i := range sondasSaudaveis {
		if res := Probe(t.Context(), client, especificacao(srv.URL)); res.Status != StatusUp {
			t.Errorf("sonda saudável %d: res = %+v, queria up", i, res)
		}
	}
	close(parar)
	wg.Wait()

	if got := conexoes.Load(); got != sondasSaudaveis {
		t.Errorf("%d sondas saudáveis abriram %d conexões, queria uma por sonda", sondasSaudaveis, got)
	}
}
