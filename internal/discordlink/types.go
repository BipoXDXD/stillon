// Package discordlink vincula a conta do StillOn a uma identidade do Discord
// e concilia o cargo de verificado no servidor. O cargo nunca autoriza nada
// no produto: só este pacote lê o estado dele.
package discordlink

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/discordapi"
)

// API é o que o serviço e o worker usam do Discord. O cliente real é o
// discordapi.HTTPClient; os testes usam um falso.
type API interface {
	IdentityFromCode(ctx context.Context, code, verifier, redirectURL string) (discordapi.Identity, error)
	Member(ctx context.Context, guildID, userID string) (discordapi.Member, error)
	AddRole(ctx context.Context, guildID, userID, roleID string) error
	RemoveRole(ctx context.Context, guildID, userID, roleID string) error
}

var _ API = (*discordapi.HTTPClient)(nil)

// Principal é quem pede: a conta, a família de sessão que fez o pedido e os
// metadados da requisição.
type Principal struct {
	UserID, FamilyID uuid.UUID
	Meta             auth.Meta
}

// State é o estado do vínculo que o painel mostra.
type State string

const (
	StateUnavailable       State = "unavailable"
	StateUnlinked          State = "unlinked"
	StateAwaitingMember    State = "awaiting_member"
	StateAwaitingScreening State = "awaiting_screening"
	StateRolePending       State = "role_pending"
	StateConfirmed         State = "confirmed"
	StateRemovalPending    State = "removal_pending"
	StatePaused            State = "paused"
)

// Status é a leitura do vínculo da conta para o painel.
type Status struct {
	Enabled              bool
	State                State
	DisplayName          string
	LastResult           LastResult
	ConfirmedAt, RetryAt *time.Time
	InviteURL            string
}

// Start é o começo do OAuth: a URL de autorização do Discord e o verifier,
// que só sai no cookie de ponte.
type Start struct {
	AuthorizationURL, Verifier string
	ExpiresAt                  time.Time
}

// Callback é o retorno do Discord: state e code (ou o erro do provedor) da
// query, e o verifier do cookie de ponte.
type Callback struct {
	State, Verifier, Code, ProviderError string
	Meta                                 auth.Meta
}

// Options é a configuração do serviço. Enabled falso desliga tudo, sem tocar
// no banco nem no Discord.
type Options struct {
	Enabled                                bool
	ClientID, GuildID, RoleID, RedirectURL string
	InviteURL                              InviteURL
}

// LastResult é o desfecho da tentativa de OAuth mais recente da pessoa.
type LastResult string

const (
	LastResultNone      LastResult = ""
	LastResultCancelled LastResult = "cancelled"
	LastResultExpired   LastResult = "expired"
	LastResultFailed    LastResult = "failed"
	LastResultLinked    LastResult = "linked"
)

var (
	// ErrSessionGone: a família de sessão que começou a vinculação não está
	// mais viva (logout, revogação, troca de senha ou suspensão).
	ErrSessionGone = errors.New("discordlink: sessão encerrada")
	// ErrInvalidAttempt: a prova do callback não acha tentativa aberta (state
	// ou navegador errado, já consumida ou vencida).
	ErrInvalidAttempt = errors.New("discordlink: tentativa inválida")
	// ErrIdentityInUse: o DiscordID já está vinculado a outra conta, ou a
	// conta já tem vínculo. Não diz qual dos dois, nem de quem.
	ErrIdentityInUse = errors.New("discordlink: identidade em uso")
	// ErrAlreadyLinked: a conta já tem vínculo, em qualquer estado.
	ErrAlreadyLinked = errors.New("discordlink: conta já vinculada")
	// ErrUnavailable: a vinculação está desligada na configuração.
	ErrUnavailable = errors.New("discordlink: vinculação desligada")
)

// Pending diz se há trabalho do worker agendado: o cargo a conferir ou a
// remoção a concluir. A API responde 202 nesses casos.
func (s Status) Pending() bool {
	return s.State == StateRolePending || s.State == StateRemovalPending
}
