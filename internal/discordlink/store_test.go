package discordlink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

var agora = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

// Snowflakes sintéticos: 18 dígitos, sem zero à esquerda.
const (
	discordIDDeA = "100000000000000001"
	discordIDDeB = "100000000000000002"
	servidor     = "200000000000000001"
	cargo        = "300000000000000001"
)

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// prova devolve o hash do state e o do cookie de ponte da tentativa nome.
func prova(nome string) (state, browser []byte) {
	return hash("state-" + nome), hash("browser-" + nome)
}

// users não tem RLS; a aplicação é dona da tabela.
func novoUsuario(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`, id, id.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	return id
}

// novoPrincipal cria a conta e uma família de sessão viva por 30 dias.
func novoPrincipal(t *testing.T, pool *pgxpool.Pool) Principal {
	t.Helper()
	u := novoUsuario(t, pool)
	return Principal{UserID: u, FamilyID: novaFamilia(t, u)}
}

func novaFamilia(t *testing.T, u uuid.UUID) uuid.UUID {
	t.Helper()
	return testdb.FamiliaSintetica(t, u, agora.Add(-time.Hour), agora.Add(30*24*time.Hour),
		hash(uuid.NewString()), nil)
}

// iniciar abre a tentativa nome, válida por 5 minutos a partir de agora.
func iniciar(t *testing.T, s *store, p Principal, nome string) {
	t.Helper()
	st, br := prova(nome)
	if err := s.criarTentativa(context.Background(), p, st, br, agora.Add(5*time.Minute), agora); err != nil {
		t.Fatalf("criar tentativa %s: %v", nome, err)
	}
}

func reservar(t *testing.T, s *store, nome string) tentativa {
	t.Helper()
	st, br := prova(nome)
	tt, err := s.reservarTentativa(context.Background(), st, br, agora)
	if err != nil {
		t.Fatalf("reservar tentativa %s: %v", nome, err)
	}
	return tt
}

func gravar(s *store, tt tentativa, discordID string) error {
	return s.gravarVinculo(context.Background(), tt, discordID, "Fulano", servidor, cargo, hash("ip"), agora)
}

func contarAdmin(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// O DO NOTHING vale com a linha de A invisível para B. Vermelho sem o
// UNIQUE (discord_id): B vincularia o mesmo DiscordID.
func TestDiscordIDUnicoEntreDonos(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	a, b := novoPrincipal(t, pool), novoPrincipal(t, pool)

	iniciar(t, s, a, "a")
	if err := gravar(s, reservar(t, s, "a"), discordIDDeA); err != nil {
		t.Fatalf("vínculo de A: %v", err)
	}
	antes, _, err := s.linhaDoUsuario(context.Background(), a.UserID)
	if err != nil {
		t.Fatal(err)
	}

	iniciar(t, s, b, "b")
	if err := gravar(s, reservar(t, s, "b"), discordIDDeA); !errors.Is(err, ErrIdentityInUse) {
		t.Fatalf("B com o DiscordID de A deu %v, queria ErrIdentityInUse", err)
	}

	depois, ok, err := s.linhaDoUsuario(context.Background(), a.UserID)
	if err != nil || !ok {
		t.Fatalf("a linha de A sumiu: ok=%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(depois, antes) {
		t.Errorf("a linha de A mudou:\nantes  %+v\ndepois %+v", antes, depois)
	}
	if _, ok, err := s.linhaDoUsuario(context.Background(), b.UserID); err != nil || ok {
		t.Errorf("B ficou com vínculo: ok=%v err=%v", ok, err)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_links WHERE discord_id = $1`, discordIDDeA); n != 1 {
		t.Errorf("%d vínculos com o DiscordID de A, queria 1", n)
	}
}

// Duas tentativas reservadas antes do primeiro vínculo (duas famílias): a
// segunda gravação recebe ErrIdentityInUse. Vermelho sem o UNIQUE (user_id).
func TestUmVinculoPorConta(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	a := novoPrincipal(t, pool)
	outra := Principal{UserID: a.UserID, FamilyID: novaFamilia(t, a.UserID)}

	iniciar(t, s, a, "um")
	iniciar(t, s, outra, "dois")
	primeira, segunda := reservar(t, s, "um"), reservar(t, s, "dois")

	if err := gravar(s, primeira, discordIDDeA); err != nil {
		t.Fatalf("primeiro vínculo: %v", err)
	}
	if err := gravar(s, segunda, discordIDDeB); !errors.Is(err, ErrIdentityInUse) {
		t.Fatalf("segundo DiscordID na mesma conta deu %v, queria ErrIdentityInUse", err)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_links WHERE user_id = $1`, a.UserID); n != 1 {
		t.Errorf("a conta tem %d vínculos, queria 1", n)
	}
}

// Vermelho sem consumed_at IS NULL no UPDATE da reserva.
func TestReservaConsomeUmaVez(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	ctx := context.Background()
	a := novoPrincipal(t, pool)

	iniciar(t, s, a, "a")
	reservar(t, s, "a")
	st, br := prova("a")
	if _, err := s.reservarTentativa(ctx, st, br, agora); !errors.Is(err, ErrInvalidAttempt) {
		t.Errorf("segunda reserva da mesma prova deu %v, queria ErrInvalidAttempt", err)
	}

	iniciar(t, s, a, "vencida")
	st, br = prova("vencida")
	if _, err := s.reservarTentativa(ctx, st, br, agora.Add(5*time.Minute)); !errors.Is(err, ErrInvalidAttempt) {
		t.Errorf("reserva da tentativa vencida deu %v, queria ErrInvalidAttempt", err)
	}
}

// Família revogada entre o início e o callback: ErrSessionGone, e o rollback
// deixa a tentativa aberta. Vermelho sem o FamilyIsLive da reserva.
func TestReservaComFamiliaMortaFalha(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	a := novoPrincipal(t, pool)
	iniciar(t, s, a, "a")

	if _, err := testdb.Admin(t).Exec(context.Background(),
		`UPDATE sessions SET revoked_at = now() WHERE family_id = $1`, a.FamilyID); err != nil {
		t.Fatal(err)
	}
	st, br := prova("a")
	if _, err := s.reservarTentativa(context.Background(), st, br, agora); !errors.Is(err, ErrSessionGone) {
		t.Fatalf("reserva com a família revogada deu %v, queria ErrSessionGone", err)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts
		WHERE state_hash = $1 AND consumed_at IS NULL AND result IS NULL`, st); n != 1 {
		t.Error("a tentativa não ficou intacta depois do rollback")
	}
}

// Só o state certo, ou só o browser certo, não acha a tentativa. A contagem
// crua, sem WHERE, é o que uma query que esquecesse o filtro veria: só a
// política a contém. Vermelho com a política do callback só por state_hash.
func TestEscopoDoCallbackSoAchaPelaProvaDupla(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	ctx := context.Background()
	a := novoPrincipal(t, pool)
	iniciar(t, s, a, "a")
	st, br := prova("a")
	outroSt, outroBr := prova("outra")

	casos := []struct {
		nome           string
		state, browser []byte
		visiveis       int
	}{
		{"só o state", st, outroBr, 0},
		{"só o browser", outroSt, br, 0},
		{"os dois", st, br, 1},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx,
				`SELECT set_config('app.discord_state_hash', $1, true), set_config('app.discord_browser_hash', $2, true)`,
				hex.EncodeToString(c.state), hex.EncodeToString(c.browser)); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM discord_oauth_attempts`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != c.visiveis {
				t.Errorf("o escopo do callback viu %d tentativas, queria %d", n, c.visiveis)
			}
			if c.visiveis == 0 {
				if _, err := s.reservarTentativa(ctx, c.state, c.browser, agora); !errors.Is(err, ErrInvalidAttempt) {
					t.Errorf("reserva com %s deu %v, queria ErrInvalidAttempt", c.nome, err)
				}
			}
		})
	}
	reservar(t, s, "a") // a tentativa continuou aberta
}

// O erro injetado depois do INSERT do vínculo (um gatilho em audit_log, só
// neste teste; o testdb restaura o snapshot depois) desfaz tudo: nem vínculo
// nem auditoria nem result. Vermelho com a auditoria fora da transação.
func TestRollbackNaoDeixaVinculoNemAuditoria(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	ctx := context.Background()
	a := novoPrincipal(t, pool)
	iniciar(t, s, a, "a")
	tt := reservar(t, s, "a")

	admin := testdb.Admin(t)
	for _, sql := range []string{
		`CREATE FUNCTION falha_injetada() RETURNS trigger LANGUAGE plpgsql AS $$
		 BEGIN RAISE EXCEPTION 'falha injetada'; END $$`,
		`CREATE TRIGGER falha_injetada BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION falha_injetada()`,
	} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	err := gravar(s, tt, discordIDDeA)
	if err == nil || errors.Is(err, ErrIdentityInUse) {
		t.Fatalf("gravar com a auditoria falhando deu %v, queria o erro injetado", err)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_links WHERE user_id = $1`, a.UserID); n != 0 {
		t.Errorf("ficaram %d vínculos depois do rollback", n)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM audit_log WHERE user_id = $1`, a.UserID); n != 0 {
		t.Errorf("ficaram %d registros de auditoria depois do rollback", n)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts WHERE id = $1 AND result IS NULL`, tt.ID); n != 1 {
		t.Error("a tentativa ficou marcada como linked depois do rollback")
	}
}

// O desfecho vem da tentativa mais recente: aberta, vazio; cancelada pelo
// callback, cancelled; vencida sem consumo, expired; consumida sem result,
// failed; vinculada, linked. Vermelho trocando a ordem de failed e expired em
// ultimoResultado, ou com cancelarTentativa sem gravar result.
func TestUltimoResultadoDaTentativaMaisRecente(t *testing.T) {
	pool := testdb.New(t)
	s := &store{pool: pool}
	ctx := context.Background()

	resultado := func(t *testing.T, u uuid.UUID, em time.Time) LastResult {
		t.Helper()
		r, err := s.ultimoResultado(ctx, u, em)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	sem := novoPrincipal(t, pool)
	if r := resultado(t, sem.UserID, agora); r != LastResultNone {
		t.Errorf("sem tentativa: %q, queria vazio", r)
	}

	aberta := novoPrincipal(t, pool)
	iniciar(t, s, aberta, "aberta")
	if r := resultado(t, aberta.UserID, agora); r != LastResultNone {
		t.Errorf("aberta: %q, queria vazio", r)
	}
	if r := resultado(t, aberta.UserID, agora.Add(5*time.Minute)); r != LastResultExpired {
		t.Errorf("vencida: %q, queria expired", r)
	}

	cancelada := novoPrincipal(t, pool)
	iniciar(t, s, cancelada, "cancelada")
	st, br := prova("cancelada")
	if err := s.cancelarTentativa(ctx, st, br, agora); err != nil {
		t.Fatalf("cancelar: %v", err)
	}
	if err := s.cancelarTentativa(ctx, st, br, agora); !errors.Is(err, ErrInvalidAttempt) {
		t.Errorf("segundo cancelamento deu %v, queria ErrInvalidAttempt", err)
	}
	if r := resultado(t, cancelada.UserID, agora.Add(time.Hour)); r != LastResultCancelled {
		t.Errorf("cancelada: %q, queria cancelled", r)
	}

	falha := novoPrincipal(t, pool)
	iniciar(t, s, falha, "falha")
	reservar(t, s, "falha")
	if r := resultado(t, falha.UserID, agora.Add(time.Hour)); r != LastResultFailed {
		t.Errorf("consumida sem result: %q, queria failed", r)
	}

	vinculada := novoPrincipal(t, pool)
	iniciar(t, s, vinculada, "vinculada")
	if err := gravar(s, reservar(t, s, "vinculada"), discordIDDeA); err != nil {
		t.Fatal(err)
	}
	if r := resultado(t, vinculada.UserID, agora.Add(time.Hour)); r != LastResultLinked {
		t.Errorf("vinculada: %q, queria linked", r)
	}
}
