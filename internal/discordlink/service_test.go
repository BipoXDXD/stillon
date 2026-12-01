package discordlink

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/discordapi"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

var chaveDeIP = bytes.Repeat([]byte{7}, 32)

const (
	clienteOAuth = "400000000000000001"
	redirectFixo = "https://stillon.tech/api/v1/oauth/discord/callback"
	ipDoPedido   = "203.0.113.9"
)

// apiFalsa conta as trocas e, com entrou e soltar, para dentro da troca até
// o teste soltar.
type apiFalsa struct {
	mu         sync.Mutex
	trocas     int
	identidade discordapi.Identity
	erro       error
	entrou     chan struct{}
	soltar     chan struct{}
}

func (f *apiFalsa) IdentityFromCode(_ context.Context, _, _, _ string) (discordapi.Identity, error) {
	f.mu.Lock()
	f.trocas++
	f.mu.Unlock()
	if f.entrou != nil {
		f.entrou <- struct{}{}
		<-f.soltar
	}
	return f.identidade, f.erro
}

func (f *apiFalsa) Member(context.Context, string, string) (discordapi.Member, error) {
	return discordapi.Member{}, errors.New("não usado")
}
func (f *apiFalsa) AddRole(context.Context, string, string, string) error {
	return errors.New("não usado")
}
func (f *apiFalsa) RemoveRole(context.Context, string, string, string) error {
	return errors.New("não usado")
}

func (f *apiFalsa) numTrocas() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.trocas
}

func novaAPI(discordID string) *apiFalsa {
	return &apiFalsa{identidade: discordapi.Identity{ID: discordID, DisplayName: "Fulano"}}
}

func opcoes(t *testing.T) Options {
	t.Helper()
	convite, err := ParseInviteURL("https://discord.gg/stillon")
	if err != nil {
		t.Fatal(err)
	}
	return Options{Enabled: true, ClientID: clienteOAuth, GuildID: servidor, RoleID: cargo,
		RedirectURL: redirectFixo, InviteURL: convite}
}

func novoServico(t *testing.T, pool *pgxpool.Pool, api API) (*LinkService, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(agora)
	return NewService(pool, opcoes(t), api, clk, chaveDeIP), clk
}

func comecar(t *testing.T, s *LinkService, p Principal) Start {
	t.Helper()
	st, err := s.Begin(context.Background(), p)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	return st
}

// stateDe tira o state da URL de autorização.
func stateDe(t *testing.T, st Start) string {
	t.Helper()
	u, err := url.Parse(st.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

func retorno(t *testing.T, st Start) Callback {
	t.Helper()
	return Callback{State: stateDe(t, st), Verifier: st.Verifier, Code: "code-do-teste",
		Meta: auth.Meta{IP: ipDoPedido, UserAgent: "teste"}}
}

func status(t *testing.T, s *LinkService, p Principal) Status {
	t.Helper()
	got, err := s.Get(context.Background(), p)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return got
}

func vinculos(t *testing.T, u uuid.UUID) int {
	t.Helper()
	return contarAdmin(t, `SELECT count(*) FROM discord_links WHERE user_id = $1`, u)
}

func TestNewServiceRecusaChaveCurta(t *testing.T) {
	for _, tc := range []struct {
		nome  string
		chave []byte
		panic bool
	}{
		{"nil", nil, true},
		{"31 bytes", bytes.Repeat([]byte{1}, 31), true},
		{"32 bytes", bytes.Repeat([]byte{1}, 32), false},
	} {
		t.Run(tc.nome, func(t *testing.T) {
			defer func() {
				if r := recover(); (r != nil) != tc.panic {
					t.Errorf("panic = %v, queria panic %v", r, tc.panic)
				}
			}()
			NewService(nil, Options{}, nil, clock.NewFake(agora), tc.chave)
		})
	}
}

func TestBeginMontaURLComPKCE(t *testing.T) {
	pool := testdb.New(t)
	s, _ := novoServico(t, pool, novaAPI(discordIDDeA))
	st := comecar(t, s, novoPrincipal(t, pool))

	u, err := url.Parse(st.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "discord.com" || u.Path != "/oauth2/authorize" {
		t.Errorf("URL de autorização %s://%s%s", u.Scheme, u.Host, u.Path)
	}
	q := u.Query()
	state := q.Get("state")
	sum := sha256.Sum256([]byte(st.Verifier))
	for chave, queria := range map[string]string{
		"response_type":         "code",
		"client_id":             clienteOAuth,
		"scope":                 "identify",
		"redirect_uri":          redirectFixo,
		"code_challenge":        base64.RawURLEncoding.EncodeToString(sum[:]),
		"code_challenge_method": "S256",
	} {
		if got := q.Get(chave); got != queria {
			t.Errorf("%s = %q, queria %q", chave, got, queria)
		}
	}
	if len(state) != 43 || len(st.Verifier) != 43 {
		t.Errorf("state com %d caracteres e verifier com %d, queria 43", len(state), len(st.Verifier))
	}
	if state == st.Verifier {
		t.Error("state e verifier iguais")
	}
	if !st.ExpiresAt.Equal(agora.Add(5 * time.Minute)) {
		t.Errorf("ExpiresAt = %v, queria agora + 5 min", st.ExpiresAt)
	}
}

func TestBeginComVinculoDa409(t *testing.T) {
	for _, tc := range []struct{ nome, desejado, pausa string }{
		{"presente", "present", "NULL"},
		{"ausente", "absent", "NULL"},
		{"pausado", "present", "now()"},
	} {
		t.Run(tc.nome, func(t *testing.T) {
			pool := testdb.New(t)
			s, _ := novoServico(t, pool, novaAPI(discordIDDeA))
			p := novoPrincipal(t, pool)
			if _, err := testdb.Admin(t).Exec(context.Background(),
				`INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired,
				 paused_at, created_at, updated_at)
				 VALUES ($1, $2, $3, 'Fulano', $4, $5, $6, `+tc.pausa+`, now(), now())`,
				uuid.Must(uuid.NewV7()), discordIDDeA, p.UserID, servidor, cargo, tc.desejado); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Begin(context.Background(), p); !errors.Is(err, ErrAlreadyLinked) {
				t.Fatalf("Begin com vínculo deu %v, queria ErrAlreadyLinked", err)
			}
			if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts WHERE user_id = $1`, p.UserID); n != 0 {
				t.Errorf("%d tentativas gravadas, queria 0", n)
			}
		})
	}
}

// O segundo início da mesma família invalida o primeiro: o callback da
// primeira aba não troca nem vincula, e o resultado nunca é linked.
func TestSegundoInicioInvalidaOCallbackDoPrimeiro(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	p := novoPrincipal(t, pool)

	primeira := comecar(t, s, p)
	comecar(t, s, p)

	if err := s.Complete(context.Background(), retorno(t, primeira)); !errors.Is(err, ErrInvalidAttempt) {
		t.Fatalf("Complete da primeira deu %v, queria ErrInvalidAttempt", err)
	}
	if n := api.numTrocas(); n != 0 {
		t.Errorf("%d trocas, queria 0", n)
	}
	// Na hora, sem avançar o relógio: a primeira aba lê expired, nunca linked.
	if got := status(t, s, p); got.State != StateUnlinked || got.LastResult != LastResultExpired {
		t.Errorf("depois do callback da primeira aba: %+v, queria unlinked com expired", got)
	}
	if n := vinculos(t, p.UserID); n != 0 {
		t.Errorf("%d vínculos, queria 0", n)
	}
}

// Uma tentativa nova, ainda aberta, não apaga o desfecho da anterior: o
// painel continua mostrando o cancelamento até a nova se encerrar.
func TestTentativaAbertaNaoApagaUltimoResultado(t *testing.T) {
	pool := testdb.New(t)
	s, _ := novoServico(t, pool, novaAPI(discordIDDeA))
	p := novoPrincipal(t, pool)
	cb := retorno(t, comecar(t, s, p))
	cb.Code, cb.ProviderError = "", "access_denied"
	if err := s.Complete(context.Background(), cb); err != nil {
		t.Fatalf("cancelar no provedor: %v", err)
	}
	comecar(t, s, p)

	if got := status(t, s, p); got.LastResult != LastResultCancelled {
		t.Errorf("LastResult = %q com a nova aberta, queria cancelled", got.LastResult)
	}
}

// O verifier do cookie de outro navegador não acha a tentativa.
func TestCallbackOutroNavegadorRejeitado(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	a, b := novoPrincipal(t, pool), novoPrincipal(t, pool)
	deA, deB := comecar(t, s, a), comecar(t, s, b)

	cb := retorno(t, deA)
	cb.Verifier = deB.Verifier
	if err := s.Complete(context.Background(), cb); !errors.Is(err, ErrInvalidAttempt) {
		t.Fatalf("Complete com o verifier de outra tentativa deu %v, queria ErrInvalidAttempt", err)
	}
	if n := api.numTrocas(); n != 0 {
		t.Errorf("%d trocas, queria 0", n)
	}
	if n := vinculos(t, a.UserID) + vinculos(t, b.UserID); n != 0 {
		t.Errorf("%d vínculos, queria 0", n)
	}
}

// State adulterado não acha a tentativa, e ela continua aberta.
func TestCallbackStateAdulterado(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	p := novoPrincipal(t, pool)
	st := comecar(t, s, p)

	cb := retorno(t, st)
	adulterado := []byte(cb.State)
	if adulterado[0] == 'A' {
		adulterado[0] = 'B'
	} else {
		adulterado[0] = 'A'
	}
	cb.State = string(adulterado)
	if err := s.Complete(context.Background(), cb); !errors.Is(err, ErrInvalidAttempt) {
		t.Fatalf("Complete com state adulterado deu %v, queria ErrInvalidAttempt", err)
	}
	if n := api.numTrocas(); n != 0 {
		t.Errorf("%d trocas, queria 0", n)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts
		WHERE user_id = $1 AND consumed_at IS NULL`, p.UserID); n != 1 {
		t.Errorf("%d tentativas abertas, queria 1", n)
	}
}

func TestCallbacksConcorrentesTrocamUmCode(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	p := novoPrincipal(t, pool)
	cb := retorno(t, comecar(t, s, p))

	largada := make(chan struct{})
	erros := make([]error, 2)
	var wg sync.WaitGroup
	for i := range erros {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-largada
			erros[i] = s.Complete(context.Background(), cb)
		}()
	}
	close(largada)
	wg.Wait()

	ok := 0
	for _, err := range erros {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrInvalidAttempt):
			t.Errorf("erro inesperado: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d callbacks vincularam, queria 1 (erros: %v)", ok, erros)
	}
	if n := api.numTrocas(); n != 1 {
		t.Errorf("%d trocas, queria 1", n)
	}
	if n := vinculos(t, p.UserID); n != 1 {
		t.Errorf("%d vínculos, queria 1", n)
	}
}

// A família é reconferida depois da troca: revogada durante o HTTP, não
// vincula. Um refresh legítimo (a família continua viva em outra sessão)
// passa.
func TestRevogacaoDuranteATrocaNaoVincula(t *testing.T) {
	for _, tc := range []struct {
		nome    string
		mudanca string
		queria  error
	}{
		{"revogada", `UPDATE sessions SET revoked_at = now() WHERE family_id = $1`, ErrSessionGone},
		{"refresh", `WITH usada AS (UPDATE sessions SET used_at = now() WHERE family_id = $1 RETURNING user_id, expires_at)
			INSERT INTO sessions (id, user_id, family_id, token_hash, expires_at)
			SELECT gen_random_uuid(), user_id, $1, sha256(gen_random_uuid()::text::bytea), expires_at FROM usada`, nil},
	} {
		t.Run(tc.nome, func(t *testing.T) {
			pool := testdb.New(t)
			api := novaAPI(discordIDDeA)
			api.entrou, api.soltar = make(chan struct{}), make(chan struct{})
			s, _ := novoServico(t, pool, api)
			p := novoPrincipal(t, pool)
			cb := retorno(t, comecar(t, s, p))

			fim := make(chan error, 1)
			go func() { fim <- s.Complete(context.Background(), cb) }()
			<-api.entrou
			if _, err := testdb.Admin(t).Exec(context.Background(), tc.mudanca, p.FamilyID); err != nil {
				close(api.soltar)
				t.Fatal(err)
			}
			close(api.soltar)

			err := <-fim
			if !errors.Is(err, tc.queria) || (tc.queria == nil && err != nil) {
				t.Fatalf("Complete deu %v, queria %v", err, tc.queria)
			}
			queria := 0
			if tc.queria == nil {
				queria = 1
			}
			if n := vinculos(t, p.UserID); n != queria {
				t.Errorf("%d vínculos, queria %d", n, queria)
			}
		})
	}
}

// R7: a suspensão revoga as famílias, e o callback seguinte morre na reserva,
// antes da troca.
func TestCallbackDepoisDaSuspensaoNaoVincula(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, clk := novoServico(t, pool, api)
	p := novoPrincipal(t, pool)
	cb := retorno(t, comecar(t, s, p))

	if _, _, err := account.NewService(pool, nil, clk, chaveDeIP).Suspend(context.Background(),
		p.UserID.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.Complete(context.Background(), cb); !errors.Is(err, ErrSessionGone) {
		t.Fatalf("Complete depois da suspensão deu %v, queria ErrSessionGone", err)
	}
	if n := api.numTrocas(); n != 0 {
		t.Errorf("%d trocas, queria 0", n)
	}
	if n := vinculos(t, p.UserID); n != 0 {
		t.Errorf("%d vínculos, queria 0", n)
	}
}

func TestCancelamentoNoProvedor(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	p := novoPrincipal(t, pool)
	cb := retorno(t, comecar(t, s, p))
	cb.Code, cb.ProviderError = "", "access_denied"

	if err := s.Complete(context.Background(), cb); err != nil {
		t.Fatalf("Complete com erro do provedor deu %v, queria nil", err)
	}
	if n := api.numTrocas(); n != 0 {
		t.Errorf("%d trocas, queria 0", n)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts
		WHERE user_id = $1 AND consumed_at IS NOT NULL AND result = 'cancelled'`, p.UserID); n != 1 {
		t.Errorf("%d tentativas consumidas com cancelled, queria 1", n)
	}
	if got := status(t, s, p); got.LastResult != LastResultCancelled {
		t.Errorf("LastResult = %q, queria cancelled", got.LastResult)
	}
}

func TestIdentidadeEmUsoNaoRevelaOutraConta(t *testing.T) {
	pool := testdb.New(t)
	api := novaAPI(discordIDDeA)
	s, _ := novoServico(t, pool, api)
	a, b := novoPrincipal(t, pool), novoPrincipal(t, pool)

	if err := s.Complete(context.Background(), retorno(t, comecar(t, s, a))); err != nil {
		t.Fatalf("vínculo de A: %v", err)
	}
	antes, _, err := s.store.linhaDoUsuario(context.Background(), a.UserID)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Complete(context.Background(), retorno(t, comecar(t, s, b))); !errors.Is(err, ErrIdentityInUse) {
		t.Fatalf("B com o DiscordID de A deu %v, queria ErrIdentityInUse", err)
	}
	queria := Status{Enabled: true, State: StateUnlinked, LastResult: LastResultFailed,
		InviteURL: "https://discord.gg/stillon"}
	if got := status(t, s, b); !reflect.DeepEqual(got, queria) {
		t.Errorf("Get de B:\n got   %+v\nqueria %+v", got, queria)
	}
	depois, _, err := s.store.linhaDoUsuario(context.Background(), a.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(depois, antes) {
		t.Errorf("a linha de A mudou:\nantes  %+v\ndepois %+v", antes, depois)
	}
}

func TestVinculoGravaAuditoriaNaMesmaTransacao(t *testing.T) {
	pool := testdb.New(t)
	s, _ := novoServico(t, pool, novaAPI(discordIDDeA))
	p := novoPrincipal(t, pool)
	if err := s.Complete(context.Background(), retorno(t, comecar(t, s, p))); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	var linkID, entityID uuid.UUID
	var ipHash []byte
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT l.id, a.entity_id, a.ip_hash FROM discord_links l
		   JOIN audit_log a ON a.user_id = l.user_id AND a.action = 'discord.linked'
		  WHERE l.user_id = $1`, p.UserID).Scan(&linkID, &entityID, &ipHash); err != nil {
		t.Fatalf("ler vínculo e auditoria: %v", err)
	}
	if entityID != linkID {
		t.Errorf("entity_id = %s, queria o id do vínculo %s", entityID, linkID)
	}
	if want := crypto.HashIP(chaveDeIP, ipDoPedido); ipHash == nil || !bytes.Equal(ipHash, want) {
		t.Errorf("ip_hash = %x, queria %x", ipHash, want)
	}
}

// Desligado, nada toca o banco nem a API (nil): Get diz unavailable mesmo
// com vínculo gravado, e os outros métodos dão ErrUnavailable.
func TestDesligadoNaoTocaBancoNemApi(t *testing.T) {
	pool := testdb.New(t)
	ligado, _ := novoServico(t, pool, novaAPI(discordIDDeA))
	a, b := novoPrincipal(t, pool), novoPrincipal(t, pool)
	if err := ligado.Complete(context.Background(), retorno(t, comecar(t, ligado, a))); err != nil {
		t.Fatalf("vínculo de A: %v", err)
	}
	cbB := retorno(t, comecar(t, ligado, b))

	desligado := NewService(pool, Options{}, nil, clock.NewFake(agora), chaveDeIP)
	ctx := context.Background()
	got, err := desligado.Get(ctx, a)
	if err != nil || !reflect.DeepEqual(got, Status{State: StateUnavailable}) {
		t.Errorf("Get desligado = %+v, %v; queria {State: unavailable}", got, err)
	}
	if _, err := desligado.Begin(ctx, b); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Begin desligado deu %v", err)
	}
	if err := desligado.Complete(ctx, cbB); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Complete desligado deu %v", err)
	}
	if _, err := desligado.Check(ctx, a); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Check desligado deu %v", err)
	}
	if _, err := desligado.Unlink(ctx, a); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Unlink desligado deu %v", err)
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts
		WHERE user_id = $1 AND consumed_at IS NULL AND result IS NULL`, b.UserID); n != 1 {
		t.Errorf("%d tentativas de B intactas, queria 1", n)
	}
}

// HasLink lê o banco mesmo desligado: a exclusão de conta pergunta antes de
// gastar a senha.
func TestHasLinkLeMesmoDesligado(t *testing.T) {
	pool := testdb.New(t)
	ligado, _ := novoServico(t, pool, novaAPI(discordIDDeA))
	a, b := novoPrincipal(t, pool), novoPrincipal(t, pool)
	if err := ligado.Complete(context.Background(), retorno(t, comecar(t, ligado, a))); err != nil {
		t.Fatalf("vínculo de A: %v", err)
	}
	desligado := NewService(pool, Options{}, nil, clock.NewFake(agora), chaveDeIP)
	for _, tc := range []struct {
		quem   uuid.UUID
		queria bool
	}{{a.UserID, true}, {b.UserID, false}} {
		if got, err := desligado.HasLink(context.Background(), tc.quem); err != nil || got != tc.queria {
			t.Errorf("HasLink(%s) = %v, %v; queria %v", tc.quem, got, err, tc.queria)
		}
	}
}
