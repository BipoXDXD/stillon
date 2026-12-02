package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"
)

func lerConfigDoLog(t *testing.T, env map[string]string) (map[string]any, string) {
	t.Helper()
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("boot", "cfg", cfg)
	var registro struct {
		Cfg map[string]any `json:"cfg"`
	}
	if err := json.Unmarshal(buf.Bytes(), &registro); err != nil {
		t.Fatalf("log não é JSON: %v", err)
	}
	return registro.Cfg, buf.String()
}

// Cada campo sensível sai como o marcador, e nada além dele: procurar no log
// só o base64 das chaves deixaria passar os bytes crus ou a string de conexão
// inteira, com a senha do banco.
func TestLogValueRedigeCadaCampoSensivel(t *testing.T) {
	env := validEnv()
	env["DATABASE_URL"] = "postgres://stillon:senha-canaria@banco.exemplo/stillon"
	env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_chave_canaria", "a@b.dev"
	for nome, valor := range discordCanarios {
		env[nome] = valor
	}
	cfgLog, bruto := lerConfigDoLog(t, env)
	for _, nome := range []string{"DISCORD_OAUTH_CLIENT_SECRET", "DISCORD_BOT_TOKEN"} {
		if strings.Contains(bruto, discordCanarios[nome]) {
			t.Errorf("o log contém o valor de %s: %s", nome, bruto)
		}
	}
	for _, campo := range []string{
		"database_url", "master_key", "jwt_secret", "ip_hash_key", "resend_api_key",
		"discord_oauth_client_secret", "discord_bot_token",
	} {
		t.Run(campo, func(t *testing.T) {
			if got := cfgLog[campo]; got != "[REDACTED]" {
				t.Errorf("%s = %v, queria [REDACTED]", campo, got)
			}
		})
	}
}

// O prazo de encerramento da spec §6.2: o stop_grace_period do compose e o
// orçamento do dispatcher são contas feitas sobre este valor.
func TestShutdownGraceEhODaSpec(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ShutdownGrace != 15*time.Second {
		t.Errorf("ShutdownGrace = %v, queria 15s", cfg.ShutdownGrace)
	}
}

// O prazo de produção de cada requisição é 15 s, abaixo do WriteTimeout de
// 30 s do servidor; os testes que pedem mais montam o Config à mão.
func TestRequestTimeoutDeProducaoEh15s(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RequestTimeout != 15*time.Second {
		t.Errorf("RequestTimeout = %v, queria 15s", cfg.RequestTimeout)
	}
}

// O prazo não vem do ambiente: nenhuma variável afrouxa a proteção em
// produção, nem com um nome plausível.
func TestLoadIgnoraOPrazoDaRequisicaoNoAmbiente(t *testing.T) {
	for _, nome := range []string{"REQUEST_TIMEOUT", "HTTP_REQUEST_TIMEOUT"} {
		t.Run(nome, func(t *testing.T) {
			env := validEnv()
			env[nome] = "1h"
			cfg, err := Load(getenvFrom(env))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.RequestTimeout != 15*time.Second {
				t.Errorf("com %s=1h, RequestTimeout = %v, queria 15s", nome, cfg.RequestTimeout)
			}
		})
	}
}

// Só o /0 confia em qualquer origem. Um /1 é largo, mas é decisão do operador
// e não a falha aberta que a recusa existe para evitar.
func TestTrustedProxiesSoRecusaOPrefixoZero(t *testing.T) {
	cases := []struct {
		valor string
		ok    bool
	}{
		{"0.0.0.0/0", false},
		{"::/0", false},
		{"128.0.0.0/1", true},
		{"8000::/1", true},
	}
	for _, c := range cases {
		t.Run(c.valor, func(t *testing.T) {
			env := validEnv()
			env["TRUSTED_PROXIES"] = c.valor
			_, err := Load(getenvFrom(env))
			if c.ok && err != nil {
				t.Fatalf("recusado: %v", err)
			}
			if !c.ok && (err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES")) {
				t.Fatalf("aceito (err = %v)", err)
			}
		})
	}
}

// Um espaço colado no segredo chegaria ao cabeçalho do Resend e ao remetente.
func TestEmailSemEspacoNasPontas(t *testing.T) {
	env := validEnv()
	env["RESEND_API_KEY"], env["EMAIL_FROM"] = "  re_chave\t", " a@b.dev\n"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ResendAPIKey != "re_chave" {
		t.Errorf("ResendAPIKey = %q, queria %q", cfg.ResendAPIKey, "re_chave")
	}
	if cfg.EmailFrom != "a@b.dev" {
		t.Errorf("EmailFrom = %q, queria %q", cfg.EmailFrom, "a@b.dev")
	}
}

// O X-Forwarded-For tem mensagem própria, em qualquer caixa: ela diz o que
// fazer (deixar vazio), em vez de só dizer que o cabeçalho não serve.
func TestXForwardedForTemMensagemPropriaEmQualquerCaixa(t *testing.T) {
	for _, nome := range []string{"X-Forwarded-For", "x-forwarded-for", "X-FORWARDED-FOR"} {
		t.Run(nome, func(t *testing.T) {
			env := validEnv()
			env["CLIENT_IP_HEADER"] = nome
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), "deixe vazio") {
				t.Fatalf("err = %v, queria a orientação de deixar vazio", err)
			}
		})
	}
}

// Dígito é caractere válido num nome de cabeçalho de proxy.
func TestClientIPHeaderAceitaDigito(t *testing.T) {
	env := validEnv()
	env["CLIENT_IP_HEADER"] = "x-client-ip6"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientIPHeader != "X-Client-Ip6" {
		t.Errorf("ClientIPHeader = %q, queria %q", cfg.ClientIPHeader, "X-Client-Ip6")
	}
}

// hostLocal lê a URL como o operador a escreveu, com espaço nas pontas.
func TestHostLocalIgnoraEspacoNasPontas(t *testing.T) {
	cases := []struct {
		url  string
		quer bool
	}{
		{" http://localhost:8080 ", true},
		{"\thttp://127.0.0.1/\n", true},
		{" http://exemplo.com ", false},
	}
	for _, c := range cases {
		t.Run(c.url, func(t *testing.T) {
			if got := hostLocal(c.url); got != c.quer {
				t.Errorf("hostLocal(%q) = %v, queria %v", c.url, got, c.quer)
			}
		})
	}
}

func TestLogValueIncluiContagensOperacionais(t *testing.T) {
	t.Run("padroes", func(t *testing.T) {
		got, _ := lerConfigDoLog(t, validEnv())
		if got["trusted_proxies"] != float64(0) {
			t.Errorf("trusted_proxies = %v, queria 0", got["trusted_proxies"])
		}
		querArgon2 := float64(min(runtime.GOMAXPROCS(0), 4))
		if got["argon2_max_concurrent"] != querArgon2 {
			t.Errorf("argon2_max_concurrent = %v, queria %v", got["argon2_max_concurrent"], querArgon2)
		}
		if got["content_rules_per_host"] != float64(5) {
			t.Errorf("content_rules_per_host = %v, queria 5", got["content_rules_per_host"])
		}
	})

	t.Run("configurados", func(t *testing.T) {
		env := validEnv()
		env["TRUSTED_PROXIES"] = "10.0.0.0/8, 2001:db8::/32"
		env["ARGON2_MAX_CONCURRENT"] = "7"
		env["CONTENT_RULES_PER_HOST"] = "12"
		got, _ := lerConfigDoLog(t, env)
		if got["trusted_proxies"] != float64(2) {
			t.Errorf("trusted_proxies = %v, queria 2", got["trusted_proxies"])
		}
		if got["argon2_max_concurrent"] != float64(7) {
			t.Errorf("argon2_max_concurrent = %v, queria 7", got["argon2_max_concurrent"])
		}
		if got["content_rules_per_host"] != float64(12) {
			t.Errorf("content_rules_per_host = %v, queria 12", got["content_rules_per_host"])
		}
	})
}
