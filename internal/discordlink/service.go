package discordlink

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
)

const (
	// validadeDaTentativa é o prazo entre o início e o callback.
	validadeDaTentativa = 5 * time.Minute
	// autorizacaoDiscord é fixa: o painel só navega para este endereço.
	autorizacaoDiscord = "https://discord.com/oauth2/authorize"
	// bytesAleatorios dá 43 caracteres em base64url sem padding.
	bytesAleatorios = 32
	tamanhoDoValor  = 43
)

// LinkService vincula uma identidade do Discord à sessão autenticada. Com
// Options.Enabled falso, nenhum método além de HasLink toca o banco ou a API.
type LinkService struct {
	store store
	opts  Options
	api   API
	clk   clock.Clock
	ipKey []byte
}

// NewService entra em panic com ipKey curta, como auth.NewManager: o panic de
// crypto.HashIP só estouraria no primeiro callback em produção.
func NewService(pool *pgxpool.Pool, opts Options, api API, clk clock.Clock, ipKey []byte) *LinkService {
	if len(ipKey) < crypto.KeySize {
		panic("discordlink: NewService exige ipKey de ao menos 32 bytes")
	}
	return &LinkService{store: store{pool: pool}, opts: opts, api: api, clk: clk, ipKey: ipKey}
}

// Get é o estado do vínculo da conta e o desfecho da tentativa mais recente.
func (s *LinkService) Get(ctx context.Context, p Principal) (Status, error) {
	if !s.opts.Enabled {
		return Status{State: StateUnavailable}, nil
	}
	l, ok, err := s.store.linhaDoUsuario(ctx, p.UserID)
	if err != nil {
		return Status{}, err
	}
	res, err := s.store.ultimoResultado(ctx, p.UserID, s.clk.Now())
	if err != nil {
		return Status{}, err
	}
	st := Status{Enabled: true, State: StateUnlinked, LastResult: res, InviteURL: s.opts.InviteURL.String()}
	if ok {
		st.State = estadoDaLinha(l)
		st.DisplayName = l.DisplayName
		st.ConfirmedAt = l.ConfirmedAt
		st.RetryAt = retryAtDaLinha(l)
	}
	return st, nil
}

// estadoDaLinha: pausada, depois remoção pendente, depois o observado
// (unknown é role_pending, present é confirmed).
func estadoDaLinha(l linha) State {
	switch {
	case l.PausedAt != nil:
		return StatePaused
	case l.Desired != desejadoPresente:
		return StateRemovalPending
	}
	switch l.Observed {
	case observadoAguardandoMembro:
		return StateAwaitingMember
	case observadoAguardandoTriagem:
		return StateAwaitingScreening
	case observadoPresente:
		return StateConfirmed
	default:
		return StateRolePending
	}
}

// Begin abre a tentativa da família de p e monta a URL de autorização com
// PKCE S256. O banco guarda só os hashes do state e do verifier; o verifier
// volta para o cookie de ponte.
func (s *LinkService) Begin(ctx context.Context, p Principal) (Start, error) {
	if !s.opts.Enabled {
		return Start{}, ErrUnavailable
	}
	state, err := valorAleatorio()
	if err != nil {
		return Start{}, err
	}
	verifier, err := valorAleatorio()
	if err != nil {
		return Start{}, err
	}
	now := s.clk.Now()
	expira := now.Add(validadeDaTentativa)
	if err := s.store.criarTentativa(ctx, p, sha256De(state), sha256De(verifier), expira, now); err != nil {
		return Start{}, err
	}
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {s.opts.ClientID},
		"scope":                 {"identify"},
		"redirect_uri":          {s.opts.RedirectURL},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sha256De(verifier))},
		"code_challenge_method": {"S256"},
	}
	return Start{AuthorizationURL: autorizacaoDiscord + "?" + q.Encode(), Verifier: verifier, ExpiresAt: expira}, nil
}

// Complete trata o callback. Erro do provedor consome a tentativa como
// cancelled, sem troca, e devolve nil. Senão reserva a tentativa numa
// transação curta, já fechada quando a troca do code começa: nenhuma conexão
// fica presa durante o HTTP. Uma falha depois da reserva deixa a tentativa
// consumida (failed) e exige nova autorização, sem repetir a troca.
func (s *LinkService) Complete(ctx context.Context, c Callback) error {
	if !s.opts.Enabled {
		return ErrUnavailable
	}
	if len(c.State) != tamanhoDoValor || len(c.Verifier) != tamanhoDoValor {
		return ErrInvalidAttempt
	}
	stateHash, browserHash := sha256De(c.State), sha256De(c.Verifier)
	if c.ProviderError != "" {
		return s.store.cancelarTentativa(ctx, stateHash, browserHash, s.clk.Now())
	}
	if c.Code == "" {
		return ErrInvalidAttempt
	}
	t, err := s.store.reservarTentativa(ctx, stateHash, browserHash, s.clk.Now())
	if err != nil {
		return err
	}
	id, err := s.api.IdentityFromCode(ctx, c.Code, c.Verifier, s.opts.RedirectURL)
	if err != nil {
		return fmt.Errorf("trocar o code do Discord: %w", err)
	}
	return s.store.gravarVinculo(ctx, t, id.ID, id.DisplayName, s.opts.GuildID, s.opts.RoleID,
		crypto.HashIP(s.ipKey, c.Meta.IP), s.clk.Now())
}

// Check é Verificar participação: agenda a reconferência quando o vínculo
// não tem trabalho ativo, ou retoma o pausado depois de 15 min da pausa e do
// prazo guardado; ao agendar, o cargo volta a "a conferir" (role_pending),
// para a resposta não anunciar o cargo antes da leitura. Trabalho ativo não
// muda, e sem vínculo nada acontece. A leitura do membro é do worker; Check
// devolve o estado atual.
func (s *LinkService) Check(ctx context.Context, p Principal) (Status, error) {
	if !s.opts.Enabled {
		return Status{}, ErrUnavailable
	}
	if err := s.store.verificar(ctx, p, s.clk.Now()); err != nil {
		return Status{}, err
	}
	return s.Get(ctx, p)
}

// Unlink pede a remoção do vínculo e do cargo: desired=absent, tentativas
// abertas canceladas e auditoria, numa transação. O worker retira o cargo e
// apaga a linha. Repetir, ou não ter vínculo, é sucesso sem efeito.
func (s *LinkService) Unlink(ctx context.Context, p Principal) (Status, error) {
	if !s.opts.Enabled {
		return Status{}, ErrUnavailable
	}
	if err := s.store.desvincular(ctx, p, crypto.HashIP(s.ipKey, p.Meta.IP), s.clk.Now()); err != nil {
		return Status{}, err
	}
	return s.Get(ctx, p)
}

// HasLink diz se a conta tem vínculo em qualquer estado. Lê o banco mesmo com
// a função desligada: a exclusão de conta depende dele.
func (s *LinkService) HasLink(ctx context.Context, userID uuid.UUID) (bool, error) {
	_, ok, err := s.store.linhaDoUsuario(ctx, userID)
	return ok, err
}

// valorAleatorio é um state ou verifier: 32 bytes de crypto/rand em base64url
// sem padding (43 caracteres).
func valorAleatorio() (string, error) {
	b := make([]byte, bytesAleatorios)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("gerar valor aleatório: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256De(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}
