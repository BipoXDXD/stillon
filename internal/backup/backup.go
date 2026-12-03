// Package backup supervisiona a referência consistente e o dump; o restauro
// e a aceitação do backup continuam no chamador.
package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Protocol = "stillon-backup-snapshot-v1"

type Reference struct{ Version, Users, Targets int64 }

type options struct {
	connectTimeout, prepareTimeout, dumpTimeout, totalTimeout time.Duration
	grace, cleanup, checkInterval                             time.Duration
	psqlPath, dumpPath                                        string
	protectParent                                             bool
	afterReference                                            func(context.Context, Reference) error
}

func defaultOptions() options {
	return options{connectTimeout: 10 * time.Second, prepareTimeout: 30 * time.Second, dumpTimeout: 540 * time.Second, totalTimeout: 600 * time.Second, grace: 5 * time.Second, cleanup: 5 * time.Second, checkInterval: time.Second, psqlPath: "/usr/local/bin/psql", dumpPath: "/usr/local/bin/pg_dump", protectParent: true}
}

// Run não imprime nem inclui URI ou senha nos erros; em falha dos clientes,
// anexa diagnóstico sanitizado do stderr (com classe SQLSTATE quando houver).
// O sucesso exige dump/Wait, ausência de outras sessões da execução e
// rollback/EOF/Wait do exportador. A ausência posterior do próprio backend é
// verificada nos ensaios por uma conexão observadora externa.
func Run(ctx context.Context, publicURI, password, output string) (Reference, error) {
	return run(ctx, publicURI, password, output, defaultOptions())
}

func validateURI(raw string) error {
	invalid := errors.New("URI pública da origem inválida ou com parâmetro reservado")
	if strings.ContainsAny(raw, "\x00\r\n") {
		return invalid
	}
	u, e := url.Parse(raw)
	if e != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil || u.User.Username() == "" || u.Fragment != "" {
		return invalid
	}
	if _, has := u.User.Password(); has {
		return invalid
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return invalid
	}
	for key := range q {
		switch strings.ToLower(key) {
		case "options", "service", "application_name", "fallback_application_name", "connect_timeout", "password", "sslpassword", "passfile", "oauth_client_secret", "scram_client_key", "scram_server_key":
			return invalid
		}
	}
	return nil
}

var snapshotID = regexp.MustCompile(`^[0-9A-Fa-f]+-[0-9A-Fa-f]+-[0-9]+$`)

func parseReference(line string) (string, Reference, error) {
	bad := errors.New("referência da origem inválida")
	if len(line) > 512 || !strings.HasSuffix(line, "\n") {
		return "", Reference{}, bad
	}
	fields := strings.Split(strings.TrimSuffix(line, "\n"), "|")
	if len(fields) != 4 || !snapshotID.MatchString(fields[0]) {
		return "", Reference{}, bad
	}
	nums := [3]int64{}
	for i, field := range fields[1:] {
		if field == "" || strings.ContainsAny(field, "+- \r\n\t") {
			return "", Reference{}, bad
		}
		n, e := strconv.ParseInt(field, 10, 64)
		if e != nil || n < 0 {
			return "", Reference{}, bad
		}
		nums[i] = n
	}
	return fields[0], Reference{Version: nums[0], Users: nums[1], Targets: nums[2]}, nil
}

func sourceEnv(inherited []string, password, app, pgOptions string, connect time.Duration) []string {
	env := make([]string, 0, len(inherited)+4)
	for _, v := range inherited {
		key, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "PG") {
			env = append(env, v)
		}
	}
	seconds := int64((connect + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return append(env, "PGPASSWORD="+password, "PGAPPNAME="+app, "PGOPTIONS="+pgOptions, "PGCONNECT_TIMEOUT="+strconv.FormatInt(seconds, 10))
}

// origem é a conexão de leitura do backup: URI pública (validada, sem
// segredo) e a senha, que só viaja no ambiente dos clientes.
type origem struct{ uri, senha string }

// run supervisiona uma execução. Os defers formam a ordem de encerramento (o
// último registrado roda primeiro) e por isso ficam no corpo da fase que abre
// cada recurso: run guarda a saída e a proteção parental, supervisionarExportador
// guarda pipes, exportador e clientes, e as fases seguintes só encadeiam passos.
func run(parent context.Context, publicURI, password, output string, o options) (ref Reference, err error) {
	if e := conferirPartida(parent, publicURI, password, output); e != nil {
		return ref, e
	}
	ctx, cancel := context.WithTimeout(parent, o.totalTimeout)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	created, e := criarSaida(output)
	defer func() { descartarSaidaSeFalhou(output, created, &err) }()
	if e != nil {
		return ref, e
	}
	release, e := protegerPai(o)
	if e != nil {
		return ref, e
	}
	defer func() { registrarFalhaTardia(&ref, &err, release(), "proteção parental não foi desarmada") }()
	identity, e := novaIdentidade()
	if e != nil {
		return ref, e
	}
	x := &execucao{
		o: o, src: origem{uri: publicURI, senha: password}, output: output, created: created,
		ctx: ctx, cancel: cancel,
		exportName: identity + "_exporter", dumpName: identity + "_dump",
	}
	return x.supervisionarExportador()
}

// execucao é o estado de uma execução de run: o que é fixo desde a partida e
// os recursos que as fases vão abrindo (campos abaixo de exporterCtx).
type execucao struct {
	o          options
	src        origem
	output     string
	created    os.FileInfo
	ctx        context.Context
	cancel     context.CancelFunc
	exportName string
	dumpName   string

	exporterCtx       context.Context
	cancelExporter    context.CancelCauseFunc
	p                 pipes
	null              *os.File
	s                 *supervisao
	exporter          *exec.Cmd
	exporterStderr    stderrLimitado
	exporterWaited    bool
	falhaDoExportador bool
	dump              *exec.Cmd // nil até o dump iniciar
	dumpWaited        bool
}

// supervisionarExportador abre pipes, saída privada e exportador; a partir do
// Start, o defer final garante que nenhum cliente fica vivo.
func (x *execucao) supervisionarExportador() (ref Reference, err error) {
	exporterCtx, cancelExporter := context.WithCancelCause(x.ctx)
	x.exporterCtx, x.cancelExporter = exporterCtx, cancelExporter
	defer cancelExporter(nil)
	p, e := abrirPipes()
	if e != nil {
		return ref, e
	}
	x.p = p
	defer p.fecharTudo()
	aguardarFechamento := fecharPipesAoCancelar(exporterCtx, p)
	defer func() { registrarFalhaTardia(&ref, &err, aguardarFechamento(), "fechamento dos pipes falhou") }()
	null, e := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if e != nil {
		return ref, fmt.Errorf("saída privada indisponível: %w", e)
	}
	x.null = null
	defer null.Close()
	x.exporter = novoExportador(exporterCtx, x.o, x.src, x.exportName, p, &x.exporterStderr)
	if e = x.exporter.Start(); e != nil {
		return ref, fmt.Errorf("exportador não iniciou: %w", e)
	}
	defer func() {
		x.cancel()
		// Em falha, a primeira causa já é sanitizada. Os resultados do cleanup
		// são consumidos; não podem converter a falha em sucesso.
		registrarFalhaTardia(&ref, &err, encerrarClientes(p, x.pendentes()...), "encerramento dos clientes falhou")
		if err != nil && x.falhaDoExportador && !errors.Is(err, errEncerramentoExcedido) {
			err = anexarDiagnosticoStderr(err, &x.exporterStderr, x.src)
		}
	}()
	if e = errors.Join(closePipe(p.inRead), closePipe(p.outWrite)); e != nil {
		return ref, fmt.Errorf("fechamento das extremidades dos filhos falhou: %w", e)
	}
	x.s = &supervisao{ctx: x.ctx, inWrite: p.inWrite, outRead: p.outRead, reader: bufio.NewReaderSize(p.outRead, maxLinhaProtocolo)}
	return x.exportar()
}

// exportar roda as fases com o exportador de pé: referência, dump e
// encerramento. Só o sucesso devolve a referência.
func (x *execucao) exportar() (Reference, error) {
	snapshot, ref, e := x.s.prepararReferencia(x.o.prepareTimeout)
	if e != nil {
		x.falhaDoExportador = true
		return Reference{}, e
	}
	if x.o.afterReference != nil {
		if e = x.o.afterReference(x.ctx, ref); e != nil {
			return Reference{}, fmt.Errorf("preparação interrompida: %w", e)
		}
	}
	dumpCtx, cancelDump := context.WithTimeout(x.ctx, x.o.dumpTimeout)
	defer cancelDump()
	if e = x.executarDump(dumpCtx, snapshot); e != nil {
		return Reference{}, e
	}
	if e = x.encerrarExportador(); e != nil {
		return Reference{}, e
	}
	return ref, nil
}

func (x *execucao) executarDump(ctx context.Context, snapshot string) error {
	var stderr stderrLimitado
	dump := novoDump(ctx, x.o, x.src, x.dumpName, snapshot, x.output, x.null, &stderr)
	if e := dump.Start(); e != nil {
		return fmt.Errorf("dump não iniciou: %w", e)
	}
	x.dump = dump
	e := dump.Wait()
	x.dumpWaited = true
	if e != nil {
		// O prazo do dump vence como sinal no processo; a causa que importa
		// para o log é o prazo, e ela vai junto.
		return anexarDiagnosticoStderr(
			fmt.Errorf("dump interrompido ou falhou: %w", errors.Join(e, context.Cause(ctx))),
			&stderr,
			x.src,
		)
	}
	return nil
}

// encerrarExportador é a fase final: uma fração do prazo de encerramento espera as
// sessões sumirem da origem e o resto fica para o ROLLBACK e o Wait do
// exportador. Com o mesmo prazo do pipe e do timer, o erro de uma sessão que
// não fecha saía da corrida entre os três (#317).
func (x *execucao) encerrarExportador() (err error) {
	prazo := iniciarPrazoDeEncerramento(x.cancelExporter, x.o.cleanup)
	defer func() { prazo.concluir(&err) }()
	if e := x.s.definirPrazos(x.o.cleanup); e != nil {
		x.falhaDoExportador = true
		return e
	}
	if e := x.s.aguardarSessoesEncerradas(x.o.cleanup/divisorDaEsperaPorSessoes, x.exportName, x.dumpName); e != nil {
		x.falhaDoExportador = true
		return e
	}
	if e := x.s.pedirFimDoExportador(); e != nil {
		x.falhaDoExportador = true
		return e
	}
	e := x.exporter.Wait()
	x.exporterWaited = true
	if e != nil {
		return anexarDiagnosticoStderr(
			fmt.Errorf("exportador não encerrou corretamente: %w", e),
			&x.exporterStderr,
			x.src,
		)
	}
	if e = errors.Join(context.Cause(x.ctx), context.Cause(x.exporterCtx)); e != nil {
		return fmt.Errorf("prazo ou cancelamento antes da conclusão: %w", e)
	}
	return conferirSaida(x.output, x.created)
}

// pendentes são os clientes iniciados e ainda não esperados.
func (x *execucao) pendentes() []*exec.Cmd {
	var cmds []*exec.Cmd
	if x.dump != nil && !x.dumpWaited {
		cmds = append(cmds, x.dump)
	}
	if !x.exporterWaited {
		cmds = append(cmds, x.exporter)
	}
	return cmds
}

// conferirPartida recusa a execução antes de qualquer efeito: entrada
// inválida, contexto já cancelado ou plataforma sem suporte.
func conferirPartida(parent context.Context, publicURI, password, output string) error {
	if e := validarEntrada(publicURI, password, output); e != nil {
		return e
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return supported()
}

// descartarSaidaSeFalhou apaga a saída que esta execução criou quando ela
// falhou. Se o descarte também falha, preserva as duas causas, com a falha
// do backup primeiro.
func descartarSaidaSeFalhou(output string, created os.FileInfo, err *error) {
	if *err == nil || created == nil {
		return
	}
	if e := descartarSaida(output, created); e != nil {
		*err = errors.Join(*err, e)
	}
}

// protegerPai arma a proteção parental quando as opções pedem; sem ela,
// devolve um desarme que não faz nada.
func protegerPai(o options) (release func() error, err error) {
	if !o.protectParent {
		return func() error { return nil }, nil
	}
	return protectParent()
}

// registrarFalhaTardia transforma uma falha descoberta no encerramento em
// resultado de run, mas só se a execução ainda não tinha falhado: a primeira
// causa vence.
func registrarFalhaTardia(ref *Reference, err *error, causa error, contexto string) {
	if causa != nil && *err == nil {
		*ref = Reference{}
		*err = fmt.Errorf("%s: %w", contexto, causa)
	}
}

// fecharPipesAoCancelar fecha os pipes do pai quando ctx é cancelado. O
// retorno para a escuta e devolve o erro de um fechamento que já disparou.
func fecharPipesAoCancelar(ctx context.Context, p pipes) (aguardar func() error) {
	feito := make(chan error, 1)
	parar := context.AfterFunc(ctx, func() { feito <- errors.Join(closePipe(p.inWrite), closePipe(p.outRead)) })
	return func() error {
		if parar() {
			return nil
		}
		return <-feito
	}
}

// prazoDeEncerramento cancela o exportador, com errEncerramentoExcedido como
// causa, se a checagem final não terminar dentro do limite.
type prazoDeEncerramento struct {
	limite   time.Duration
	inicio   time.Time
	timer    *time.Timer
	disparou chan struct{}
}

func iniciarPrazoDeEncerramento(cancelExporter context.CancelCauseFunc, limite time.Duration) *prazoDeEncerramento {
	p := &prazoDeEncerramento{limite: limite, disparou: make(chan struct{})}
	p.inicio = time.Now()
	p.timer = time.AfterFunc(limite, func() { cancelExporter(errEncerramentoExcedido); close(p.disparou) })
	return p
}

// concluir para o timer e, se o prazo estourou, rotula a falha com ele.
func (p *prazoDeEncerramento) concluir(err *error) {
	fired := !p.timer.Stop()
	if fired {
		<-p.disparou
	}
	// O prazo fecha os pipes e vence a leitura quase ao mesmo tempo, e o
	// erro que chega primeiro (EOF, "file already closed", i/o timeout,
	// context canceled) varia com a corrida. A causa não varia. O relógio
	// decide, não o Stop: um timer vencido que ainda não rodou também é
	// parado com sucesso, e o i/o timeout já indica o prazo vencido.
	if *err != nil && (fired || time.Since(p.inicio) >= p.limite) && !errors.Is(*err, errEncerramentoExcedido) {
		*err = fmt.Errorf("%w (%w após %s)", *err, errEncerramentoExcedido, p.limite)
	}
}

// encerrarClientes fecha as pontas do pai e encerra os clientes que ainda não
// foram esperados, nessa ordem e todos, mesmo depois de um problema. Close
// duplo por cancelamento é normalizado por closePipe.
func encerrarClientes(p pipes, pendentes ...*exec.Cmd) error {
	problemas := []error{closePipe(p.inWrite), closePipe(p.outRead)}
	for _, cmd := range pendentes {
		problemas = append(problemas, terminate(cmd))
		problemas = append(problemas, cmd.Wait())
	}
	return errors.Join(problemas...)
}

func validarEntrada(publicURI, password, output string) error {
	if e := validateURI(publicURI); e != nil {
		return e
	}
	if password == "" || strings.ContainsRune(password, '\x00') || output == "" || strings.ContainsRune(output, '\x00') {
		return errors.New("origem ou saída incompleta")
	}
	return nil
}

// criarSaida cria a saída desta execução. A saída pertence a esta execução;
// nunca truncar um arquivo ou symlink anterior. O chamador fornece um
// diretório privado e mantém esse domínio de escrita até o restauro (a
// reabertura por pg_dump usa o mesmo pathname). O FileInfo devolvido, mesmo
// com erro, identifica o inode criado para o descarte.
func criarSaida(output string) (os.FileInfo, error) {
	artifact, e := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) // #nosec G304 -- SAIDA é o contrato de arquivo privado; O_EXCL recusa arquivos/symlinks anteriores e o inode é conferido.
	if e != nil {
		return nil, fmt.Errorf("saída não é um arquivo novo gravável: %w", e)
	}
	created, e := artifact.Stat()
	if e == nil {
		e = artifact.Chmod(0600)
	}
	closeErr := artifact.Close()
	if e = errors.Join(e, closeErr); e != nil {
		return created, fmt.Errorf("saída privada indisponível: %w", e)
	}
	if created == nil || !created.Mode().IsRegular() {
		return created, errors.New("saída privada indisponível")
	}
	return created, nil
}

// descartarSaida remove a saída parcial, só se ela ainda for o inode que esta
// execução criou.
func descartarSaida(output string, created os.FileInfo) error {
	current, statErr := os.Lstat(output)
	if statErr != nil || !os.SameFile(created, current) {
		return nil
	}
	if removeErr := os.Remove(output); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return fmt.Errorf("descarte da saída parcial falhou: %w", removeErr)
	}
	return nil
}

func novaIdentidade() (string, error) {
	var token [16]byte
	if _, e := rand.Read(token[:]); e != nil {
		return "", fmt.Errorf("identidade da execução indisponível: %w", e)
	}
	return "stillon_snapshot_" + hex.EncodeToString(token[:]), nil
}

// pipes são as duas conversas com o exportador: in (stdin dele) e out
// (stdout dele). As extremidades dos filhos (inRead, outWrite) fecham no pai
// logo depois do Start.
type pipes struct{ inRead, inWrite, outRead, outWrite *os.File }

func abrirPipes() (pipes, error) {
	inRead, inWrite, e := os.Pipe()
	if e != nil {
		return pipes{}, fmt.Errorf("pipe de entrada indisponível: %w", e)
	}
	outRead, outWrite, e := os.Pipe()
	if e != nil {
		_ = inWrite.Close() // a falha que importa é a do pipe de saída
		_ = inRead.Close()
		return pipes{}, fmt.Errorf("pipe de saída indisponível: %w", e)
	}
	return pipes{inRead: inRead, inWrite: inWrite, outRead: outRead, outWrite: outWrite}, nil
}

// fecharTudo é a rede final: os fechamentos que importam já foram conferidos
// por closePipe, e aqui sobra só o já fechado ou o caminho de falha.
func (p pipes) fecharTudo() {
	_ = p.outWrite.Close()
	_ = p.outRead.Close()
	_ = p.inWrite.Close()
	_ = p.inRead.Close()
}

func novoExportador(ctx context.Context, o options, src origem, nome string, p pipes, stderr io.Writer) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.psqlPath, "-XAtq", "--no-password", "-v", "ON_ERROR_STOP=1", src.uri) // #nosec G204 -- Executável fixo no produto; testes privados trocam o path. URI validada é um argumento, sem shell/segredo.
	cmd.Env = sourceEnv(os.Environ(), src.senha, nome, opcoesDoExportador(o), o.connectTimeout)
	cmd.Stdin = p.inRead
	cmd.Stdout = p.outWrite
	configurarCliente(cmd, o, stderr)
	return cmd
}

func novoDump(ctx context.Context, o options, src origem, nome, snapshot, output string, null *os.File, stderr io.Writer) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.dumpPath, "--format=custom", "--no-password", "--snapshot="+snapshot, "--lock-wait-timeout="+strconv.FormatInt(milissegundos(o.connectTimeout), 10), "--file="+output, src.uri) // #nosec G204 -- Path fixo no produto e argumentos individuais; snapshot validado, SAIDA nova e URI sem segredo, nunca shell.
	cmd.Env = sourceEnv(os.Environ(), src.senha, nome, "-c client_connection_check_interval="+strconv.FormatInt(milissegundos(o.checkInterval), 10), o.connectTimeout)
	cmd.Stdout = null
	configurarCliente(cmd, o, stderr)
	return cmd
}

func configurarCliente(cmd *exec.Cmd, o options, stderr io.Writer) {
	protectChild(cmd)
	cmd.Cancel = func() error { return terminate(cmd) }
	cmd.WaitDelay = o.grace
	cmd.Stderr = stderr
}

const (
	// maxStderrBytes limita a memória retida do stderr de psql e pg_dump.
	maxStderrBytes      = 8192
	maxDiagnosticoBytes = 240
)

// stderrLimitado captura até maxStderrBytes do stderr de um cliente e drena
// o restante sem erro para não bloquear ou gerar SIGPIPE no processo filho.
type stderrLimitado struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	truncado bool
}

func (s *stderrLimitado) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	restante := maxStderrBytes - s.buf.Len()
	if restante > 0 {
		if len(p) > restante {
			s.buf.Write(p[:restante])
			s.truncado = true
		} else {
			s.buf.Write(p)
		}
	} else if len(p) > 0 {
		s.truncado = true
	}
	return len(p), nil
}

func (s *stderrLimitado) resumo() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String(), s.truncado
}

var (
	reURL             = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s'"<>)]+`)
	reUserPass        = regexp.MustCompile(`[^\s/:@]+:[^\s/@]+@`)
	reHeaderAuth      = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization)[ \t]*[:=][ \t]*(?:bearer|basic|token|digest)[ \t]+(?:'[^'\r\n]*'|"[^"\r\n]*"|\S+)`)
	reParamSegredo    = regexp.MustCompile(`(?i)\b(pgpassword|sslpassword|password|oauth_client_secret|scram_client_key|scram_server_key|passfile|pgsslkey|pass|pwd|secret|token|apikey|api_key|authorization)\s*[:=]\s*(?:'[^']*'|"[^"]*"|\S+)`)
	reVerboseSQLSTATE = regexp.MustCompile(`\b(?:ERROR|FATAL|PANIC):\s+([0-9A-Z]{5}):`)
	reSQLSTATE        = regexp.MustCompile(`(?i)\bSQLSTATE(?:\s*[:=]\s*|\s+)([0-9A-Z]{5})\b`)
)

func anexarDiagnosticoStderr(err error, s *stderrLimitado, src origem) error {
	if err == nil || s == nil {
		return err
	}
	raw, truncado := s.resumo()
	diag := extrairDiagnosticoStderr(raw, truncado, src)
	if diag == "" {
		return err
	}
	return fmt.Errorf("%w (%s)", err, diag)
}

func extrairDiagnosticoStderr(raw string, truncado bool, src origem) string {
	sanitizado := sanitizarStderr(raw, src)
	code, classe := extrairSQLSTATE(sanitizado)
	linha := escolherLinhaDiagnostico(sanitizado)
	if code == "" && linha == "" {
		return ""
	}
	var b strings.Builder
	if code != "" {
		fmt.Fprintf(&b, "SQLSTATE %s (classe %s", code, classe)
		if desc := descricaoClasseSQLSTATE(classe); desc != "" {
			b.WriteString(" - ")
			b.WriteString(desc)
		}
		b.WriteByte(')')
		if linha != "" {
			b.WriteString(": ")
			b.WriteString(linha)
		}
	} else {
		b.WriteString("stderr: ")
		b.WriteString(linha)
	}
	if truncado {
		b.WriteString(" [stderr truncado]")
	}
	return b.String()
}

func sanitizarStderr(raw string, src origem) string {
	s := raw
	if src.uri != "" {
		s = strings.ReplaceAll(s, src.uri, "[URI omitida]")
	}
	s = reURL.ReplaceAllString(s, "[URI omitida]")
	s = reUserPass.ReplaceAllString(s, "[credencial]@")
	s = reHeaderAuth.ReplaceAllString(s, "$1=[omitido]")
	s = reParamSegredo.ReplaceAllString(s, "$1=[omitido]")
	for _, segredo := range []string{src.senha, url.QueryEscape(src.senha), url.PathEscape(src.senha)} {
		if len(segredo) >= 4 {
			s = strings.ReplaceAll(s, segredo, "[segredo omitido]")
		}
	}
	return s
}

func extrairSQLSTATE(texto string) (code, classe string) {
	for _, re := range []*regexp.Regexp{reVerboseSQLSTATE, reSQLSTATE} {
		if m := re.FindStringSubmatch(texto); len(m) == 2 {
			cand := strings.ToUpper(m[1])
			if temDigitoASCII(cand) {
				return cand, cand[:2]
			}
		}
	}
	return "", ""
}

func temDigitoASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

func descricaoClasseSQLSTATE(classe string) string {
	switch classe {
	case "08":
		return "conexão"
	case "22":
		return "dados"
	case "23":
		return "integridade"
	case "28":
		return "autenticação"
	case "3D":
		return "banco inexistente"
	case "40":
		return "transação"
	case "42":
		return "sintaxe ou acesso"
	case "53":
		return "recursos insuficientes"
	case "54":
		return "limite do programa"
	case "55":
		return "estado ou trava"
	case "57":
		return "intervenção do servidor"
	case "58":
		return "sistema"
	case "XX":
		return "erro interno"
	default:
		return ""
	}
}

func escolherLinhaDiagnostico(texto string) string {
	primeira := ""
	for _, bruto := range strings.Split(texto, "\n") {
		linha := limparLinhaStderr(bruto)
		if linha == "" {
			continue
		}
		if primeira == "" {
			primeira = linha
		}
		lower := strings.ToLower(linha)
		if strings.Contains(lower, "error:") || strings.Contains(lower, "fatal:") || strings.Contains(lower, "panic:") || strings.Contains(lower, "sqlstate") {
			return truncarUTF8(linha, maxDiagnosticoBytes)
		}
	}
	return truncarUTF8(primeira, maxDiagnosticoBytes)
}

func limparLinhaStderr(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	espaco := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			if b.Len() > 0 {
				espaco = true
			}
			continue
		}
		if espaco {
			b.WriteByte(' ')
			espaco = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func truncarUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	limite := max(maxBytes-3, 0)
	corte := 0
	for i := range s {
		if i > limite {
			break
		}
		corte = i
	}
	return s[:corte] + "..."
}

func opcoesDoExportador(o options) string {
	return fmt.Sprintf("-c transaction_timeout=%d -c idle_in_transaction_session_timeout=%d -c statement_timeout=%d -c lock_timeout=%d -c client_connection_check_interval=%d", milissegundos(o.totalTimeout), milissegundos(o.totalTimeout), milissegundos(o.prepareTimeout), milissegundos(o.connectTimeout), milissegundos(o.checkInterval))
}

// milissegundos arredonda para baixo, com piso de 1: zero desligaria o prazo
// no Postgres.
func milissegundos(d time.Duration) int64 {
	return max(d.Milliseconds(), 1)
}

// errEncerramentoExcedido é a causa do cancelamento do exportador quando a
// checagem final não termina dentro do prazo de encerramento.
var errEncerramentoExcedido = errors.New("prazo de encerramento esgotado")

// divisorDaEsperaPorSessoes parte o prazo de encerramento: a espera pelas
// sessões abertas usa 1/N dele e vence antes do timer e do prazo do pipe, que
// usam o prazo inteiro. Com N = 2 a margem é metade do prazo.
const divisorDaEsperaPorSessoes = 2

// maxLinhaProtocolo é o maior tamanho de linha que o exportador pode mandar.
const maxLinhaProtocolo = 512

const consultaReferencia = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\nSELECT pg_export_snapshot(),(SELECT max(version_id) FROM goose_db_version),(SELECT count(*) FROM users),(SELECT count(*) FROM targets);\n"

// supervisao é a conversa com o exportador pelo protocolo de linhas do psql.
type supervisao struct {
	ctx     context.Context
	inWrite *os.File
	outRead *os.File
	reader  *bufio.Reader
}

func (s *supervisao) definirPrazos(d time.Duration) error {
	limit := time.Now().Add(d)
	if deadline, ok := s.ctx.Deadline(); ok && deadline.Before(limit) {
		limit = deadline
	}
	if e := s.inWrite.SetWriteDeadline(limit); e != nil {
		return fmt.Errorf("deadline da entrada indisponível: %w", e)
	}
	if e := s.outRead.SetReadDeadline(limit); e != nil {
		return fmt.Errorf("deadline da saída indisponível: %w", e)
	}
	return nil
}

func (s *supervisao) lerLinha() (string, error) {
	data, e := s.reader.ReadSlice('\n')
	if e != nil {
		return "", fmt.Errorf("protocolo da origem interrompido ou excessivo: %w", e)
	}
	line := string(data)
	if len(line) > maxLinhaProtocolo {
		return "", errors.New("protocolo da origem interrompido ou excessivo")
	}
	return line, nil
}

// prepararReferencia abre a transação RR, exporta o snapshot e lê a
// referência que o restauro vai conferir.
func (s *supervisao) prepararReferencia(prazo time.Duration) (string, Reference, error) {
	if e := s.definirPrazos(prazo); e != nil {
		return "", Reference{}, e
	}
	if _, e := io.WriteString(s.inWrite, consultaReferencia); e != nil {
		return "", Reference{}, fmt.Errorf("preparação da origem interrompida: %w", e)
	}
	line, e := s.lerLinha()
	if e != nil {
		return "", Reference{}, e
	}
	return parseReference(line)
}

// aguardarSessoesEncerradas espera, até prazo, que nenhuma outra sessão desta
// execução continue aberta na origem.
func (s *supervisao) aguardarSessoesEncerradas(prazo time.Duration, exportName, dumpName string) error {
	// pg_stat_clear_snapshot descarta qualquer cache de estatísticas da transação
	// RR. As identidades são geradas internamente em hexadecimal, nunca da URI.
	clearAndCount := fmt.Sprintf("SELECT pg_stat_clear_snapshot();\nSELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND usename=current_user AND application_name IN ('%s','%s') AND pid<>pg_backend_pid();\n", exportName, dumpName)
	end := time.Now().Add(prazo)
	for {
		n, e := s.contarSessoes(clearAndCount)
		if e != nil {
			return e
		}
		if n == 0 {
			return nil
		}
		if !time.Now().Before(end) {
			return errors.New("sessão da execução permaneceu aberta")
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return fmt.Errorf("checagem das sessões interrompida: %w", context.Cause(s.ctx))
		case <-timer.C:
		}
	}
}

func (s *supervisao) contarSessoes(consulta string) (uint64, error) {
	if _, e := io.WriteString(s.inWrite, consulta); e != nil {
		return 0, fmt.Errorf("checagem das sessões interrompida: %w", e)
	}
	blank, e := s.lerLinha()
	if e != nil {
		return 0, fmt.Errorf("checagem das sessões interrompida: %w", e)
	}
	if blank != "\n" {
		return 0, errors.New("checagem das sessões inválida")
	}
	count, e := s.lerLinha()
	if e != nil {
		return 0, fmt.Errorf("checagem das sessões interrompida: %w", e)
	}
	n, e := strconv.ParseUint(strings.TrimSuffix(count, "\n"), 10, 64)
	if e != nil {
		// Sem %w: o erro do ParseUint repete a linha lida da origem, e nada
		// que a origem mande entra numa mensagem.
		return 0, errors.New("checagem das sessões inválida")
	}
	return n, nil
}

// pedirFimDoExportador encerra a transação e a entrada do psql, e exige que
// nada mais saia dele.
func (s *supervisao) pedirFimDoExportador() error {
	if _, e := io.WriteString(s.inWrite, "ROLLBACK;\n\\q\n"); e != nil {
		return fmt.Errorf("fechamento do exportador interrompido: %w", e)
	}
	if e := closePipe(s.inWrite); e != nil {
		return fmt.Errorf("fechamento da entrada do exportador falhou: %w", e)
	}
	remainder, e := io.ReadAll(io.LimitReader(s.reader, maxLinhaProtocolo+1))
	if e != nil {
		return fmt.Errorf("fechamento do exportador inválido: %w", e)
	}
	if len(remainder) != 0 {
		return errors.New("fechamento do exportador inválido")
	}
	return nil
}

// conferirSaida exige que a saída ainda seja o inode privado e regular que
// esta execução criou.
func conferirSaida(output string, created os.FileInfo) error {
	current, statErr := os.Lstat(output)
	if statErr != nil {
		return fmt.Errorf("saída da execução foi substituída ou alterada: %w", statErr)
	}
	if !os.SameFile(created, current) || !current.Mode().IsRegular() || current.Mode().Perm() != 0600 {
		return errors.New("saída da execução foi substituída ou alterada")
	}
	return nil
}

// O callback de cancelamento e o cleanup podem fechar o mesmo FD. Já fechado
// é benigno; os demais erros são tratados pelo chamador.
func closePipe(f *os.File) error {
	err := f.Close()
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}
