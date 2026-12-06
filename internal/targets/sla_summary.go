package targets

import (
	"context"
	"fmt"
	"time"

	"github.com/BipoXDXD/stillon/internal/rollupcut"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// ProjectSLASummary reúne os indicadores agregados de SLA dos alvos ativos
// do projeto e os incidentes abertos (GET /projects/{projectID}/sla-summary).
type ProjectSLASummary struct {
	TargetsTotal  int32
	TargetsUp     int32
	OpenIncidents int32
	Uptime24h     *float64
	Uptime7d      *float64
	Uptime30d     *float64
	P50_24hMS     *int32
	P95_24hMS     *int32
}

const (
	slaWindow7d  = 7 * 24 * time.Hour
	slaWindow30d = 30 * 24 * time.Hour
)

type slaJanelas struct {
	agora    time.Time
	since24h time.Time
	since7d  time.Time
	since30d time.Time
	janela   rollupcut.Janela
}

func calcularJanelasSLA(agora time.Time) (slaJanelas, error) {
	utc := agora.UTC()
	h := utc.Truncate(time.Hour)
	since24h := h.Add(-SparkHours * time.Hour)
	since7d := h.Add(-slaWindow7d)
	since30d := h.Add(-slaWindow30d)
	janela, err := rollupcut.NovaJanela(since30d, h.Add(time.Hour), utc)
	if err != nil {
		return slaJanelas{}, fmt.Errorf("janela do resumo de SLA: %w", err)
	}
	return slaJanelas{
		agora:    utc,
		since24h: since24h,
		since7d:  since7d,
		since30d: since30d,
		janela:   janela,
	}, nil
}

// SLASummary calcula o resumo de SLA do projeto corrente sob InProjectTx
// (PermRead), combinando rollups horários e checks brutos via rollupcut.
func (s *Service) SLASummary(ctx context.Context, sc tenancy.ProjectScope) (ProjectSLASummary, error) {
	j, err := calcularJanelasSLA(s.clk.Now())
	if err != nil {
		return ProjectSLASummary{}, err
	}

	var out ProjectSLASummary
	err = storage.InProjectTx(ctx, s.pool, sc.UserID, sc.ProjectID, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		marca, err := q.LatestProjectRollupBucket(ctx, db.LatestProjectRollupBucketParams{
			Before:    j.janela.Hora(),
			ProjectID: atual.ProjectID,
		})
		if err != nil {
			return fmt.Errorf("marca d'água dos rollups do SLA: %w", err)
		}
		row, err := q.ProjectSLASummary(ctx, db.ProjectSLASummaryParams{
			ProjectID: atual.ProjectID,
			NowAt:     j.agora,
			Since30d:  j.since30d,
			Cut:       j.janela.Corte(marca),
			Until:     j.janela.Ate(),
			Since24h:  j.since24h,
			Since7d:   j.since7d,
		})
		if err != nil {
			return fmt.Errorf("consultar resumo de SLA: %w", err)
		}
		out = ProjectSLASummary{
			TargetsTotal:  row.TargetsTotal,
			TargetsUp:     row.TargetsUp,
			OpenIncidents: row.OpenIncidents,
			Uptime24h:     row.Uptime24h,
			Uptime7d:      row.Uptime7d,
			Uptime30d:     row.Uptime30d,
			P50_24hMS:     row.P5024hMS,
			P95_24hMS:     row.P9524hMS,
		}
		return nil
	})
	return out, err
}
