package config

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func validEnv() map[string]string {
	k := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	return map[string]string{
		"DATABASE_URL":    "postgres://localhost/stillon",
		"PUBLIC_BASE_URL": "https://stillon.example",
		"CORS_ORIGIN":     "https://app.stillon.example",
		"MASTER_KEY":      k,
		"JWT_SECRET":      k,
		"IP_HASH_KEY":     k,
		// PUBLIC_BASE_URL https é produção, e produção que sonda (ROLE padrão,
		// all) exige a lista da hospedagem. 192.0.2.10 é de documentação
		// (RFC 5737): nenhum alvo de teste cai nela.
		"PROBE_BLOCKED_CIDRS": "192.0.2.10",
	}
}

func getenvFrom(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestLoadValid(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatalf("esperava sucesso, veio: %v", err)
	}
	if cfg.Role != RoleAll {
		t.Errorf("Role padrão = %q, queria %q", cfg.Role, RoleAll)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr padrão = %q, queria \":8080\"", cfg.HTTPAddr)
	}
	if len(cfg.MasterKey) != 32 {
		t.Errorf("MasterKey tem %d bytes, queria 32", len(cfg.MasterKey))
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel padrão = %v, queria Info", cfg.LogLevel)
	}
}

func TestLoadReportsEveryMissingVarAtOnce(t *testing.T) {
	env := validEnv()
	delete(env, "DATABASE_URL")
	delete(env, "CORS_ORIGIN")

	_, err := Load(getenvFrom(env))
	if err == nil {
		t.Fatal("esperava erro quando faltam variáveis")
	}
	for _, want := range []string{"DATABASE_URL", "CORS_ORIGIN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("erro não menciona %s: %v", want, err)
		}
	}
}

func TestLoadRejectsShortKey(t *testing.T) {
	env := validEnv()
	env["MASTER_KEY"] = base64.StdEncoding.EncodeToString([]byte("curta"))

	_, err := Load(getenvFrom(env))
	if err == nil || !strings.Contains(err.Error(), "MASTER_KEY") {
		t.Fatalf("esperava erro citando MASTER_KEY, veio: %v", err)
	}
}

func TestLoadRejectsUnknownRole(t *testing.T) {
	env := validEnv()
	env["ROLE"] = "banana"

	_, err := Load(getenvFrom(env))
	if err == nil || !strings.Contains(err.Error(), "ROLE") {
		t.Fatalf("esperava erro citando ROLE, veio: %v", err)
	}
}

func TestRolePredicates(t *testing.T) {
	cases := []struct {
		role              Role
		wantAPI, wantProb bool
	}{
		{RoleAll, true, true},
		{RoleAPI, true, false},
		{RoleProber, false, true},
	}
	for _, c := range cases {
		if got := c.role.RunsAPI(); got != c.wantAPI {
			t.Errorf("%s.RunsAPI() = %v, queria %v", c.role, got, c.wantAPI)
		}
		if got := c.role.RunsProber(); got != c.wantProb {
			t.Errorf("%s.RunsProber() = %v, queria %v", c.role, got, c.wantProb)
		}
	}
}

func TestLogValueRedactsSecrets(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("boot", "cfg", cfg)
	out := buf.String()

	secret := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	if strings.Contains(out, secret) {
		t.Error("o log vazou material de chave")
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Errorf("esperava marcador de redação no log, veio: %s", out)
	}
}

func TestLoadParsesTrustedProxies(t *testing.T) {
	env := validEnv()
	env["TRUSTED_PROXIES"] = "10.0.0.0/8, 2001:db8::/32"

	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatalf("esperava sucesso, veio: %v", err)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("%d prefixos confiáveis, queria 2", len(cfg.TrustedProxies))
	}
	if got := cfg.TrustedProxies[0].String(); got != "10.0.0.0/8" {
		t.Errorf("primeiro prefixo = %q, queria 10.0.0.0/8", got)
	}
}

// Vazio é o padrão e significa "não confie em X-Forwarded-For de ninguém" —
// a falha fechada. Ver middleware.ClientIP.
func TestTrustedProxiesDefaultsToEmpty(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("sem TRUSTED_PROXIES vieram %d prefixos, queria nenhum", len(cfg.TrustedProxies))
	}
}

// Um CIDR errado não pode virar silêncio: uma lista que o operador achou que
// tinha preenchido, e que na verdade ficou vazia, é a pior das duas falhas.
func TestLoadRejectsAMalformedTrustedProxy(t *testing.T) {
	env := validEnv()
	env["TRUSTED_PROXIES"] = "10.0.0.0/8, isto-nao-e-um-cidr"

	if _, err := Load(getenvFrom(env)); err == nil {
		t.Fatal("esperava erro para CIDR inválido em TRUSTED_PROXIES")
	} else if !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
		t.Errorf("o erro não menciona TRUSTED_PROXIES: %v", err)
	}
}

// Spec §5.7: /metrics entrega o mapa operacional, e só pode escutar em
// loopback. "off" desliga.
func TestMetricsAddrMustBeLoopback(t *testing.T) {
	cases := []struct {
		valor string
		quer  string // "" com ok=true significa desligado
		ok    bool
	}{
		{"", "127.0.0.1:9090", true}, // padrão
		{"off", "", true},
		{"OFF", "", true},
		{"Off", "", true},
		{"127.0.0.1:9100", "127.0.0.1:9100", true},
		{"[::1]:9090", "[::1]:9090", true},
		{"localhost:9090", "localhost:9090", true},
		{":9090", "", false},
		{"0.0.0.0:9090", "", false},
		{"[::]:9090", "", false},
		{"10.0.0.5:9090", "", false},
		{"sem-porta", "", false},
		{"127.0.0.1:", "", false},
		{"127.0.0.1:0", "", false},
		{"127.0.0.1:65536", "", false},
		{"127.0.0.1:abc", "", false},
		{"[::1]:0", "", false},
		{"localhost:", "", false},
		{"127.0.0.1:09090", "", false},
	}
	for _, c := range cases {
		t.Run(c.valor, func(t *testing.T) {
			env := validEnv()
			if c.valor != "" {
				env["METRICS_ADDR"] = c.valor
			}
			cfg, err := Load(getenvFrom(env))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "METRICS_ADDR") {
					t.Fatalf("METRICS_ADDR=%q aceito (err = %v)", c.valor, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("METRICS_ADDR=%q recusado: %v", c.valor, err)
			}
			if cfg.MetricsAddr != c.quer {
				t.Errorf("MetricsAddr = %q, queria %q", cfg.MetricsAddr, c.quer)
			}
		})
	}
}

func TestLoadValidatesHTTPAddr(t *testing.T) {
	cases := []struct {
		valor string
		quer  string
		ok    bool
	}{
		{"", ":8080", true},
		{":8080", ":8080", true},
		{"127.0.0.1:8080", "127.0.0.1:8080", true},
		{"[::1]:8080", "[::1]:8080", true},
		{"0.0.0.0:8080", "0.0.0.0:8080", true},
		{"localhost:8080", "localhost:8080", true},
		{"lixo", "", false},
		{"127.0.0.1:", "", false},
		{":0", "", false},
		{"127.0.0.1:0", "", false},
		{":65536", "", false},
		{":abc", "", false},
		{":+8080", "", false},
		{":-1", "", false},
		{":080", "", false},
		{"host invalido:8080", "", false},
	}
	for _, c := range cases {
		t.Run(c.valor, func(t *testing.T) {
			env := validEnv()
			if c.valor != "" {
				env["HTTP_ADDR"] = c.valor
			}
			cfg, err := Load(getenvFrom(env))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "HTTP_ADDR") {
					t.Fatalf("HTTP_ADDR=%q aceito (err = %v)", c.valor, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("HTTP_ADDR=%q recusado: %v", c.valor, err)
			}
			if cfg.HTTPAddr != c.quer {
				t.Errorf("HTTPAddr = %q, queria %q", cfg.HTTPAddr, c.quer)
			}
		})
	}
}

// Sem METRICS_ADDR, o padrão depende do papel efetivo,
// para que --role=api e --role=prober no mesmo host não disputem a porta. Com
// METRICS_ADDR definida (inclusive off), ela vale para qualquer papel, e as
// validações de sempre continuam.
func TestMetricsAddrDefaultsByRole(t *testing.T) {
	cases := []struct {
		role, metrics string
		quer          string
		ok            bool
	}{
		{"", "", "127.0.0.1:9090", true}, // ROLE ausente é all
		{"all", "", "127.0.0.1:9090", true},
		{"api", "", "127.0.0.1:9090", true},
		{"prober", "", "127.0.0.1:9091", true},
		{"prober", "127.0.0.1:9100", "127.0.0.1:9100", true},
		{"api", "127.0.0.1:9091", "127.0.0.1:9091", true},
		{"prober", "off", "", true},
		{"prober", "0.0.0.0:9091", "", false},
		{"prober", ":9091", "", false},
	}
	for _, c := range cases {
		t.Run(c.role+"/"+c.metrics, func(t *testing.T) {
			env := validEnv()
			if c.role != "" {
				env["ROLE"] = c.role
			}
			if c.metrics != "" {
				env["METRICS_ADDR"] = c.metrics
			}
			cfg, err := Load(getenvFrom(env))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "METRICS_ADDR") {
					t.Fatalf("ROLE=%q METRICS_ADDR=%q aceito (err = %v)", c.role, c.metrics, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ROLE=%q METRICS_ADDR=%q recusado: %v", c.role, c.metrics, err)
			}
			if cfg.MetricsAddr != c.quer {
				t.Errorf("ROLE=%q METRICS_ADDR=%q: MetricsAddr = %q, queria %q", c.role, c.metrics, cfg.MetricsAddr, c.quer)
			}
		})
	}
}

func TestEmailSettingsGoTogether(t *testing.T) {
	cases := []struct {
		nome        string
		chave, from string
		ligado, ok  bool
	}{
		{"nenhuma", "", "", false, true},
		{"as duas", "re_123", "StillOn <alertas@stillon.example>", true, true},
		{"só a chave", "re_123", "", false, false},
		{"só o remetente", "", "alertas@stillon.example", false, false},
		{"remetente inválido", "re_123", "não é e-mail", false, false},
	}
	for _, c := range cases {
		t.Run(c.nome, func(t *testing.T) {
			env := validEnv()
			env["RESEND_API_KEY"], env["EMAIL_FROM"] = c.chave, c.from
			cfg, err := Load(getenvFrom(env))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "EMAIL_FROM") {
					t.Fatalf("aceito (err = %v)", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.EmailEnabled() != c.ligado {
				t.Errorf("EmailEnabled = %v, queria %v", cfg.EmailEnabled(), c.ligado)
			}
		})
	}
}

func TestLogValueRedactsTheResendKey(t *testing.T) {
	env := validEnv()
	env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_chave_secreta", "a@b.dev"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("cfg", "cfg", cfg)
	if strings.Contains(buf.String(), "re_chave_secreta") || !strings.Contains(buf.String(), `"email_enabled":true`) {
		t.Errorf("log = %s", buf.String())
	}
}

func TestLoadParsesTheClientIPHeader(t *testing.T) {
	env := validEnv()
	env["CLIENT_IP_HEADER"] = "fly-client-ip"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientIPHeader != "Fly-Client-Ip" {
		t.Errorf("ClientIPHeader = %q, queria a forma canônica Fly-Client-Ip", cfg.ClientIPHeader)
	}
}

func TestClientIPHeaderDefaultsToEmpty(t *testing.T) {
	cfg, err := Load(getenvFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientIPHeader != "" {
		t.Errorf("sem CLIENT_IP_HEADER veio %q, queria vazio (último salto do XFF)", cfg.ClientIPHeader)
	}
}

func TestLoadRejectsABadClientIPHeader(t *testing.T) {
	for _, v := range []string{"Fly Client IP", "Fly-Client-IP:", "X-Forwarded-For", "x-forwarded-for"} {
		env := validEnv()
		env["CLIENT_IP_HEADER"] = v
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "CLIENT_IP_HEADER") {
			t.Errorf("CLIENT_IP_HEADER=%q: erro = %v, queria recusa citando a variável", v, err)
		}
	}
}

// Nomes que nunca carregam o IP do cliente são recusados no boot, em
// qualquer caixa. Sem isto, o erro só aparecia como um balde de rate limit
// dividido por todos os clientes.
func TestLoadRejectsHeadersThatNeverCarryTheClientIP(t *testing.T) {
	// Lista literal, e não cabecalhosProibidos: um teste que percorresse a
	// própria lista encolheria junto com ela, e ficaria verde com a lista
	// vazia.
	nomes := []string{
		"Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port",
		"Host", "Cookie", "Authorization", "Proxy-Authorization",
		"Connection", "Upgrade", "TE", "Trailer", "Transfer-Encoding", "Keep-Alive",
		"Content-Length", "Content-Type",
	}
	for _, nome := range nomes {
		for _, v := range []string{nome, strings.ToLower(nome), strings.ToUpper(nome), " " + nome + " "} {
			env := validEnv()
			env["CLIENT_IP_HEADER"] = v
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), "CLIENT_IP_HEADER") {
				t.Errorf("CLIENT_IP_HEADER=%q: erro = %v, queria recusa citando a variável", v, err)
			}
		}
	}
	// A perna positiva: os cabeçalhos de IP de cliente dos proxies comuns
	// passam, inclusive um que começa parecido com a família proibida.
	for _, v := range []string{"Fly-Client-IP", "CF-Connecting-IP", "True-Client-IP", "X-Real-IP", "X-Forwarded"} {
		env := validEnv()
		env["CLIENT_IP_HEADER"] = v
		if _, err := Load(getenvFrom(env)); err != nil {
			t.Errorf("CLIENT_IP_HEADER=%q foi recusado: %v", v, err)
		}
	}
}

// As chaves de demonstração do compose.yaml são públicas no repositório. Com
// elas em produção, qualquer um forja JWT e decifra os segredos.
func TestLoadRejectsDemoKeysOverHTTPS(t *testing.T) {
	// O esquema não diferencia maiúsculas (RFC 3986): "HTTPS://" também é
	// produção, e não pode passar pelo portão como se fosse http.
	// https em loopback também recusa: o portão é "http E
	// loopback", e não "loopback"; sem estes dois casos, uma regressão para
	// só !hostLocal passaria no CI.
	for _, base := range []string{"https://stillon.example", "HTTPS://stillon.example", "https://localhost", "https://127.0.0.1"} {
		for i, nome := range []string{"MASTER_KEY", "JWT_SECRET", "IP_HASH_KEY"} {
			env := validEnv()
			env["PUBLIC_BASE_URL"] = base
			// Cada variável com a chave de demo de OUTRA: embaralhar não escapa.
			// O % 3 gira só entre as três chaves de hoje (as três primeiras de
			// chavesDeDemo): MASTER_KEY recebe a do JWT_SECRET, e assim por
			// diante. As antigas: TestLoadRejectsEveryDemoKeyOverHTTPS.
			env[nome] = base64.StdEncoding.EncodeToString(chavesDeDemo[(i+1)%3])
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), nome) || !strings.Contains(err.Error(), "demonstração") {
				t.Errorf("%s com chave de demo e %s: erro = %v, queria recusa", nome, base, err)
				continue
			}
			// A mensagem vai para o log do boot: não pode repetir a chave,
			// nem em texto nem em base64.
			vazamentos := []string{"naouse"}
			for _, d := range chavesDeDemo {
				vazamentos = append(vazamentos, string(d), base64.StdEncoding.EncodeToString(d))
			}
			for _, vazado := range vazamentos {
				if strings.Contains(err.Error(), vazado) {
					t.Errorf("%s com %s: a mensagem de erro repete a chave (%q): %v", nome, base, vazado, err)
				}
			}
		}
	}
}

// Toda chave de demo é recusada em produção, inclusive as três do nome
// anterior do projeto: um .env copiado de um compose antigo não pode subir
// com uma chave pública. O teste acima só usa os índices 1 a 3; este passa
// por todos.
func TestLoadRejectsEveryDemoKeyOverHTTPS(t *testing.T) {
	if len(chavesDeDemo) != 6 {
		t.Fatalf("chavesDeDemo tem %d chaves, queria 6 (as três de hoje e as três do nome anterior)", len(chavesDeDemo))
	}
	for i, k := range chavesDeDemo {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = "https://stillon.example"
		env["MASTER_KEY"] = base64.StdEncoding.EncodeToString(k)
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "MASTER_KEY") || !strings.Contains(err.Error(), "demonstração") {
			t.Errorf("chave de demo %d em MASTER_KEY com https: erro = %v, queria recusa", i, err)
		}
	}
}

func TestEhHTTPS(t *testing.T) {
	casos := map[string]bool{
		"https://stillon.example":   true,
		"HTTPS://stillon.example":   true,
		"Https://stillon.example":   true,
		" https://stillon.example ": true,
		"http://localhost:8080":     false,
		"HTTP://localhost:8080":     false,
		"httpsx://stillon.example":  false,
		"stillon.example":           false,
		"":                          false,
	}
	for s, want := range casos {
		if got := EhHTTPS(s); got != want {
			t.Errorf("EhHTTPS(%q) = %v, queria %v", s, got, want)
		}
	}
}

func TestLoadAcceptsDemoKeysOverHTTP(t *testing.T) {
	env := validEnv()
	env["PUBLIC_BASE_URL"] = "http://localhost:8080"
	env["MASTER_KEY"] = base64.StdEncoding.EncodeToString(chavesDeDemo[0])
	env["JWT_SECRET"] = base64.StdEncoding.EncodeToString(chavesDeDemo[1])
	env["IP_HASH_KEY"] = base64.StdEncoding.EncodeToString(chavesDeDemo[2])
	if _, err := Load(getenvFrom(env)); err != nil {
		t.Errorf("chaves de demo com http (o compose) deveriam subir: %v", err)
	}
}

// As chaves de demo têm de ter o tamanho certo: senão o compose nem sobe, e
// a recusa acima nunca seria exercida por quem copiou o arquivo.
func TestDemoKeysHaveTheRequiredLength(t *testing.T) {
	for i, k := range chavesDeDemo {
		if len(k) != keyLen {
			t.Errorf("chave de demo %d tem %d bytes, queria %d", i, len(k), keyLen)
		}
	}
}

// PUBLIC_BASE_URL decide se o processo está em produção. Um valor malformado
// que começa com https:// não pode passar como http e ligar as chaves de demo,
// tirar o Secure do cookie e calar o aviso de TRUSTED_PROXIES: o boot recusa.
func TestLoadRejectsMalformedPublicBaseURL(t *testing.T) {
	for _, v := range []string{
		"https://exa mple.com",
		`"https://x"`,
		"ftp://x",
		"https://",
		"x",
		"https://x%zz",
		"https://[::1",
		"https://:443",
		"https://usuario:segredo@[::1",
	} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = v
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL") {
			t.Errorf("PUBLIC_BASE_URL=%q: erro = %v, queria recusa", v, err)
			continue
		}
		if strings.Contains(err.Error(), "segredo") {
			t.Errorf("PUBLIC_BASE_URL=%q: a mensagem repete a credencial: %v", v, err)
		}
	}
}

func TestLoadAcceptsValidPublicBaseURL(t *testing.T) {
	for _, v := range []string{
		"https://stillon.example",
		"HTTPS://stillon.example",
		"https://stillon.example/",
		"https://stillon.example/status",
		"https://stillon.example/status%3F%23",
		"http://localhost:8080",
		"http://127.0.0.1:8080",
		"http://[::1]:8080",
	} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = v
		cfg, err := Load(getenvFrom(env))
		if err != nil {
			t.Errorf("PUBLIC_BASE_URL=%q: %v", v, err)
			continue
		}
		if cfg.PublicBaseURL != v {
			t.Errorf("PUBLIC_BASE_URL=%q guardado como %q", v, cfg.PublicBaseURL)
		}
	}
}

func TestLoadRejectsQueryAndFragmentInPublicBaseURL(t *testing.T) {
	for _, suffix := range []string{"?chave=segredo", "?", "#segredo", "#"} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = "https://stillon.example/status" + suffix
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL não pode trazer query ou fragmento") {
			t.Errorf("sufixo %q: erro = %v, queria recusa de query ou fragmento", suffix, err)
			continue
		}
		if strings.Contains(err.Error(), "segredo") {
			t.Errorf("a mensagem repete o valor configurado: %v", err)
		}
	}
}

func TestLoadRejectsMalformedCORSOrigin(t *testing.T) {
	for _, v := range []string{
		"null",
		"*",
		"ftp://app.stillon.example",
		"https://",
		"https://:443",
		"https://[::1",
		"https://exa mple.com",
		"https://*",
		"https://*.stillon.example",
		"https://a.com,b.com",
		"https://exa%20mple.com",
		"https://app.stillon.example/",
		"https://app.stillon.example/api",
		"https://usuario:segredo@app.stillon.example",
		"https://app.stillon.example?k=segredo",
		"https://app.stillon.example#segredo",
		"https://app.stillon.example:",
		"https://app.stillon.example:0",
		"https://app.stillon.example:99999",
	} {
		env := validEnv()
		env["CORS_ORIGIN"] = v
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "CORS_ORIGIN") {
			t.Errorf("CORS_ORIGIN=%q: erro = %v, queria recusa", v, err)
			continue
		}
		if strings.Contains(err.Error(), "segredo") {
			t.Errorf("CORS_ORIGIN=%q: a mensagem repete o valor configurado: %v", v, err)
		}
	}
}

func TestLoadAcceptsValidCORSOrigin(t *testing.T) {
	for _, v := range []string{
		"https://app.stillon.example",
		"HTTPS://app.stillon.example",
		"http://localhost:5173",
		"http://127.0.0.1:5173",
		"http://[::1]:5173",
	} {
		env := validEnv()
		env["CORS_ORIGIN"] = v
		cfg, err := Load(getenvFrom(env))
		if err != nil {
			t.Errorf("CORS_ORIGIN=%q: %v", v, err)
			continue
		}
		if cfg.CORSOrigin != v {
			t.Errorf("CORS_ORIGIN=%q guardado como %q", v, cfg.CORSOrigin)
		}
	}
}

// As chaves de demo só servem numa máquina local. Um compose copiado para um
// servidor com http e um host de verdade (ou 0.0.0.0) também é produção, e o
// esquema sozinho não pega isso.
func TestLoadRejectsDemoKeysOnANonLoopbackHost(t *testing.T) {
	for _, base := range []string{
		"http://stillon.example",
		"http://stillon.example:8080",
		"http://10.0.0.5:8080",
		"http://192.168.1.10",
		"http://0.0.0.0:8080",
		"http://[::]:8080",
		"http://[2001:db8::1]:8080",
		"http://localhost.stillon.example",
		"http://127.0.0.1.nip.io",
	} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = base
		env["JWT_SECRET"] = base64.StdEncoding.EncodeToString(chavesDeDemo[1])
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "JWT_SECRET") || !strings.Contains(err.Error(), "demonstração") {
			t.Errorf("chave de demo com %s: erro = %v, queria recusa", base, err)
		}
	}
}

func TestLoadAcceptsDemoKeysOnLoopback(t *testing.T) {
	for _, base := range []string{
		"http://localhost:8080",
		"http://LocalHost:8080",
		"http://localhost",
		"http://127.0.0.1:18080",
		"http://127.8.9.1",
		"http://[::1]:8080",
	} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = base
		env["MASTER_KEY"] = base64.StdEncoding.EncodeToString(chavesDeDemo[0])
		env["JWT_SECRET"] = base64.StdEncoding.EncodeToString(chavesDeDemo[1])
		env["IP_HASH_KEY"] = base64.StdEncoding.EncodeToString(chavesDeDemo[2])
		if _, err := Load(getenvFrom(env)); err != nil {
			t.Errorf("chaves de demo com %s (máquina local) deveriam subir: %v", base, err)
		}
	}
}

// Credencial na PUBLIC_BASE_URL vai parar em link de e-mail e no log do boot:
// o boot recusa, e a mensagem não repete o valor.
func TestLoadRejectsUserinfoInPublicBaseURL(t *testing.T) {
	for _, v := range []string{
		"https://usuario:segredo@stillon.example",
		"https://segredo@stillon.example",
		"http://usuario:segredo@localhost:8080",
		"https://:segredo@stillon.example",
	} {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = v
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "PUBLIC_BASE_URL") {
			t.Errorf("PUBLIC_BASE_URL=%q: erro = %v, queria recusa", v, err)
			continue
		}
		if strings.Contains(err.Error(), "segredo") || strings.Contains(err.Error(), "usuario") {
			t.Errorf("PUBLIC_BASE_URL=%q: a mensagem repete a credencial: %v", v, err)
		}
	}
}

// Um prefixo /0 em TRUSTED_PROXIES confia no X-Forwarded-For (ou no
// CLIENT_IP_HEADER) de qualquer origem: é a falha aberta que a lista existe
// para evitar. Também dentro de uma lista com outros prefixos.
func TestLoadRejectsAZeroBitTrustedProxy(t *testing.T) {
	for _, v := range []string{"0.0.0.0/0", "::/0", "10.0.0.0/8, 0.0.0.0/0", "1.2.3.4/0"} {
		env := validEnv()
		env["TRUSTED_PROXIES"] = v
		_, err := Load(getenvFrom(env))
		if err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") || !strings.Contains(err.Error(), "/0") {
			t.Errorf("TRUSTED_PROXIES=%q: erro = %v, queria recusa citando /0", v, err)
		}
	}
}

// O par do Turnstile anda junto, como o do Resend: com só uma das duas, é
// quase sempre esquecimento, e o boot recusa.
func TestTurnstileExigeOPar(t *testing.T) {
	for nome, par := range map[string][2]string{
		"só a site key": {"1x00000000000000000000AA", ""},
		"só o secret":   {"", "1x0000000000000000000000000000000AA"},
	} {
		t.Run(nome, func(t *testing.T) {
			env := validEnv()
			env["TURNSTILE_SITE_KEY"], env["TURNSTILE_SECRET_KEY"] = par[0], par[1]
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), "TURNSTILE_SITE_KEY e TURNSTILE_SECRET_KEY") {
				t.Fatalf("aceito (err = %v)", err)
			}
		})
	}
}

func TestSignupEnabled(t *testing.T) {
	casos := []struct {
		nome          string
		turnstile     bool
		email, ligado bool
	}{
		{"par do Turnstile e e-mail", true, true, true},
		{"par do Turnstile sem e-mail", true, false, false},
		{"e-mail sem o par do Turnstile", false, true, false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			env := validEnv()
			if c.turnstile {
				// validEnv é produção: as chaves de teste da Cloudflare
				// seriam recusadas (TestProducaoRecusaChavesDeTesteDoTurnstile).
				env["TURNSTILE_SITE_KEY"] = "0x4AAAAAAAsinteticaSite"
				env["TURNSTILE_SECRET_KEY"] = "0x4AAAAAAAsinteticaSecret"
			}
			if c.email {
				env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_123", "alertas@stillon.example"
			}
			cfg, err := Load(getenvFrom(env))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.SignupEnabled() != c.ligado {
				t.Errorf("SignupEnabled = %v, queria %v", cfg.SignupEnabled(), c.ligado)
			}
		})
	}
}

// As chaves de teste públicas da Cloudflare passam qualquer desafio (ou
// nenhum): em produção, o cadastro ficaria aberto a robôs. O boot recusa,
// com o e-mail ligado ou não, e cada chave conta sozinha.
func TestProducaoRecusaChavesDeTesteDoTurnstile(t *testing.T) {
	casos := map[string][2]string{
		"site key que passa":     {"1x00000000000000000000AA", "0x4AAAAAAAsinteticaSecret"},
		"site key que falha":     {"2x00000000000000000000AB", "0x4AAAAAAAsinteticaSecret"},
		"site key interativa":    {"3x00000000000000000000FF", "0x4AAAAAAAsinteticaSecret"},
		"secret que passa":       {"0x4AAAAAAAsinteticaSite", "1x0000000000000000000000000000000AA"},
		"secret que falha":       {"0x4AAAAAAAsinteticaSite", "2x0000000000000000000000000000000AA"},
		"secret de token gasto":  {"0x4AAAAAAAsinteticaSite", "3x0000000000000000000000000000000AA"},
		"par de teste com folga": {" 1x00000000000000000000AA ", " 1x0000000000000000000000000000000AA "},
	}
	for nome, par := range casos {
		t.Run(nome, func(t *testing.T) {
			env := validEnv()
			env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_123", "alertas@stillon.example"
			env["TURNSTILE_SITE_KEY"], env["TURNSTILE_SECRET_KEY"] = par[0], par[1]
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), "chave de teste do Turnstile") {
				t.Fatalf("aceito em produção (err = %v)", err)
			}
		})
	}
}

// Em dev (http em localhost), as chaves de teste são o padrão do compose.yaml.
func TestDevAceitaChavesDeTesteDoTurnstile(t *testing.T) {
	env := validEnv()
	env["PUBLIC_BASE_URL"] = "http://localhost:8080"
	env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_123", "alertas@stillon.example"
	env["TURNSTILE_SITE_KEY"], env["TURNSTILE_SECRET_KEY"] = "1x00000000000000000000AA", "1x0000000000000000000000000000000AA"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SignupEnabled() {
		t.Error("SignupEnabled = false com o par de teste em dev, queria true")
	}
}

func TestRemetenteDeContaCaiNoEmailFrom(t *testing.T) {
	env := validEnv()
	env["RESEND_API_KEY"], env["EMAIL_FROM"] = "re_123", "StillOn <alertas@stillon.example>"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.RemetenteDeConta(); got != "StillOn <alertas@stillon.example>" {
		t.Errorf("sem ACCOUNT_EMAIL_FROM: RemetenteDeConta = %q, queria o EMAIL_FROM", got)
	}

	env["ACCOUNT_EMAIL_FROM"] = "StillOn <conta@conta.stillon.example>"
	cfg, err = Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.RemetenteDeConta(); got != "StillOn <conta@conta.stillon.example>" {
		t.Errorf("com ACCOUNT_EMAIL_FROM: RemetenteDeConta = %q, queria o ACCOUNT_EMAIL_FROM", got)
	}
}

func TestAccountEmailFromSemResendFalha(t *testing.T) {
	casos := []struct {
		nome, chave, from, conta string
	}{
		{"sem o Resend", "", "", "conta@conta.stillon.example"},
		{"remetente inválido", "re_123", "alertas@stillon.example", "não é e-mail"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			env := validEnv()
			env["RESEND_API_KEY"], env["EMAIL_FROM"], env["ACCOUNT_EMAIL_FROM"] = c.chave, c.from, c.conta
			_, err := Load(getenvFrom(env))
			if err == nil || !strings.Contains(err.Error(), "ACCOUNT_EMAIL_FROM") {
				t.Fatalf("aceito (err = %v)", err)
			}
		})
	}
}

func TestHostDoTurnstileSoEmProducao(t *testing.T) {
	casos := map[string]string{
		"https://stillon.example":      "stillon.example",
		"https://stillon.example:8443": "stillon.example",
		"http://203.0.113.9:8080":      "203.0.113.9",
		"http://localhost:8080":        "",
		"http://127.0.0.1:18080":       "",
	}
	for base, want := range casos {
		env := validEnv()
		env["PUBLIC_BASE_URL"] = base
		cfg, err := Load(getenvFrom(env))
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		if got := cfg.HostDoTurnstile(); got != want {
			t.Errorf("%s: HostDoTurnstile = %q, queria %q", base, got, want)
		}
	}
}

func TestLogValueRedactsTheTurnstileSecret(t *testing.T) {
	env := validEnv()
	env["TURNSTILE_SITE_KEY"], env["TURNSTILE_SECRET_KEY"] = "site-publica", "secret-do-turnstile"
	cfg, err := Load(getenvFrom(env))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("cfg", "cfg", cfg)
	if strings.Contains(buf.String(), "secret-do-turnstile") {
		t.Errorf("o log vazou o secret do Turnstile: %s", buf.String())
	}
}

// As seis variáveis da vinculação Discord, cada uma com um valor canário: o
// erro de boot nomeia as variáveis e nunca repete um valor (dois deles são
// segredos).
var discordCanarios = map[string]string{
	"DISCORD_OAUTH_CLIENT_ID":     "canario-client-id-111",
	"DISCORD_OAUTH_CLIENT_SECRET": "canario-client-secret-222",
	"DISCORD_BOT_TOKEN":           "canario-bot-token-333",
	"DISCORD_GUILD_ID":            "444000000000000444",
	"DISCORD_VERIFIED_ROLE_ID":    "555000000000000555",
	"DISCORD_INVITE_URL":          "https://discord.gg/canario666",
}

func envComDiscord(publicBaseURL string) map[string]string {
	env := validEnv()
	env["PUBLIC_BASE_URL"] = publicBaseURL
	for nome, valor := range discordCanarios {
		env[nome] = valor
	}
	return env
}

// O servidor e o cargo são IDs do Discord (snowflakes, o formato dos CHECKs
// de discord_links): um valor fora dele derruba o boot nomeando a variável,
// sem repetir o valor, em vez de virar uma falha de config no worker.
func TestConfigDiscordIDsPrecisamSerSnowflake(t *testing.T) {
	for _, nome := range []string{"DISCORD_GUILD_ID", "DISCORD_VERIFIED_ROLE_ID"} {
		for _, valor := range []string{"canario-777", "0777000000000000777", "777", "7770000000000000000777", " 777000000000000777x"} {
			t.Run(nome+"="+valor, func(t *testing.T) {
				env := envComDiscord("https://stillon.example")
				env[nome] = valor
				_, err := Load(getenvFrom(env))
				if err == nil || !strings.Contains(err.Error(), nome) {
					t.Fatalf("aceito (err = %v)", err)
				}
				if strings.Contains(err.Error(), strings.TrimSpace(valor)) {
					t.Errorf("erro repete o valor: %v", err)
				}
			})
		}
	}
}

// Todo subconjunto de uma a cinco das seis variáveis derruba o boot. Nenhuma
// desliga a função; as seis a ligam.
func TestConfigDiscordParcialSemValoresNoErro(t *testing.T) {
	for nome := range discordCanarios {
		if !slices.Contains(discordNomes[:], nome) {
			t.Fatalf("discordNomes não tem %s", nome)
		}
	}
	for mascara := 0; mascara < 1<<len(discordNomes); mascara++ {
		env := validEnv()
		var definidas []string
		for i, nome := range discordNomes {
			if mascara&(1<<i) != 0 {
				env[nome] = discordCanarios[nome]
				definidas = append(definidas, nome)
			}
		}
		t.Run(strings.Join(definidas, "+"), func(t *testing.T) {
			cfg, err := Load(getenvFrom(env))
			switch len(definidas) {
			case 0, len(discordNomes):
				if err != nil {
					t.Fatalf("recusado: %v", err)
				}
				if quer := len(definidas) > 0; cfg.DiscordEnabled() != quer {
					t.Errorf("DiscordEnabled = %v, queria %v", cfg.DiscordEnabled(), quer)
				}
				return
			}
			if err == nil {
				t.Fatal("aceito com configuração parcial")
			}
			for _, nome := range discordNomes {
				if !strings.Contains(err.Error(), nome) {
					t.Errorf("erro não nomeia %s: %v", nome, err)
				}
			}
			for _, valor := range discordCanarios {
				if strings.Contains(err.Error(), valor) {
					t.Errorf("erro repete o valor %q: %v", valor, err)
				}
			}
		})
	}
}

// A flag de loopback só existe para o desenvolvimento local: com ela, nem
// https nem http remoto passam.
func TestConfigDiscordLoopbackRecusaHTTPSEHostRemoto(t *testing.T) {
	casos := []struct {
		url string
		ok  bool
	}{
		{"https://stillon.example", false},
		{"http://stillon.example", false},
		{"http://192.0.2.10:8080", false},
		{"http://localhost:8080", true},
		{"http://127.0.0.1:8080", true},
	}
	for _, c := range casos {
		t.Run(c.url, func(t *testing.T) {
			env := envComDiscord(c.url)
			env["DISCORD_ALLOW_INSECURE_LOOPBACK"] = "true"
			cfg, err := Load(getenvFrom(env))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "DISCORD_ALLOW_INSECURE_LOOPBACK") {
					t.Fatalf("aceito (err = %v)", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("recusado: %v", err)
			}
			if !cfg.DiscordEnabled() || !cfg.DiscordAllowInsecureLoopback {
				t.Errorf("DiscordEnabled = %v, DiscordAllowInsecureLoopback = %v", cfg.DiscordEnabled(), cfg.DiscordAllowInsecureLoopback)
			}
		})
	}
	t.Run("https com a função desligada", func(t *testing.T) {
		env := validEnv()
		env["DISCORD_ALLOW_INSECURE_LOOPBACK"] = "true"
		if _, err := Load(getenvFrom(env)); err == nil || !strings.Contains(err.Error(), "DISCORD_ALLOW_INSECURE_LOOPBACK") {
			t.Fatalf("aceito (err = %v)", err)
		}
	})
	t.Run("valor que não é booleano", func(t *testing.T) {
		env := envComDiscord("http://localhost:8080")
		env["DISCORD_ALLOW_INSECURE_LOOPBACK"] = "sim"
		if _, err := Load(getenvFrom(env)); err == nil || !strings.Contains(err.Error(), "DISCORD_ALLOW_INSECURE_LOOPBACK precisa ser true ou false") {
			t.Fatalf("aceito (err = %v)", err)
		}
	})
}

// Ligada e sem a flag, a função exige PUBLIC_BASE_URL https: nunca cai para
// http, nem em localhost.
func TestConfigDiscordLigadoExigeHTTPSOuLoopbackExplicito(t *testing.T) {
	casos := []struct {
		url string
		ok  bool
	}{
		{"http://stillon.example", false},
		{"http://localhost:8080", false},
		{"", false},
		{"https://stillon.example", true},
	}
	for _, c := range casos {
		t.Run(c.url, func(t *testing.T) {
			cfg, err := Load(getenvFrom(envComDiscord(c.url)))
			if !c.ok {
				if err == nil || !strings.Contains(err.Error(), "a vinculação Discord exige") {
					t.Fatalf("aceito (err = %v)", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("recusado: %v", err)
			}
			if !cfg.DiscordEnabled() || cfg.DiscordAllowInsecureLoopback {
				t.Errorf("DiscordEnabled = %v, DiscordAllowInsecureLoopback = %v", cfg.DiscordEnabled(), cfg.DiscordAllowInsecureLoopback)
			}
		})
	}
}
