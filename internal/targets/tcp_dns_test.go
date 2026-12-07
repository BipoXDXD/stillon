package targets

import (
	"strings"
	"testing"
)

func TestValidateTCPTarget(t *testing.T) {
	t.Run("tcp://host:port válido passa sem headers nem content_rule", func(t *testing.T) {
		f := camposDoCadastro(Input{
			Name:        "Postgres",
			Kind:        KindTCP,
			URL:         "tcp://db.exemplo.com:5432",
			IntervalSec: 60,
			TimeoutMS:   5000,
			Enabled:     true,
		})
		if verr := validate(&f); verr != nil {
			t.Fatalf("validate falhou: %+v", verr.Fields)
		}
		if f.Kind != KindTCP || f.Method != DefaultMethod || f.ExpectedStatus != DefaultExpectedStatus {
			t.Errorf("campos normalizados inesperados: %+v", f)
		}
	})

	t.Run("rejeita portas inválidas, caminhos, query, IPs internos e single-label", func(t *testing.T) {
		casos := []struct {
			url    string
			motivo string
		}{
			{"https://exemplo.com:443", ReasonInvalid},
			{"tcp://exemplo.com", ReasonInvalid},
			{"tcp://exemplo.com:0", ReasonInvalid},
			{"tcp://exemplo.com:65536", ReasonInvalid},
			{"tcp://exemplo.com:443/caminho", ReasonInvalid},
			{"tcp://exemplo.com:443?x=1", ReasonInvalid},
			{"tcp://user:pass@exemplo.com:443", ReasonInvalid},
			{"tcp://127.0.0.1:5432", ReasonForbidden},
			{"tcp://10.0.0.1:5432", ReasonForbidden},
			{"tcp://169.254.169.254:80", ReasonForbidden},
			{"tcp://localhost:5432", ReasonForbidden},
			{"tcp://db:5432", ReasonForbidden},
		}
		for _, tc := range casos {
			f := camposDoCadastro(Input{Name: "TCP", Kind: KindTCP, URL: tc.url})
			verr := validate(&f)
			if verr == nil {
				t.Errorf("URL %q deveria falhar com %s", tc.url, tc.motivo)
				continue
			}
			if !temFieldError(verr, "url", tc.motivo) {
				t.Errorf("URL %q: campos = %+v, queria url/%s", tc.url, verr.Fields, tc.motivo)
			}
		}
	})

	t.Run("recusa headers e content_rule em TCP e DNS", func(t *testing.T) {
		for _, kind := range []TargetKind{KindTCP, KindDNS} {
			u := "tcp://exemplo.com:443"
			var rec *string
			if kind == KindDNS {
				u = "dns://exemplo.com"
				r := "A"
				rec = &r
			}
			f := camposDoCadastro(Input{
				Name:          "X",
				Kind:          kind,
				URL:           u,
				DNSRecordType: rec,
				Headers:       map[string]string{"X-A": "1"},
				ContentRule:   &ContentRule{Mode: ContentContains, Value: "ok"},
			})
			verr := validate(&f)
			if !temFieldError(verr, "headers", ReasonForbidden) || !temFieldError(verr, "content_rule", ReasonForbidden) {
				t.Errorf("kind=%s: erros = %+v, queria headers/forbidden e content_rule/forbidden", kind, verr)
			}
		}
	})
}

func TestValidateDNSTarget(t *testing.T) {
	t.Run("dns://hostname válido com A/AAAA/CNAME/TXT/MX", func(t *testing.T) {
		for _, rec := range []string{"A", "AAAA", "CNAME", "TXT", "MX"} {
			exp := "93.184.216.34"
			f := camposDoCadastro(Input{
				Name:          "DNS " + rec,
				Kind:          KindDNS,
				URL:           "dns://exemplo.com",
				DNSRecordType: &rec,
				DNSExpected:   &exp,
			})
			if verr := validate(&f); verr != nil {
				t.Errorf("%s: validate falhou: %+v", rec, verr.Fields)
			}
		}
	})

	t.Run("rejeita .local, .internal, .localhost, .home.arpa, single-label e IPs literais", func(t *testing.T) {
		rec := "A"
		for _, u := range []string{
			"dns://db.local",
			"dns://metadata.google.internal",
			"dns://api.localhost",
			"dns://nas.home.arpa",
			"dns://intranet",
			"dns://8.8.8.8",
			"dns://127.0.0.1",
			"dns://[2001:4860:4860::8888]",
			"dns://127.1",
		} {
			f := camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: u, DNSRecordType: &rec})
			verr := validate(&f)
			if verr == nil || (!temFieldError(verr, "url", ReasonForbidden) && !temFieldError(verr, "url", ReasonInvalid)) {
				t.Errorf("URL %q deveria falhar: %+v", u, verr)
			}
		}
	})

	t.Run("rejeita porta, caminho, tipo ausente/inválido e dns_expected longo ou com controle", func(t *testing.T) {
		rec := "A"
		f := camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: "dns://exemplo.com:53", DNSRecordType: &rec})
		if verr := validate(&f); !temFieldError(verr, "url", ReasonInvalid) {
			t.Errorf("porta em DNS: %+v", verr)
		}

		f = camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: "dns://exemplo.com"})
		if verr := validate(&f); !temFieldError(verr, "dns_record_type", ReasonRequired) {
			t.Errorf("sem dns_record_type: %+v", verr)
		}

		badRec := "SRV"
		f = camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: "dns://exemplo.com", DNSRecordType: &badRec})
		if verr := validate(&f); !temFieldError(verr, "dns_record_type", ReasonInvalid) {
			t.Errorf("dns_record_type SRV: %+v", verr)
		}

		longo := strings.Repeat("a", 256)
		f = camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: "dns://exemplo.com", DNSRecordType: &rec, DNSExpected: &longo})
		if verr := validate(&f); !temFieldError(verr, "dns_expected", ReasonTooLong) {
			t.Errorf("dns_expected 256: %+v", verr)
		}

		ctrl := "ok\x00"
		f = camposDoCadastro(Input{Name: "DNS", Kind: KindDNS, URL: "dns://exemplo.com", DNSRecordType: &rec, DNSExpected: &ctrl})
		if verr := validate(&f); !temFieldError(verr, "dns_expected", ReasonInvalid) {
			t.Errorf("dns_expected controle: %+v", verr)
		}
	})

	t.Run("PATCH com kind explicitamente vazio rejeita kind/invalid sem normalizar para http", func(t *testing.T) {
		f := camposDoCadastro(Input{Name: "HTTP", Kind: KindHTTP, URL: "https://exemplo.com"})
		vazio := TargetKind("")
		p := Patch{Kind: &vazio}
		p.aplicarCampos(&f)
		verr := validate(&f)
		if !temFieldError(verr, "kind", ReasonInvalid) {
			t.Errorf("esperava kind/invalid, veio %+v", verr)
		}
	})
}

func temFieldError(verr *ValidationError, field, reason string) bool {
	if verr == nil {
		return false
	}
	for _, fe := range verr.Fields {
		if fe.Field == field && fe.Reason == reason {
			return true
		}
	}
	return false
}
