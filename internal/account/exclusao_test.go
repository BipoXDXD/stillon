package account_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
	"github.com/BipoXDXD/stillon/internal/tenancy/pgstore"
)

// avisoDeExclusao é um e-mail que a exclusão entregou ao mailer.
type avisoDeExclusao struct {
	para, assunto, corpo string
	entrega              account.EntregaDeEmail
}

// carteiroDaExclusao guarda os avisos, sem fila nem rede.
type carteiroDaExclusao struct {
	mu       sync.Mutex
	enviados []avisoDeExclusao
}

func (c *carteiroDaExclusao) SendAccountEmail(_ context.Context, to, subject, body string, entrega account.EntregaDeEmail) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enviados = append(c.enviados, avisoDeExclusao{para: to, assunto: subject, corpo: body, entrega: entrega})
	return nil
}

func (c *carteiroDaExclusao) avisos() []avisoDeExclusao {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.enviados)
}

// cenaDaExclusao é o cenario da troca de senha (dono@exemplo.com com uma
// sessão viva) com o Projeto padrão e a Exclusao montada.
type cenaDaExclusao struct {
	cenario
	exc    *account.Exclusao
	cofre  *crypto.Box
	carta  *carteiroDaExclusao
	padrao uuid.UUID
	ctx    context.Context
}

const emailDaCena = "dono@exemplo.com"

func montarExclusao(t *testing.T) cenaDaExclusao {
	t.Helper()
	c := montar(t)
	cofre, err := crypto.NewBox([]byte("chave-mestra-de-teste-32-bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	carta := &carteiroDaExclusao{}
	return cenaDaExclusao{
		cenario: c, exc: account.NovaExclusao(c.svc, cofre, carta), cofre: cofre, carta: carta,
		padrao: testdb.ProjetoPadrao(t, c.user), ctx: context.Background(),
	}
}

func (c cenaDaExclusao) excluir(senhaDada, codigo string) error {
	return c.exc.Excluir(c.ctx, c.user, c.atual, senhaDada, codigo)
}

// outraConta cria, por fora, uma conta com a senha do teste, sem sessão.
func outraConta(t *testing.T, email string) uuid.UUID {
	t.Helper()
	hash, err := hashBarato(context.Background(), senha)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if _, err := testdb.Admin(t).Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, $3)`, id, email, hash); err != nil {
		t.Fatal(err)
	}
	return id
}

// ligar2FA cadastra e confirma o segundo fator da conta da cena e devolve os
// códigos de recuperação.
func ligar2FA(t *testing.T, c cenaDaExclusao) []string {
	t.Helper()
	uri, err := c.totp.Enroll(c.ctx, c.user, emailDaCena)
	if err != nil {
		t.Fatal(err)
	}
	key, err := otp.NewKeyFromURL(uri)
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(key.Secret(), c.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	codes, err := c.totp.Confirm(c.ctx, c.user, c.atual, code, c.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.clk.Advance(30 * time.Second)
	return codes
}

// recursosDoProjeto semeia, por fora, um alvo com check e incidente, um
// heartbeat com evento, um canal Discord com notificação pendente e a página
// de status, com user_id = dono. Devolve os ids por tabela.
func recursosDoProjeto(t *testing.T, dono, projeto uuid.UUID, slug string, agora time.Time) map[string]uuid.UUID {
	t.Helper()
	ids := map[string]uuid.UUID{}
	for _, k := range []string{"targets", "incidents", "heartbeats", "notif_channels", "status_pages"} {
		ids[k] = uuid.Must(uuid.NewV7())
	}
	agora = agora.UTC()
	passos := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms,
		                       expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'alvo', 'https://exemplo.com', 'GET', 300, 5000, 200, true, $4, $4)`,
			[]any{ids["targets"], dono, projeto, agora}},
		{`SELECT ensure_checks_partition($1::date)`, []any{agora}},
		{`INSERT INTO checks (id, target_id, checked_at, status, latency_ms, status_code)
		  VALUES ($1, $2, $3, 'up', 12, 200)`, []any{uuid.Must(uuid.NewV7()), ids["targets"], agora}},
		{`INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
			[]any{ids["incidents"], ids["targets"], agora}},
		{`INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec,
		                          enabled, created_at, deadline_at, description, ping_resumes)
		  VALUES ($1, $2, $3, 'heartbeat', sha256(convert_to(gen_random_uuid()::text, 'UTF8')), 3600, 300, true, $4, $4, '', false)`,
			[]any{ids["heartbeats"], dono, projeto, agora}},
		{`INSERT INTO heartbeat_events (id, heartbeat_id, at, kind) VALUES ($1, $2, $3, 'success')`,
			[]any{uuid.Must(uuid.NewV7()), ids["heartbeats"], agora}},
		{`INSERT INTO notif_channels (id, user_id, project_id, kind, config_enc, verified_at, created_at)
		  VALUES ($1, $2, $3, 'discord', '\x01', $4, $4)`, []any{ids["notif_channels"], dono, projeto, agora}},
		{`INSERT INTO notifications (id, incident_id, channel_id, event, next_attempt_at, created_at)
		  VALUES ($1, $2, $3, 'opened', $4, $4)`,
			[]any{uuid.Must(uuid.NewV7()), ids["incidents"], ids["notif_channels"], agora}},
		{`INSERT INTO status_pages (id, user_id, project_id, slug, title, published, created_at)
		  VALUES ($1, $2, $3, $4, 'Status', true, $5)`, []any{ids["status_pages"], dono, projeto, slug, agora}},
	}
	for _, p := range passos {
		if _, err := testdb.Admin(t).Exec(context.Background(), p.sql, p.args...); err != nil {
			t.Fatalf("semear %s: %v", p.sql, err)
		}
	}
	return ids
}

func TestRecursosDoProjetoUsaMesUTCNaViradaDoMes(t *testing.T) {
	c := montarExclusao(t)
	brt := time.FixedZone("BRT", -3*60*60)
	agora := time.Date(2026, time.September, 30, 23, 30, 0, 0, brt)
	admin := testdb.Admin(t)

	// Sem a partição UTC preexistente, o INSERT denuncia se o fixture
	// voltar a criar setembro a partir da data local recebida.
	var existe bool
	if err := admin.QueryRow(c.ctx, `SELECT to_regclass('public.checks_2026_10') IS NOT NULL`).Scan(&existe); err != nil {
		t.Fatal(err)
	}
	if existe {
		t.Fatal("a partição de outubro já existe antes de preparar os recursos")
	}

	ids := recursosDoProjeto(t, c.user, c.padrao, "status-virada-utc", agora)
	var particao string
	var gravado time.Time
	if err := admin.QueryRow(c.ctx, `SELECT tableoid::regclass::text, checked_at FROM checks WHERE target_id = $1`,
		ids["targets"]).Scan(&particao, &gravado); err != nil {
		t.Fatal(err)
	}
	if particao != "checks_2026_10" || !gravado.Equal(agora) {
		t.Errorf("check em %s, instante %s; queria checks_2026_10 e %s", particao, gravado, agora.UTC())
	}
}

// canalDeEmail grava, por fora, um canal de e-mail verificado com o endereço
// selado como o notify sela (AAD da linha).
func canalDeEmail(t *testing.T, cofre *crypto.Box, dono, projeto uuid.UUID, endereco string) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	selado, err := cofre.Seal([]byte(endereco), crypto.AAD("notif_channels", "config_enc", id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO notif_channels (id, user_id, project_id, kind, config_enc, verified_at, created_at)
		VALUES ($1, $2, $3, 'email', $4, now(), now())`, id, dono, projeto, selado); err != nil {
		t.Fatal(err)
	}
	return id
}

// segurarMembros toma, numa conexão do Admin, a trava stillon.members do
// projeto, e devolve a função que a solta (idempotente; o cleanup também
// solta, para ninguém esperar para sempre se o teste morrer).
func segurarMembros(t *testing.T, projeto uuid.UUID) (soltar func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := testdb.Admin(t).Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	chave := `hashtextextended('stillon.members:' || $1::uuid::text, 0)`
	var umaVez sync.Once
	soltar = func() {
		umaVez.Do(func() {
			if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(`+chave+`)`, projeto); err != nil {
				t.Error(err)
			}
			conn.Release()
		})
	}
	t.Cleanup(soltar)
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(`+chave+`)`, projeto); err != nil {
		t.Fatal(err)
	}
	return soltar
}

// receber espera o resultado de uma operação ao fundo, com prazo largo: o
// prazo só existe para o teste não pendurar se a operação ficar presa.
func receber(t *testing.T, fim <-chan error, oque string) error {
	t.Helper()
	select {
	case err := <-fim:
		return err
	case <-time.After(15 * time.Second):
		t.Fatalf("%s não terminou depois de soltar a trava", oque)
		return nil
	}
}

func excluirAoFundo(c cenaDaExclusao) chan error {
	fim := make(chan error, 1)
	go func() { fim <- c.excluir(senha, "") }()
	return fim
}

func bloqueada(t *testing.T, err error) account.ErroDeExclusaoBloqueada {
	t.Helper()
	var b account.ErroDeExclusaoBloqueada
	if !errors.As(err, &b) {
		t.Fatalf("err = %v, queria ErroDeExclusaoBloqueada", err)
	}
	return b
}

func contaExiste(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	return contar(t, `SELECT count(*) FROM users WHERE id = $1`, id) == 1
}

func TestExcluirContaApagaProjetosSoDela(t *testing.T) {
	c := montarExclusao(t)
	solo := testdb.NovoProjeto(t, c.user, "Solo")
	recPadrao := recursosDoProjeto(t, c.user, c.padrao, "status-padrao", time.Now())
	recSolo := recursosDoProjeto(t, c.user, solo, "status-solo", time.Now())
	if _, err := testdb.Admin(t).Exec(c.ctx,
		`INSERT INTO project_invitations (id, project_id, email, role, token_hash, invited_by, created_at, expires_at)
		 VALUES ($1, $2, 'x@exemplo.com', 'viewer', sha256('convite'::bytea), $3, now(), now() + interval '7 days')`,
		uuid.Must(uuid.NewV7()), solo, c.user); err != nil {
		t.Fatal(err)
	}

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}

	if n := contar(t, `SELECT count(*) FROM projects WHERE titular_id = $1`, c.user); n != 0 {
		t.Errorf("%d projetos com ela titular depois da exclusão", n)
	}
	projetos := []uuid.UUID{c.padrao, solo}
	for _, tabela := range []string{"targets", "heartbeats", "notif_channels", "status_pages", "project_invitations"} {
		if n := contar(t, `SELECT count(*) FROM `+tabela+` WHERE project_id = ANY($1)`, projetos); n != 0 {
			t.Errorf("%d linhas em %s nos projetos dela", n, tabela)
		}
	}
	alvos := []uuid.UUID{recPadrao["targets"], recSolo["targets"]}
	hbs := []uuid.UUID{recPadrao["heartbeats"], recSolo["heartbeats"]}
	canais := []uuid.UUID{recPadrao["notif_channels"], recSolo["notif_channels"]}
	for sql, ids := range map[string][]uuid.UUID{
		`SELECT count(*) FROM checks WHERE target_id = ANY($1)`:              alvos,
		`SELECT count(*) FROM incidents WHERE target_id = ANY($1)`:           alvos,
		`SELECT count(*) FROM heartbeat_events WHERE heartbeat_id = ANY($1)`: hbs,
		`SELECT count(*) FROM notifications WHERE channel_id = ANY($1)`:      canais,
	} {
		if n := contar(t, sql, ids); n != 0 {
			t.Errorf("%s = %d, queria 0", sql, n)
		}
	}
	if contaExiste(t, c.user) {
		t.Error("a linha de users continua")
	}
	if _, err := c.svc.CreateUser(c.ctx, emailDaCena, senha); err != nil {
		t.Errorf("CreateUser com o e-mail liberado: %v", err)
	}
}

func TestExcluirContaLimpaAsTabelasDaConta(t *testing.T) {
	c := montarExclusao(t)
	abrirSessao(t, c.pool, c.clk, c.user) // a segunda sessão, antes do 2FA
	codigos := ligar2FA(t, c)
	admin := testdb.Admin(t)
	if _, err := admin.Exec(c.ctx, `
		INSERT INTO session_family_proofs (family_id, user_id, generation, reserved, errors, updated_at)
		VALUES ($1, $2, $3, 1, 1, now())`, c.atual, c.user, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(c.ctx, `
		INSERT INTO account_tokens (token_hash, user_id, purpose, created_at, expires_at)
		VALUES (sha256('token'::bytea), $1, 'reset_password', now(), now() + interval '1 hour')`, c.user); err != nil {
		t.Fatal(err)
	}
	teto := storage.NewTetoDeEmailsDeConta(c.pool, c.clk, 50, 10)
	if recusa, err := teto.Reservar(c.ctx, c.user); err != nil || recusa != "" {
		t.Fatalf("reservar e-mail da conta: %q, %v", recusa, err)
	}
	a := outraConta(t, "a@exemplo.com")
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, c.user, "member")
	auditoria := uuid.Must(uuid.NewV7())
	if _, err := admin.Exec(c.ctx, `
		INSERT INTO audit_log (id, user_id, action, ip_hash, at) VALUES ($1, $2, 'user.login', '\x0102', now())`,
		auditoria, c.user); err != nil {
		t.Fatal(err)
	}

	if err := c.excluir(senha, codigos[0]); err != nil {
		t.Fatalf("Excluir: %v", err)
	}

	for _, tabela := range []string{"sessions", "totp_recovery_codes", "session_family_proofs",
		"account_tokens", "account_email_daily_by_user", "project_members"} {
		if n := contar(t, `SELECT count(*) FROM `+tabela+` WHERE user_id = $1`, c.user); n != 0 {
			t.Errorf("%d linhas em %s com user_id da conta apagada", n, tabela)
		}
	}
	var dono *uuid.UUID
	var ipHash []byte
	if err := admin.QueryRow(c.ctx, `SELECT user_id, ip_hash FROM audit_log WHERE id = $1`, auditoria).
		Scan(&dono, &ipHash); err != nil {
		t.Fatal(err)
	}
	if dono != nil || string(ipHash) != "\x01\x02" {
		t.Errorf("auditoria antiga = (%v, %x), queria user_id NULL e o mesmo ip_hash", dono, ipHash)
	}
}

func TestExcluirContaBloqueiaTitularDeProjetoCompartilhado(t *testing.T) {
	c := montarExclusao(t)
	codigos := ligar2FA(t, c)
	o := outraConta(t, "o@exemplo.com")
	equipe := testdb.NovoProjeto(t, c.user, "Equipe")
	testdb.Membro(t, equipe, o, "owner")

	b := bloqueada(t, c.excluir(senha, codigos[0]))
	if len(b.Projetos) != 1 || b.Projetos[0].ID != equipe || b.Projetos[0].Nome != "Equipe" || b.Projetos[0].Padrao {
		t.Errorf("bloqueantes = %+v, queria só Equipe com Padrao=false", b.Projetos)
	}
	if !contaExiste(t, c.user) {
		t.Fatal("a conta sumiu")
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE titular_id = $1`, c.user); n != 2 {
		t.Errorf("%d projetos dela, queria 2", n)
	}
	if n := familiasVivas(t, c.pool, c.user); n != 1 {
		t.Errorf("%d sessões vivas, queria 1", n)
	}
	// B12: a recusa vem antes das provas, e o código de recuperação fica.
	if err := c.totp.Verify(c.ctx, c.user, codigos[0], c.clk.Now()); err != nil {
		t.Errorf("o código de recuperação foi gasto pela exclusão recusada: %v", err)
	}
}

func TestExcluirContaBloqueiaPadraoComMembro(t *testing.T) {
	c := montarExclusao(t)
	x := outraConta(t, "x@exemplo.com")
	testdb.Membro(t, c.padrao, x, "viewer")

	b := bloqueada(t, c.excluir(senha, ""))
	if len(b.Projetos) != 1 || b.Projetos[0].ID != c.padrao || !b.Projetos[0].Padrao {
		t.Errorf("bloqueantes = %+v, queria o padrão com Padrao=true", b.Projetos)
	}
	previa, err := c.exc.Previa(c.ctx, c.user)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(previa.Bloqueantes, b.Projetos) {
		t.Errorf("Previa.Bloqueantes = %+v, queria %+v", previa.Bloqueantes, b.Projetos)
	}
}

func TestExcluirContaComPropostaFeitaPorEla(t *testing.T) {
	c := montarExclusao(t)
	o := outraConta(t, "o@exemplo.com")
	testdb.ProjetoPadrao(t, o)
	equipe := testdb.NovoProjeto(t, c.user, "Equipe")
	testdb.Membro(t, equipe, o, "owner")
	st := pgstore.New(c.pool)
	if err := st.ProposeTransfer(c.ctx, c.user, equipe, o); err != nil {
		t.Fatal(err)
	}

	b := bloqueada(t, c.excluir(senha, ""))
	if len(b.Projetos) != 1 || b.Projetos[0].ID != equipe || !b.Projetos[0].TransferenciaPendente {
		t.Errorf("bloqueantes = %+v, queria Equipe com TransferenciaPendente=true", b.Projetos)
	}

	if _, err := st.AcceptTransfer(c.ctx, o, equipe, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir depois do aceite: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1 AND titular_id = $2`, equipe, o); n != 1 {
		t.Error("Equipe não continua com O titular")
	}
	if n := contar(t, `SELECT count(*) FROM project_members WHERE project_id = $1 AND user_id = $2`, equipe, c.user); n != 0 {
		t.Error("ela continua em Equipe")
	}
}

func TestExcluirContaAnulaPropostaFeitaAEla(t *testing.T) {
	c := montarExclusao(t)
	a := outraConta(t, "a@exemplo.com")
	equipe := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, equipe, c.user, "owner")
	if err := pgstore.New(c.pool).ProposeTransfer(c.ctx, a, equipe, c.user); err != nil {
		t.Fatal(err)
	}

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects
		WHERE id = $1 AND titular_id = $2 AND pending_titular_id IS NULL`, equipe, a); n != 1 {
		t.Error("Equipe não ficou com A titular e sem proposta")
	}
}

func temDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// O foco da ordem das travas (R1): o aceite de uma transferência para ela
// pega members:p e depois projects:<ela>. A exclusão pega members:p antes de
// projects:<ela>; na ordem inversa, as duas esperam uma pela outra.
func TestExcluirContaNaoTravaComAceiteDeTransferencia(t *testing.T) {
	c := montarExclusao(t)
	a := outraConta(t, "a@exemplo.com")
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, c.user, "owner")
	st := pgstore.New(c.pool)
	if err := st.ProposeTransfer(c.ctx, a, p, c.user); err != nil {
		t.Fatal(err)
	}

	soltar := segurarMembros(t, p)
	inicio := time.Now()
	aceite := make(chan error, 1)
	go func() {
		_, err := st.AcceptTransfer(context.Background(), c.user, p, time.Now())
		aceite <- err
	}()
	if !testdb.EsperarBloqueados(t, c.pool, 1, aceite) {
		t.Fatalf("o aceite terminou sem esperar a trava dos membros: %v", <-aceite)
	}
	exclusao := excluirAoFundo(c)
	if !testdb.EsperarBloqueados(t, c.pool, 2, exclusao) {
		t.Fatalf("a exclusão terminou sem esperar a trava dos membros: %v", <-exclusao)
	}
	soltar()

	errAceite := receber(t, aceite, "o aceite")
	errExclusao := receber(t, exclusao, "a exclusão")
	if temDeadlock(errAceite) || temDeadlock(errExclusao) {
		t.Fatalf("deadlock: aceite %v, exclusão %v", errAceite, errExclusao)
	}
	if errAceite != nil {
		t.Errorf("aceite: %v, queria nil", errAceite)
	}
	b := bloqueada(t, errExclusao)
	if len(b.Projetos) != 1 || b.Projetos[0].ID != p {
		t.Errorf("bloqueantes = %+v, queria só p", b.Projetos)
	}
	if d := time.Since(inicio); d > 5*time.Second {
		t.Errorf("as duas levaram %v, queria menos de 5 s", d)
	}
}

func TestExcluirContaCorreComAceiteDeConvite(t *testing.T) {
	montarCorrida := func(t *testing.T) (cenaDaExclusao, uuid.UUID, uuid.UUID, []byte) {
		c := montarExclusao(t)
		x := outraConta(t, "x@exemplo.com")
		solo := testdb.NovoProjeto(t, c.user, "Solo")
		token := testdb.Convite(t, solo, "x@exemplo.com", "viewer")
		return c, x, solo, crypto.HashToken(token)
	}
	aceitarAoFundo := func(c cenaDaExclusao, x uuid.UUID, hash []byte) chan error {
		fim := make(chan error, 1)
		go func() {
			_, err := pgstore.NewInvitations(c.pool).Accept(context.Background(), x, hash, time.Now())
			fim <- err
		}()
		return fim
	}

	t.Run("aceite primeiro", func(t *testing.T) {
		c, x, solo, hash := montarCorrida(t)
		soltar := segurarMembros(t, solo)
		aceite := aceitarAoFundo(c, x, hash)
		if !testdb.EsperarBloqueados(t, c.pool, 1, aceite) {
			t.Fatalf("o aceite terminou sem esperar a trava: %v", <-aceite)
		}
		exclusao := excluirAoFundo(c)
		if !testdb.EsperarBloqueados(t, c.pool, 2, exclusao) {
			t.Fatalf("a exclusão terminou sem esperar a trava: %v", <-exclusao)
		}
		soltar()

		if err := receber(t, aceite, "o aceite"); err != nil {
			t.Errorf("aceite: %v, queria nil", err)
		}
		bloqueada(t, receber(t, exclusao, "a exclusão"))
		if n := contar(t, `SELECT count(*) FROM project_members WHERE project_id = $1 AND user_id = $2`, solo, x); n != 1 {
			t.Error("Solo não continua com X")
		}
	})

	t.Run("exclusão primeiro", func(t *testing.T) {
		c, x, solo, hash := montarCorrida(t)
		soltar := segurarMembros(t, solo)
		exclusao := excluirAoFundo(c)
		if !testdb.EsperarBloqueados(t, c.pool, 1, exclusao) {
			t.Fatalf("a exclusão terminou sem esperar a trava: %v", <-exclusao)
		}
		aceite := aceitarAoFundo(c, x, hash)
		if !testdb.EsperarBloqueados(t, c.pool, 2, aceite) {
			t.Fatalf("o aceite terminou sem esperar a trava: %v", <-aceite)
		}
		soltar()

		if err := receber(t, exclusao, "a exclusão"); err != nil {
			t.Errorf("exclusão: %v, queria nil", err)
		}
		if err := receber(t, aceite, "o aceite"); !errors.Is(err, tenancy.ErrInvitationInvalid) {
			t.Errorf("aceite: %v, queria ErrInvitationInvalid", err)
		}
		if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, solo); n != 0 {
			t.Error("Solo sobrou")
		}
		if n := contar(t, `SELECT count(*) FROM project_members WHERE user_id = $1`, x); n != 0 {
			t.Error("X ficou com vínculo")
		}
	})
}

func TestExcluirContaRelistaSobAsTravas(t *testing.T) {
	c := montarExclusao(t)
	soltar := segurarMembros(t, c.padrao)
	exclusao := excluirAoFundo(c)
	if !testdb.EsperarBloqueados(t, c.pool, 1, exclusao) {
		t.Fatalf("a exclusão terminou sem esperar a trava: %v", <-exclusao)
	}
	nova := uuid.Must(uuid.NewV7())
	if _, err := pgstore.New(c.pool).Create(c.ctx, tenancy.NewProject{
		ID: nova, Name: "Nova", TitularID: c.user, Now: time.Now(),
	}); err != nil {
		t.Fatalf("criar Nova com a exclusão esperando: %v", err)
	}
	soltar()

	if err := receber(t, exclusao, "a exclusão"); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = ANY($1)`, []uuid.UUID{c.padrao, nova}); n != 0 {
		t.Errorf("%d projetos sobraram, queria 0", n)
	}
	if contaExiste(t, c.user) {
		t.Error("a linha de users continua")
	}
}

// esperarNaTravaDeMembros espera alguém ficar na fila da trava
// stillon.members do projeto (true) ou a operação de fim terminar antes
// (false). Diferente do EsperarBloqueados, diz em QUAL trava a espera está:
// depois de soltar uma trava, a exclusão só conta como presa de novo quando
// chega à próxima.
func esperarNaTravaDeMembros(t *testing.T, c cenaDaExclusao, projeto uuid.UUID, fim <-chan error) bool {
	t.Helper()
	if cap(fim) == 0 {
		t.Fatal("esperarNaTravaDeMembros precisa de um canal com buffer")
	}
	passo := time.NewTicker(20 * time.Millisecond)
	defer passo.Stop()
	for {
		var n int
		if err := testdb.Admin(t).QueryRow(c.ctx, `
			SELECT count(*) FROM pg_locks
			 WHERE locktype = 'advisory' AND NOT granted AND objsubid = 1
			   AND ((classid::bigint << 32) | objid::bigint)
			       = hashtextextended('stillon.members:' || $1::uuid::text, 0)`, projeto).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return true
		}
		if len(fim) > 0 {
			return false
		}
		<-passo.C
	}
}

// criarProjetoDaConta cria, pelo caminho normal, um projeto solo da conta da cena.
func criarProjetoDaConta(t *testing.T, c cenaDaExclusao, nome string) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	if _, err := pgstore.New(c.pool).Create(c.ctx, tenancy.NewProject{
		ID: id, Name: nome, TitularID: c.user, Now: time.Now(),
	}); err != nil {
		t.Fatalf("criar %s com a exclusão esperando: %v", nome, err)
	}
	return id
}

// R11: o projeto que aparece só na relistagem não é apagado sem a sua trava
// de membros; a exclusão recomeça e espera por ela.
// Sabotagem: trocar o laço da relistagem por `_ = comTrava`.
func TestExcluirContaRecomecaEEsperaAMembrosDoProjetoNovo(t *testing.T) {
	c := montarExclusao(t)
	soltarPadrao := segurarMembros(t, c.padrao)
	exclusao := excluirAoFundo(c)
	if !esperarNaTravaDeMembros(t, c, c.padrao, exclusao) {
		t.Fatalf("a exclusão terminou sem esperar a trava do padrão: %v", <-exclusao)
	}
	nova := criarProjetoDaConta(t, c, "Nova")
	soltarNova := segurarMembros(t, nova)
	soltarPadrao()

	if !esperarNaTravaDeMembros(t, c, nova, exclusao) {
		t.Fatalf("a exclusão terminou sem a trava de membros de Nova: %v", <-exclusao)
	}
	if !contaExiste(t, c.user) {
		t.Fatal("a conta sumiu com a trava de Nova ainda presa")
	}
	soltarNova()

	if err := receber(t, exclusao, "a exclusão"); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = ANY($1)`, []uuid.UUID{c.padrao, nova}); n != 0 {
		t.Errorf("%d projetos sobraram, queria 0", n)
	}
	if contaExiste(t, c.user) {
		t.Error("a linha de users continua")
	}
}

// A relistagem que muda nas três tentativas encerra a exclusão com erro, sem
// apagar nada nem mandar aviso. Cada tentativa espera na trava de membros do
// projeto criado na anterior, e um projeto novo nasce enquanto ela espera.
// Sabotagem: subir tentativasDaExclusao (3 → 100) ou tirar o return do teto.
func TestExcluirContaDesisteDepoisDeTresRelistagensDiferentes(t *testing.T) {
	c := montarExclusao(t)
	soltar := segurarMembros(t, c.padrao)
	exclusao := excluirAoFundo(c)
	if !esperarNaTravaDeMembros(t, c, c.padrao, exclusao) {
		t.Fatalf("a exclusão terminou sem esperar a trava do padrão: %v", <-exclusao)
	}
	projetos := []uuid.UUID{c.padrao}
	for tentativa := 1; tentativa <= 3; tentativa++ {
		// Por fora do Create: o teto de projetos da conta comum barraria o terceiro.
		nova := testdb.NovoProjeto(t, c.user, fmt.Sprintf("Nova %d", tentativa))
		projetos = append(projetos, nova)
		soltarNova := segurarMembros(t, nova)
		soltar()
		soltar = soltarNova
		if esperarNaTravaDeMembros(t, c, nova, exclusao) != (tentativa < 3) {
			if tentativa < 3 {
				t.Fatalf("tentativa %d: a exclusão terminou sem recomeçar: %v", tentativa, <-exclusao)
			}
			t.Fatal("a exclusão começou uma quarta tentativa")
		}
	}
	soltar()

	err := receber(t, exclusao, "a exclusão")
	if err == nil || !strings.Contains(err.Error(), "3 vezes") {
		t.Fatalf("err = %v, queria o erro das 3 tentativas", err)
	}
	var b account.ErroDeExclusaoBloqueada
	if errors.As(err, &b) || errors.Is(err, account.ErrInvalidCredentials) {
		t.Errorf("err = %v, queria um erro interno, não bloqueio nem credencial", err)
	}
	if !contaExiste(t, c.user) {
		t.Error("a conta sumiu")
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = ANY($1)`, projetos); n != len(projetos) {
		t.Errorf("%d de %d projetos ficaram", n, len(projetos))
	}
	if n := len(c.carta.avisos()); n != 0 {
		t.Errorf("%d avisos enviados, queria 0", n)
	}
}

func TestExcluirContaDeMembroPreservaRecursosNoProjetoAlheio(t *testing.T) {
	c := montarExclusao(t)
	a := outraConta(t, "a@exemplo.com")
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, c.user, "member")
	ids := recursosDoProjeto(t, c.user, p, "status-equipe", time.Now())

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	for _, tabela := range []string{"targets", "heartbeats", "notif_channels", "status_pages"} {
		if n := contar(t, `SELECT count(*) FROM `+tabela+` WHERE id = $1 AND user_id IS NULL AND project_id = $2`,
			ids[tabela], p); n != 1 {
			t.Errorf("%s: o recurso não ficou em p com user_id NULL", tabela)
		}
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, p); n != 1 {
		t.Error("o projeto alheio sumiu")
	}
	if n := contar(t, `SELECT count(*) FROM notif_channels WHERE id = $1 AND enabled`, ids["notif_channels"]); n != 1 {
		t.Error("o canal Discord foi desligado")
	}
}

func TestExcluirContaTrataCanaisDeEmailConformeD4(t *testing.T) {
	c := montarExclusao(t)
	if _, err := testdb.Admin(t).Exec(c.ctx, `UPDATE users SET email = 'ana@exemplo.com' WHERE id = $1`, c.user); err != nil {
		t.Fatal(err)
	}
	a := outraConta(t, "a@exemplo.com")
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, c.user, "member")
	dela := canalDeEmail(t, c.cofre, c.user, p, "Ana@Exemplo.com")
	daEquipe := canalDeEmail(t, c.cofre, c.user, p, "equipe@exemplo.com")
	// Uma notificação e o channel_health no canal dela, que saem pela cascata.
	alvo := uuid.Must(uuid.NewV7())
	incidente := uuid.Must(uuid.NewV7())
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms,
		                       expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'alvo', 'https://exemplo.com', 'GET', 300, 5000, 200, true, now(), now())`,
			[]any{alvo, a, p}},
		{`INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, now(), 'timeout')`,
			[]any{incidente, alvo}},
		{`INSERT INTO notifications (id, incident_id, channel_id, event, next_attempt_at, created_at)
		  VALUES ($1, $2, $3, 'opened', now(), now())`, []any{uuid.Must(uuid.NewV7()), incidente, dela}},
		{`INSERT INTO channel_health (channel_id, last_success_at) VALUES ($1, now())`, []any{dela}},
	} {
		if _, err := testdb.Admin(t).Exec(c.ctx, s.sql, s.args...); err != nil {
			t.Fatalf("%s: %v", s.sql, err)
		}
	}

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM notif_channels WHERE id = $1`, dela); n != 0 {
		t.Error("o canal com o e-mail dela (outra caixa) ficou")
	}
	if n := contar(t, `SELECT count(*) FROM notifications WHERE channel_id = $1`, dela); n != 0 {
		t.Error("as notificações do canal dela ficaram")
	}
	if n := contar(t, `SELECT count(*) FROM channel_health WHERE channel_id = $1`, dela); n != 0 {
		t.Error("o channel_health do canal dela ficou")
	}
	if n := contar(t, `SELECT count(*) FROM notif_channels
		WHERE id = $1 AND NOT enabled AND user_id IS NULL`, daEquipe); n != 1 {
		t.Error("o canal da equipe não ficou desligado e sem dono")
	}
}

func TestExcluirContaExigeSenhaE2FA(t *testing.T) {
	c := montarExclusao(t)

	t.Run("senha errada", func(t *testing.T) {
		if err := c.excluir("outra-senha-qualquer", ""); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Errorf("err = %v, queria ErrInvalidCredentials", err)
		}
	})
	codigos := ligar2FA(t, c)
	t.Run("2FA sem código", func(t *testing.T) {
		if err := c.excluir(senha, ""); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Errorf("err = %v, queria ErrInvalidCredentials", err)
		}
	})
	if !contaExiste(t, c.user) {
		t.Fatal("a conta sumiu sem as provas")
	}
	t.Run("código de recuperação", func(t *testing.T) {
		if err := c.excluir(senha, codigos[0]); err != nil {
			t.Fatalf("Excluir: %v", err)
		}
		if n := contar(t, `SELECT count(*) FROM totp_recovery_codes WHERE user_id = $1`, c.user); n != 0 {
			t.Errorf("%d códigos de recuperação sobraram", n)
		}
	})
}

func TestExcluirContaCASDaSenha(t *testing.T) {
	c := montarExclusao(t)
	c.exc.SetAntesDaTransacao(func() {
		if _, err := testdb.Admin(t).Exec(context.Background(),
			`UPDATE users SET password_hash = $2 WHERE id = $1`, c.user, prefixoBarato+"outra"); err != nil {
			t.Error(err)
		}
	})

	if err := c.excluir(senha, ""); !errors.Is(err, account.ErrInvalidCredentials) {
		t.Fatalf("err = %v, queria ErrInvalidCredentials", err)
	}
	if !contaExiste(t, c.user) {
		t.Error("a conta sumiu com a senha trocada no meio")
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, c.padrao); n != 1 {
		t.Error("o padrão sumiu com a senha trocada no meio")
	}
	if n := len(c.carta.avisos()); n != 0 {
		t.Errorf("%d avisos enviados, queria 0", n)
	}
}

func TestExcluirContaFamiliaMortaNoMeio(t *testing.T) {
	c := montarExclusao(t)
	c.exc.SetAntesDaTransacao(func() {
		if err := c.svc.RevokeSession(context.Background(), c.user, c.atual, auth.Meta{IP: "203.0.113.9"}); err != nil {
			t.Error(err)
		}
	})

	if err := c.excluir(senha, ""); !errors.Is(err, account.ErrSessionGone) {
		t.Fatalf("err = %v, queria ErrSessionGone", err)
	}
	if !contaExiste(t, c.user) {
		t.Error("a conta sumiu com a família morta")
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = $1`, c.padrao); n != 1 {
		t.Error("o padrão sumiu com a família morta")
	}
}

func TestExcluirContaRecusaOperador(t *testing.T) {
	c := montarExclusao(t)
	testdb.Operador(t, c.user)

	if err := c.excluir("outra-senha-qualquer", ""); !errors.Is(err, account.ErrContaDoOperador) {
		t.Errorf("err = %v, queria ErrContaDoOperador antes da senha", err)
	}
	previa, err := c.exc.Previa(c.ctx, c.user)
	if err != nil {
		t.Fatal(err)
	}
	if !previa.Operador {
		t.Error("Previa.Operador = false")
	}
	if !contaExiste(t, c.user) {
		t.Error("a conta do operador sumiu")
	}
}

func TestExcluirContaGravaAuditoriaSemDadoPessoal(t *testing.T) {
	c := montarExclusao(t)
	solo := testdb.NovoProjeto(t, c.user, "Solo")

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM audit_log WHERE action = 'user.deleted' AND user_id IS NULL
		AND entity = 'user' AND entity_id = $1 AND ip_hash IS NULL`, c.user); n != 1 {
		t.Errorf("%d linhas user.deleted sem dado pessoal, queria 1", n)
	}
	for _, p := range []uuid.UUID{c.padrao, solo} {
		if n := contar(t, `SELECT count(*) FROM audit_log WHERE action = 'project.deleted' AND user_id IS NULL
			AND entity = 'project' AND entity_id = $1`, p); n != 1 {
			t.Errorf("projeto %v: %d linhas project.deleted sem user_id, queria 1", p, n)
		}
	}
	if n := contar(t, `SELECT count(*) FROM audit_log WHERE action ILIKE '%' || $1 || '%'
		OR entity ILIKE '%' || $1 || '%'`, emailDaCena); n != 0 {
		t.Errorf("%d linhas de auditoria com o e-mail", n)
	}
}

func TestExcluirContaEnviaAvisoDepoisDoCommit(t *testing.T) {
	t.Run("sucesso", func(t *testing.T) {
		c := montarExclusao(t)
		if err := c.excluir(senha, ""); err != nil {
			t.Fatalf("Excluir: %v", err)
		}
		avisos := c.carta.avisos()
		if len(avisos) != 1 {
			t.Fatalf("%d avisos, queria 1", len(avisos))
		}
		a := avisos[0]
		if a.para != emailDaCena || a.assunto != "Sua conta no StillOn foi excluída" {
			t.Errorf("aviso para %q com assunto %q", a.para, a.assunto)
		}
		if a.entrega.Conta != uuid.Nil {
			t.Errorf("EntregaDeEmail.Conta = %v, queria uuid.Nil", a.entrega.Conta)
		}
	})
	t.Run("bloqueada", func(t *testing.T) {
		c := montarExclusao(t)
		testdb.Membro(t, c.padrao, outraConta(t, "x@exemplo.com"), "viewer")
		bloqueada(t, c.excluir(senha, ""))
		if n := len(c.carta.avisos()); n != 0 {
			t.Errorf("%d avisos, queria 0", n)
		}
	})
}

func TestPreviaSeparaBloqueantesEApagados(t *testing.T) {
	c := montarExclusao(t)

	previa, err := c.exc.Previa(c.ctx, c.user)
	if err != nil {
		t.Fatal(err)
	}
	if previa.Bloqueantes == nil || len(previa.Bloqueantes) != 0 {
		t.Errorf("Bloqueantes = %#v, queria [] e não nil", previa.Bloqueantes)
	}

	solo := testdb.NovoProjeto(t, c.user, "Solo")
	equipe := testdb.NovoProjeto(t, c.user, "Equipe")
	testdb.Membro(t, equipe, outraConta(t, "o@exemplo.com"), "owner")
	previa, err = c.exc.Previa(c.ctx, c.user)
	if err != nil {
		t.Fatal(err)
	}
	apagados := []account.ProjetoResumo{{ID: c.padrao, Nome: "Projeto padrão"}, {ID: solo, Nome: "Solo"}}
	slices.SortFunc(apagados, func(a, b account.ProjetoResumo) int { return slices.Compare(a.ID[:], b.ID[:]) })
	if !slices.Equal(previa.Apagados, apagados) {
		t.Errorf("Apagados = %+v, queria %+v", previa.Apagados, apagados)
	}
	if len(previa.Bloqueantes) != 1 || previa.Bloqueantes[0].ID != equipe {
		t.Errorf("Bloqueantes = %+v, queria só Equipe", previa.Bloqueantes)
	}
	if previa.Operador {
		t.Error("Operador = true")
	}
}

// vincularDiscordPorFora grava, por fora da RLS, o vínculo Discord da conta
// com o desired dado.
func vincularDiscordPorFora(t *testing.T, ctx context.Context, user uuid.UUID, desired string) {
	t.Helper()
	if _, err := testdb.Admin(t).Exec(ctx, `
		INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, created_at, updated_at)
		VALUES ($1, '123456789012345678', $2, 'Dono no Discord', '611111111111111111', '722222222222222222', $3, now(), now())`,
		uuid.New(), user, desired); err != nil {
		t.Fatal(err)
	}
}

// O vínculo criado depois da pré-checagem do handler (a corrida) bate na FK
// RESTRICT dentro da transação: o erro é ErrVinculoDiscordAtivo, nunca o
// 23503 cru (um 500), e nada fica apagado.
// Sabotagem: devolver o erro do DeleteUserAccount sem traduzir.
func TestExcluirContaMapeiaFKDoVinculo(t *testing.T) {
	c := montarExclusao(t)
	solo := testdb.NovoProjeto(t, c.user, "Solo")
	c.exc.SetAntesDaTransacao(func() { vincularDiscordPorFora(t, context.Background(), c.user, "present") })

	err := c.excluir(senha, "")
	if !errors.Is(err, account.ErrVinculoDiscordAtivo) {
		t.Fatalf("err = %v, queria ErrVinculoDiscordAtivo", err)
	}
	if !contaExiste(t, c.user) {
		t.Error("a conta sumiu com o vínculo Discord vivo")
	}
	if n := contar(t, `SELECT count(*) FROM projects WHERE id = ANY($1)`, []uuid.UUID{c.padrao, solo}); n != 2 {
		t.Errorf("%d dos 2 projetos dela ficaram: a transação não voltou inteira", n)
	}
	if n := contar(t, `SELECT count(*) FROM audit_log WHERE action IN ('user.deleted', 'project.deleted')`); n != 0 {
		t.Errorf("%d auditorias da exclusão ficaram, queria 0", n)
	}
	if n := len(c.carta.avisos()); n != 0 {
		t.Errorf("%d avisos enviados, queria 0", n)
	}
}

// As tentativas de OAuth da conta (abertas ou não) somem com ela pela cascata.
// Sabotagem: trocar o CASCADE de discord_oauth_attempts_user_id_fkey por RESTRICT.
func TestExcluirContaSemVinculoApagaTentativas(t *testing.T) {
	c := montarExclusao(t)
	for i := range 2 {
		estado := make([]byte, 32)
		estado[0] = byte(i + 1)
		if _, err := testdb.Admin(t).Exec(c.ctx, `
			INSERT INTO discord_oauth_attempts (id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
			VALUES ($1, $2, $3, $4, $4, now() + interval '5 minutes', now())`,
			uuid.New(), c.user, c.atual, estado); err != nil {
			t.Fatal(err)
		}
	}

	if err := c.excluir(senha, ""); err != nil {
		t.Fatalf("Excluir: %v", err)
	}
	if n := contar(t, `SELECT count(*) FROM discord_oauth_attempts WHERE user_id = $1`, c.user); n != 0 {
		t.Errorf("%d tentativas de OAuth da conta apagada sobraram", n)
	}
}
