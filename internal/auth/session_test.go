package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

var ipKey = []byte("chave-de-teste-com-32-bytes-ok!!")

func setup(t *testing.T) (*auth.Manager, *pgxpool.Pool, *clock.Fake, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	clk := clock.NewFake(time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC))
	mgr := auth.NewManager(auth.NewPGStore(pool), clk, ipKey)

	userID := uuid.New()
	_, err := pool.Exec(context.Background(),
		`INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		userID, "pessoa@exemplo.com")
	if err != nil {
		t.Fatalf("criar usuário de teste: %v", err)
	}
	return mgr, pool, clk, userID
}

var meta = auth.Meta{IP: "203.0.113.9", UserAgent: "teste"}

// carimbo é a prova de senha verificada do usuário de setup, cujo hash é 'x'.
var carimbo = auth.PasswordStamp("x")

// O segredo do enrollment existe antes de a confirmação tornar o fator
// obrigatório. O limite compartilhado precisa distinguir as duas situações,
// inclusive um estado confirmado sem segredo utilizável (recusa fechada).
func TestIssueRequiresAConfirmedSecondFactor(t *testing.T) {
	for _, caso := range []struct {
		nome       string
		segredo    []byte
		confirmado bool
	}{
		{"sem cadastro", nil, false},
		{"cadastro não confirmado", []byte("segredo-cifrado-pendente"), false},
		{"fator confirmado", []byte("segredo-cifrado-ativo"), true},
		{"confirmado sem segredo", nil, true},
	} {
		t.Run(caso.nome, func(t *testing.T) {
			mgr, pool, clk, userID := setup(t)
			ctx := context.Background()
			var confirmadoEm *time.Time
			if caso.confirmado {
				agora := clk.Now()
				confirmadoEm = &agora
			}
			if _, err := pool.Exec(ctx,
				`UPDATE users SET totp_secret_enc = $2, totp_confirmed_at = $3 WHERE id = $1`,
				userID, caso.segredo, confirmadoEm); err != nil {
				t.Fatal(err)
			}
			token, sessao, err := mgr.Issue(ctx, userID, carimbo, meta)
			quer := 1
			if caso.confirmado {
				quer = 0
				if !errors.Is(err, auth.ErrStaleSecondFactor) || token != "" || sessao.ID != uuid.Nil {
					t.Errorf("fator ativo sem prova: token=%q sessão=%v erro=%v", token, sessao.ID, err)
				}
			} else if err != nil || token == "" || sessao.ID == uuid.Nil {
				t.Errorf("fator não confirmado: token=%q sessão=%v erro=%v", token, sessao.ID, err)
			}
			var n int
			if err := testdb.Admin(t).QueryRow(ctx,
				`SELECT count(*) FROM sessions WHERE user_id = $1`, userID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != quer {
				t.Errorf("%d sessões gravadas, queria %d", n, quer)
			}
		})
	}
}

// Issue só abre sessão se o hash do usuário ainda é o que foi verificado: um
// carimbo de outro hash (a senha mudou depois do login) é recusado, e nada é
// gravado. Carimbo vazio nem chega ao banco.
func TestIssueRefusesAStalePassword(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	for nome, c := range map[string]string{
		"hash antigo":         auth.PasswordStamp("hash-de-antes-do-set-password"),
		"o próprio hash":      "x",
		"usuário inexistente": carimbo,
	} {
		id := userID
		if nome == "usuário inexistente" {
			id = uuid.New()
		}
		if _, _, err := mgr.Issue(ctx, id, c, meta); !errors.Is(err, auth.ErrStalePassword) {
			t.Errorf("%s: erro = %v, queria ErrStalePassword", nome, err)
		}
	}
	if _, _, err := mgr.Issue(ctx, userID, "", meta); err == nil || errors.Is(err, auth.ErrStalePassword) {
		t.Errorf("carimbo vazio: erro = %v, queria recusa antes do banco", err)
	}
	var n int
	if err := testdb.Admin(t).QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d sessões gravadas com carimbo recusado", n)
	}
	// O contraponto positivo: com o carimbo certo, abre.
	if _, _, err := mgr.Issue(ctx, userID, carimbo, meta); err != nil {
		t.Errorf("carimbo certo: %v", err)
	}
}

func TestIssueThenRotate(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok1, s1, err := mgr.Issue(ctx, userID, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}
	if tok1 == "" {
		t.Fatal("token vazio")
	}

	tok2, s2, err := mgr.Rotate(ctx, tok1, meta)
	if err != nil {
		t.Fatalf("rotação deveria funcionar: %v", err)
	}
	if tok2 == tok1 {
		t.Error("a rotação devolveu o mesmo token")
	}
	if s2.FamilyID != s1.FamilyID {
		t.Error("a rotação mudou de família; deveria manter a mesma")
	}
	if s2.UserID != userID {
		t.Error("a sessão nova aponta para outro usuário")
	}
}

// O coração da defesa. Um token já consumido só reaparece se alguém o copiou.
// Como não há como saber se quem chegou primeiro foi o ladrão ou o dono, a
// resposta é derrubar a família inteira e exigir login novo.
func TestReusedTokenRevokesEntireFamily(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok1, _, _ := mgr.Issue(ctx, userID, carimbo, meta)
	tok2, _, err := mgr.Rotate(ctx, tok1, meta)
	if err != nil {
		t.Fatal(err)
	}

	// O atacante usa o token antigo, que ele copiou antes da rotação.
	if _, _, err := mgr.Rotate(ctx, tok1, meta); !errors.Is(err, auth.ErrTokenReuse) {
		t.Fatalf("erro = %v, queria ErrTokenReuse", err)
	}

	// O token do usuário legítimo também morre: não dá para distinguir.
	if _, _, err := mgr.Rotate(ctx, tok2, meta); err == nil {
		t.Error("o token legítimo continuou valendo depois da detecção de reúso")
	}

	var vivas int
	err = testdb.Admin(t).QueryRow(ctx,
		`SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`,
		userID).Scan(&vivas)
	if err != nil {
		t.Fatal(err)
	}
	if vivas != 0 {
		t.Errorf("%d sessões continuaram vivas; queria 0", vivas)
	}
}

func TestReuseIsRecordedInAuditLog(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok1, _, _ := mgr.Issue(ctx, userID, carimbo, meta)
	_, _, _ = mgr.Rotate(ctx, tok1, meta)
	_, _, _ = mgr.Rotate(ctx, tok1, meta)

	var n int
	err := testdb.Admin(t).QueryRow(ctx,
		`SELECT count(*) FROM audit_log WHERE user_id = $1 AND action = 'session.reuse_detected'`,
		userID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d registros de auditoria, queria 1", n)
	}
}

func TestExpiredTokenIsRejected(t *testing.T) {
	mgr, _, clk, userID := setup(t)
	ctx := context.Background()

	tok, _, _ := mgr.Issue(ctx, userID, carimbo, meta)

	clk.Advance(31 * 24 * time.Hour) // TTL de refresh é 30 dias (spec §5.2)

	if _, _, err := mgr.Rotate(ctx, tok, meta); !errors.Is(err, auth.ErrInvalidSession) {
		t.Errorf("erro = %v, queria ErrInvalidSession", err)
	}
}

func TestUnknownTokenIsRejected(t *testing.T) {
	mgr, _, _, _ := setup(t)

	if _, _, err := mgr.Rotate(context.Background(), "token-que-nunca-existiu", meta); !errors.Is(err, auth.ErrInvalidSession) {
		t.Errorf("erro = %v, queria ErrInvalidSession", err)
	}
}

func TestRevokedTokenIsRejected(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok, _, _ := mgr.Issue(ctx, userID, carimbo, meta)
	if err := mgr.Revoke(ctx, tok); err != nil {
		t.Fatal(err)
	}

	if _, _, err := mgr.Rotate(ctx, tok, meta); !errors.Is(err, auth.ErrInvalidSession) {
		t.Errorf("erro = %v, queria ErrInvalidSession", err)
	}
}

// O IP nunca pode chegar em claro ao banco (spec §4.2).
func TestIPIsStoredHashed(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	if _, _, err := mgr.Issue(ctx, userID, carimbo, auth.Meta{IP: "203.0.113.9", UserAgent: "teste"}); err != nil {
		t.Fatal(err)
	}

	var ipHash []byte
	err := testdb.Admin(t).QueryRow(ctx, `SELECT ip_hash FROM sessions WHERE user_id = $1`, userID).Scan(&ipHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(ipHash) != 32 {
		t.Errorf("ip_hash tem %d bytes, queria 32 (HMAC-SHA256)", len(ipHash))
	}
	if string(ipHash) == "203.0.113.9" {
		t.Error("o IP foi gravado em claro")
	}
}

// Trava que o hash do IP é HMAC com a chave configurada, e não um SHA-256
// qualquer: o teste acima aceitaria qualquer digest de 32 bytes, inclusive um
// hash sem chave — justamente o hash enumerável que a §4.2 proíbe.
func TestIPHashIsKeyedHMAC(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	const ip = "203.0.113.9"
	if _, _, err := mgr.Issue(ctx, userID, carimbo, auth.Meta{IP: ip, UserAgent: "teste"}); err != nil {
		t.Fatal(err)
	}

	var ipHash []byte
	if err := testdb.Admin(t).QueryRow(ctx, `SELECT ip_hash FROM sessions WHERE user_id = $1`, userID).Scan(&ipHash); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(ipHash, crypto.HashIP(ipKey, ip)) {
		t.Error("ip_hash não é o HMAC-SHA256 do IP com a chave do Manager")
	}
	semChave := sha256.Sum256([]byte(ip))
	if bytes.Equal(ipHash, semChave[:]) {
		t.Error("ip_hash é SHA-256 sem chave: enumerável em minutos (spec §4.2)")
	}
}

// A ordem das checagens em Rotate é parte da defesa. O reúso tem de ser
// avaliado ANTES de revogação e expiração: depois da primeira detecção a
// família inteira está revogada, e se a revogação fosse checada primeiro o
// atacante insistindo com o mesmo token receberia ErrInvalidSession — a
// evidência do incidente sumiria do erro devolvido a quem chama.
func TestReuseIsReportedEvenAfterFamilyRevocation(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok1, _, _ := mgr.Issue(ctx, userID, carimbo, meta)
	if _, _, err := mgr.Rotate(ctx, tok1, meta); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.Rotate(ctx, tok1, meta); !errors.Is(err, auth.ErrTokenReuse) {
		t.Fatalf("primeira detecção: erro = %v, queria ErrTokenReuse", err)
	}

	// Agora tok1 tem used_at E revoked_at preenchidos.
	if _, _, err := mgr.Rotate(ctx, tok1, meta); !errors.Is(err, auth.ErrTokenReuse) {
		t.Errorf("erro = %v, queria ErrTokenReuse; a checagem de reúso ficou atrás da de revogação", err)
	}
}

// Duas rotações simultâneas com o mesmo token. O SELECT ... FOR UPDATE faz a
// segunda esperar a primeira commitar e então enxergar used_at preenchido:
// exatamente uma ganha, a outra é reúso. Sem o lock, as duas leem
// used_at = NULL e as duas emitem token novo — a detecção deixa de existir.
//
// A barreira garante que as duas transações estão abertas antes de qualquer
// uma ler a linha, que é o momento em que a ausência do lock aparece.
//
// Uma versão anterior deste comentário afirmava que sem a barreira o teste
// passaria até com o FOR UPDATE removido. Isso foi medido e é FALSO: com o
// lock removido, o teste falha na primeira rodada com ou sem barreira, três
// execuções de três. A barreira torna a detecção imediata e determinística,
// não possível — as dez rodadas existem porque, mesmo com ela, nada impede
// que a primeira goroutine commite antes de a segunda ler, e aí a rodada
// acusa reúso sem ter exercitado o lock. Comentário errado sobre propriedade
// de segurança é passivo: quem lesse o anterior teria tirado a conclusão
// oposta sobre o que o teste prova.
type storeComBarreira struct {
	inner   auth.Store
	entrada *sync.WaitGroup
}

func (s storeComBarreira) InTx(ctx context.Context, fn func(context.Context, auth.Tx) error) error {
	return s.inner.InTx(ctx, func(ctx context.Context, tx auth.Tx) error {
		s.entrada.Done()
		s.entrada.Wait() // só segue quando a outra transação também abriu
		return fn(ctx, tx)
	})
}

func TestConcurrentRotationLetsOnlyOneWin(t *testing.T) {
	mgr, pool, clk, userID := setup(t)
	ctx := context.Background()

	// A disputa é repetida: mesmo com a barreira, de vez em quando uma
	// goroutine termina a transação inteira antes de a outra ler a linha, e aí
	// a rodada não exercita o lock. Dez rodadas independentes tornam a
	// detecção praticamente certa sem tornar o teste instável — com o lock,
	// toda rodada termina em 1 vitória e 1 reúso.
	const rodadas = 10
	for rodada := range rodadas {
		tok, _, err := mgr.Issue(ctx, userID, carimbo, meta)
		if err != nil {
			t.Fatal(err)
		}

		var entrada sync.WaitGroup
		entrada.Add(2)
		concorrente := auth.NewManager(
			storeComBarreira{inner: auth.NewPGStore(pool), entrada: &entrada}, clk, ipKey)

		var wg sync.WaitGroup
		erros := make([]error, 2)
		for i := range erros {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, erros[i] = concorrente.Rotate(ctx, tok, meta)
			}()
		}
		wg.Wait()

		var ok, reuso int
		for _, err := range erros {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, auth.ErrTokenReuse):
				reuso++
			default:
				t.Fatalf("rodada %d: erro inesperado: %v", rodada, err)
			}
		}
		if ok != 1 || reuso != 1 {
			t.Fatalf("rodada %d: %d rotações bem-sucedidas e %d reúsos; queria 1 e 1", rodada, ok, reuso)
		}
	}

	// Detectado o reúso, a família cai inteira — inclusive o token que a
	// rotação vencedora acabou de emitir.
	var vivas int
	if err := testdb.Admin(t).QueryRow(ctx,
		`SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`,
		userID).Scan(&vivas); err != nil {
		t.Fatal(err)
	}
	if vivas != 0 {
		t.Errorf("%d sessões continuaram vivas; queria 0", vivas)
	}
}

// A chave do HMAC de IP é validada na construção. Sem isso, a
// chave curta só apareceria como panic de crypto.HashIP dentro do handler,
// no primeiro login em produção, em vez de na partida do processo.
func TestNewManagerRejectsShortIPKey(t *testing.T) {
	casos := map[string][]byte{
		"nil":            nil,
		"vazia":          {},
		"31 bytes":       []byte("chave-de-teste-com-31-bytes-ok!"),
		"32 bytes serve": ipKey, // não pode entrar em panic
	}
	for nome, chave := range casos {
		t.Run(nome, func(t *testing.T) {
			deveEntrarEmPanic := len(chave) < 32

			defer func() {
				r := recover()
				if deveEntrarEmPanic && r == nil {
					t.Errorf("chave de %d bytes foi aceita; queria panic", len(chave))
				}
				if !deveEntrarEmPanic && r != nil {
					t.Errorf("chave de 32 bytes entrou em panic: %v", r)
				}
			}()

			_ = auth.NewManager(nil, clock.Real{}, chave)
		})
	}
}

// Fakes para exercitar a falha de commit sem banco: só o InTx precisa mentir.
type txFalsa struct{ usadaEm time.Time }

func (t txFalsa) LockSessionByHash(context.Context, []byte) (auth.SessionRow, error) {
	// Sessão já consumida: leva Rotate ao ramo de detecção de reúso.
	return auth.SessionRow{
		ID: uuid.New(), UserID: uuid.New(), FamilyID: uuid.New(),
		ExpiresAt: t.usadaEm.Add(time.Hour), UsedAt: &t.usadaEm,
	}, nil
}

func (txFalsa) SessionUserByHash(context.Context, []byte) (uuid.UUID, error) {
	return uuid.New(), nil
}
func (txFalsa) LockUserSessions(context.Context, uuid.UUID) error { return nil }
func (txFalsa) UserPasswordHash(context.Context, uuid.UUID) (string, error) {
	return "x", nil
}
func (txFalsa) UserTOTPSecret(context.Context, uuid.UUID) ([]byte, bool, error) {
	return nil, false, nil
}
func (txFalsa) UserSuspended(context.Context, uuid.UUID) (bool, error) {
	return false, nil
}
func (txFalsa) InsertSession(context.Context, auth.SessionRow) error { return nil }
func (txFalsa) MarkSessionUsed(context.Context, uuid.UUID, time.Time) error {
	return nil
}
func (txFalsa) RevokeFamily(context.Context, uuid.UUID, time.Time) error { return nil }
func (txFalsa) InsertAudit(context.Context, uuid.UUID, string, []byte, time.Time) error {
	return nil
}

type storeQueFalhaNoCommit struct {
	agora time.Time
	err   error
}

func (s storeQueFalhaNoCommit) InTx(ctx context.Context, fn func(context.Context, auth.Tx) error) error {
	if err := fn(ctx, txFalsa{usadaEm: s.agora}); err != nil {
		return err
	}
	return s.err // o callback devolveu nil; é o commit que falha
}

// Detectado o reúso, a revogação da família e a auditoria só valem se a
// transação commitar. Se o commit falha, nada disso persistiu, e devolver
// ErrTokenReuse afirmaria uma defesa que não aconteceu — quem chama tem de
// receber o erro da transação.
func TestRotateReturnsCommitErrorInsteadOfReuse(t *testing.T) {
	agora := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	falhaNoCommit := errors.New("commit falhou")

	mgr := auth.NewManager(
		storeQueFalhaNoCommit{agora: agora, err: falhaNoCommit},
		clock.NewFake(agora), ipKey)

	_, _, err := mgr.Rotate(context.Background(), "qualquer-token", meta)
	if !errors.Is(err, falhaNoCommit) {
		t.Errorf("erro = %v, queria o erro do commit", err)
	}
	if errors.Is(err, auth.ErrTokenReuse) {
		t.Error("devolveu ErrTokenReuse por cima de um commit falho: afirma uma revogação que não persistiu")
	}
}

// O refresh token nunca pode chegar em claro ao banco (spec §5.2). Hoje a
// propriedade sobreviveria por acidente — gravar em claro e buscar em claro
// continua funcionando —, então ela precisa de trava própria, do mesmo
// jeito que o ip_hash.
func TestTokenIsStoredHashed(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	tok, s, err := mgr.Issue(ctx, userID, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}

	var tokenHash []byte
	if err := testdb.Admin(t).QueryRow(ctx,
		`SELECT token_hash FROM sessions WHERE id = $1`, s.ID).Scan(&tokenHash); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(tokenHash, crypto.HashToken(tok)) {
		t.Error("token_hash não é o SHA-256 do token devolvido")
	}
	if bytes.Contains(tokenHash, []byte(tok)) {
		t.Error("o token foi gravado em claro: quem ler a tabela assume qualquer sessão")
	}
}

// TestLogoutKillsTheWholeFamily dá ao logout o efeito que o usuário supõe
// que ele tem.
//
// Cenário: o refresh da vítima foi copiado e o ladrão já rotacionou, então a
// cadeia viva é a dele. A vítima desconfia e faz logout — que marcava apenas
// a linha do cookie dela. A detecção de reúso não salva: ela exige uma
// ROTAÇÃO, e a vítima acabou de fazer o oposto. Logout é a única alavanca que
// o usuário tem contra uma sessão suspeita, e não havia outra: não existe
// "encerrar todas as sessões" nem troca de senha que revogue.
func TestLogoutKillsTheWholeFamily(t *testing.T) {
	mgr, _, _, userID := setup(t)
	ctx := context.Background()

	daVitima, _, err := mgr.Issue(ctx, userID, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}

	// O ladrão rotaciona com o token copiado e passa a ter a cadeia viva.
	doLadrao, _, err := mgr.Rotate(ctx, daVitima, meta)
	if err != nil {
		t.Fatal(err)
	}

	vivas := func() int {
		t.Helper()
		var n int
		if err := testdb.Admin(t).QueryRow(ctx,
			`SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`,
			userID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if vivas() == 0 {
		t.Fatal("nenhuma sessão viva antes do logout; o resto do teste seria vácuo")
	}

	if err := mgr.Revoke(ctx, daVitima); err != nil {
		t.Fatal(err)
	}

	if n := vivas(); n != 0 {
		t.Errorf("%d sessões vivas depois do logout: a cadeia do ladrão sobreviveu", n)
	}
	// A prova direta: o token do ladrão não rotaciona mais.
	if _, _, err := mgr.Rotate(ctx, doLadrao, meta); err == nil {
		t.Error("o ladrão rotacionou depois do logout da vítima")
	}
}

// Logout continua idempotente e não diz nada sobre a
// existência do token.
func TestRevokingAnUnknownTokenStaysSilent(t *testing.T) {
	mgr, _, _, _ := setup(t)
	if err := mgr.Revoke(context.Background(), "token-que-nunca-existiu"); err != nil {
		t.Errorf("revogar token desconhecido devolveu %v, queria nil", err)
	}
}

// A prova de segundo fator sem segredo não vale para quem não tem 2FA: nil e
// nil são iguais para bytes.Equal, e a sessão sairia sem fator nenhum.
func TestSecondFactorProofWithoutASecretIsStale(t *testing.T) {
	mgr, _, _, userID := setup(t)
	_, _, err := mgr.IssueAfterSecondFactor(context.Background(), userID, carimbo, auth.SecondFactorProof{}, meta)
	if !errors.Is(err, auth.ErrStaleSecondFactor) {
		t.Errorf("erro = %v, queria ErrStaleSecondFactor", err)
	}
}

// On point do vencimento: no instante exato de expires_at o refresh ainda vale.
func TestRefreshStillRotatesAtTheExactExpiry(t *testing.T) {
	mgr, _, clk, userID := setup(t)
	ctx := context.Background()
	tok, _, err := mgr.Issue(ctx, userID, carimbo, meta)
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(auth.RefreshTTL)
	if _, _, err := mgr.Rotate(ctx, tok, meta); err != nil {
		t.Errorf("rotação no instante do vencimento: %v", err)
	}
}

type txQueRegistra struct {
	txFalsa
	ordem *[]string
}

func (t txQueRegistra) anotar(passo string) { *t.ordem = append(*t.ordem, passo) }

func (t txQueRegistra) LockUserSessions(context.Context, uuid.UUID) error {
	t.anotar("trava do usuário")
	return nil
}

func (t txQueRegistra) UserPasswordHash(ctx context.Context, id uuid.UUID) (string, error) {
	t.anotar("lê o hash")
	return t.txFalsa.UserPasswordHash(ctx, id)
}

func (t txQueRegistra) UserTOTPSecret(ctx context.Context, id uuid.UUID) ([]byte, bool, error) {
	t.anotar("lê o fator")
	return t.txFalsa.UserTOTPSecret(ctx, id)
}

func (t txQueRegistra) SessionUserByHash(ctx context.Context, h []byte) (uuid.UUID, error) {
	t.anotar("acha o usuário")
	return t.txFalsa.SessionUserByHash(ctx, h)
}

func (t txQueRegistra) LockSessionByHash(ctx context.Context, h []byte) (auth.SessionRow, error) {
	t.anotar("trava a linha")
	return t.txFalsa.LockSessionByHash(ctx, h)
}

// confereOrdem exige que os dois passos tenham acontecido, nessa ordem.
func confereOrdem(t *testing.T, ordem []string, primeiro, depois string) {
	t.Helper()
	i, j := slices.Index(ordem, primeiro), slices.Index(ordem, depois)
	if i < 0 || j < 0 || i > j {
		t.Errorf("ordem = %v; queria %q antes de %q", ordem, primeiro, depois)
	}
}

type storeDeTx struct{ tx auth.Tx }

func (s storeDeTx) InTx(ctx context.Context, fn func(context.Context, auth.Tx) error) error {
	return fn(ctx, s.tx)
}

// A trava do usuário vem antes da leitura do hash: é ela que fecha a corrida
// com uma redefinição de senha.
func TestIssueLocksTheUserBeforeReadingTheHash(t *testing.T) {
	agora := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	var ordem []string
	mgr := auth.NewManager(storeDeTx{txQueRegistra{txFalsa{usadaEm: agora}, &ordem}}, clock.NewFake(agora), ipKey)
	if _, _, err := mgr.Issue(context.Background(), uuid.New(), carimbo, meta); err != nil {
		t.Fatal(err)
	}
	confereOrdem(t, ordem, "trava do usuário", "lê o hash")
	confereOrdem(t, ordem, "trava do usuário", "lê o fator")
}

// Quem muda sessões pega a trava do usuário antes da trava da linha.
func TestRotateLocksTheUserBeforeTheRow(t *testing.T) {
	agora := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	var ordem []string
	mgr := auth.NewManager(storeDeTx{txQueRegistra{txFalsa{usadaEm: agora}, &ordem}}, clock.NewFake(agora), ipKey)
	// A sessão falsa já foi usada: o Rotate termina em reúso, depois das travas.
	if _, _, err := mgr.Rotate(context.Background(), "qualquer", meta); !errors.Is(err, auth.ErrTokenReuse) {
		t.Fatalf("erro = %v, queria ErrTokenReuse", err)
	}
	confereOrdem(t, ordem, "trava do usuário", "trava a linha")
}
