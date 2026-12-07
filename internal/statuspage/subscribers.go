package statuspage

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

const (
	// ConfirmTTL é a validade do link de confirmação da assinatura (24h).
	ConfirmTTL                = 24 * time.Hour
	subscriberTokenBytes      = 32
	defaultDailyConfirmEmails = 30
	subscribeSendTimeout      = 10 * time.Second
)

var (
	ErrEmailUnavailable       = errors.New("envio de e-mail indisponível")
	ErrInvalidEmail           = errors.New("endereço de e-mail inválido")
	ErrDailySubscribeLimit    = errors.New("limite diário de assinaturas atingido")
	ErrSubscriberLimitReached = errors.New("limite de assinantes da página atingido")
	ErrInvalidSubscriberToken = errors.New("link de assinatura inválido ou expirado")
)

// SubscriptionMailer envia o link de confirmação double opt-in ao assinante.
type SubscriptionMailer interface {
	SendStatusPageConfirmation(ctx context.Context, to crypto.Secret, pageTitle, confirmLink string) error
}

// ConfirmState representa o estado do token consultado via GET /p/{slug}/confirm/{token}.
type ConfirmState int

const (
	ConfirmInvalid ConfirmState = iota
	ConfirmPending
	ConfirmDone
)

// Subscribe solicita a assinatura de atualizações da status page publicada.
// A resposta externa deve ser sempre neutra quando não houver erro 400/404/429/503,
// evitando enumeração de e-mails já inscritos.
func (s *Service) Subscribe(ctx context.Context, slug, rawEmail string) error {
	if !slugRE.MatchString(slug) {
		return ErrNotFound
	}
	email, ok := notify.NormalizeEmail(rawEmail)
	if !ok {
		return ErrInvalidEmail
	}
	if s.mailer == nil || s.box == nil || len(s.emailHashKey) < crypto.KeySize {
		return ErrEmailUnavailable
	}

	now := s.clk.Now()
	emailHash := crypto.HashIP(s.emailHashKey, email)
	var envio struct {
		necessario  bool
		pageID      uuid.UUID
		confirmHash []byte
		titulo      string
		confirmLink string
	}

	err := storage.InPublicSubscribeTx(ctx, s.pool, slug, func(q *db.Queries) error {
		target, err := q.GetPublicSubscriptionTarget(ctx, slug)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !target.AllowSubscriptions) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("buscar página para assinatura: %w", err)
		}

		// Reserva o teto diário antes de olhar se o e-mail já está confirmado,
		// impedindo que o teto sirva de oráculo para enumerar inscritos.
		if _, err := q.ReserveSubscriberDailyEmail(ctx, db.ReserveSubscriberDailyEmailParams{
			StatusPageID: target.ID,
			Day:          now.UTC(),
			Teto:         min(s.dailyConfirmLimit, int32(100000)),
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDailySubscribeLimit
			}
			return fmt.Errorf("reservar teto diário de assinaturas: %w", err)
		}

		sub, err := q.GetSubscriberByEmailHash(ctx, db.GetSubscriberByEmailHashParams{
			StatusPageID: target.ID,
			EmailHash:    emailHash,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("consultar assinante: %w", err)
		}
		if err == nil && sub.ConfirmedAt != nil {
			// Já confirmado: não reenvia nem revela que já está inscrito.
			return nil
		}

		var subID uuid.UUID
		if err == nil {
			subID = sub.ID
		} else {
			subID, err = uuid.NewV7()
			if err != nil {
				return fmt.Errorf("gerar id de assinante: %w", err)
			}
		}

		confirmToken, confirmHash, err := newSubscriberToken()
		if err != nil {
			return err
		}
		unsubToken, unsubHash, err := newSubscriberToken()
		if err != nil {
			return err
		}
		emailEnc, err := s.box.Seal([]byte(email), crypto.AAD("status_page_subscribers", "email_enc", subID))
		if err != nil {
			return fmt.Errorf("cifrar e-mail do assinante: %w", err)
		}
		unsubEnc, err := s.box.Seal([]byte(unsubToken), crypto.AAD("status_page_subscribers", "unsub_token_enc", subID))
		if err != nil {
			return fmt.Errorf("cifrar token de descadastro: %w", err)
		}
		expiresAt := now.Add(ConfirmTTL)
		if err := q.UpsertPendingSubscriber(ctx, db.UpsertPendingSubscriberParams{
			ID:               subID,
			StatusPageID:     target.ID,
			EmailEnc:         emailEnc,
			EmailHash:        emailHash,
			ConfirmTokenHash: confirmHash,
			ConfirmExpiresAt: expiresAt,
			UnsubTokenHash:   unsubHash,
			UnsubTokenEnc:    unsubEnc,
			CreatedAt:        now,
		}); err != nil {
			return fmt.Errorf("gravar assinatura pendente: %w", err)
		}

		envio.necessario = true
		envio.pageID = target.ID
		envio.confirmHash = confirmHash
		envio.titulo = target.Title
		envio.confirmLink = strings.TrimSuffix(s.baseURL, "/") + "/p/" + slug + "/confirm/" + confirmToken
		return nil
	})
	if err != nil {
		return err
	}
	if !envio.necessario {
		return nil
	}

	sendCtx, cancel := context.WithTimeout(ctx, subscribeSendTimeout)
	defer cancel()
	if err := s.mailer.SendStatusPageConfirmation(sendCtx, crypto.Secret(email), envio.titulo, envio.confirmLink); err != nil {
		slog.Warn("e-mail de confirmação de status page falhou", "slug", slug, "motivo", motivoEnvio(err))
		// Compensa a reserva diária e o token pendente sem devolver 503,
		// mantendo a resposta neutra contra oráculo de e-mails já confirmados.
		compCtx, compCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer compCancel()
		if compErr := storage.InPublicSubscribeTx(compCtx, s.pool, slug, func(q *db.Queries) error {
			if err := q.ReleaseSubscriberDailyEmail(compCtx, db.ReleaseSubscriberDailyEmailParams{
				StatusPageID: envio.pageID,
				Day:          now.UTC(),
			}); err != nil {
				return err
			}
			return q.DeleteUnconfirmedSubscriberByConfirmHash(compCtx, db.DeleteUnconfirmedSubscriberByConfirmHashParams{
				StatusPageID: envio.pageID,
				TokenHash:    envio.confirmHash,
			})
		}); compErr != nil {
			slog.Warn("compensar reserva de assinatura após falha de envio", "slug", slug, "erro", compErr)
		}
	}
	return nil
}

func motivoEnvio(err error) notify.Reason {
	var se *notify.SendError
	if errors.As(err, &se) {
		return se.Reason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return notify.ReasonTimeout
	}
	return notify.ReasonUnknown
}

// CheckConfirmToken consulta o estado do token de confirmação sem jamais
// confirmar (GET seguro contra prefetchers de e-mail).
func (s *Service) CheckConfirmToken(ctx context.Context, slug, token string) (ConfirmState, string, error) {
	if !slugRE.MatchString(slug) {
		return ConfirmInvalid, "", nil
	}
	hash, ok := parseSubscriberTokenHash(token)
	if !ok {
		return ConfirmInvalid, "", nil
	}
	var estado ConfirmState
	var titulo string
	err := storage.InSubscriberTokenTx(ctx, s.pool, slug, hash, func(q *db.Queries) error {
		row, err := q.FindSubscriberByConfirmHash(ctx, db.FindSubscriberByConfirmHashParams{
			TokenHash: hash,
			Slug:      slug,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			estado = ConfirmInvalid
		case err != nil:
			return fmt.Errorf("consultar confirmação de assinante: %w", err)
		case !row.AllowSubscriptions:
			estado = ConfirmInvalid
		case row.ConfirmedAt != nil:
			estado = ConfirmDone
			titulo = row.PageTitle
		case row.ConfirmExpiresAt == nil || !s.clk.Now().Before(*row.ConfirmExpiresAt):
			estado = ConfirmInvalid
		default:
			estado = ConfirmPending
			titulo = row.PageTitle
		}
		return nil
	})
	return estado, titulo, err
}

// ConfirmSubscription efetiva a confirmação via POST respeitando validade e cota.
func (s *Service) ConfirmSubscription(ctx context.Context, slug, token string) (string, error) {
	if !slugRE.MatchString(slug) {
		return "", ErrInvalidSubscriberToken
	}
	hash, ok := parseSubscriberTokenHash(token)
	if !ok {
		return "", ErrInvalidSubscriberToken
	}
	var titulo string
	err := storage.InSubscriberConfirmTx(ctx, s.pool, slug, hash, func(q *db.Queries, contarAtivos func(uuid.UUID) (int64, error)) error {
		row, err := q.FindSubscriberByConfirmHash(ctx, db.FindSubscriberByConfirmHashParams{
			TokenHash: hash,
			Slug:      slug,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidSubscriberToken
		}
		if err != nil {
			return fmt.Errorf("buscar assinante para confirmar: %w", err)
		}
		if !row.AllowSubscriptions {
			return ErrInvalidSubscriberToken
		}
		titulo = row.PageTitle
		if row.ConfirmedAt != nil {
			return nil
		}
		if row.ConfirmExpiresAt == nil || !s.clk.Now().Before(*row.ConfirmExpiresAt) {
			return ErrInvalidSubscriberToken
		}

		ativos, err := contarAtivos(row.StatusPageID)
		if err != nil {
			return fmt.Errorf("contar assinantes ativos: %w", err)
		}
		if ativos >= tenancy.LimitesDe(row.IsOperator).AssinantesPorStatusPage {
			return ErrSubscriberLimitReached
		}

		n, err := q.ConfirmSubscriberByHash(ctx, db.ConfirmSubscriberByHashParams{
			Now:       s.clk.Now(),
			TokenHash: hash,
		})
		if err != nil {
			return fmt.Errorf("confirmar assinante: %w", err)
		}
		if n == 0 {
			return ErrInvalidSubscriberToken
		}
		return nil
	})
	return titulo, err
}

// Unsubscribe remove a assinatura correspondente ao token (1 clique ou formulário).
func (s *Service) Unsubscribe(ctx context.Context, slug, token string) error {
	if !slugRE.MatchString(slug) {
		return ErrInvalidSubscriberToken
	}
	hash, ok := parseSubscriberTokenHash(token)
	if !ok {
		return ErrInvalidSubscriberToken
	}
	return storage.InSubscriberTokenTx(ctx, s.pool, slug, hash, func(q *db.Queries) error {
		n, err := q.DeleteSubscriberByUnsubHash(ctx, db.DeleteSubscriberByUnsubHashParams{
			Slug:      slug,
			TokenHash: hash,
		})
		if err != nil {
			return fmt.Errorf("remover assinatura: %w", err)
		}
		if n == 0 {
			return ErrInvalidSubscriberToken
		}
		return nil
	})
}

func newSubscriberToken() (string, []byte, error) {
	b := make([]byte, subscriberTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("gerar token de assinante: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, crypto.HashToken(token), nil
}

func parseSubscriberTokenHash(token string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != subscriberTokenBytes {
		return nil, false
	}
	return crypto.HashToken(token), true
}
