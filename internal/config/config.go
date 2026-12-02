// Package config carrega e valida a configuração do processo a partir do
// ambiente. Falha no boot é preferível a falha em runtime: Load acumula todos
// os problemas e os reporta de uma vez, para que o operador corrija tudo numa
// passada só.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Role define quais subsistemas este processo executa (spec §3.1).
type Role string

const (
	RoleAll    Role = "all"
	RoleAPI    Role = "api"
	RoleProber Role = "prober"
)

func (r Role) RunsAPI() bool    { return r == RoleAll || r == RoleAPI }
func (r Role) RunsProber() bool { return r == RoleAll || r == RoleProber }

// chavesDeDemo são as chaves que o compose.yaml publica, de propósito, no
// repositório. Com elas, qualquer um forja JWT e decifra os segredos. O boot
// só as aceita numa máquina local: PUBLIC_BASE_URL http com host localhost ou
// IP de loopback (hostLocal). Https, ou qualquer outro host, é produção.
//
// As três primeiras são as do compose.yaml de hoje, na ordem MASTER_KEY,
// JWT_SECRET e IP_HASH_KEY (TestComposeUsesTheDemoKeys compara pelo índice).
// As três seguintes são as chaves de demo do nome anterior do projeto, e
// continuam recusadas: um .env copiado de um compose antigo as traria para
// produção. Ficam em base64 (demoAntiga), como estavam no compose.
//
// Não mude estes valores sozinhos: o .gitleaks.toml libera exatamente o base64
// destas seis strings, e o compose.yaml usa as três primeiras. Mudar uma chave
// aqui exige mudar as duas pontas junto.
var chavesDeDemo = [][]byte{
	[]byte("demo-stillon-MASTER_KEY-naouse!!"),
	[]byte("demo-stillon-JWT_SECRET-naouse!!"),
	[]byte("demo-stillon-IP_HASH_KEY-naouse!"),
	demoAntiga("ZGVtby12aWdpbHVtZS1NQVNURVJfS0VZLW5hb3VzZSE="),
	demoAntiga("ZGVtby12aWdpbHVtZS1KV1RfU0VDUkVULW5hb3VzZSE="),
	demoAntiga("ZGVtby12aWdpbHVtZS1JUF9IQVNIX0tFWS1uYW91c2U="),
}

// demoAntiga decodifica uma chave de demo antiga escrita em base64. Um valor
// inválido é defeito do código, e não da configuração: panic na inicialização.
func demoAntiga(b64 string) []byte {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		panic("config: chave de demo antiga com base64 inválido: " + err.Error())
	}
	return k
}

// keyLen é o tamanho exigido para toda chave simétrica: 32 bytes (AES-256,
// HMAC-SHA256).
const keyLen = 32

// shutdownGrace é o prazo que o app se dá para encerrar depois do SIGTERM
// (spec §6.2). O stop_grace_period do app no compose.prod.yaml tem de ficar
// acima dele (TestComposeProdGracePeriodCoversTheAppShutdown).
const shutdownGrace = 15 * time.Second

// requestTimeout termina o trabalho no banco antes do WriteTimeout de 30 s
// do servidor, deixando margem para responder com o envelope de erro. A
// exportação da conta (GET /api/v1/me/export) é a exceção: tem prazo próprio
// (httpapi.prazoExportacao) e renova o prazo de escrita a cada escrita.
const requestTimeout = 15 * time.Second

type Config struct {
	Role           Role
	HTTPAddr       string
	MetricsAddr    string
	DatabaseURL    string
	PublicBaseURL  string
	CORSOrigin     string
	MasterKey      []byte
	JWTSecret      []byte
	IPHashKey      []byte
	TrustedProxies []netip.Prefix
	// ClientIPHeader é o cabeçalho de um valor só em que o proxy da
	// plataforma escreve o IP do cliente (no Fly, "Fly-Client-IP"). Vazio,
	// vale o último salto do X-Forwarded-For. Só é lido de TRUSTED_PROXIES.
	//
	// Só serve atrás de um proxy que SUBSTITUI esse cabeçalho em toda
	// requisição, como o do Fly. Um proxy genérico (o Caddy, por padrão)
	// repassa o valor que o cliente mandou, e a origem confiável não prova
	// que foi o proxy que o escreveu: qualquer um escolheria o próprio IP em
	// todo limitador e no ip_hash. Atrás do Caddy, deixe vazio.
	ClientIPHeader string
	LogLevel       slog.Level
	ShutdownGrace  time.Duration
	// RequestTimeout é o prazo de cada requisição da API, de /verify/ e de
	// /p/. Não vem do ambiente: o Load fixa requestTimeout e só os testes,
	// que montam o Config à mão, escolhem outro.
	RequestTimeout time.Duration
	// Argon2MaxConcurrent é o teto de Argon2id simultâneos:
	// cada um custa 64 MiB. ARGON2_MAX_CONCURRENT, de 1 a 64; sem a variável,
	// min(GOMAXPROCS, 4).
	Argon2MaxConcurrent int
	// ContentRulesPerHost é o teto de alvos com regra de conteúdo por host de
	// destino, por usuário: limita o oráculo de leitura da regra.
	// CONTENT_RULES_PER_HOST, de 1 a 100; sem a variável, 5. 100 equivale a
	// desligar, porque é o teto de alvos por usuário.
	ContentRulesPerHost int

	// ProbeBlockedCIDRs são as faixas da própria hospedagem que a sonda
	// recusa, além da lista fixa do safedial (PROBE_BLOCKED_CIDRS). A VPS é
	// dividida com outros projetos, e o IP público dela não é privado.
	// Obrigatória em produção nos papéis que sondam (o boot recusa a variável
	// ausente ou vazia); em dev, vazia, o sondador avisa.
	ProbeBlockedCIDRs []netip.Prefix

	// E-mail pelo Resend (spec §8). A chave é do operador; vazia, o canal
	// de e-mail fica indisponível.
	ResendAPIKey string
	EmailFrom    string

	// AccountEmailFrom é o remetente dos e-mails de conta (confirmação,
	// redefinição de senha, verificação de canal). Opcional: vazio, vale o
	// EmailFrom. Exige o Resend configurado.
	AccountEmailFrom string

	// Par do Turnstile da Cloudflare, para o cadastro público e o "esqueci
	// a senha". Os dois andam juntos; vazios, o cadastro fica desligado. A
	// site key é pública (vai ao painel); o secret, não.
	TurnstileSiteKey   string
	TurnstileSecretKey string

	// Vinculação com o Discord: as seis andam juntas; vazias, a função fica
	// desligada. O client secret e o token do bot são segredos, como a
	// ResendAPIKey: o main os embrulha em crypto.Secret ao montar o cliente.
	// O convite é validado por discordlink.ParseInviteURL no main, porque
	// este pacote só importa a biblioteca padrão.
	DiscordOAuthClientID     string
	DiscordOAuthClientSecret string
	DiscordBotToken          string
	DiscordGuildID           string
	DiscordVerifiedRoleID    string
	DiscordInviteURL         string

	// DiscordAllowInsecureLoopback permite o callback do OAuth em http, só
	// com PUBLIC_BASE_URL http de loopback (desenvolvimento local). Padrão
	// false; nunca vale para http remoto.
	DiscordAllowInsecureLoopback bool
}

// DiscordEnabled diz se o operador configurou a vinculação com o Discord: as
// seis variáveis definidas.
func (c *Config) DiscordEnabled() bool {
	for _, v := range c.discord() {
		if v == "" {
			return false
		}
	}
	return true
}

// discord devolve os valores das seis variáveis na ordem de discordNomes.
func (c *Config) discord() [6]string {
	return [6]string{
		c.DiscordOAuthClientID, c.DiscordOAuthClientSecret, c.DiscordBotToken,
		c.DiscordGuildID, c.DiscordVerifiedRoleID, c.DiscordInviteURL,
	}
}

// discordNomes são as variáveis da vinculação, na ordem de Config.discord.
var discordNomes = [6]string{
	"DISCORD_OAUTH_CLIENT_ID", "DISCORD_OAUTH_CLIENT_SECRET", "DISCORD_BOT_TOKEN",
	"DISCORD_GUILD_ID", "DISCORD_VERIFIED_ROLE_ID", "DISCORD_INVITE_URL",
}

// EmailEnabled diz se o operador configurou o envio de e-mail.
func (c *Config) EmailEnabled() bool { return c.ResendAPIKey != "" }

// SignupEnabled diz se o cadastro público está ligado: exige o par do
// Turnstile e o e-mail, porque sem e-mail ninguém confirma a conta.
func (c *Config) SignupEnabled() bool {
	return c.TurnstileSiteKey != "" && c.TurnstileSecretKey != "" && c.EmailEnabled()
}

// RemetenteDeConta é o remetente dos e-mails de conta: ACCOUNT_EMAIL_FROM
// ou, vazio, o EMAIL_FROM.
func (c *Config) RemetenteDeConta() string {
	if c.AccountEmailFrom != "" {
		return c.AccountEmailFrom
	}
	return c.EmailFrom
}

// HostDoTurnstile é o hostname que o siteverify precisa devolver: o da
// PUBLIC_BASE_URL em produção. Em dev, vazio desliga a conferência, porque
// as chaves de teste respondem sempre example.com.
func (c *Config) HostDoTurnstile() string {
	if !emProducao(c.PublicBaseURL) {
		return ""
	}
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Load recebe getenv como parâmetro em vez de chamar os.Getenv diretamente.
// Isso torna a função pura e testável sem mexer no ambiente do processo de
// teste, o que evita testes que interferem uns nos outros ao rodar em paralelo.
//
// A ordem das leituras é a ordem dos erros no errors.Join, e quem corrige um
// deploy quebrado lê de cima para baixo: ela segue a dos campos do Config.
func Load(getenv func(string) string) (*Config, error) {
	l := &leitor{getenv: getenv}

	// O papel efetivo vem antes das métricas: o padrão de METRICS_ADDR depende
	// dele. O --role já sobrepôs ROLE antes do Load.
	role := l.papel()

	cfg := &Config{
		Role:                role,
		HTTPAddr:            l.httpAddr("HTTP_ADDR", ":8080"),
		MetricsAddr:         l.metricsAddr("METRICS_ADDR", role),
		DatabaseURL:         l.obrigatoria("DATABASE_URL"),
		PublicBaseURL:       l.publicBaseURL("PUBLIC_BASE_URL"),
		CORSOrigin:          l.corsOrigin("CORS_ORIGIN"),
		MasterKey:           l.chave("MASTER_KEY"),
		JWTSecret:           l.chave("JWT_SECRET"),
		IPHashKey:           l.chave("IP_HASH_KEY"),
		TrustedProxies:      l.proxies("TRUSTED_PROXIES"),
		ClientIPHeader:      l.clientIPHeader("CLIENT_IP_HEADER"),
		ProbeBlockedCIDRs:   l.hospedagem("PROBE_BLOCKED_CIDRS"),
		ShutdownGrace:       shutdownGrace,
		RequestTimeout:      requestTimeout,
		Argon2MaxConcurrent: l.argon2("ARGON2_MAX_CONCURRENT"),
		ContentRulesPerHost: l.regrasPorHost("CONTENT_RULES_PER_HOST"),
		ResendAPIKey:        strings.TrimSpace(getenv("RESEND_API_KEY")),
		EmailFrom:           strings.TrimSpace(getenv("EMAIL_FROM")),
		AccountEmailFrom:    strings.TrimSpace(getenv("ACCOUNT_EMAIL_FROM")),
		TurnstileSiteKey:    strings.TrimSpace(getenv("TURNSTILE_SITE_KEY")),
		TurnstileSecretKey:  strings.TrimSpace(getenv("TURNSTILE_SECRET_KEY")),

		DiscordOAuthClientID:         strings.TrimSpace(getenv("DISCORD_OAUTH_CLIENT_ID")),
		DiscordOAuthClientSecret:     strings.TrimSpace(getenv("DISCORD_OAUTH_CLIENT_SECRET")),
		DiscordBotToken:              strings.TrimSpace(getenv("DISCORD_BOT_TOKEN")),
		DiscordGuildID:               strings.TrimSpace(getenv("DISCORD_GUILD_ID")),
		DiscordVerifiedRoleID:        strings.TrimSpace(getenv("DISCORD_VERIFIED_ROLE_ID")),
		DiscordInviteURL:             strings.TrimSpace(getenv("DISCORD_INVITE_URL")),
		DiscordAllowInsecureLoopback: l.booleano("DISCORD_ALLOW_INSECURE_LOOPBACK"),
	}

	l.exigirEmailPareado(cfg)
	l.exigirRemetenteDeConta(cfg)
	l.exigirTurnstilePareado(cfg)
	l.exigirDiscord(cfg)
	avisarSeFaltaListaDeProxies(cfg)
	l.exigirListaDaHospedagem(cfg)
	l.recusarChavesDeDemo(cfg)
	l.recusarTurnstileDeTeste(cfg)
	cfg.LogLevel = l.nivelDeLog()

	if len(l.errs) > 0 {
		return nil, errors.Join(l.errs...)
	}
	return cfg, nil
}

// leitor lê as variáveis de ambiente e acumula os problemas: o Load reporta
// todos de uma vez, na ordem em que foram achados.
type leitor struct {
	getenv func(string) string
	errs   []error
}

func (l *leitor) falha(formato string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf(formato, args...))
}

func (l *leitor) obrigatoria(name string) string {
	v := strings.TrimSpace(l.getenv(name))
	if v == "" {
		l.falha("variável obrigatória ausente: %s", name)
	}
	return v
}

func (l *leitor) opcional(name, def string) string {
	if v := strings.TrimSpace(l.getenv(name)); v != "" {
		return v
	}
	return def
}

// booleano lê uma variável true/false; vazia é false. A mensagem omite o
// valor, como as demais.
func (l *leitor) booleano(name string) bool {
	raw := strings.TrimSpace(l.getenv(name))
	if raw == "" {
		return false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		l.falha("%s precisa ser true ou false", name)
		return false
	}
	return v
}

func (l *leitor) chave(name string) []byte {
	raw := l.obrigatoria(name)
	if raw == "" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		l.falha("%s não é base64 válido", name)
		return nil
	}
	if len(b) != keyLen {
		l.falha("%s deve ter %d bytes depois de decodificar, tem %d", name, keyLen, len(b))
		return nil
	}
	return b
}

func (l *leitor) papel() Role {
	role := Role(l.opcional("ROLE", string(RoleAll)))
	switch role {
	case RoleAll, RoleAPI, RoleProber:
	default:
		l.falha("ROLE inválido: %q (use all, api ou prober)", role)
	}
	return role
}

// proxies lê TRUSTED_PROXIES, a lista de origens cujo X-Forwarded-For vale.
// Vazia por padrão, e isso é deliberado: sem lista, o cabeçalho é ignorado e a
// falha é FECHADA (todos dividem um balde de rate limit). Acreditar no
// XFF de qualquer origem seria falha ABERTA — o atacante escolheria o
// próprio balde e a origem gravada na auditoria. Em produção atrás de um
// proxy, preencher esta lista é obrigatório; o aviso no boot cobra isso.
func (l *leitor) proxies(name string) []netip.Prefix {
	raw := strings.TrimSpace(l.getenv(name))
	if raw == "" {
		return nil
	}
	var out []netip.Prefix
	for _, parte := range strings.Split(raw, ",") {
		parte = strings.TrimSpace(parte)
		if parte == "" {
			continue
		}
		p, err := netip.ParsePrefix(parte)
		if err != nil {
			l.falha("%s: %q não é um CIDR válido", name, parte)
			continue
		}
		// Um /0 confia em qualquer origem: a falha aberta que a lista
		// existe para evitar. Para medir o proxy, use o /32 ou o /128.
		if p.Bits() == 0 {
			l.falha("%s: %q é um prefixo /0, que confiaria no cabeçalho de qualquer origem; liste só os proxies", name, parte)
			continue
		}
		out = append(out, p)
	}
	return out
}

// hospedagem lê PROBE_BLOCKED_CIDRS: IPs ou CIDRs da própria hospedagem, v4 ou
// v6, separados por vírgula, sem espaço nem item vazio. Um item inválido
// derruba o boot: uma lista lida pela metade deixaria a hospedagem aberta
// sem aviso, e ",,," lida como vazia esconderia o erro de digitação.
func (l *leitor) hospedagem(name string) []netip.Prefix {
	valor := l.getenv(name)
	if valor == "" {
		return nil
	}
	var out []netip.Prefix
	for _, parte := range strings.Split(valor, ",") {
		p, err := faixaDaHospedagem(parte)
		if err != nil {
			l.falha("%s: %q %w", name, parte, err)
			continue
		}
		out = append(out, p)
	}
	return out
}

// httpAddr lê o endereço de escuta da API: host opcional (IP ou hostname) e
// porta obrigatória de 1 a 65535. Sem a variável, usa def.
func (l *leitor) httpAddr(name, def string) string {
	raw := l.opcional(name, def)
	host, porta, err := net.SplitHostPort(raw)
	if err == nil && portaValida(porta) && (host == "" || hostValido(host)) {
		return raw
	}
	l.falha("%s %q precisa ser host:porta válido com porta de 1 a 65535", name, raw)
	return ""
}

// metricsAddr lê o endereço de /metrics, que entrega o mapa operacional
// (spec §5.7): quantos alvos, que latências, quanta conexão. Só escuta em
// loopback; "off", em qualquer caixa, desliga. Um host vazio (":9090")
// escutaria em todas as interfaces, e por isso é erro, não padrão.
//
// Sem a variável, o padrão é por papel: o sondador fica
// na 9091, e --role=api e --role=prober no mesmo host deixam de disputar
// a 9090. Definida (inclusive off), ela vale como sempre.
func (l *leitor) metricsAddr(name string, role Role) string {
	padrao := "127.0.0.1:9090"
	if role == RoleProber {
		padrao = "127.0.0.1:9091"
	}
	raw := l.opcional(name, padrao)
	if strings.EqualFold(raw, "off") {
		return ""
	}
	host, porta, err := net.SplitHostPort(raw)
	if err == nil && portaValida(porta) {
		if strings.EqualFold(host, "localhost") {
			return raw
		}
		if ip, perr := netip.ParseAddr(host); perr == nil && ip.IsLoopback() {
			return raw
		}
	}
	l.falha("%s %q precisa escutar em loopback (127.0.0.1, [::1] ou localhost) com porta de 1 a 65535 ou ser \"off\"", name, raw)
	return ""
}

// urlHTTPBase lê uma variável obrigatória e garante esquema http(s), host não
// vazio e ausência de credenciais na URL, sem repetir o valor configurado.
func (l *leitor) urlHTTPBase(name, msgInvalida, msgCredenciais string) (*url.URL, string, bool) {
	raw := l.obrigatoria(name)
	if raw == "" {
		return nil, "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" ||
		!(strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
		l.falha(msgInvalida, name)
		return nil, "", false
	}
	if u.User != nil {
		l.falha(msgCredenciais, name)
		return nil, "", false
	}
	return u, raw, true
}

// corsOrigin lê CORS_ORIGIN: esquema http(s), host válido e porta opcional
// válida, sem credenciais, path, query ou fragmento. Omite o valor nos erros.
func (l *leitor) corsOrigin(name string) string {
	const msgInvalida = "%s precisa ser uma origem http(s) sem path, como https://app.exemplo.com"
	u, raw, ok := l.urlHTTPBase(
		name,
		msgInvalida,
		"%s não pode trazer credenciais na origem (a parte com @ antes do host)",
	)
	if !ok {
		return ""
	}
	if !hostValido(u.Hostname()) {
		l.falha(msgInvalida, name)
		return ""
	}
	if strings.ContainsAny(raw, "?#") || u.Path != "" {
		l.falha("%s deve conter só esquema, host e porta opcional, sem path, query ou fragmento", name)
		return ""
	}
	if strings.HasSuffix(u.Host, ":") || (u.Port() != "" && !portaValida(u.Port())) {
		l.falha("%s precisa ter porta válida de 1 a 65535", name)
		return ""
	}
	return raw
}

func portaValida(porta string) bool {
	if porta == "" || porta[0] == '0' {
		return false
	}
	for i := 0; i < len(porta); i++ {
		if porta[i] < '0' || porta[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(porta)
	return err == nil && n >= 1 && n <= 65535
}

func hostValido(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for rotulo := range strings.SplitSeq(host, ".") {
		if rotulo == "" || len(rotulo) > 63 || rotulo[0] == '-' || rotulo[len(rotulo)-1] == '-' {
			return false
		}
		for i := 0; i < len(rotulo); i++ {
			c := rotulo[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}

// publicBaseURL decide se o processo está em produção (https): recusa
// das chaves de demo, cookie Secure, aviso de TRUSTED_PROXIES. Um valor
// malformado que começa com https:// não pode passar como http (falha
// aberta), então ele precisa ser uma URL http(s) absoluta, com host.
// Credenciais, query e fragmento são recusados para montar links. As
// mensagens omitem o valor, que pode conter segredos.
func (l *leitor) publicBaseURL(name string) string {
	_, raw, ok := l.urlHTTPBase(
		name,
		"%s precisa ser uma URL http(s) absoluta com host, como https://status.exemplo.com",
		"%s não pode trazer credenciais na URL (a parte com @ antes do host)",
	)
	if !ok {
		return ""
	}
	if strings.ContainsAny(raw, "?#") {
		l.falha("%s não pode trazer query ou fragmento", name)
		return ""
	}
	return raw
}

// clientIPHeader lê CLIENT_IP_HEADER, um nome de cabeçalho HTTP de um valor
// só. O X-Forwarded-For é recusado aqui porque tem vários valores e já é o
// comportamento padrão (variável vazia). Só para proxy que substitui o
// cabeçalho (o do Fly); atrás do Caddy, vazio (ver Config.ClientIPHeader).
func (l *leitor) clientIPHeader(name string) string {
	raw := strings.TrimSpace(l.getenv(name))
	if raw == "" {
		return ""
	}
	if !nomeDeCabecalho(raw) {
		l.falha("%s %q não é um nome de cabeçalho HTTP", name, raw)
		return ""
	}
	if strings.EqualFold(raw, "X-Forwarded-For") {
		l.falha("%s: deixe vazio para usar o X-Forwarded-For; a variável é para um cabeçalho de um valor só, como Fly-Client-IP", name)
		return ""
	}
	if cabecalhoProibido(raw) {
		l.falha("%s %q não carrega o IP do cliente: a variável é para o cabeçalho de um valor só que o proxy escreve, como Fly-Client-IP", name, raw)
		return ""
	}
	return http.CanonicalHeaderKey(raw)
}

// argon2 lê ARGON2_MAX_CONCURRENT: o teto de Argon2id simultâneos. Zero
// trancaria todo login; acima de 64 (4 GiB) o teto deixa de proteger a memória.
// O padrão é o mesmo de auth.DefaultArgon2MaxConcurrent (o config não importa o
// auth).
func (l *leitor) argon2(name string) int {
	raw := strings.TrimSpace(l.getenv(name))
	if raw == "" {
		return min(runtime.GOMAXPROCS(0), 4)
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 64 {
		l.falha("%s %q precisa ser um inteiro de 1 a 64", name, raw)
		return 0
	}
	return n
}

// regrasPorHost lê CONTENT_RULES_PER_HOST: o teto de regras de conteúdo por
// host. O padrão é o mesmo de targets.DefaultContentRulesPerHost (o
// config não importa o targets).
func (l *leitor) regrasPorHost(name string) int {
	raw := strings.TrimSpace(l.getenv(name))
	if raw == "" {
		return 5
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 {
		l.falha("%s %q precisa ser um inteiro de 1 a 100", name, raw)
		return 0
	}
	return n
}

// exigirEmailPareado cobra que as duas variáveis de e-mail andam juntas. Sem
// nenhuma, o e-mail fica desligado, e cadastrar um canal de e-mail responde
// que ele está indisponível. Com só uma, é quase sempre esquecimento, e o boot
// recusa.
func (l *leitor) exigirEmailPareado(cfg *Config) {
	switch {
	case (cfg.ResendAPIKey == "") != (cfg.EmailFrom == ""):
		l.errs = append(l.errs, errors.New("RESEND_API_KEY e EMAIL_FROM andam juntas: defina as duas, ou nenhuma"))
	case cfg.EmailFrom != "":
		if _, err := mail.ParseAddress(cfg.EmailFrom); err != nil {
			l.errs = append(l.errs, errors.New("EMAIL_FROM não é um endereço válido (use \"Nome <a@b.com>\" ou a@b.com)"))
		}
	}
}

// exigirRemetenteDeConta aplica ao ACCOUNT_EMAIL_FROM a regra do
// exigirEmailPareado: sem o Resend, o remetente não serve para nada, e o
// boot recusa o esquecimento; com ele, precisa ser um endereço válido.
func (l *leitor) exigirRemetenteDeConta(cfg *Config) {
	switch {
	case cfg.AccountEmailFrom == "":
	case cfg.ResendAPIKey == "":
		l.errs = append(l.errs, errors.New("ACCOUNT_EMAIL_FROM exige RESEND_API_KEY e EMAIL_FROM: defina as três, ou deixe ACCOUNT_EMAIL_FROM vazia"))
	default:
		if _, err := mail.ParseAddress(cfg.AccountEmailFrom); err != nil {
			l.errs = append(l.errs, errors.New("ACCOUNT_EMAIL_FROM não é um endereço válido (use \"Nome <a@b.com>\" ou a@b.com)"))
		}
	}
}

// exigirTurnstilePareado cobra que o par do Turnstile anda junto. Sem
// nenhuma das duas, o cadastro fica desligado; com só uma, o boot recusa.
func (l *leitor) exigirTurnstilePareado(cfg *Config) {
	if (cfg.TurnstileSiteKey == "") != (cfg.TurnstileSecretKey == "") {
		l.errs = append(l.errs, errors.New("TURNSTILE_SITE_KEY e TURNSTILE_SECRET_KEY andam juntas: defina as duas, ou nenhuma"))
	}
}

// snowflakeDoDiscord é o formato de um ID do Discord, o mesmo dos CHECKs de
// discord_links e do discordapi: servidor e cargo fora dele virariam uma
// falha de configuração só no worker, depois do boot.
var snowflakeDoDiscord = regexp.MustCompile(`^[1-9][0-9]{16,19}$`)

// exigirDiscord cobra que as seis variáveis do Discord andam juntas, como o
// par do Resend, e que o callback do OAuth nunca caia para http remoto: com a
// função ligada, PUBLIC_BASE_URL é https, ou http de loopback com a flag
// explícita. A flag fora do loopback é recusada mesmo com a função desligada.
// As mensagens nomeiam as variáveis e nunca repetem um valor.
func (l *leitor) exigirDiscord(cfg *Config) {
	var faltam []string
	for i, v := range cfg.discord() {
		if v == "" {
			faltam = append(faltam, discordNomes[i])
		}
	}
	if len(faltam) > 0 && len(faltam) < len(discordNomes) {
		l.falha("%s andam juntas: defina as seis, ou nenhuma (faltam: %s)",
			strings.Join(discordNomes[:], ", "), strings.Join(faltam, ", "))
	}
	if cfg.DiscordEnabled() {
		for _, id := range []struct{ nome, valor string }{
			{"DISCORD_GUILD_ID", cfg.DiscordGuildID}, {"DISCORD_VERIFIED_ROLE_ID", cfg.DiscordVerifiedRoleID},
		} {
			if !snowflakeDoDiscord.MatchString(id.valor) {
				l.falha("%s precisa ser um ID do Discord: só dígitos, de 17 a 20, sem zero à esquerda", id.nome)
			}
		}
	}
	if cfg.DiscordAllowInsecureLoopback && (EhHTTPS(cfg.PublicBaseURL) || !hostLocal(cfg.PublicBaseURL)) {
		l.falha("DISCORD_ALLOW_INSECURE_LOOPBACK=true só vale com PUBLIC_BASE_URL http em localhost ou num IP de loopback")
	}
	if cfg.DiscordEnabled() && !EhHTTPS(cfg.PublicBaseURL) && !cfg.DiscordAllowInsecureLoopback {
		l.falha("a vinculação Discord exige PUBLIC_BASE_URL https " +
			"(em desenvolvimento local, http de loopback com DISCORD_ALLOW_INSECURE_LOOPBACK=true)")
	}
}

// avisarSeFaltaListaDeProxies cobre o https sem lista de proxies, que quase
// sempre significa "esqueci de configurar": o deploy é atrás de um proxy, e sem
// a lista todo o rate limit por IP e todo o ip_hash da auditoria colapsam num
// valor só. É aviso e não erro porque um TLS terminado no próprio processo é
// legítimo, só é raro.
func avisarSeFaltaListaDeProxies(cfg *Config) {
	if EhHTTPS(cfg.PublicBaseURL) && len(cfg.TrustedProxies) == 0 {
		slog.Warn("TRUSTED_PROXIES vazio com PUBLIC_BASE_URL https: " +
			"se houver proxy na frente, o rate limit por IP e o ip_hash da auditoria " +
			"colapsam num valor único para todos os clientes")
	}
}

// exigirListaDaHospedagem é o fail-closed da sonda: sem a lista, ela alcança as
// portas dos vizinhos da VPS. Lê o valor cru: um item inválido já tem o
// erro dele, e "ausente" ao lado esconderia o erro de digitação.
func (l *leitor) exigirListaDaHospedagem(cfg *Config) {
	if exigeListaDaHospedagem(cfg.PublicBaseURL, cfg.Role) && l.getenv("PROBE_BLOCKED_CIDRS") == "" {
		l.errs = append(l.errs, errors.New(erroListaDaHospedagemAusente))
	}
}

// recusarChavesDeDemo faz as chaves de demo só valerem numa máquina local (http
// e host de loopback). Um compose copiado para um servidor com http e um host
// de verdade, ou 0.0.0.0, também é produção.
func (l *leitor) recusarChavesDeDemo(cfg *Config) {
	if !emProducao(cfg.PublicBaseURL) {
		return
	}
	for _, k := range []struct {
		nome  string
		valor []byte
	}{{"MASTER_KEY", cfg.MasterKey}, {"JWT_SECRET", cfg.JWTSecret}, {"IP_HASH_KEY", cfg.IPHashKey}} {
		if chaveDeDemo(k.valor) {
			l.falha("%s é uma chave de demonstração do compose.yaml, pública no repositório; "+
				"ela só é aceita com PUBLIC_BASE_URL http em localhost ou num IP de loopback; "+
				"gere uma com `openssl rand -base64 32`", k.nome)
		}
	}
}

// prefixosDeTesteDoTurnstile são os das chaves de teste públicas da
// Cloudflare (site keys e secrets): 1x passa sempre, 2x falha sempre, 3x
// força o desafio interativo ou responde token já usado.
var prefixosDeTesteDoTurnstile = []string{"1x00000000", "2x00000000", "3x00000000"}

// recusarTurnstileDeTeste faz as chaves de teste do Turnstile só valerem
// fora de produção (a mesma regra das chaves de demo). O secret de teste
// aceita o token fixo que qualquer um conhece: em produção, o cadastro
// ficaria aberto a robôs. Recusa com o e-mail ligado ou não, porque ligar o
// e-mail depois não deve abrir o cadastro com a chave errada.
func (l *leitor) recusarTurnstileDeTeste(cfg *Config) {
	if !emProducao(cfg.PublicBaseURL) {
		return
	}
	for _, k := range []struct{ nome, valor string }{
		{"TURNSTILE_SITE_KEY", cfg.TurnstileSiteKey},
		{"TURNSTILE_SECRET_KEY", cfg.TurnstileSecretKey},
	} {
		for _, p := range prefixosDeTesteDoTurnstile {
			if strings.HasPrefix(k.valor, p) {
				l.falha("%s é uma chave de teste do Turnstile, pública na documentação da Cloudflare; "+
					"ela só é aceita com PUBLIC_BASE_URL http em localhost ou num IP de loopback; "+
					"use as chaves do widget criado no painel da Cloudflare", k.nome)
				break
			}
		}
	}
}

func (l *leitor) nivelDeLog() slog.Level {
	switch lvl := strings.ToLower(l.opcional("LOG_LEVEL", "info")); lvl {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		l.falha("LOG_LEVEL inválido: %q (use debug, info, warn ou error)", lvl)
		return slog.LevelInfo
	}
}

// EhHTTPS diz se PUBLIC_BASE_URL (ou outra URL) usa o esquema https. O esquema
// de uma URL não diferencia maiúsculas (RFC 3986, 3.1): "HTTPS://…" é https, e
// um prefixo literal "https://" deixaria esse valor passar como http pelo
// portão das chaves de demo e tiraria o Secure do cookie de refresh.
func EhHTTPS(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && strings.EqualFold(u.Scheme, "https")
}

// emProducao é a regra única de produção do boot: PUBLIC_BASE_URL https, ou
// http com host fora do loopback (um compose copiado para um servidor também
// é produção). Vazia é a PUBLIC_BASE_URL que já falhou, e não decide nada.
func emProducao(publicBaseURL string) bool {
	return publicBaseURL != "" && (EhHTTPS(publicBaseURL) || !hostLocal(publicBaseURL))
}

// exigeListaDaHospedagem diz se o boot recusa PROBE_BLOCKED_CIDRS vazia:
// em produção (a mesma regra das chaves de demo) e só nos papéis que
// sondam. O papel api nunca disca um alvo; em dev não há vizinhos.
func exigeListaDaHospedagem(publicBaseURL string, role Role) bool {
	return emProducao(publicBaseURL) && role.RunsProber()
}

// erroListaDaHospedagemAusente é estável, para o teste e para a busca no log.
const erroListaDaHospedagemAusente = "variável obrigatória ausente em produção: PROBE_BLOCKED_CIDRS " +
	"(os IPs públicos da própria VPS: o v4 e a /64 do v6, separados só por vírgula; " +
	"sem ela a sonda alcança as portas dos outros projetos da máquina)"

// faixaDaHospedagem lê um item de PROBE_BLOCKED_CIDRS. O IP solto vira /32 ou
// /128, e o v4 mapeado vira v4: o safedial compara o IP já com Unmap. Pelo
// mesmo motivo, um CIDR escrito como v6 mapeado é recusado, porque nunca
// casaria. O erro completa a frase "<variável>: <item> ...".
func faixaDaHospedagem(s string) (netip.Prefix, error) {
	switch {
	case s == "":
		return netip.Prefix{}, errors.New("é um item vazio entre vírgulas")
	case s != strings.TrimSpace(s):
		return netip.Prefix{}, errors.New("tem espaço em volta; separe os itens só por vírgula")
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, errors.New("não é um CIDR válido")
		}
		if p.Addr().Is4In6() {
			return netip.Prefix{}, errors.New("é um CIDR IPv4 escrito como IPv6 mapeado; use a forma IPv4")
		}
		// Como no TRUSTED_PROXIES: um /0 recusaria todo alvo, e todos os
		// monitores cairiam em down/blocked por um erro de digitação.
		if p.Bits() == 0 {
			return netip.Prefix{}, errors.New("é um prefixo /0, que recusaria todo alvo; liste só a hospedagem")
		}
		return p.Masked(), nil
	}
	ip, err := netip.ParseAddr(s)
	if err != nil || ip.Zone() != "" {
		return netip.Prefix{}, errors.New("não é um IP nem um CIDR válido")
	}
	ip = ip.Unmap()
	return netip.PrefixFrom(ip, ip.BitLen()), nil
}

// hostLocal diz se o host da URL é localhost ou um IP de loopback
// (127.0.0.0/8, ::1). Um nome que só começa com "localhost" ou "127." (como
// localhost.exemplo.com ou 127.0.0.1.nip.io) resolve para onde o dono do
// domínio quiser, e não conta.
func hostLocal(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}

func chaveDeDemo(k []byte) bool {
	for _, d := range chavesDeDemo {
		if bytes.Equal(k, d) {
			return true
		}
	}
	return false
}

// cabecalhosProibidos são nomes que nunca carregam o IP do cliente, mas que
// alguém copiaria por engano para o CLIENT_IP_HEADER. Com um deles,
// o app leria um valor que não é IP, cairia no endereço do proxy para todo
// cliente e só avisaria uma vez por minuto no log: o erro de configuração
// apareceria como rate limit coletivo, e não no boot.
//
// É uma lista de proibidos, e não de permitidos, de propósito: uma lista de
// permitidos recusaria o cabeçalho de um proxy legítimo que não estivesse
// nela, e trocar de provedor exigiria mudar código.
var cabecalhosProibidos = []string{
	"Forwarded",
	"Host", "Cookie", "Authorization", "Proxy-Authorization",
	"Connection", "Upgrade", "TE", "Trailer", "Transfer-Encoding", "Keep-Alive",
	"Content-Length", "Content-Type",
}

// cabecalhoProibido também recusa toda a família X-Forwarded-* (Host, Proto,
// Port...): nenhum deles é o endereço do cliente. O X-Forwarded-For tem
// mensagem própria antes desta checagem.
func cabecalhoProibido(nome string) bool {
	if len(nome) >= len("X-Forwarded-") && strings.EqualFold(nome[:len("X-Forwarded-")], "X-Forwarded-") {
		return true
	}
	for _, p := range cabecalhosProibidos {
		if strings.EqualFold(nome, p) {
			return true
		}
	}
	return false
}

// nomeDeCabecalho aceita só os caracteres de "token" da RFC 9110 que fazem
// sentido num nome de cabeçalho: letras, dígitos e hífen.
func nomeDeCabecalho(s string) bool {
	for _, c := range s {
		ok := c == '-' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !ok {
			return false
		}
	}
	return true
}

// LogValue garante que registrar a configuração nunca imprime material de
// chave nem a string de conexão (que embute a senha do banco). É a mesma
// estratégia do tipo crypto.Secret: a proteção é do tipo, não da disciplina.
func (c *Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("role", string(c.Role)),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("metrics_addr", c.MetricsAddr),
		slog.String("public_base_url", c.PublicBaseURL),
		slog.String("cors_origin", c.CORSOrigin),
		slog.Int("trusted_proxies", len(c.TrustedProxies)),
		slog.String("client_ip_header", c.ClientIPHeader),
		slog.Int("probe_blocked_cidrs", len(c.ProbeBlockedCIDRs)),
		slog.Int("argon2_max_concurrent", c.Argon2MaxConcurrent),
		slog.Int("content_rules_per_host", c.ContentRulesPerHost),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("database_url", "[REDACTED]"),
		slog.String("master_key", "[REDACTED]"),
		slog.String("jwt_secret", "[REDACTED]"),
		slog.String("ip_hash_key", "[REDACTED]"),
		slog.Bool("email_enabled", c.EmailEnabled()),
		slog.String("email_from", c.EmailFrom),
		slog.String("resend_api_key", "[REDACTED]"),
		slog.String("account_email_from", c.AccountEmailFrom),
		slog.Bool("signup_enabled", c.SignupEnabled()),
		slog.String("turnstile_site_key", c.TurnstileSiteKey),
		slog.String("turnstile_secret_key", "[REDACTED]"),
		slog.Bool("discord_enabled", c.DiscordEnabled()),
		slog.String("discord_oauth_client_id", c.DiscordOAuthClientID),
		slog.String("discord_oauth_client_secret", "[REDACTED]"),
		slog.String("discord_bot_token", "[REDACTED]"),
		slog.String("discord_guild_id", c.DiscordGuildID),
		slog.String("discord_verified_role_id", c.DiscordVerifiedRoleID),
		slog.String("discord_invite_url", c.DiscordInviteURL),
		slog.Bool("discord_allow_insecure_loopback", c.DiscordAllowInsecureLoopback),
	)
}
