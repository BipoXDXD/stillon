package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// senhaMarcada é distinta o bastante para ser procurada na saída: ela nunca
// pode aparecer no stdout nem no stderr.
const senhaMarcada = "marca-d-agua-7f3a9c-senha-do-teste"

type execucao struct {
	codigo         int
	stdout, stderr string
}

func (e execucao) saida() string { return e.stdout + e.stderr }

// rodarUser chama runUser com o DSN do papel da aplicação e a senha num pipe.
func rodarUser(t *testing.T, dsn string, stdin string, args ...string) execucao {
	t.Helper()
	return rodarUserCom(t, dsn, entradaDaSenha{pipe: strings.NewReader(stdin)}, nil, args...)
}

func rodarUserCom(t *testing.T, dsn string, in entradaDaSenha, env map[string]string, args ...string) execucao {
	t.Helper()
	var out, errb bytes.Buffer
	getenv := func(k string) string {
		if k == "DATABASE_URL" {
			return dsn
		}
		return env[k]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := runUser(ctx, args, in, &out, &errb, getenv)
	return execucao{codigo: c, stdout: out.String(), stderr: errb.String()}
}

func usuarios(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// senhaConfere lê o hash gravado e o confere com a senha dada.
func senhaGravadaConfere(t *testing.T, pool *pgxpool.Pool, email, senha string) bool {
	t.Helper()
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT password_hash FROM users WHERE email = $1`, email).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	ok, _, err := auth.VerifyPassword(context.Background(), hash, senha)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func auditorias(t *testing.T, _ *pgxpool.Pool, acao string) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE action = $1`, acao).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUserCreateFromPipe(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)

	r := rodarUser(t, dsn, senhaMarcada+"\n", "create", "--email", "  Dono@Exemplo.com ")
	if r.codigo != saidaOK {
		t.Fatalf("código %d, queria 0; stderr: %s", r.codigo, r.stderr)
	}
	if !strings.Contains(r.stdout, "Dono@Exemplo.com") {
		t.Errorf("stdout não diz quem foi criado: %q", r.stdout)
	}
	// O e-mail sai normalizado como no login (espaço em volta) e com a caixa
	// preservada; o citext compara sem ela.
	if !senhaGravadaConfere(t, pool, "dono@exemplo.com", senhaMarcada) {
		t.Error("o hash gravado não confere com a senha do stdin")
	}
	if n := auditorias(t, pool, "user.created"); n != 1 {
		t.Errorf("%d registros user.created, queria 1", n)
	}
}

// Um \n ou \r\n final sai; mais de uma linha é recusado. Provado pelo
// set-password, que troca a senha do mesmo usuário a cada rodada.
func TestUserPasswordLineHandling(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	if r := rodarUser(t, dsn, senhaMarcada, "create", "--email", "dono@exemplo.com"); r.codigo != saidaOK {
		t.Fatalf("create: código %d; %s", r.codigo, r.stderr)
	}

	for fim, nome := range map[string]string{"\n": "lf", "\r\n": "crlf", "": "nada"} {
		nova := "outra-senha-comprida-" + nome
		r := rodarUser(t, dsn, nova+fim, "set-password", "--email", "dono@exemplo.com")
		if r.codigo != saidaOK {
			t.Fatalf("fim %q: código %d; %s", fim, r.codigo, r.stderr)
		}
		if !senhaGravadaConfere(t, pool, "dono@exemplo.com", nova) {
			t.Errorf("fim %q: a senha gravada não é a linha sem a quebra", fim)
		}
	}

	for _, entrada := range []string{"primeira-linha-longa\nsegunda-linha-longa", "senha-comprida-demais\r", "a\n\n"} {
		r := rodarUser(t, dsn, entrada, "set-password", "--email", "dono@exemplo.com")
		if r.codigo != saidaUso {
			t.Errorf("entrada %q: código %d, queria 2", entrada, r.codigo)
		}
	}
	// A última senha boa continua valendo: as recusas não mexeram em nada.
	senhas := 0
	for _, nome := range []string{"lf", "crlf", "nada"} {
		if senhaGravadaConfere(t, pool, "dono@exemplo.com", "outra-senha-comprida-"+nome) {
			senhas++
		}
	}
	if senhas != 1 {
		t.Error("uma entrada recusada mudou a senha")
	}
}

// E-mail já cadastrado (também com outra caixa): create sai com 3 e não muda
// nada, nem cria outro, nem mexe na senha do existente. O seed do compose
// conta com esse 3 para ser idempotente.
func TestUserCreateRefusesWhenEmailExists(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	if r := rodarUser(t, dsn, senhaMarcada, "create", "--email", "dono@exemplo.com"); r.codigo != saidaOK {
		t.Fatalf("primeiro create: código %d; %s", r.codigo, r.stderr)
	}

	for _, email := range []string{"dono@exemplo.com", "Dono@Exemplo.com"} {
		r := rodarUser(t, dsn, "uma-senha-nova-bem-longa", "create", "--email", email)
		if r.codigo != saidaJaExiste {
			t.Errorf("%s: código %d, queria 3", email, r.codigo)
		}
		if !strings.Contains(r.stderr, "já existe uma conta com esse e-mail") {
			t.Errorf("%s: stderr %q não diz que o e-mail já tem conta", email, r.stderr)
		}
	}
	// A conferência vem antes da senha: com o stdin vazio, sai 3, e não o 2
	// de "senha muito curta".
	if r := rodarUser(t, dsn, "", "create", "--email", "dono@exemplo.com"); r.codigo != saidaJaExiste {
		t.Errorf("stdin vazio: código %d, queria 3 antes de ler a senha; %s", r.codigo, r.stderr)
	}
	if n := usuarios(t, pool); n != 1 {
		t.Errorf("%d usuários depois das recusas, queria 1", n)
	}
	if !senhaGravadaConfere(t, pool, "dono@exemplo.com", senhaMarcada) {
		t.Error("a recusa trocou a senha do usuário existente")
	}
}

// Sem a trava de usuário único: outro e-mail cria outra conta.
func TestUserCreateAcceptsSecondEmail(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	for _, email := range []string{"dono@exemplo.com", "outra@exemplo.com"} {
		if r := rodarUser(t, dsn, senhaMarcada, "create", "--email", email); r.codigo != saidaOK {
			t.Fatalf("%s: código %d, queria 0; %s", email, r.codigo, r.stderr)
		}
	}
	if n := usuarios(t, pool); n != 2 {
		t.Errorf("%d usuários, queria 2", n)
	}
}

// A senha nunca sai: nem no sucesso, nem num erro de política, nem na
// confirmação que não confere.
func TestUserPasswordNeverLeaves(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)

	longa := senhaMarcada + strings.Repeat("x", auth.MaxPasswordLen)
	execucoes := map[string]execucao{
		"muito longa": rodarUser(t, dsn, longa, "create", "--email", "dono@exemplo.com"),
		"confirmação diferente": rodarUserCom(t, dsn, entradaDaSenha{terminal: true, lerSemEco: sequencia(senhaMarcada, senhaMarcada+"!")},
			nil, "create", "--email", "dono@exemplo.com"),
		"sucesso": rodarUser(t, dsn, senhaMarcada, "create", "--email", "dono@exemplo.com"),
	}
	for nome, r := range execucoes {
		if strings.Contains(r.saida(), "marca-d-agua") {
			t.Errorf("%s: a senha apareceu na saída: %q", nome, r.saida())
		}
	}
	if execucoes["muito longa"].codigo != saidaUso || execucoes["confirmação diferente"].codigo != saidaUso {
		t.Error("as recusas não saíram com 2")
	}
	if n := usuarios(t, pool); n != 1 {
		t.Errorf("%d usuários, queria 1 (só o do sucesso)", n)
	}
}

// sequencia devolve cada senha numa chamada, como o terminal faria.
func sequencia(senhas ...string) func() ([]byte, error) {
	i := 0
	return func() ([]byte, error) {
		if i >= len(senhas) {
			return nil, errors.New("leitura a mais")
		}
		i++
		return []byte(senhas[i-1]), nil
	}
}

func TestUserTerminalAsksTwice(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)

	r := rodarUserCom(t, dsn, entradaDaSenha{terminal: true, lerSemEco: sequencia(senhaMarcada, senhaMarcada)},
		nil, "create", "--email", "dono@exemplo.com")
	if r.codigo != saidaOK {
		t.Fatalf("código %d; %s", r.codigo, r.stderr)
	}
	if !strings.Contains(r.stderr, "Confirme a senha") {
		t.Error("o terminal não pediu a confirmação")
	}
	if !senhaGravadaConfere(t, pool, "dono@exemplo.com", senhaMarcada) {
		t.Error("a senha digitada não foi a gravada")
	}
}

// Não existe flag nem variável de ambiente de senha. Com o
// stdin vazio e uma senha válida no ambiente, o resultado tem de ser "muito
// curta" — a variável não foi lida.
func TestUserHasNoPasswordFlagOrEnv(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)

	if r := rodarUser(t, dsn, "", "create", "--email", "dono@exemplo.com", "--password", senhaMarcada); r.codigo != saidaUso {
		t.Errorf("--password: código %d, queria 2", r.codigo)
	}
	if r := rodarUser(t, dsn, "", "create", "--email", "dono@exemplo.com", senhaMarcada); r.codigo != saidaUso {
		t.Errorf("senha posicional: código %d, queria 2", r.codigo)
	}
	env := map[string]string{"STILLON_PASSWORD": senhaMarcada, "PASSWORD": senhaMarcada, "SENHA": senhaMarcada}
	r := rodarUserCom(t, dsn, entradaDaSenha{pipe: strings.NewReader("")}, env, "create", "--email", "dono@exemplo.com")
	if r.codigo != saidaUso || !strings.Contains(r.stderr, "muito curta") {
		t.Errorf("senha no ambiente: código %d, stderr %q; queria 2 e \"muito curta\"", r.codigo, r.stderr)
	}
	if n := usuarios(t, pool); n != 0 {
		t.Errorf("%d usuários criados sem senha no stdin", n)
	}
}

func TestUserRejectsBadInvocations(t *testing.T) {
	testdb.New(t)
	dsn := testdb.DSN(t)
	casos := map[string][]string{
		"sem subcomando":       {},
		"subcomando estranho":  {"delete", "--email", "dono@exemplo.com"},
		"sem e-mail":           {"create"},
		"e-mail sem arroba":    {"create", "--email", "dono"},
		"com nome de exibição": {"create", "--email", "Dono <dono@exemplo.com>"},
	}
	for nome, args := range casos {
		if r := rodarUser(t, dsn, senhaMarcada, args...); r.codigo != saidaUso {
			t.Errorf("%s: código %d, queria 2", nome, r.codigo)
		}
	}
	if r := rodarUser(t, "", senhaMarcada, "create", "--email", "dono@exemplo.com"); r.codigo != saidaUso {
		t.Errorf("sem DATABASE_URL: código %d, queria 2", r.codigo)
	}
}

// A mensagem de cada recusa de argumento e de e-mail desconhecido é parte do
// contrato do CLI (quem roda num terminal ou num script lê o texto): o
// reset-2fa não fala de senha, e o e-mail aparece para quem errou de banco.
func TestUserRefusalMessages(t *testing.T) {
	testdb.New(t)
	dsn := testdb.DSN(t)
	casos := []struct {
		nome   string
		dsn    string
		args   []string
		codigo int
		msg    string
	}{
		{"argumento sobrando no create", dsn, []string{"create", "--email", "dono@exemplo.com", "x"}, saidaUso,
			`stillon user: argumento inesperado: "x" (a senha vem do stdin)` + "\n"},
		{"argumento sobrando no reset-2fa", dsn, []string{"reset-2fa", "--email", "dono@exemplo.com", "x"}, saidaUso,
			`stillon user: argumento inesperado: "x"` + "\n"},
		{"e-mail inválido", dsn, []string{"create", "--email", "dono"}, saidaUso,
			"stillon user: --email precisa ser um endereço, como dono@exemplo.com\n"},
		{"sem DATABASE_URL", "", []string{"create", "--email", "dono@exemplo.com"}, saidaUso,
			"stillon user: DATABASE_URL não definida\n"},
		// A ordem das validações é: argumento sobrando, e-mail, DATABASE_URL. Cada
		// caso erra duas coisas de uma vez, e a mensagem diz qual vem primeiro.
		{"e-mail inválido antes da DATABASE_URL", "", []string{"create", "--email", "dono"}, saidaUso,
			"stillon user: --email precisa ser um endereço, como dono@exemplo.com\n"},
		{"argumento sobrando antes do e-mail", dsn, []string{"create", "--email", "dono", "x"}, saidaUso,
			`stillon user: argumento inesperado: "x" (a senha vem do stdin)` + "\n"},
		{"argumento sobrando antes da DATABASE_URL", "", []string{"reset-2fa", "--email", "dono@exemplo.com", "x"}, saidaUso,
			`stillon user: argumento inesperado: "x"` + "\n"},
		{"set-password sem usuário", dsn, []string{"set-password", "--email", "ninguem@exemplo.com"}, saidaNaoCadastrado,
			"stillon user: nenhum usuário com o e-mail ninguem@exemplo.com; nada foi alterado\n"},
		{"reset-2fa sem usuário", dsn, []string{"reset-2fa", "--email", "ninguem@exemplo.com"}, saidaNaoCadastrado,
			"stillon user: nenhum usuário com o e-mail ninguem@exemplo.com; nada foi alterado\n"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			r := rodarUser(t, c.dsn, senhaMarcada, c.args...)
			if r.codigo != c.codigo || r.stderr != c.msg {
				t.Errorf("código %d, stderr %q; queria %d e %q", r.codigo, r.stderr, c.codigo, c.msg)
			}
		})
	}
}

// O CLI recusa o superusuário ANTES de migrar, como o boot. Só o código não
// basta, porque ele sai igual nas duas ordens: o que trava a ordem é o banco
// continuar vazio.
func TestUserRefusesSuperuserBeforeMigrating(t *testing.T) {
	vazio, err := url.Parse(testdb.EmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := url.Parse(testdb.AdminDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	vazio.User = admin.User

	r := rodarUser(t, vazio.String(), senhaMarcada, "create", "--email", "dono@exemplo.com")
	if r.codigo != saidaAmbiente {
		t.Errorf("superusuário: código %d, queria 1; stderr %q", r.codigo, r.stderr)
	}

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, vazio.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var tabela *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('users')::text`).Scan(&tabela); err != nil {
		t.Fatal(err)
	}
	if tabela != nil {
		t.Error("o CLI migrou como superusuário antes de recusar: as tabelas nasceram com o dono errado")
	}
}

// set-password é o caminho de recuperação: senha nova, bloqueio desfeito, TODAS
// as sessões do usuário encerradas, e só as dele. O segundo fator fica.
func TestSetPasswordRevokesEverySessionAndClearsTheLock(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	ctx := context.Background()
	if r := rodarUser(t, dsn, senhaMarcada, "create", "--email", "dono@exemplo.com"); r.codigo != saidaOK {
		t.Fatalf("create: código %d; %s", r.codigo, r.stderr)
	}
	var dono uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users`).Scan(&dono); err != nil {
		t.Fatal(err)
	}
	// Outro usuário, inserido por fora (o CLI só cria o primeiro).
	outro := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, 'outro@exemplo.com', 'x')`, outro); err != nil {
		t.Fatal(err)
	}

	mgr := auth.NewManager(auth.NewPGStore(pool), clock.Real{}, []byte("chave-de-teste-com-32-bytes-ok!!"))
	meta := auth.Meta{IP: "203.0.113.9", UserAgent: "teste"}
	var hashDoDono string
	if err := pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, dono).Scan(&hashDoDono); err != nil {
		t.Fatal(err)
	}
	carimbo := auth.PasswordStamp(hashDoDono)
	// Duas sessões vivas do dono, e a primeira renovada três vezes: quatro
	// linhas numa família só. A mensagem conta sessões (famílias), não linhas:
	// RevokeAllFamilies só marca a linha viva de cada família.
	primeiro, _, err := mgr.Issue(ctx, dono, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}
	renovada := primeiro
	for range 3 {
		if renovada, _, err = mgr.Rotate(ctx, renovada, meta); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := mgr.Issue(ctx, dono, carimbo, meta); err != nil {
		t.Fatal(err)
	}
	// Uma família vencida, que ninguém revogou: já não é sessão, e não conta.
	_, vencida, err := mgr.Issue(ctx, dono, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testdb.Admin(t).Exec(ctx, `UPDATE sessions SET expires_at = now() - interval '1 minute' WHERE family_id = $1`,
		vencida.FamilyID); err != nil {
		t.Fatal(err)
	}
	doOutro, _, err := mgr.Issue(ctx, outro, auth.PasswordStamp("x"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE users SET failed_attempts = 5, locked_until = now() + interval '1 hour', totp_confirmed_at = now() WHERE id = $1`,
		dono); err != nil {
		t.Fatal(err)
	}

	r := rodarUser(t, dsn, "a-senha-nova-do-dono", "set-password", "--email", "dono@exemplo.com")
	if r.codigo != saidaOK {
		t.Fatalf("set-password: código %d; %s", r.codigo, r.stderr)
	}
	if !strings.Contains(r.stdout, "; 2 sessões encerradas") {
		t.Errorf("stdout = %q, queria 2 sessões encerradas (as famílias vivas, não as linhas)", r.stdout)
	}

	var vivas, revogadas, falhas int
	var travada, totp bool
	if err := testdb.Admin(t).QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE used_at IS NULL AND revoked_at IS NULL AND expires_at > now()),
		        count(*) FILTER (WHERE revoked_at IS NOT NULL)
		   FROM sessions WHERE user_id = $1`, dono).Scan(&vivas, &revogadas); err != nil {
		t.Fatal(err)
	}
	// Só as duas linhas vivas foram marcadas: as rotacionadas e a vencida não
	// são sessão, e ficam para a retenção, que as apaga sem disputar a linha
	// com a revogação (o deadlock que marcar tudo arriscava).
	if revogadas != 2 {
		t.Errorf("%d linhas marcadas como revogadas, queria 2 (só as vivas)", revogadas)
	}
	if err := pool.QueryRow(ctx,
		`SELECT failed_attempts, locked_until IS NOT NULL, totp_confirmed_at IS NOT NULL FROM users WHERE id = $1`,
		dono).Scan(&falhas, &travada, &totp); err != nil {
		t.Fatal(err)
	}
	if vivas != 0 {
		t.Errorf("%d sessões do dono continuaram vivas", vivas)
	}
	if falhas != 0 || travada {
		t.Errorf("o bloqueio ficou: %d falhas, travada = %v", falhas, travada)
	}
	if !totp {
		t.Error("set-password desligou o segundo fator")
	}
	if !senhaGravadaConfere(t, pool, "dono@exemplo.com", "a-senha-nova-do-dono") {
		t.Error("a senha nova não foi gravada")
	}
	if n := auditorias(t, pool, "user.password_reset"); n != 1 {
		t.Errorf("%d registros user.password_reset, queria 1", n)
	}
	// A sessão do outro usuário continua viva: prova direta, pelo refresh.
	if _, _, err := mgr.Rotate(ctx, doOutro, meta); err != nil {
		t.Errorf("a sessão de outro usuário caiu junto: %v", err)
	}
	// O refresh vivo morreu; o já rotacionado, que continua sem revoked_at,
	// ainda é reconhecido como reúso: Rotate olha o used_at antes do
	// revoked_at, e marcar só as linhas vivas não muda a detecção.
	if _, _, err := mgr.Rotate(ctx, renovada, meta); !errors.Is(err, auth.ErrInvalidSession) {
		t.Errorf("refresh vivo depois do set-password: %v, queria ErrInvalidSession", err)
	}
	if _, _, err := mgr.Rotate(ctx, primeiro, meta); !errors.Is(err, auth.ErrTokenReuse) {
		t.Errorf("refresh rotacionado depois do set-password: %v, queria ErrTokenReuse", err)
	}
}

func TestSetPasswordUnknownEmail(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	r := rodarUser(t, dsn, senhaMarcada, "set-password", "--email", "ninguem@exemplo.com")
	if r.codigo != saidaNaoCadastrado {
		t.Errorf("código %d, queria 4", r.codigo)
	}
	if n := usuarios(t, pool); n != 0 {
		t.Errorf("%d usuários criados por um set-password", n)
	}
}

func TestUserPolicyBoundaries(t *testing.T) {
	testdb.New(t)
	dsn := testdb.DSN(t)
	if r := rodarUser(t, dsn, strings.Repeat("a", auth.MinPasswordLen-1), "create", "--email", "dono@exemplo.com"); r.codigo != saidaUso {
		t.Errorf("14 caracteres: código %d, queria 2", r.codigo)
	}
	if r := rodarUser(t, dsn, strings.Repeat("é", auth.MinPasswordLen), "create", "--email", "dono@exemplo.com"); r.codigo != saidaOK {
		t.Errorf("15 caracteres de dois bytes: código %d, queria 0; %s", r.codigo, r.stderr)
	}
}

// leitorParado é o stdin de um operador que ainda não digitou nada: a leitura
// bloqueia e não olha contexto nenhum, como term.ReadPassword e io.ReadAll no
// stdin de verdade. lendo fecha quando a leitura começa; o t.Cleanup a solta
// no fim do teste, para a goroutine não vazar.
type leitorParado struct {
	lendo  chan struct{}
	soltar chan struct{}
	once   *sync.Once
}

func novoLeitorParado(t *testing.T) leitorParado {
	l := leitorParado{lendo: make(chan struct{}), soltar: make(chan struct{}), once: &sync.Once{}}
	t.Cleanup(func() { close(l.soltar) })
	return l
}

func (l leitorParado) ler() ([]byte, error) {
	l.once.Do(func() { close(l.lendo) })
	<-l.soltar
	return nil, errors.New("leitura solta pelo fim do teste")
}

func (l leitorParado) Read([]byte) (int, error) {
	_, err := l.ler()
	return 0, err
}

// Ctrl-C (ou SIGTERM) durante a leitura da senha encerra o comando com 130, e
// não fica esperando a senha para sempre: o signal.NotifyContext do main tira
// do SIGINT o efeito padrão, e a leitura não olha o contexto. No terminal, o
// estado de antes da leitura (com eco) é restaurado.
func TestUserPasswordReadStopsOnSignal(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)

	for _, modo := range []string{"pipe", "terminal"} {
		t.Run(modo, func(t *testing.T) {
			l := novoLeitorParado(t)
			restaurou := false
			in := entradaDaSenha{pipe: l}
			if modo == "terminal" {
				in = entradaDaSenha{terminal: true, lerSemEco: l.ler, salvarTerminal: func() (func(), error) {
					return func() { restaurou = true }, nil
				}}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var errb bytes.Buffer
			fim := make(chan int, 1)
			go func() {
				fim <- runUser(ctx, []string{"create", "--email", "dono@exemplo.com"}, in, io.Discard, &errb,
					func(k string) string {
						if k == "DATABASE_URL" {
							return dsn
						}
						return ""
					})
			}()

			select {
			case <-l.lendo:
			case c := <-fim:
				t.Fatalf("o comando terminou (%d) sem ler a senha; stderr: %s", c, errb.String())
			case <-time.After(30 * time.Second):
				t.Fatal("o comando nunca chegou à leitura da senha")
			}
			cancel() // o que o NotifyContext faz no Ctrl-C

			select {
			case c := <-fim:
				if c != saidaInterrompida {
					t.Errorf("código %d, queria %d (interrompido)", c, saidaInterrompida)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Ctrl-C durante a leitura da senha foi engolido: o comando continuou esperando")
			}
			if modo == "terminal" && !restaurou {
				t.Error("o terminal não foi restaurado: o eco ficaria desligado")
			}
			if n := usuarios(t, pool); n != 0 {
				t.Errorf("%d usuários criados por um comando interrompido", n)
			}
		})
	}
}

// Interrompido antes da senha (aqui, antes até do banco), o código é o mesmo
// 130, e não o 1 de "ambiente": o pgx devolve o erro do contexto, que não é
// culpa do ambiente.
func TestUserInterruptedBeforeThePasswordIs130(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := runUser(ctx, []string{"create", "--email", "dono@exemplo.com"},
		entradaDaSenha{pipe: strings.NewReader(senhaMarcada)}, io.Discard, io.Discard,
		func(k string) string {
			if k == "DATABASE_URL" {
				return dsn
			}
			return ""
		})
	if c != saidaInterrompida {
		t.Errorf("código %d, queria %d", c, saidaInterrompida)
	}
	if n := usuarios(t, pool); n != 0 {
		t.Errorf("%d usuários criados por um comando interrompido", n)
	}
}

// Com o stdin fora de um terminal e o stderr num (docker exec -i sem -t), o
// comando diz que está esperando a senha no stdin, em vez de parecer travado.
// Num pipe de verdade (stderr também redirecionado), não diz nada. Os dois
// casos leem a senha (create, depois set-password): o aviso só sai na leitura.
func TestUserPipeWithATerminalOnStderrExplainsTheWait(t *testing.T) {
	testdb.New(t)
	dsn := testdb.DSN(t)
	for _, c := range []struct {
		avisar bool
		sub    string
	}{{false, "create"}, {true, "set-password"}} {
		r := rodarUserCom(t, dsn, entradaDaSenha{pipe: strings.NewReader(senhaMarcada), avisarPipe: c.avisar}, nil,
			c.sub, "--email", "dono@exemplo.com")
		if r.codigo != saidaOK {
			t.Fatalf("%s: código %d; %s", c.sub, r.codigo, r.stderr)
		}
		if got := strings.Contains(r.stderr, "lendo a senha do stdin"); got != c.avisar {
			t.Errorf("avisarPipe = %v, mas o aviso apareceu = %v; stderr: %q", c.avisar, got, r.stderr)
		}
	}
}

// contaComum insere, por fora do CLI, uma conta que não é operadora (o create
// do CLI só cria operador).
func contaComum(t *testing.T, pool *pgxpool.Pool, email string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`, id, email); err != nil {
		t.Fatal(err)
	}
	return id
}

func suspensa(t *testing.T, pool *pgxpool.Pool, email string) bool {
	t.Helper()
	var s bool
	if err := pool.QueryRow(context.Background(),
		`SELECT suspended_at IS NOT NULL FROM users WHERE email = $1`, email).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// leitorProibido falha o teste se alguém o ler.
type leitorProibido struct{ t *testing.T }

func (l leitorProibido) Read([]byte) (int, error) {
	l.t.Error("o subcomando leu o stdin")
	return 0, io.EOF
}

// stdinProibido é uma entrada cujas duas formas (pipe e terminal) falham o
// teste se lidas: prova que o subcomando não lê senha.
func stdinProibido(t *testing.T) entradaDaSenha {
	return entradaDaSenha{
		pipe: leitorProibido{t},
		lerSemEco: func() ([]byte, error) {
			t.Error("o subcomando leu a senha do terminal")
			return nil, io.EOF
		},
	}
}

// suspend: conta comum suspende e conta as sessões; de novo, nada muda nem
// audita; e-mail sem conta é 4; operador é 2 e não muda nada. Nenhum caso lê
// o stdin.
func TestUserSuspendCLI(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	if r := rodarUser(t, dsn, senhaMarcada, "create", "--email", "dono@exemplo.com"); r.codigo != saidaOK {
		t.Fatalf("create: código %d; %s", r.codigo, r.stderr)
	}
	comum := contaComum(t, pool, "abuso@exemplo.com")
	agora := time.Now()
	testdb.FamiliaSintetica(t, comum, agora, agora.Add(time.Hour), []byte("token-1"), []byte("ip"))
	testdb.FamiliaSintetica(t, comum, agora, agora.Add(time.Hour), []byte("token-2"), []byte("ip"))

	casos := []struct {
		nome           string
		args           []string
		codigo         int
		stdout, stderr string
	}{
		{"conta comum", []string{"suspend", "--email", "abuso@exemplo.com"}, saidaOK,
			"conta suspensa; 2 sessões encerradas\n", ""},
		{"já suspensa", []string{"suspend", "--email", "abuso@exemplo.com"}, saidaOK,
			"a conta já estava suspensa; nada mudou\n", ""},
		{"sem conta", []string{"suspend", "--email", "ninguem@exemplo.com"}, saidaNaoCadastrado,
			"", "stillon user: nenhum usuário com o e-mail ninguem@exemplo.com; nada foi alterado\n"},
		{"operador", []string{"suspend", "--email", "dono@exemplo.com"}, saidaUso,
			"", "stillon user: a conta do operador não pode ser suspensa; nada foi alterado\n"},
		{"argumento sobrando", []string{"suspend", "--email", "abuso@exemplo.com", "x"}, saidaUso,
			"", `stillon user: argumento inesperado: "x"` + "\n"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			r := rodarUserCom(t, dsn, stdinProibido(t), nil, c.args...)
			if r.codigo != c.codigo || r.stdout != c.stdout || r.stderr != c.stderr {
				t.Errorf("código %d, stdout %q, stderr %q; queria %d, %q e %q",
					r.codigo, r.stdout, r.stderr, c.codigo, c.stdout, c.stderr)
			}
		})
	}
	// Uma sessão viva numa conta já suspensa (plantada por fora) é encerrada
	// mesmo assim, e a saída diz isso em vez de "nada mudou".
	testdb.FamiliaSintetica(t, comum, agora, agora.Add(time.Hour), []byte("token-3"), []byte("ip"))
	r := rodarUserCom(t, dsn, stdinProibido(t), nil, "suspend", "--email", "abuso@exemplo.com")
	if quer := "a conta já estava suspensa; 1 sessão encerrada\n"; r.codigo != saidaOK || r.stdout != quer {
		t.Errorf("suspend de conta suspensa com sessão viva: código %d, stdout %q; queria 0 e %q", r.codigo, r.stdout, quer)
	}
	if !suspensa(t, pool, "abuso@exemplo.com") {
		t.Error("a conta comum não ficou suspensa")
	}
	if suspensa(t, pool, "dono@exemplo.com") {
		t.Error("o operador ficou suspenso")
	}
	if n := auditorias(t, pool, "user.suspended"); n != 1 {
		t.Errorf("%d auditorias user.suspended, queria 1 (a repetição e a recusa do operador não auditam)", n)
	}
}

// unsuspend: conta suspensa volta; conta ativa (de novo, ou o operador) não
// muda nem audita; e-mail sem conta é 4. Nenhum caso lê o stdin.
func TestUserUnsuspendCLI(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	comum := contaComum(t, pool, "abuso@exemplo.com")
	testdb.Suspender(t, comum)
	testdb.Operador(t, contaComum(t, pool, "dono@exemplo.com"))

	casos := []struct {
		nome           string
		args           []string
		codigo         int
		stdout, stderr string
	}{
		{"conta suspensa", []string{"unsuspend", "--email", "abuso@exemplo.com"}, saidaOK,
			"conta reativada; as sessões encerradas não voltam: o dono entra de novo\n", ""},
		{"não suspensa", []string{"unsuspend", "--email", "abuso@exemplo.com"}, saidaOK,
			"a conta não estava suspensa; nada mudou\n", ""},
		{"operador", []string{"unsuspend", "--email", "dono@exemplo.com"}, saidaOK,
			"a conta não estava suspensa; nada mudou\n", ""},
		{"sem conta", []string{"unsuspend", "--email", "ninguem@exemplo.com"}, saidaNaoCadastrado,
			"", "stillon user: nenhum usuário com o e-mail ninguem@exemplo.com; nada foi alterado\n"},
		{"argumento sobrando", []string{"unsuspend", "--email", "abuso@exemplo.com", "x"}, saidaUso,
			"", `stillon user: argumento inesperado: "x"` + "\n"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			r := rodarUserCom(t, dsn, stdinProibido(t), nil, c.args...)
			if r.codigo != c.codigo || r.stdout != c.stdout || r.stderr != c.stderr {
				t.Errorf("código %d, stdout %q, stderr %q; queria %d, %q e %q",
					r.codigo, r.stdout, r.stderr, c.codigo, c.stdout, c.stderr)
			}
		})
	}
	if suspensa(t, pool, "abuso@exemplo.com") {
		t.Error("a conta continua suspensa")
	}
	if n := auditorias(t, pool, "user.unsuspended"); n != 1 {
		t.Errorf("%d auditorias user.unsuspended, queria 1 (conta ativa não audita)", n)
	}
}

// usage: o cenário do plano (conta grátis acima do teto de alvos, a Loja
// acima de canais e de membros com os convites) sai exatamente assim; no
// limite exato (o padrão com 5/5 canais e 1 membro mais 2 convites) não há
// ACIMA. E-mail sem conta é 4.
// Nenhum caso lê o stdin.
func TestUserUsageCLI(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	u := contaComum(t, pool, "x@y")
	padrao := testdb.ProjetoPadrao(t, u)
	loja := testdb.NovoProjeto(t, u, "Loja")
	testdb.Recursos(t, u, padrao, 15, 2, 5)
	testdb.Recursos(t, u, loja, 6, 1, 6)
	testdb.Membro(t, padrao, contaComum(t, pool, "m1@exemplo.com"), "member")
	testdb.Membro(t, loja, contaComum(t, pool, "m2@exemplo.com"), "member")
	testdb.Membro(t, loja, contaComum(t, pool, "m3@exemplo.com"), "viewer")
	testdb.Convite(t, loja, "c1@exemplo.com", "member")
	testdb.Convite(t, loja, "c2@exemplo.com", "viewer")
	testdb.Convite(t, padrao, "c3@exemplo.com", "member")
	testdb.Convite(t, padrao, "c4@exemplo.com", "viewer")
	ano, mes, dia := time.Now().UTC().Date()
	hoje := time.Date(ano, mes, dia, 0, 0, 0, 0, time.UTC)
	admin := testdb.Admin(t)
	if _, err := admin.Exec(context.Background(),
		`INSERT INTO account_email_daily (day, sent) VALUES ($1, 17)`, hoje); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(context.Background(),
		`INSERT INTO account_email_daily_by_user (user_id, day, sent) VALUES ($1, $2, 4)`, u, hoje); err != nil {
		t.Fatal(err)
	}

	casos := []struct {
		nome           string
		args           []string
		codigo         int
		stdout, stderr string
	}{
		{"conta acima", []string{"usage", "--email", "x@y"}, saidaOK,
			"conta: x@y (grátis, ativa)\n" +
				"projetos: 2/3\n" +
				"alvos: 21/20 ACIMA\n" +
				"heartbeats: 3/20\n" +
				"e-mails de conta hoje: 4/10 (global 17/50)\n" +
				`projeto "Projeto padrão" (padrão): 15 alvos, 2 heartbeats, 5/5 canais, 1/3 membros (+2 convites)` + "\n" +
				`projeto "Loja": 6 alvos, 1 heartbeat, 6/5 canais ACIMA, 2/3 membros (+2 convites) ACIMA` + "\n", ""},
		{"sem conta", []string{"usage", "--email", "ninguem@exemplo.com"}, saidaNaoCadastrado,
			"", "stillon user: nenhum usuário com o e-mail ninguem@exemplo.com; nada foi alterado\n"},
		{"argumento sobrando", []string{"usage", "--email", "x@y", "x"}, saidaUso,
			"", `stillon user: argumento inesperado: "x"` + "\n"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			r := rodarUserCom(t, dsn, stdinProibido(t), nil, c.args...)
			if r.codigo != c.codigo || r.stdout != c.stdout || r.stderr != c.stderr {
				t.Errorf("código %d, stdout %q, stderr %q; queria %d, %q e %q",
					r.codigo, r.stdout, r.stderr, c.codigo, c.stdout, c.stderr)
			}
		})
	}
}

// A primeira linha diz o plano e a suspensão, com o instante em UTC.
func TestUserUsageCLIFirstLine(t *testing.T) {
	pool := testdb.New(t)
	dsn := testdb.DSN(t)
	o := contaComum(t, pool, "operador@exemplo.com")
	testdb.Operador(t, o)
	testdb.ProjetoPadrao(t, o)
	s := contaComum(t, pool, "suspensa@exemplo.com")
	testdb.ProjetoPadrao(t, s)
	em := time.Date(2026, 11, 28, 11, 3, 0, 0, time.FixedZone("BRT", -3*3600))
	if _, err := testdb.Admin(t).Exec(context.Background(),
		`UPDATE users SET suspended_at = $2 WHERE id = $1`, s, em); err != nil {
		t.Fatal(err)
	}

	for email, quer := range map[string]string{
		"operador@exemplo.com": "conta: operador@exemplo.com (operador, ativa)\n",
		"suspensa@exemplo.com": "conta: suspensa@exemplo.com (grátis, suspensa desde 2026-11-28 14:03 UTC)\n",
	} {
		r := rodarUserCom(t, dsn, stdinProibido(t), nil, "usage", "--email", email)
		if primeira, _, _ := strings.Cut(r.stdout, "\n"); r.codigo != saidaOK || primeira+"\n" != quer {
			t.Errorf("usage de %s: código %d, stdout %q; queria 0 e a primeira linha %q", email, r.codigo, r.stdout, quer)
		}
	}
}

// Um de cada sai no singular: alvo, heartbeat e convite.
func TestFormatarUsoSingular(t *testing.T) {
	uso := account.Uso{
		Email:    "x@y",
		Limites:  tenancy.LimitesDe(false),
		Projetos: []account.UsoDoProjeto{{Nome: "Um", Alvos: 1, Heartbeats: 1, Canais: 1, Convites: 1}},
	}
	quer := `projeto "Um": 1 alvo, 1 heartbeat, 1/5 canais, 0/3 membros (+1 convite)` + "\n"
	if saida := formatarUso(uso); !strings.HasSuffix(saida, quer) {
		t.Errorf("formatarUso deu %q; queria terminar em %q", saida, quer)
	}
}

// O uso lista os subcomandos novos.
func TestUserSubcommandsListedInUsage(t *testing.T) {
	for _, sub := range []string{"stillon user suspend --email", "stillon user unsuspend --email", "stillon user usage --email"} {
		if !strings.Contains(usoUser, sub) {
			t.Errorf("usoUser não cita %q", sub)
		}
	}
}
