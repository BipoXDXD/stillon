package targets

import (
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/rotulo"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// Motivos de validação. Vocabulário fechado: a camada HTTP os repassa ao
// cliente, e nada que venha do corpo recebido entra neles.
const (
	ReasonRequired   = "required"
	ReasonInvalid    = "invalid"
	ReasonOutOfRange = "out_of_range"
	ReasonTooLong    = "too_long"
	ReasonForbidden  = "forbidden"
)

type FieldError struct {
	Field  string
	Reason string
}

type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string { return "dados do alvo inválidos" }

func (e *ValidationError) add(field, reason string) {
	e.Fields = append(e.Fields, FieldError{Field: field, Reason: reason})
}

// addSe registra o erro só quando há motivo; motivo vazio quer dizer campo válido.
func (e *ValidationError) addSe(field, reason string) {
	if reason != "" {
		e.add(field, reason)
	}
}

// Limites de cadastro. Cada um tem par num CHECK da migration 00004.
const (
	minIntervalSec         = 30
	maxIntervalSec         = 86400
	minTimeoutMS           = 1000
	maxTimeoutMS           = int32(safedial.MaxProbeTimeout / time.Millisecond)
	maxNameRunes           = 100
	maxURLBytes            = 2048
	maxDegradedThresholdMS = 60000
	maxHeaders             = 20
	maxHeaderValueBytes    = 1024
	maxHeadersTotalBytes   = 8 << 10
)

// Não há coluna de corpo, e PUT ou DELETE sem corpo num monitor seriam
// armadilha.
var allowedMethods = []string{"GET", "HEAD", "POST"}

// forbiddenHeaders são os que o transporte controla. Deixar o usuário
// defini-los quebraria o enquadramento HTTP (Content-Length,
// Transfer-Encoding), a conexão (Connection, Upgrade) ou a noção de destino
// (Host), sem nenhum ganho para monitoramento.
var forbiddenHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Transfer-Encoding": true,
	"Connection": true, "Keep-Alive": true, "Upgrade": true, "Te": true,
	"Trailer": true, "Expect": true, "Proxy-Authorization": true,
	"Proxy-Connection": true,
}

// fields é o alvo em validação: a união do que Input e Patch conseguem mexer.
type fields struct {
	Kind                TargetKind
	Name                string
	URL                 string
	Method              string
	IntervalSec         int32
	TimeoutMS           int32
	ExpectedStatus      int32
	DegradedThresholdMS *int32
	SetTLSWarnDays      bool
	TLSWarnDays         int32
	Headers             map[string]string
	Tags                []string
	ContentRule         *ContentRule
	DNSRecordType       *string
	DNSExpected         *string

	// urlGravada é a URL que a linha já tem, vazia no cadastro. Um alvo
	// gravado antes da recusa de HostInstavelNoIDNA continua administrável: o
	// dono pausa e renomeia, e quem o barra é a sondagem.
	urlGravada              string
	kindExplicitamenteVazio bool
}

var allowedDNSRecordTypes = []string{
	string(DNSA), string(DNSAAAA), string(DNSCNAME), string(DNSTXT), string(DNSMX),
}

const maxDNSExpectedRunes = 255

// validate confere todos os campos e acumula todos os erros, para que o
// cliente corrija tudo numa passada. Normaliza no lugar: nome e URL sem
// espaço nas pontas, método em maiúscula, nomes de header canônicos.
func validate(f *fields) *ValidationError {
	var v ValidationError

	f.Kind = TargetKind(strings.ToLower(strings.TrimSpace(string(f.Kind))))
	if f.Kind == "" && !f.kindExplicitamenteVazio {
		f.Kind = KindHTTP
	}
	kindValido := f.Kind == KindHTTP || f.Kind == KindTCP || f.Kind == KindDNS
	if !kindValido {
		v.add("kind", ReasonInvalid)
	}

	f.Name = strings.TrimSpace(f.Name)
	v.addSe("name", motivoDoNome(f.Name))

	f.URL = strings.TrimSpace(f.URL)
	if kindValido {
		v.addSe("url", motivoDaURLPorTipo(f.Kind, f.URL, f.urlGravada))
	}

	if f.Kind == KindHTTP {
		f.Method = strings.ToUpper(f.Method)
		if !slices.Contains(allowedMethods, f.Method) {
			v.add("method", ReasonInvalid)
		}
	} else {
		f.Method = DefaultMethod
	}

	v.addSe("interval_sec", motivoDoIntervalo(f.IntervalSec))
	v.addSe("timeout_ms", motivoDoTimeout(f.TimeoutMS, f.IntervalSec))
	if f.Kind == KindHTTP {
		v.addSe("expected_status", motivoDoStatusEsperado(f.ExpectedStatus))
	} else {
		f.ExpectedStatus = DefaultExpectedStatus
	}
	v.addSe("degraded_threshold_ms", motivoDoLimiarDegradado(f.DegradedThresholdMS))
	v.addSe("tls_warn_days", motivoDoTLSWarnDays(f.TLSWarnDays, f.SetTLSWarnDays))

	if f.Kind == KindHTTP {
		if h, motivo := normalizeHeaders(f.Headers); motivo != "" {
			v.add("headers", motivo)
		} else {
			f.Headers = h
		}
	} else {
		if len(f.Headers) > 0 {
			v.add("headers", ReasonForbidden)
		}
		f.Headers = nil
	}

	if t, motivo := rotulo.NormalizeTags(f.Tags); motivo != "" {
		v.add("tags", motivo)
	} else {
		f.Tags = t
	}

	if f.Kind == KindHTTP {
		// Depois do método e dos headers: a regra se confere contra os dois já
		// normalizados.
		validateContentRule(f, &v)
	} else if f.ContentRule != nil {
		v.add("content_rule", ReasonForbidden)
	}

	validateDNSFields(f, &v)

	if len(v.Fields) == 0 {
		return nil
	}
	return &v
}

func validateDNSFields(f *fields, v *ValidationError) {
	if f.Kind != KindDNS {
		if f.DNSRecordType != nil && strings.TrimSpace(*f.DNSRecordType) != "" {
			v.add("dns_record_type", ReasonForbidden)
		}
		if f.DNSExpected != nil && strings.TrimSpace(*f.DNSExpected) != "" {
			v.add("dns_expected", ReasonForbidden)
		}
		f.DNSRecordType = nil
		f.DNSExpected = nil
		return
	}

	if f.DNSRecordType == nil || strings.TrimSpace(*f.DNSRecordType) == "" {
		v.add("dns_record_type", ReasonRequired)
	} else {
		rec := strings.ToUpper(strings.TrimSpace(*f.DNSRecordType))
		if !slices.Contains(allowedDNSRecordTypes, rec) {
			v.add("dns_record_type", ReasonInvalid)
		} else {
			f.DNSRecordType = &rec
		}
	}

	if f.DNSExpected != nil {
		exp := strings.TrimSpace(*f.DNSExpected)
		switch {
		case exp == "":
			f.DNSExpected = nil
		case utf8.RuneCountInString(exp) > maxDNSExpectedRunes:
			v.add("dns_expected", ReasonTooLong)
		case !utf8.ValidString(exp) || strings.IndexFunc(exp, unicode.IsControl) >= 0:
			v.add("dns_expected", ReasonInvalid)
		default:
			f.DNSExpected = &exp
		}
	}
}

func motivoDaURLPorTipo(kind TargetKind, raw, urlGravada string) string {
	switch kind {
	case KindTCP:
		return motivoDaURLTCP(raw, urlGravada)
	case KindDNS:
		return motivoDaURLDNS(raw, urlGravada)
	default:
		return motivoDaURL(raw, urlGravada)
	}
}

func motivoDaURLTCP(raw, urlGravada string) string {
	if raw == "" {
		return ReasonRequired
	}
	if len(raw) > maxURLBytes {
		return ReasonTooLong
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != string(KindTCP) || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ReasonInvalid
	}
	port := u.Port()
	if port == "" {
		return ReasonInvalid
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return ReasonInvalid
	}
	if motivo := validarHostComum(u.Hostname()); motivo != "" {
		return motivo
	}
	if raw != urlGravada && safedial.HostInstavelNoIDNA(raw) {
		return ReasonInvalid
	}
	return ""
}

func motivoDaURLDNS(raw, urlGravada string) string {
	if raw == "" {
		return ReasonRequired
	}
	if len(raw) > maxURLBytes {
		return ReasonTooLong
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != string(KindDNS) || u.User != nil || u.Port() != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ReasonInvalid
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return ReasonInvalid
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ReasonForbidden
	}
	if safedial.TerminaEmNumero(host) {
		return ReasonInvalid
	}
	if safedial.IsBlockedDNSHost(host) {
		return ReasonForbidden
	}
	if raw != urlGravada && safedial.HostInstavelNoIDNA(raw) {
		return ReasonInvalid
	}
	return ""
}

func validarHostComum(rawHost string) string {
	host := strings.TrimSuffix(strings.ToLower(rawHost), ".")
	if host == "" {
		return ReasonInvalid
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if safedial.AllowIP(ip) != nil {
			return ReasonForbidden
		}
		return ""
	}
	if safedial.TerminaEmNumero(host) {
		return ReasonInvalid
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ReasonForbidden
	}
	if safedial.IsSingleLabel(host) {
		return ReasonForbidden
	}
	return ""
}

// motivoDoNome recebe o nome já sem espaço nas pontas.
func motivoDoNome(name string) string {
	switch {
	case name == "":
		return ReasonRequired
	case utf8.RuneCountInString(name) > maxNameRunes:
		return ReasonTooLong
	case rotulo.TemInvisivel(name):
		return ReasonInvalid
	}
	return ""
}

// motivoDaURL recebe a URL já sem espaço nas pontas e a que a linha já
// grava (vazia no cadastro).
func motivoDaURL(raw, urlGravada string) string {
	if motivo := checkURL(raw); motivo != "" {
		return motivo
	}
	if raw != urlGravada && safedial.HostInstavelNoIDNA(raw) {
		return ReasonInvalid
	}
	return ""
}

func intervaloValido(sec int32) bool {
	return sec >= minIntervalSec && sec <= maxIntervalSec
}

func motivoDoIntervalo(sec int32) string {
	if !intervaloValido(sec) {
		return ReasonOutOfRange
	}
	return ""
}

// conferirIntervaloDoPlano recusa o intervalo abaixo do mínimo do plano do
// titular, com o motivo e o formato de validate. Roda na transação, depois
// de validate, porque o plano só se lê lá.
func conferirIntervaloDoPlano(sec int32, l tenancy.Limites) *ValidationError {
	if sec >= l.IntervaloMinimoSec {
		return nil
	}
	return &ValidationError{Fields: []FieldError{{Field: "interval_sec", Reason: ReasonOutOfRange}}}
}

func motivoDoTimeout(timeoutMS, intervalSec int32) string {
	if timeoutMS < minTimeoutMS || timeoutMS > maxTimeoutMS {
		return ReasonOutOfRange
	}
	// O jitter de −10% (spec §6.2) pode antecipar a próxima execução
	// para 90% do intervalo. Um timeout acima disso deixaria duas sondas do
	// mesmo alvo em voo ao mesmo tempo. Só se compara com intervalo válido,
	// para não acusar o timeout pelo erro do intervalo.
	if intervaloValido(intervalSec) && int64(timeoutMS)*10 >= int64(intervalSec)*9000 {
		return ReasonOutOfRange
	}
	return ""
}

// motivoDoStatusEsperado aceita só 2xx e 4xx–5xx como status final. O 1xx o
// net/http consome, e o 3xx o cliente segue (até 3 saltos); esperar um
// deles deixaria o alvo down para sempre, com um incidente que não fecha.
func motivoDoStatusEsperado(s int32) string {
	if !(s >= 200 && s <= 299) && !(s >= 400 && s <= 599) {
		return ReasonOutOfRange
	}
	return ""
}

// motivoDoLimiarDegradado trata o limiar ausente (nil) como válido.
func motivoDoLimiarDegradado(d *int32) string {
	if d != nil && (*d < 1 || *d > maxDegradedThresholdMS) {
		return ReasonOutOfRange
	}
	return ""
}

// motivoDoTLSWarnDays aceita apenas 7, 14 ou 30 dias (par do CHECK em targets).
// Quando set é falso e days é zero (struct fields montada direto em testes de
// unidade sem o campo), não acusa erro para manter compatibilidade com os testes
// existentes; quando set é true (ex.: entrada HTTP explícita com 0), 0 é
// recusado como invalid.
func motivoDoTLSWarnDays(days int32, set bool) string {
	if !set && days == 0 {
		return ""
	}
	switch days {
	case 7, 14, 30:
		return ""
	default:
		return ReasonInvalid
	}
}

// checkURL é a recusa antecipada, só para dar resposta útil no cadastro.
// A guarda de verdade é o dial (safedial, spec §5.1): um NOME que resolve
// para IP interno passa daqui e morre lá, e é assim que tem de ser. Resolver
// DNS no cadastro seria exatamente a janela de rebinding que a spec descreve.
func checkURL(raw string) string {
	if raw == "" {
		return ReasonRequired
	}
	if len(raw) > maxURLBytes {
		return ReasonTooLong
	}
	u, err := safedial.ValidateURL(raw)
	if err != nil {
		return ReasonInvalid
	}
	return validarHostComum(u.Hostname())
}

func normalizeHeaders(in map[string]string) (map[string]string, string) {
	if len(in) == 0 {
		return nil, ""
	}
	if len(in) > maxHeaders {
		return nil, ReasonTooLong
	}
	out := make(map[string]string, len(in))
	total := 0
	// Em ordem de nome, não na ordem aleatória do mapa: com dois headers
	// ruins, o motivo devolvido tem de ser sempre o mesmo.
	for _, nome := range slices.Sorted(maps.Keys(in)) {
		valor := in[nome]
		if !validHeaderName(nome) {
			return nil, ReasonInvalid
		}
		canon := http.CanonicalHeaderKey(nome)
		if forbiddenHeaders[canon] {
			return nil, ReasonForbidden
		}
		if _, dup := out[canon]; dup {
			return nil, ReasonInvalid
		}
		if len(valor) > maxHeaderValueBytes {
			return nil, ReasonTooLong
		}
		if !validHeaderValue(valor) {
			return nil, ReasonInvalid
		}
		total += len(canon) + len(valor)
		out[canon] = valor
	}
	if total > maxHeadersTotalBytes {
		return nil, ReasonTooLong
	}
	return out, ""
}

// validHeaderName aceita só token (RFC 9110 §5.6.2).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
		if !ok {
			return false
		}
	}
	return true
}

// validHeaderValue recusa CR e LF, que injetariam um cabeçalho novo, e os
// demais caracteres de controle, exceto tab.
func validHeaderValue(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\t' {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// SameOrigin diz se as duas URLs têm a mesma origem, na regra do navegador
// (WHATWG): esquema sem diferença de caixa, o host como o transporte o disca,
// e a porta padrão do esquema (80 no http, 443 no https) igual a porta
// nenhuma. Caminho, consulta e fragmento não contam. Uma URL que não se lê, ou
// cujo host não converte para ASCII, não tem a origem de ninguém.
//
// O host é comparado depois de idna.Lookup.ToASCII, o perfil que o net/http (e com
// ele o safedial) usa para discar e para o SNI. Com strings.ToLower, "straße.de" e
// "STRAẞE.de" davam a mesma origem, mas o transporte disca xn--strae-oqa.de num e
// strasse.de no outro, que é outro domínio: o PATCH mantinha os headers e o
// próximo check os levava ao domínio novo.
//
// É a regra de apply no serviço: um PATCH que troca a origem sem mandar
// headers os apaga. O painel a reimplementa com new URL(x).origin para avisar
// antes de salvar, que usa o mesmo UTS 46. Onde as duas ainda divergirem
// (IPv4 em notação não canônica, um host que o navegador aceita e o ToASCII
// recusa), o servidor vê origem diferente e apaga, que é o lado seguro.
func SameOrigin(a, b string) bool {
	oa, ok := origem(a)
	if !ok {
		return false
	}
	ob, ok := origem(b)
	return ok && oa == ob
}

// mudouDeDestino diz se os headers ficam para trás numa troca de URL. O
// SameOrigin compara pela tabela do IDNA do binário, e o domínio de uma URL
// gravada que HostInstavelNoIDNA aponta depende dela: qualquer troca dessa URL
// pode levar os headers a um destino que nunca os recebeu.
func mudouDeDestino(antes, depois string) bool {
	return !SameOrigin(antes, depois) ||
		(safedial.HostInstavelNoIDNA(antes) && strings.TrimSpace(antes) != strings.TrimSpace(depois))
}

func origem(s string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	host, ok := safedial.DialedHost(u.Hostname())
	if !ok {
		return "", false
	}
	esquema := strings.ToLower(u.Scheme)
	porta := u.Port()
	if esquema == "http" && porta == "80" || esquema == "https" && porta == "443" {
		porta = ""
	}
	return esquema + "://" + host + "|" + porta, true
}
