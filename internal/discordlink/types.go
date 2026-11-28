// Package discordlink vincula a conta do StillOn a uma identidade do Discord
// e concilia o cargo de verificado no servidor. O cargo nunca autoriza nada
// no produto: só este pacote lê o estado dele.
package discordlink

import (
	"errors"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/auth"
)

// Principal é quem pede: a conta, a família de sessão que fez o pedido e os
// metadados da requisição.
type Principal struct {
	UserID, FamilyID uuid.UUID
	Meta             auth.Meta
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
)
