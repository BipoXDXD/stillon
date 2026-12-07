// Package prober executa as sondas e as agenda (spec §6).
package prober

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"slices"
	"sync"
	"time"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/targets"
)

type Status string

const (
	StatusUp       Status = "up"
	StatusDegraded Status = "degraded"
	StatusDown     Status = "down"
)

const userAgent = safedial.UserAgent

// Spec é o que uma sonda precisa saber sobre o alvo, já decifrado.
type Spec struct {
	Kind              targets.TargetKind // "" equivale a targets.KindHTTP
	URL               string
	Method            string
	Timeout           time.Duration
	ExpectedStatus    int
	DegradedThreshold time.Duration // 0: sem classificação degraded
	Headers           map[string]string
	Content           *RegraDaSonda // nil: sem regra de conteúdo
	DNSRecordType     string
	DNSExpected       string
}

// LogValue mostra os NOMES dos headers e nunca os valores. Os
// headers chegam aqui decifrados e costumam ser credencial de terceiro
// (Authorization, X-Api-Key); sem isto, um slog.Any("spec", spec) gravaria
// essa credencial no log. A proteção é do tipo, não da disciplina, como no
// crypto.Secret e no config.Config. A URL sai como está: o dono já a vê na
// API, e credenciais na URL são recusadas no cadastro. Da regra de conteúdo
// sai só o modo: o valor e o ponteiro são texto do dono.
func (s Spec) LogValue() slog.Value {
	nomes := make([]string, 0, len(s.Headers))
	for nome := range s.Headers {
		nomes = append(nomes, nome)
	}
	slices.Sort(nomes)
	attrs := []slog.Attr{
		slog.String("url", s.URL),
		slog.String("method", s.Method),
		slog.Duration("timeout", s.Timeout),
		slog.Int("expected_status", s.ExpectedStatus),
		slog.Duration("degraded_threshold", s.DegradedThreshold),
		slog.Any("headers", nomes),
	}
	if s.Kind != "" {
		attrs = append(attrs, slog.String("kind", string(s.Kind)))
	}
	if s.DNSRecordType != "" {
		attrs = append(attrs, slog.String("dns_record_type", s.DNSRecordType))
	}
	if s.Content != nil {
		attrs = append(attrs, slog.String("content_mode", string(s.Content.Mode)))
	}
	return slog.GroupValue(attrs...)
}

// Result é o que sai de uma sonda. Não tem campo para mensagem de erro, e é
// isso que impede que uma mensagem crua chegue ao banco (spec §4.2).
type Result struct {
	Status     Status
	Latency    time.Duration
	StatusCode int       // 0 quando não houve resposta
	ErrorKind  ErrorKind // "" quando não é down
	// CertNotAfter é a validade efetiva do certificado do host cadastrado,
	// lida dos handshakes verificados desta sonda. Zero: sem leitura (http,
	// IP literal, TLS não verificado ou só handshakes de outro host).
	CertNotAfter time.Time
	// Breakdown por fase (nil quando a fase não ocorreu na sonda).
	DNSMS  *int32
	TCPMS  *int32
	TLSMS  *int32
	TTFBMS *int32
}

// Probe faz uma requisição e a classifica. Nunca devolve erro: toda falha é
// um resultado, e o resultado é o produto.
//
// O prazo é do context, e vale para cabeçalho E corpo. A latência vai do
// envio ao fim da leitura do corpo, limitada a 64 KiB (spec §5.1), com a
// regra de conteúdo ou sem ela. A ordem é transporte, status, regra e
// lentidão: status errado segue http_status com qualquer corpo. A latência é
// medida pelo relógio monotônico real, e não pelo relógio injetado, porque
// o relógio falso dos testes não anda durante a sonda.
//
// Os handshakes TLS de todos os saltos são observados por um trace no
// context, e não por resp.TLS, que só mostra o último salto: um redirect para
// outro host leria o certificado alheio. A validade vale também quando a
// sonda sai down, se antes houve um handshake verificado do host cadastrado.
func Probe(ctx context.Context, client *http.Client, s Spec) Result {
	handshakes, coletados := coletorDeHandshakes()
	trace, fases := coletorDeTiming(handshakes)
	res := sondar(httptrace.WithClientTrace(ctx, trace), client, s)
	res.CertNotAfter = validadeLida(s.URL, coletados())
	res.DNSMS, res.TCPMS, res.TLSMS, res.TTFBMS = fases()
	return res
}

// coletorDeTiming compõe os hooks de httptrace preservando base (como
// coletorDeHandshakes) e mede DNS, TCP, TLS e TTFB sem alterar o
// comportamento das sondas que usam Transport mockado em testes.
func coletorDeTiming(base *httptrace.ClientTrace) (*httptrace.ClientTrace, func() (dns, tcp, tlsD, ttfb *int32)) {
	var (
		mu                               sync.Mutex
		dnsStart, tlsStart, reqStart     time.Time
		dnsTotal, tcpTotal, tlsTotal     time.Duration
		ttfbTotal                        time.Duration
		hasDNS, hasTCP, hasTLS, hasTTFB  bool
		ttfbDone                         bool
		connectStarts                    = map[string]time.Time{}
	)
	trace := &httptrace.ClientTrace{
		DNSStart: func(_ httptrace.DNSStartInfo) {
			mu.Lock()
			dnsStart = time.Now()
			mu.Unlock()
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			mu.Lock()
			if info.Err == nil && !dnsStart.IsZero() {
				dnsTotal += time.Since(dnsStart)
				hasDNS = true
			}
			dnsStart = time.Time{}
			mu.Unlock()
		},
		ConnectStart: func(network, addr string) {
			mu.Lock()
			connectStarts[network+"|"+addr] = time.Now()
			mu.Unlock()
		},
		ConnectDone: func(network, addr string, err error) {
			key := network + "|" + addr
			mu.Lock()
			start, ok := connectStarts[key]
			delete(connectStarts, key)
			if ok && err == nil {
				tcpTotal += time.Since(start)
				hasTCP = true
			}
			mu.Unlock()
		},
		TLSHandshakeStart: func() {
			mu.Lock()
			tlsStart = time.Now()
			mu.Unlock()
		},
		TLSHandshakeDone: func(estado tls.ConnectionState, err error) {
			if base != nil && base.TLSHandshakeDone != nil {
				base.TLSHandshakeDone(estado, err)
			}
			mu.Lock()
			if err == nil && !tlsStart.IsZero() {
				tlsTotal += time.Since(tlsStart)
				hasTLS = true
			}
			tlsStart = time.Time{}
			mu.Unlock()
		},
		GotConn: func(_ httptrace.GotConnInfo) {
			mu.Lock()
			reqStart = time.Now()
			ttfbDone = false
			mu.Unlock()
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			mu.Lock()
			if info.Err == nil && !ttfbDone {
				reqStart = time.Now()
			}
			mu.Unlock()
		},
		GotFirstResponseByte: func() {
			mu.Lock()
			if !reqStart.IsZero() && !ttfbDone {
				ttfbTotal += time.Since(reqStart)
				hasTTFB = true
				ttfbDone = true
			}
			mu.Unlock()
		},
	}
	fases := func() (dns, tcp, tlsD, ttfb *int32) {
		mu.Lock()
		defer mu.Unlock()
		return msPtr(dnsTotal, hasDNS), msPtr(tcpTotal, hasTCP), msPtr(tlsTotal, hasTLS), msPtr(ttfbTotal, hasTTFB)
	}
	return trace, fases
}

func msPtr(d time.Duration, ok bool) *int32 {
	if !ok {
		return nil
	}
	v := int32Limitado(d.Milliseconds())
	return &v
}

func sondar(ctx context.Context, client *http.Client, s Spec) Result {
	client, liberar := clienteDaSonda(client)
	defer liberar()
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()

	req, sondaPedeGzip, err := montarRequisicao(ctx, s)
	if err != nil {
		// A URL já foi validada no cadastro; chegar aqui é defeito, e o
		// resultado honesto é "não deu para sondar".
		return Result{Status: StatusDown, ErrorKind: KindUnknown}
	}

	inicio := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return Result{Status: StatusDown, Latency: time.Since(inicio), ErrorKind: Classify(err)}
	}
	defer resp.Body.Close()

	lido, err := lerCorpoDaResposta(resp, s, sondaPedeGzip)
	latencia := time.Since(inicio)
	if err != nil {
		return Result{Status: StatusDown, Latency: latencia, StatusCode: resp.StatusCode, ErrorKind: Classify(err)}
	}
	return veredito(s, resp.StatusCode, latencia, lido)
}

// montarRequisicao monta a requisição da sonda e diz se a própria sonda pediu
// gzip (e, portanto, precisa descomprimir).
func montarRequisicao(ctx context.Context, s Spec) (req *http.Request, sondaPedeGzip bool, err error) {
	req, err = http.NewRequestWithContext(ctx, s.Method, s.URL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	for nome, valor := range s.Headers {
		req.Header.Set(nome, valor)
	}
	// O transporte não pede gzip (safedial.DisableCompression): quem pede é a
	// sonda, para não baixar o corpo cru. Com regra, ela sempre pede e o
	// descomprime ela mesma (lerCorpoDaRegra); o cadastro recusa o
	// Accept-Encoding e o Range do dono. Sem regra, ela repete a guarda do
	// transporte do Go: só pede (e só descomprime) se o dono não negociou a
	// codificação nem pediu uma fatia, porque a fatia de um gzip não abre
	// sozinha.
	sondaPedeGzip = s.Content != nil || !donoNegociaCorpo(req.Header)
	if sondaPedeGzip {
		req.Header.Set("Accept-Encoding", safedial.AcceptEncodingDaSonda)
	}
	return req, sondaPedeGzip, nil
}

// corpoLido é o que a leitura da resposta entrega ao veredito: o corpo só
// existe quando há regra de conteúdo.
type corpoLido struct {
	corpo    []byte
	cortado  bool
	ilegivel bool
}

// lerCorpoDaResposta lê (ou só drena) o corpo da resposta conforme a sonda
// tenha regra de conteúdo e tenha pedido gzip.
func lerCorpoDaResposta(resp *http.Response, s Spec, sondaPedeGzip bool) (corpoLido, error) {
	var (
		lido corpoLido
		err  error
	)
	switch {
	case s.Content != nil:
		lido.corpo, lido.cortado, lido.ilegivel, err = lerCorpoDaRegra(resp)
	case sondaPedeGzip:
		err = drenarSemRegra(resp)
	default:
		err = drenarCru(resp.Body)
	}
	return lido, err
}

// veredito classifica uma resposta lida até o fim, na ordem status, regra de
// conteúdo e lentidão: status errado segue http_status com qualquer corpo.
func veredito(s Spec, statusCode int, latencia time.Duration, lido corpoLido) Result {
	if statusCode != s.ExpectedStatus {
		return Result{Status: StatusDown, Latency: latencia, StatusCode: statusCode, ErrorKind: KindHTTPStatus}
	}
	if s.Content != nil {
		kind := KindContentEncoding
		if !lido.ilegivel {
			kind = avaliarConteudo(*s.Content, lido.corpo, lido.cortado)
		}
		if kind != "" {
			return Result{Status: StatusDown, Latency: latencia, StatusCode: statusCode, ErrorKind: kind}
		}
	}
	if s.DegradedThreshold > 0 && latencia > s.DegradedThreshold {
		return Result{Status: StatusDegraded, Latency: latencia, StatusCode: statusCode}
	}
	return Result{Status: StatusUp, Latency: latencia, StatusCode: statusCode}
}

// clienteDaSonda devolve uma cópia de modelo com um transporte só desta sonda,
// e a função que o encerra.
//
// Desde o Go 1.23 o net/http disca com context.WithoutCancel: o prazo da
// sonda não chega ao dial, e o dial que ela abandona segue vivo (num handshake
// TLS mudo, para sempre, com socket e goroutines). CloseIdleConnections
// cancela os dials que ninguém mais espera, efeito que a documentação não
// promete; por isso o safedial também põe teto no dial e no handshake.
//
// O transporte é da sonda, e não compartilhado, porque CloseIdleConnections
// num transporte comum fecharia a conexão HTTP/2 que outra sonda acabou de
// abrir e ainda não usou (o net/http a põe no pool antes do primeiro stream):
// essa sonda discaria de novo, com latência dobrada. O Clone monta pool HTTP/2
// próprio e mantém a configuração TLS do modelo. Na primeira chamada, ele
// também liga o HTTP/2 no próprio modelo (nextProtoOnce), o que é inofensivo:
// o modelo nunca disca.
//
// Um RoundTripper que não seja *http.Transport (só em testes) é usado como
// está: não há o que clonar.
func clienteDaSonda(modelo *http.Client) (*http.Client, func()) {
	base, ok := modelo.Transport.(*http.Transport)
	if !ok {
		return modelo, func() {}
	}
	proprio := base.Clone()
	client := *modelo
	client.Transport = proprio
	return &client, proprio.CloseIdleConnections
}

// donoNegociaCorpo diz se os headers do dono já decidem a forma do corpo: com
// Accept-Encoding ou Range dele, o transporte do Go não pedia gzip nem
// descomprimia, e a sonda sem regra faz o mesmo.
func donoNegociaCorpo(h http.Header) bool {
	return h.Get("Accept-Encoding") != "" || h.Get("Range") != ""
}
