package prober

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/storage/db"
)

// enfileirar grava uma notificação por canal entregável do projeto do
// recurso do incidente (spec §8), e não por canal de quem criou o recurso.
// Os ids são UUIDv7 gerados aqui, como em toda a aplicação (spec §4.2); com
// no máximo tenancy.LimitesDe(true).CanaisPorProjeto canais, um INSERT por
// canal é barato. O UNIQUE (incident, channel, event, seq), com seq 0 na
// abertura e no fechamento, torna a repetição inofensiva.
func enfileirar(ctx context.Context, q *db.Queries, incidente uuid.UUID, evento string, em time.Time) error {
	canais, err := q.ListDeliverableChannelsForIncident(ctx, db.ListDeliverableChannelsForIncidentParams{
		IncidentID: incidente,
		Event:      evento,
	})
	if err != nil {
		return fmt.Errorf("listar canais do projeto do incidente: %w", err)
	}
	for _, canal := range canais {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id de notificação: %w", err)
		}
		if err := q.EnqueueNotification(ctx, db.EnqueueNotificationParams{
			ID: id, IncidentID: incidente, ChannelID: canal, Event: evento, Now: em,
		}); err != nil {
			return fmt.Errorf("enfileirar notificação: %w", err)
		}
	}
	return enfileirarAssinantes(ctx, q, incidente, evento, em)
}

func enfileirarAssinantes(ctx context.Context, q *db.Queries, incidente uuid.UUID, evento string, em time.Time) error {
	var evKind, subPrefix, subMid, bodyPrefix, bodySuffix string
	switch evento {
	case incident.EventOpened:
		evKind = "incident_opened"
		subPrefix, subMid = "[", "] Incidente aberto: "
		bodyPrefix = "Serviço: "
		bodySuffix = fmt.Sprintf("\nEstado: Incidente aberto em %s UTC", em.UTC().Format("02/01/2006 15:04"))
	case incident.EventResolved:
		evKind = "incident_resolved"
		subPrefix, subMid = "[", "] Incidente resolvido: "
		bodyPrefix = "Serviço: "
		bodySuffix = fmt.Sprintf("\nEstado: Incidente resolvido em %s UTC", em.UTC().Format("02/01/2006 15:04"))
	default:
		return nil
	}
	if err := q.EnqueueSubscriberIncidentDeliveries(ctx, db.EnqueueSubscriberIncidentDeliveriesParams{
		EventKind:     evKind,
		SubjectPrefix: subPrefix,
		SubjectMid:    subMid,
		BodyPrefix:    bodyPrefix,
		BodySuffix:    bodySuffix,
		Now:           em,
		IncidentID:    incidente,
	}); err != nil {
		return fmt.Errorf("enfileirar avisos de assinantes: %w", err)
	}
	return nil
}

// enfileirador grava os avisos de um evento do incidente. Em produção é
// sempre enfileirar; o Scheduler o guarda num campo não exportado para que o
// teste da guarda do banco (TestGuardaNaoDesfazOCheckNemOIncidente) grave num
// canal que o fan-out nunca escolheria.
type enfileirador func(ctx context.Context, q *db.Queries, incidente uuid.UUID, evento string, em time.Time) error

// avisarAbertura marca a abertura do incidente como avisada e enfileira o
// aviso com enf. É a mesma regra para o incidente de um alvo (avaliar) e
// para o de um heartbeat. A idempotência é do banco (spec §8): o UPDATE só
// afeta a linha de quem chega primeiro, e quem vê 0 linhas não enfileira. Roda na
// transação de quem chama, e um erro aqui desfaz tudo o que ela gravou.
func avisarAbertura(ctx context.Context, q *db.Queries, enf enfileirador, incidente uuid.UUID, em time.Time) error {
	n, err := q.MarkOpenNotified(ctx, db.MarkOpenNotifiedParams{ID: incidente, Now: em})
	if err != nil {
		return fmt.Errorf("marcar abertura notificada: %w", err)
	}
	if n == 1 {
		return enf(ctx, q, incidente, incident.EventOpened, em)
	}
	return nil
}

// avisarFechamento é o par de avisarAbertura para o fechamento.
func avisarFechamento(ctx context.Context, q *db.Queries, enf enfileirador, incidente uuid.UUID, em time.Time) error {
	n, err := q.MarkCloseNotified(ctx, db.MarkCloseNotifiedParams{ID: incidente, Now: em})
	if err != nil {
		return fmt.Errorf("marcar fechamento notificado: %w", err)
	}
	if n == 1 {
		return enf(ctx, q, incidente, incident.EventResolved, em)
	}
	return nil
}
