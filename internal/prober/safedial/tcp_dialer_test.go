package safedial_test

import (
	"context"
	"errors"
	"net"
	"net/http/httptrace"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

func TestDialerBlocksInternalAndAllowsExplicitLoopback(t *testing.T) {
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

	// Produção: bloqueia loopback.
	prod := safedial.NewDialer(nil)
	if _, err := prod.DialTCP(t.Context(), ap.String()); !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("prod DialTCP(%s) erro = %v, queria ErrBlocked", ap, err)
	}

	// Single-label também é barrado antes do DNS.
	if _, err := prod.DialTCP(t.Context(), "db:5432"); !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("prod DialTCP(db:5432) erro = %v, queria ErrBlocked", err)
	}

	// Teste: libera apenas a porta do listener.
	testDialer := safedial.NewDialerAllowing(ap)
	var connectDone atomic.Int32
	trace := &httptrace.ClientTrace{
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				connectDone.Add(1)
			}
		},
	}
	ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(t.Context(), trace), 2*time.Second)
	defer cancel()
	conn, err := testDialer.DialTCP(ctx, ap.String())
	if err != nil {
		t.Fatalf("DialTCP(%s) falhou: %v", ap, err)
	}
	_ = conn.Close()
	if connectDone.Load() == 0 {
		t.Error("ConnectDone não disparou no DialTCP")
	}

	// Outra porta no mesmo 127.0.0.1 continua bloqueada.
	outraPorta := netip.AddrPortFrom(ap.Addr(), ap.Port()+1)
	if outraPorta.Port() == 0 {
		outraPorta = netip.AddrPortFrom(ap.Addr(), 1)
	}
	if _, err := testDialer.DialTCP(t.Context(), outraPorta.String()); !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("DialTCP(%s) em porta não liberada erro = %v, queria ErrBlocked", outraPorta, err)
	}

	// Faixa de hospedagem vence a exceção de porta.
	hospedagem := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	blockedHost := safedial.NewDialerAllowingBlocking(hospedagem, ap)
	if _, err := blockedHost.DialTCP(t.Context(), ap.String()); !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("DialTCP com faixa de hospedagem erro = %v, queria ErrBlocked", err)
	}
}

func TestDialerFiresDNSTraceHooksAndBlocksRebinding(t *testing.T) {
	resolverEntrega(t, "127.0.0.1")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ap := netip.MustParseAddrPort(ln.Addr().String())

	var dnsStart, dnsDone atomic.Int32
	trace := &httptrace.ClientTrace{
		DNSStart: func(_ httptrace.DNSStartInfo) { dnsStart.Add(1) },
		DNSDone:  func(_ httptrace.DNSDoneInfo) { dnsDone.Add(1) },
	}
	d := safedial.NewDialer(nil)
	ctx := httptrace.WithClientTrace(t.Context(), trace)
	_, err = d.DialTCP(ctx, nomeInterno+":"+strconv.Itoa(int(ap.Port())))
	if !errors.Is(err, safedial.ErrBlocked) {
		t.Fatalf("DialTCP para nome resolvendo em 127.0.0.1: erro = %v, queria ErrBlocked", err)
	}
	if dnsStart.Load() != 1 || dnsDone.Load() != 1 {
		t.Errorf("hooks DNS = (%d, %d), queria (1, 1)", dnsStart.Load(), dnsDone.Load())
	}
}

func TestIsBlockedDNSHost(t *testing.T) {
	casos := []struct {
		host     string
		bloqueia bool
	}{
		{"example.com", false},
		{"sub.example.org.", false},
		{"localhost", true},
		{"api.localhost", true},
		{"db.local", true},
		{"servico.internal", true},
		{"metadata.google.internal", true},
		{"nas.home.arpa", true},
		{"home.arpa", true},
		{"db", true},
		{"intranet.", true},
		{"8.8.8.8", true},
		{"127.0.0.1", true},
		{"2001:4860:4860::8888", true},
		{"2130706433", true},
		{"0x7f.1", true},
		{"", true},
	}
	for _, tc := range casos {
		if got := safedial.IsBlockedDNSHost(tc.host); got != tc.bloqueia {
			t.Errorf("IsBlockedDNSHost(%q) = %v, queria %v", tc.host, got, tc.bloqueia)
		}
	}
}
