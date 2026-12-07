package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/observability"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

// SubscriberMailer envia avisos de status page com List-Unsubscribe. *Resend satisfaz.
type SubscriberMailer interface {
	SendStatusPageUpdate(ctx context.Context, to crypto.Secret, subject, body, unsubURL, idempotencyKey string) error
}

// SubscriberDispatcher consome a outbox status_page_subscriber_deliveries no
// papel do sondador, com lease, backoff exponencial e Idempotency-Key.
type SubscriberDispatcher struct {
	pool              *pgxpool.Pool
	box               *crypto.Box
	clk               clock.Clock
	mailer            SubscriberMailer
	baseURL           string
	sendTimeout       time.Duration
	claimTimeout      time.Duration
	shutdownSendGrace time.Duration
	ritmo             ritmo
	sortear           func() float64
}

func NewSubscriberDispatcher(pool *pgxpool.Pool, box *crypto.Box, clk clock.Clock, mailer SubscriberMailer, publicBaseURL string) *SubscriberDispatcher {
	return &SubscriberDispatcher{
		pool:              pool,
		box:               box,
		clk:               clk,
		mailer:            mailer,
		baseURL:           strings.TrimSuffix(publicBaseURL, "/"),
		sendTimeout:       sendTimeout,
		claimTimeout:      claimTimeout,
		shutdownSendGrace: shutdownSendGrace,
		ritmo:             ritmoReal,
		sortear:           rand.Float64,
	}
}

// Run despacha lotes periódicos de avisos a assinantes até ctx encerrar.
func (d *SubscriberDispatcher) Run(ctx context.Context) error {
	tiques, parar := d.ritmo(dispatchEvery)
	defer parar()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tiques:
			if _, err := d.Dispatch(ctx); err != nil && ctx.Err() == nil {
				slog.Error("despachar avisos de assinantes", "erro", err)
			}
		}
	}
}

// Dispatch reivindica um lote da outbox de assinantes e envia em paralelo.
func (d *SubscriberDispatcher) Dispatch(ctx context.Context) (int, error) {
	lote, err := d.reivindicar(ctx)
	if err != nil {
		return 0, err
	}
	if len(lote) == 0 {
		return 0, nil
	}

	envios, fimEnvios := sobrevida(ctx, d.shutdownSendGrace)
	defer fimEnvios()
	gravacoes, fimGravacoes := sobrevida(ctx, d.shutdownSendGrace+persistTimeout)
	defer fimGravacoes()
	p := prazos{parada: ctx, envios: envios, gravacoes: gravacoes}

	var wg sync.WaitGroup
	for _, row := range lote {
		wg.Add(1)
		go func(r db.ClaimDueSubscriberDeliveriesRow) {
			defer wg.Done()
			defer func() {
				if rec := recover(); rec != nil {
					slog.Error("panic no envio de aviso a assinante", "delivery_id", r.ID,
						"panic", observability.DescreverPanic(rec), "stack", string(debug.Stack()))
				}
			}()
			d.entregar(p, r)
		}(row)
	}
	wg.Wait()
	return len(lote), nil
}

func (d *SubscriberDispatcher) reivindicar(ctx context.Context) ([]db.ClaimDueSubscriberDeliveriesRow, error) {
	ctx, cancel := context.WithTimeout(ctx, d.claimTimeout)
	defer cancel()
	now := d.clk.Now()
	var lote []db.ClaimDueSubscriberDeliveriesRow
	err := storage.InProberTx(ctx, d.pool, func(q *db.Queries) error {
		var err error
		lote, err = q.ClaimDueSubscriberDeliveries(ctx, db.ClaimDueSubscriberDeliveriesParams{
			Now:        now,
			MaxRows:    maxConcurrentSends,
			LeaseUntil: now.Add(lease),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("reivindicar entregas de assinantes: %w", err)
	}
	return lote, nil
}

func (d *SubscriberDispatcher) entregar(p prazos, row db.ClaimDueSubscriberDeliveriesRow) {
	var f desfecho
	if p.parada.Err() != nil {
		f = interrompida(d.clk.Now())
	} else {
		f = d.tentar(p.envios, row)
	}
	if err := d.persistir(p.gravacoes, row, f); err != nil {
		slog.Error("gravar desfecho de assinante", "delivery_id", row.ID, "erro", err)
	}
}

func (d *SubscriberDispatcher) tentar(envios context.Context, row db.ClaimDueSubscriberDeliveriesRow) desfecho {
	if row.Attempts > MaxAttempts {
		return desfecho{status: statusFailed, reason: ReasonUnknown}
	}
	if d.mailer == nil || d.box == nil {
		return desfecho{status: statusCancelled}
	}
	email, err := d.box.Open(row.EmailEnc, crypto.AAD("status_page_subscribers", "email_enc", row.SubscriberID))
	if err != nil {
		return desfecho{status: statusFailed, reason: ReasonInvalidChannel}
	}
	unsubToken, err := d.box.Open(row.UnsubTokenEnc, crypto.AAD("status_page_subscribers", "unsub_token_enc", row.SubscriberID))
	if err != nil {
		return desfecho{status: statusFailed, reason: ReasonInvalidChannel}
	}
	unsubURL := d.baseURL + "/p/" + row.Slug + "/unsubscribe/" + string(unsubToken.Reveal())
	ctx, cancel := context.WithTimeout(envios, d.sendTimeout)
	defer cancel()
	err = d.mailer.SendStatusPageUpdate(ctx, email, row.Subject, row.Body, unsubURL, "sp-delivery/"+row.ID.String())
	if err == nil {
		return desfecho{status: statusSent}
	}
	if errors.Is(context.Cause(envios), errEncerramento) {
		return interrompida(d.clk.Now())
	}
	var se *SendError
	if !errors.As(err, &se) {
		se = &SendError{Reason: ReasonUnknown}
	}
	if se.Permanent || row.Attempts >= MaxAttempts {
		return desfecho{status: statusFailed, reason: se.Reason}
	}
	espera := d.espalhar(backoff(row.Attempts))
	devolver := false
	if se.Reason == ReasonRateLimited && d.clk.Now().Sub(row.CreatedAt) < rateLimitGrace {
		devolver = true
		if se.RetryAfter > espera {
			espera = se.RetryAfter
		}
	} else if se.RetryAfter > espera {
		espera = se.RetryAfter
	}
	return desfecho{
		status:      statusPending,
		reason:      se.Reason,
		proxima:     d.clk.Now().Add(espera),
		devolver:    devolver,
		transitoria: true,
	}
}

func (d *SubscriberDispatcher) espalhar(b time.Duration) time.Duration {
	fator := 1 + jitter*(2*d.sortear()-1)
	return time.Duration(float64(b) * fator)
}

func (d *SubscriberDispatcher) persistir(ctx context.Context, row db.ClaimDueSubscriberDeliveriesRow, f desfecho) error {
	ctx, cancel := context.WithTimeout(ctx, persistTimeout)
	defer cancel()
	return storage.InProberTx(ctx, d.pool, func(q *db.Queries) error {
		var err error
		var rows int64
		switch f.status {
		case statusSent:
			rows, err = q.MarkSubscriberDeliverySent(ctx, db.MarkSubscriberDeliverySentParams{
				ID: row.ID, LeaseToken: row.LeaseToken, Now: d.clk.Now(),
			})
		case statusPending:
			var msg *string
			if f.reason != "" {
				s := string(f.reason)
				msg = &s
			}
			rows, err = q.RetrySubscriberDelivery(ctx, db.RetrySubscriberDeliveryParams{
				ID: row.ID, LeaseToken: row.LeaseToken,
				NextAttemptAt: f.proxima, LastError: msg, Refund: f.devolver,
			})
		case statusFailed, statusCancelled:
			var msg *string
			if f.reason != "" {
				s := string(f.reason)
				msg = &s
			}
			rows, err = q.CloseSubscriberDelivery(ctx, db.CloseSubscriberDeliveryParams{
				ID: row.ID, LeaseToken: row.LeaseToken,
				Status: string(f.status), LastError: msg,
			})
		default:
			return fmt.Errorf("desfecho inválido: %q", f.status)
		}
		if err != nil {
			return err
		}
		if rows == 0 {
			return errLeasePerdido
		}
		return nil
	})
}
