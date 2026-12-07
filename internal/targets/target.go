// Package targets é o domínio dos alvos de monitoramento: validação, segredo
// dos headers e o CRUD. Toda operação recebe o escopo de projeto
// (tenancy.ProjectScope) e roda sob storage.InProjectTx, que confere a
// pertença e liga a RLS daquele projeto (spec §5.5).
package targets

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("alvo não encontrado")

// ErrLimitReached: o titular já tem o teto de alvos do plano dele
// (tenancy.LimitesDe(...).Alvos; o maior é LimitesDe(true).Alvos), somando os
// projetos dele.
var ErrLimitReached = errors.New("limite de alvos atingido")

// ErrContentHostLimit: o titular já tem, somando os projetos dele, o teto de
// alvos com regra de conteúdo no host de destino. A resposta não diz o host
// nem a contagem.
var ErrContentHostLimit = errors.New("limite de regras de conteúdo no host atingido")

type TargetKind string

const (
	KindHTTP TargetKind = "http"
	KindTCP  TargetKind = "tcp"
	KindDNS  TargetKind = "dns"
)

type DNSRecordType string

const (
	DNSA     DNSRecordType = "A"
	DNSAAAA  DNSRecordType = "AAAA"
	DNSCNAME DNSRecordType = "CNAME"
	DNSTXT   DNSRecordType = "TXT"
	DNSMX    DNSRecordType = "MX"
)

// Target é o que sai do domínio. Os VALORES dos headers não saem nunca:
// o dono os escreve, o sondador os usa, e ninguém os lê de volta.
type Target struct {
	ID                  uuid.UUID
	Name                string
	Kind                TargetKind
	URL                 string
	Method              string
	IntervalSec         int32
	TimeoutMS           int32
	ExpectedStatus      int32
	DegradedThresholdMS *int32 // nil: sem classificação degraded (spec §11.5)
	Enabled             bool
	HeaderNames         []string
	Tags                []string // normalizadas e ordenadas; nunca nil
	TLSWarn             bool
	TLSWarnDays         int32
	TLS                 *CertificateReading // nil: o sondador ainda não leu um certificado do host
	ContentRule         *ContentRule        // nil: sonda só pelo status
	DNSRecordType       *string             // nil fora de KindDNS
	DNSExpected         *string             // nil fora de KindDNS ou quando omitido
	CreatedAt           time.Time
}

// CertificateReading é a validade do pior certificado que o sondador viu no
// host cadastrado (spec §5.2), em UTC. ObservedAt é quando ele a viu.
type CertificateReading struct {
	NotAfter, ObservedAt time.Time
}

// Input é o cadastro. Zero em Method, IntervalSec, TimeoutMS e ExpectedStatus
// significa "use o padrão"; zero nunca é válido em nenhum deles, então não há
// ambiguidade. DegradedThresholdMS NÃO segue essa regra: nil já significa
// "desativado", e quem traduz "campo ausente" em DefaultDegradedThresholdMS é
// a camada HTTP, a única que distingue ausente de null.
type Input struct {
	Name                string
	Kind                TargetKind
	URL                 string
	Method              string
	IntervalSec         int32
	TimeoutMS           int32
	ExpectedStatus      int32
	DegradedThresholdMS *int32
	Enabled             bool
	TLSWarn             bool // o padrão (true) é da camada HTTP, como Enabled
	SetTLSWarnDays      bool
	TLSWarnDays         int32 // zero com SetTLSWarnDays=false usa DefaultTLSWarnDays (14)
	Headers             map[string]string
	Tags                []string
	ContentRule         *ContentRule
	DNSRecordType       *string
	DNSExpected         *string
}

// Patch muda só o que vier preenchido. Nos campos com Set*, "limpar" é
// uma mudança legítima e diferente de "não mexer", e um ponteiro nil não
// separaria as duas coisas.
type Patch struct {
	Kind                                   *TargetKind
	Name, URL, Method                      *string
	IntervalSec, TimeoutMS, ExpectedStatus *int32
	TLSWarnDays                            *int32
	SetDegradedThreshold                   bool
	DegradedThresholdMS                    *int32
	Enabled, TLSWarn                       *bool
	SetHeaders                             bool
	Headers                                map[string]string
	SetTags                                bool
	Tags                                   []string
	SetContentRule                         bool
	ContentRule                            *ContentRule // nil com SetContentRule: limpa
	SetDNSRecordType                       bool
	DNSRecordType                          *string
	SetDNSExpected                         bool
	DNSExpected                            *string
}

type Check struct {
	CheckedAt  time.Time
	Status     string
	LatencyMS  int32
	StatusCode *int32
	ErrorKind  *string
	DNSMS      *int32
	TCPMS      *int32
	TLSMS      *int32
	TTFBMS     *int32
}

// Rollup é uma hora cheia (UTC) de checks de um alvo. OK conta os que não
// foram down; as latências são só deles, e ficam nil numa hora sem sucesso.
type Rollup struct {
	Bucket             time.Time
	Total, OK          int32
	P50, P95, P99, Max *int32
}

// Resolution diz de onde veio a série. Quem escolhe é o servidor, pela
// largura da janela (spec §9.1): o cliente pede tempo, não tabela.
type Resolution string

const (
	ResolutionRaw Resolution = "raw"
	Resolution1h  Resolution = "1h"
)

// Series é a resposta de Service.Checks: Checks quando a resolução é raw,
// Rollups quando é 1h. A outra fica vazia.
type Series struct {
	Resolution Resolution
	Checks     []Check
	Rollups    []Rollup
}

const (
	DefaultMethod                    = "GET"
	DefaultIntervalSec         int32 = 60
	DefaultTimeoutMS           int32 = 10000
	DefaultExpectedStatus      int32 = 200
	DefaultDegradedThresholdMS int32 = 2000
	DefaultTLSWarnDays         int32 = 14

	DefaultPageSize int32 = 50
	// MaxPageSize é o mesmo número de tenancy.LimitesDe(true).Alvos, o maior
	// teto de alvos por titular: uma página de GET /targets sempre cabe todos
	// os alvos de um projeto, e o custo de GET /targets/summary, que não
	// pagina, tem teto (~33 ms e ~180 KB com 100 alvos, medidos na spec).
	MaxPageSize int32 = 100

	// DefaultContentRulesPerHost é o teto de alvos com regra de conteúdo por
	// host quando o serviço nasce sem ComTetoDeRegrasPorHost. O padrão
	// de CONTENT_RULES_PER_HOST no config é o mesmo literal.
	DefaultContentRulesPerHost = 5

	// MaxChecksWindow é a janela que a tabela bruta atende (spec §9.1).
	// Acima disso, a série vem de check_rollup_1h.
	MaxChecksWindow = 48 * time.Hour
	// MaxRollupWindow cobre a retenção dos rollups (13 meses, spec §12):
	// guardar o que não se pode consultar seria só custo. São até 9.600
	// horas por resposta.
	MaxRollupWindow = 400 * 24 * time.Hour
)
