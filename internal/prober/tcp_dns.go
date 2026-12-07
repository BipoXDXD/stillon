package prober

import (
	"context"
	"fmt"
	"net"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/targets"
)

// DNSResolver abstrai *net.Resolver para permitir testes determinísticos sem
// rede nas sondas DNS.
type DNSResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// ProbeTCP executa uma sonda TCP (tcp://host:port) usando safedial (anti-SSRF e
// anti-DNS-rebinding), fecha a conexão limpa e devolve o resultado com DNSMS e
// TCPMS quando medidos.
func ProbeTCP(ctx context.Context, dialer *safedial.Dialer, s Spec) Result {
	host, port, ok := parseTCPAddress(s.URL)
	if !ok || safedial.HostInstavelNoIDNA(s.URL) {
		return Result{Status: StatusDown, ErrorKind: KindBlocked}
	}
	if dialer == nil {
		return Result{Status: StatusDown, ErrorKind: KindUnknown}
	}

	trace, fases := coletorDeTiming(nil)
	ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(ctx, trace), s.Timeout)
	defer cancel()

	inicio := time.Now()
	conn, err := dialer.DialTCP(ctx, net.JoinHostPort(host, port))
	latencia := time.Since(inicio)
	dnsMS, tcpMS, _, _ := fases()
	if err != nil {
		return Result{Status: StatusDown, Latency: latencia, ErrorKind: Classify(err), DNSMS: dnsMS, TCPMS: tcpMS}
	}
	_ = conn.Close()
	return vereditoSimples(s, latencia, dnsMS, tcpMS)
}

// ProbeDNS executa uma sonda DNS (dns://hostname) para A, AAAA, CNAME, TXT ou
// MX, rejeitando nomes locais/internos/IPs literais antes da consulta.
func ProbeDNS(ctx context.Context, resolver DNSResolver, s Spec) Result {
	host, ok := parseDNSHost(s.URL)
	if !ok || safedial.HostInstavelNoIDNA(s.URL) || safedial.IsBlockedDNSHost(host) {
		return Result{Status: StatusDown, ErrorKind: KindBlocked}
	}
	canon, ok := safedial.DialedHost(host)
	if !ok {
		return Result{Status: StatusDown, ErrorKind: KindBlocked}
	}
	canon = strings.TrimRight(canon, ".")
	if resolver == nil {
		resolver = net.DefaultResolver
	}

	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()

	inicio := time.Now()
	matched, errKind, err := consultarDNS(ctx, resolver, canon, strings.ToUpper(strings.TrimSpace(s.DNSRecordType)), strings.TrimSpace(s.DNSExpected))
	latencia := time.Since(inicio)
	if err != nil {
		return Result{Status: StatusDown, Latency: latencia, ErrorKind: Classify(err)}
	}
	dnsMS := msPtr(latencia, true)
	if !matched {
		return Result{Status: StatusDown, Latency: latencia, ErrorKind: errKind, DNSMS: dnsMS}
	}
	return vereditoSimples(s, latencia, dnsMS, nil)
}

func vereditoSimples(s Spec, latencia time.Duration, dnsMS, tcpMS *int32) Result {
	status := StatusUp
	if s.DegradedThreshold > 0 && latencia > s.DegradedThreshold {
		status = StatusDegraded
	}
	return Result{Status: status, Latency: latencia, DNSMS: dnsMS, TCPMS: tcpMS}
}

func parseTCPAddress(raw string) (host, port string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != string(targets.KindTCP) || u.User != nil {
		return "", "", false
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	host, port = u.Hostname(), u.Port()
	if host == "" || port == "" {
		return "", "", false
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return "", "", false
	}
	return host, port, true
}

func parseDNSHost(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != string(targets.KindDNS) || u.User != nil || u.Port() != "" {
		return "", false
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	host := strings.TrimRight(u.Hostname(), ".")
	if host == "" {
		return "", false
	}
	return host, true
}

func consultarDNS(ctx context.Context, r DNSResolver, host, recordType, expected string) (ok bool, failKind ErrorKind, err error) {
	switch targets.DNSRecordType(recordType) {
	case targets.DNSA:
		return consultarDNSIPs(ctx, r, "ip4", host, expected)
	case targets.DNSAAAA:
		return consultarDNSIPs(ctx, r, "ip6", host, expected)
	case targets.DNSCNAME:
		cname, err := r.LookupCNAME(ctx, host)
		if err != nil {
			return false, "", err
		}
		if strings.TrimSpace(cname) == "" {
			return false, KindDNS, nil
		}
		if expected != "" && normalizarNomeDNS(cname) != normalizarNomeDNS(expected) {
			return false, KindDNSMismatch, nil
		}
		return true, "", nil
	case targets.DNSTXT:
		txts, err := r.LookupTXT(ctx, host)
		if err != nil {
			return false, "", err
		}
		if len(txts) == 0 {
			return false, KindDNS, nil
		}
		if expected != "" && !slices.Contains(txts, expected) {
			return false, KindDNSMismatch, nil
		}
		return true, "", nil
	case targets.DNSMX:
		mxs, err := r.LookupMX(ctx, host)
		if err != nil {
			return false, "", err
		}
		if len(mxs) == 0 {
			return false, KindDNS, nil
		}
		if expected != "" && !correspondeMX(mxs, expected) {
			return false, KindDNSMismatch, nil
		}
		return true, "", nil
	default:
		return false, KindUnknown, nil
	}
}

func consultarDNSIPs(ctx context.Context, r DNSResolver, network, host, expected string) (bool, ErrorKind, error) {
	ips, err := r.LookupNetIP(ctx, network, host)
	if err != nil {
		return false, "", err
	}
	if len(ips) == 0 {
		return false, KindDNS, nil
	}
	if expected == "" {
		return true, "", nil
	}
	if expIP, parseErr := netip.ParseAddr(expected); parseErr == nil {
		expIP = expIP.Unmap()
		for _, ip := range ips {
			if ip.Unmap() == expIP {
				return true, "", nil
			}
		}
		return false, KindDNSMismatch, nil
	}
	for _, ip := range ips {
		if strings.EqualFold(ip.String(), expected) {
			return true, "", nil
		}
	}
	return false, KindDNSMismatch, nil
}

func normalizarNomeDNS(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

func correspondeMX(mxs []*net.MX, expected string) bool {
	alvo := normalizarNomeDNS(expected)
	for _, mx := range mxs {
		host := normalizarNomeDNS(mx.Host)
		if host == alvo || fmt.Sprintf("%d %s", mx.Pref, host) == alvo {
			return true
		}
	}
	return false
}
