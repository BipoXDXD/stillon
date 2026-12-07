package prober

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/targets"
)

type fakeDNSResolver struct {
	ips   map[string][]netip.Addr
	cname map[string]string
	txt   map[string][]string
	mx    map[string][]*net.MX
	err   error
	delay time.Duration
}

func (f *fakeDNSResolver) esperar(ctx context.Context) error {
	if f.delay <= 0 {
		return nil
	}
	select {
	case <-time.After(f.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeDNSResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if err := f.esperar(ctx); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.ips[network+":"+host], nil
}

func (f *fakeDNSResolver) LookupCNAME(ctx context.Context, host string) (string, error) {
	if err := f.esperar(ctx); err != nil {
		return "", err
	}
	if f.err != nil {
		return "", f.err
	}
	return f.cname[host], nil
}

func (f *fakeDNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if err := f.esperar(ctx); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.txt[name], nil
}

func (f *fakeDNSResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if err := f.esperar(ctx); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.mx[name], nil
}

func TestProbeHTTPBreakdown(t *testing.T) {
	t.Run("HTTP em IP literal preenche TCPMS e TTFBMS, mantendo DNSMS e TLSMS nil", func(t *testing.T) {
		srv, client := servidor(t, func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(15 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		})
		res := Probe(t.Context(), client, especificacao(srv.URL))
		if res.Status != StatusUp {
			t.Fatalf("Status = %q, queria up", res.Status)
		}
		if res.DNSMS != nil {
			t.Errorf("DNSMS = %d, queria nil para IP literal", *res.DNSMS)
		}
		if res.TLSMS != nil {
			t.Errorf("TLSMS = %d, queria nil para HTTP sem TLS", *res.TLSMS)
		}
		if res.TCPMS == nil || *res.TCPMS < 0 {
			t.Errorf("TCPMS = %v, queria >= 0", res.TCPMS)
		}
		if res.TTFBMS == nil || *res.TTFBMS < 10 {
			t.Errorf("TTFBMS = %v, queria >= 10 ms", res.TTFBMS)
		}
	})

	t.Run("HTTPS em IP literal preenche TCPMS, TLSMS e TTFBMS", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		client := safedial.NewClientAllowing(0, enderecoDe(t, srv))
		tr := client.Transport.(*http.Transport)
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig

		res := Probe(t.Context(), client, especificacao(srv.URL))
		if res.Status != StatusUp {
			t.Fatalf("Status = %q, queria up (err=%q)", res.Status, res.ErrorKind)
		}
		if res.TCPMS == nil || res.TLSMS == nil || res.TTFBMS == nil {
			t.Errorf("esperava TCPMS, TLSMS e TTFBMS preenchidos: tcp=%v tls=%v ttfb=%v", res.TCPMS, res.TLSMS, res.TTFBMS)
		}
		if res.DNSMS != nil {
			t.Errorf("DNSMS = %d, queria nil para IP literal", *res.DNSMS)
		}
	})
}

func TestProbeTCP(t *testing.T) {
	t.Run("TCP com porta aberta sai up e mede TCPMS", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()

		ap := netip.MustParseAddrPort(ln.Addr().String())
		dialer := safedial.NewDialerAllowing(ap)
		res := ProbeTCP(t.Context(), dialer, Spec{
			Kind:    targets.KindTCP,
			URL:     "tcp://" + ap.String(),
			Timeout: 2 * time.Second,
		})
		if res.Status != StatusUp || res.ErrorKind != "" {
			t.Fatalf("res = %+v, queria up", res)
		}
		if res.TCPMS == nil || *res.TCPMS < 0 {
			t.Errorf("TCPMS = %v, queria >= 0", res.TCPMS)
		}
		if res.TLSMS != nil || res.TTFBMS != nil {
			t.Errorf("TLSMS/TTFBMS devem ser nil em TCP: %v / %v", res.TLSMS, res.TTFBMS)
		}
	})

	t.Run("TCP acima do limiar sai degraded", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
		ap := netip.MustParseAddrPort(ln.Addr().String())
		dialer := safedial.NewDialerAllowing(ap)
		res := ProbeTCP(t.Context(), dialer, Spec{
			Kind:              targets.KindTCP,
			URL:               "tcp://" + ap.String(),
			Timeout:           2 * time.Second,
			DegradedThreshold: 1 * time.Nanosecond,
		})
		if res.Status != StatusDegraded {
			t.Fatalf("Status = %q, queria degraded", res.Status)
		}
	})

	t.Run("TCP com IP privado/bloqueado falha como blocked", func(t *testing.T) {
		dialer := safedial.NewDialer(nil)
		for _, u := range []string{"tcp://127.0.0.1:80", "tcp://169.254.169.254:80", "tcp://10.0.0.1:5432", "tcp://db:5432"} {
			res := ProbeTCP(t.Context(), dialer, Spec{
				Kind:    targets.KindTCP,
				URL:     u,
				Timeout: time.Second,
			})
			if res.Status != StatusDown || res.ErrorKind != KindBlocked {
				t.Errorf("%s: res = %+v, queria down/blocked", u, res)
			}
		}
	})

	t.Run("TCP com porta fechada falha como conn_refused", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ap := netip.MustParseAddrPort(ln.Addr().String())
		_ = ln.Close()

		dialer := safedial.NewDialerAllowing(ap)
		res := ProbeTCP(t.Context(), dialer, Spec{
			Kind:    targets.KindTCP,
			URL:     "tcp://" + ap.String(),
			Timeout: 2 * time.Second,
		})
		if res.Status != StatusDown || res.ErrorKind != KindConnRefused {
			t.Fatalf("res = %+v, queria down/conn_refused", res)
		}
	})
}

func TestProbeDNS(t *testing.T) {
	t.Run("rejeita nomes bloqueados e IPs literais no sondador como blocked", func(t *testing.T) {
		r := &fakeDNSResolver{}
		for _, host := range []string{
			"dns://db.local",
			"dns://metadata.google.internal",
			"dns://api.localhost",
			"dns://nas.home.arpa",
			"dns://intranet",
			"dns://8.8.8.8",
			"dns://[2001:4860:4860::8888]",
			"dns://example.com:53",
		} {
			res := ProbeDNS(t.Context(), r, Spec{
				Kind:          targets.KindDNS,
				URL:           host,
				Timeout:       time.Second,
				DNSRecordType: "A",
			})
			if res.Status != StatusDown || res.ErrorKind != KindBlocked {
				t.Errorf("%s: res = %+v, queria down/blocked", host, res)
			}
		}
	})

	t.Run("consulta A, AAAA, CNAME, TXT e MX com e sem dns_expected", func(t *testing.T) {
		r := &fakeDNSResolver{
			ips: map[string][]netip.Addr{
				"ip4:example.com": {netip.MustParseAddr("93.184.216.34")},
				"ip6:example.com": {netip.MustParseAddr("2606:2800:220:1:248:1893:25c8:1946")},
			},
			cname: map[string]string{"www.example.com": "example.com."},
			txt:   map[string][]string{"example.com": {"v=spf1 -all"}},
			mx:    map[string][]*net.MX{"example.com": {{Host: "mail.example.com.", Pref: 10}}},
		}

		// A: sucesso com match e falha com dns_mismatch
		res := ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "A", DNSExpected: "93.184.216.34"})
		if res.Status != StatusUp || res.DNSMS == nil {
			t.Fatalf("A match: res = %+v", res)
		}
		if res.TCPMS != nil || res.TLSMS != nil || res.TTFBMS != nil {
			t.Errorf("fases não-DNS devem ser nil: %+v", res)
		}
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "A", DNSExpected: "1.1.1.1"})
		if res.Status != StatusDown || res.ErrorKind != KindDNSMismatch {
			t.Errorf("A mismatch: res = %+v, queria down/dns_mismatch", res)
		}

		// AAAA
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "AAAA", DNSExpected: "2606:2800:0220:0001:0248:1893:25c8:1946"})
		if res.Status != StatusUp {
			t.Errorf("AAAA match canônico: res = %+v", res)
		}

		// CNAME (ignora ponto final e caixa)
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://www.example.com", Timeout: time.Second, DNSRecordType: "CNAME", DNSExpected: "Example.COM"})
		if res.Status != StatusUp {
			t.Errorf("CNAME match: res = %+v", res)
		}

		// TXT
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "TXT", DNSExpected: "v=spf1 -all"})
		if res.Status != StatusUp {
			t.Errorf("TXT match: res = %+v", res)
		}
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "TXT", DNSExpected: "outro"})
		if res.Status != StatusDown || res.ErrorKind != KindDNSMismatch {
			t.Errorf("TXT mismatch: res = %+v", res)
		}

		// MX (aceita host ou "pref host")
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "MX", DNSExpected: "mail.example.com"})
		if res.Status != StatusUp {
			t.Errorf("MX host match: res = %+v", res)
		}
		res = ProbeDNS(t.Context(), r, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "MX", DNSExpected: "10 mail.example.com."})
		if res.Status != StatusUp {
			t.Errorf("MX pref+host match: res = %+v", res)
		}
	})

	t.Run("erro de DNS vira dns e timeout vira timeout", func(t *testing.T) {
		rErr := &fakeDNSResolver{err: &net.DNSError{Err: "no such host", Name: "example.com", IsNotFound: true}}
		res := ProbeDNS(t.Context(), rErr, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: time.Second, DNSRecordType: "A"})
		if res.Status != StatusDown || res.ErrorKind != KindDNS {
			t.Errorf("DNS not found: res = %+v, queria down/dns", res)
		}

		rTimeout := &fakeDNSResolver{delay: 200 * time.Millisecond}
		res = ProbeDNS(t.Context(), rTimeout, Spec{Kind: targets.KindDNS, URL: "dns://example.com", Timeout: 20 * time.Millisecond, DNSRecordType: "A"})
		if res.Status != StatusDown || res.ErrorKind != KindTimeout {
			t.Errorf("DNS timeout: res = %+v, queria down/timeout", res)
		}
	})
}

func TestParamsDoCheck_PropagatesBreakdown(t *testing.T) {
	dns, tcp, tlsD, ttfb := int32(4), int32(12), int32(25), int32(40)
	p := paramsDoCheck(uuid.New(), uuid.New(), time.Now(), Result{
		Status:  StatusUp,
		Latency: 81 * time.Millisecond,
		DNSMS:   &dns,
		TCPMS:   &tcp,
		TLSMS:   &tlsD,
		TTFBMS:  &ttfb,
	})
	if p.DnsMS == nil || *p.DnsMS != 4 || p.TcpMS == nil || *p.TcpMS != 12 ||
		p.TlsMS == nil || *p.TlsMS != 25 || p.TtfbMS == nil || *p.TtfbMS != 40 {
		t.Errorf("paramsDoCheck breakdown = (%v, %v, %v, %v)", p.DnsMS, p.TcpMS, p.TlsMS, p.TtfbMS)
	}
	if strings.Contains(string(KindDNSMismatch), " ") {
		t.Fatal("KindDNSMismatch inválido")
	}
}
