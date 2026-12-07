package targets

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/rollupcut"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/targetstate"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// SparkHours é a janela do spark: as 24 horas cheias anteriores à hora
// corrente.
const SparkHours = 24

// Summary é um alvo como o dashboard o mostra (GET /targets/summary).
type Summary struct {
	ID      uuid.UUID
	Kind    TargetKind
	Name    string
	Enabled bool
	State   targetstate.State
	// LastCheckedAt e LastLatencyMS são nil sem check nenhum; LastLatencyMS é
	// nil também quando o último check foi down: a latência
	// de um down é o tempo até o timeout, não a do serviço.
	LastCheckedAt *time.Time
	LastLatencyMS *int32
	// Uptime24h é ok/total sobre as horas do spark MAIS a hora corrente:
	// uma queda em curso aparece nele. nil sem check nenhum na janela.
	Uptime24h      *float64
	OpenIncidentID *uuid.UUID
	Tags           []string
	Spark          []SparkHour
}

// SparkHour é uma hora cheia (UTC) do spark. Hora sem check não aparece. P50
// é nil numa hora sem sucesso.
type SparkHour struct {
	Bucket    time.Time
	Total, OK int32
	P50       *int32
}

type contagem struct{ total, ok int64 }

// Summary monta o dashboard numa chamada só, em cinco
// consultas na mesma transação do projeto (PermRead):
//
//  1. os alvos, com o último check e o incidente aberto;
//  2. a marca d'água dos rollups do projeto, que dá o corte;
//  3. os rollups horários de [H−24h, corte);
//  4. os checks brutos de [corte, H), agregados por hora com a fórmula dos
//     rollups, e os da hora corrente [H, H+1h), só contados;
//  5. as tags do projeto.
//
// O filtro corre aqui, e não no SQL, porque o estado é calculado aqui
// (targetstate); o teto de alvos limita o trabalho.
//
// Ler só os rollups deixaria a última hora fechada de fora por até 15 min e o
// uptime cego à queda em curso; ler só os brutos custa ~390 ms com 100 alvos
// (medido na spec). O corte é um valor fixo lido antes das consultas 3 e 4:
// uma consolidação que comite entre elas não conta hora nenhuma duas vezes.
// A regra do corte mora em rollupcut, a mesma da página pública.
func (s *Service) Summary(ctx context.Context, scope tenancy.ProjectScope, filtro SummaryFilter) ([]Summary, error) {
	agora := s.clk.Now()
	h := agora.UTC().Truncate(time.Hour)
	janela, err := rollupcut.NovaJanela(h.Add(-SparkHours*time.Hour), h.Add(time.Hour), agora)
	if err != nil {
		return nil, fmt.Errorf("janela do resumo: %w", err)
	}

	var out []Summary
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		projeto := atual.ProjectID
		alvos, err := q.ListTargetSummaries(ctx, projeto)
		if err != nil {
			return fmt.Errorf("listar alvos do resumo: %w", err)
		}
		marca, err := q.LatestProjectRollupBucket(ctx, db.LatestProjectRollupBucketParams{Before: janela.Hora(), ProjectID: projeto})
		if err != nil {
			return fmt.Errorf("marca d'água dos rollups: %w", err)
		}
		corte := janela.Corte(marca)

		rollups, err := q.ListSummaryRollups(ctx, db.ListSummaryRollupsParams{ProjectID: projeto, FromAt: janela.Desde(), ToAt: corte})
		if err != nil {
			return fmt.Errorf("rollups do resumo: %w", err)
		}
		brutos, err := q.ListRawHours(ctx, db.ListRawHoursParams{ProjectID: projeto, FromAt: corte, ToAt: janela.Hora()})
		if err != nil {
			return fmt.Errorf("checks do resumo: %w", err)
		}
		correntes, err := q.ListSummaryCurrentHour(ctx, db.ListSummaryCurrentHourParams{ProjectID: projeto, FromAt: janela.Hora(), ToAt: janela.Ate()})
		if err != nil {
			return fmt.Errorf("hora corrente do resumo: %w", err)
		}
		horas := sparkPorAlvo(rollups, brutos)
		corrente := contagemPorAlvo(correntes)

		tags, err := tagsDoProjeto(ctx, q, projeto)
		if err != nil {
			return err
		}

		out = montarResumos(alvos, resumoBase{agora: agora, filtro: filtro, tags: tags, horas: horas, corrente: corrente})
		return nil
	})
	return out, err
}

// sparkPorAlvo agrupa por alvo as horas dos rollups e, em seguida, as dos
// checks brutos, sem ordenar: quem lê ordena.
func sparkPorAlvo(rollups []db.ListSummaryRollupsRow, brutos []db.ListRawHoursRow) map[uuid.UUID][]SparkHour {
	horas := map[uuid.UUID][]SparkHour{}
	for _, r := range rollups {
		horas[r.TargetID] = append(horas[r.TargetID], SparkHour{Bucket: r.Bucket.UTC(), Total: r.Total, OK: r.Ok, P50: r.P50})
	}
	for _, r := range brutos {
		hora := horaBruta(r)
		horas[r.TargetID] = append(horas[r.TargetID], SparkHour{Bucket: hora.Bucket, Total: hora.Total, OK: hora.OK, P50: hora.P50})
	}
	return horas
}

// contagemPorAlvo indexa por alvo as contagens da hora corrente.
func contagemPorAlvo(linhas []db.ListSummaryCurrentHourRow) map[uuid.UUID]contagem {
	porAlvo := map[uuid.UUID]contagem{}
	for _, r := range linhas {
		porAlvo[r.TargetID] = contagem{total: int64(r.Total), ok: int64(r.Ok)}
	}
	return porAlvo
}

// ultimoCheck devolve o instante (UTC) e a latência do último check do alvo.
// Alvo sem check devolve nil nos dois; a latência é nil também quando o último
// check foi down, porque a de um down é o tempo até o timeout.
func ultimoCheck(a db.ListTargetSummariesRow) (em *time.Time, latenciaMS *int32) {
	if a.LastStatus == "" {
		return nil, nil
	}
	utc := a.LastCheckedAt.UTC()
	if a.LastStatus == "down" {
		return &utc, nil
	}
	ms := a.LastLatencyMS
	return &utc, &ms
}

// uptime24h é ok/total da hora corrente somada às horas do spark; nil sem
// check nenhum.
func uptime24h(corrente contagem, spark []SparkHour) *float64 {
	total, ok := corrente.total, corrente.ok
	for _, hr := range spark {
		total += int64(hr.Total)
		ok += int64(hr.OK)
	}
	if total == 0 {
		return nil
	}
	u := float64(ok) / float64(total)
	return &u
}

// resumoBase reúne o que montarResumos cruza com cada alvo.
type resumoBase struct {
	agora    time.Time
	filtro   SummaryFilter
	tags     map[uuid.UUID][]string
	horas    map[uuid.UUID][]SparkHour
	corrente map[uuid.UUID]contagem
}

// montarResumos monta o resumo de cada alvo, na ordem dos alvos, e descarta os
// que o filtro recusa. Ordena o spark de cada alvo, in place.
func montarResumos(alvos []db.ListTargetSummariesRow, b resumoBase) []Summary {
	out := make([]Summary, 0, len(alvos))
	for _, a := range alvos {
		kind := TargetKind(a.Kind)
		if kind == "" {
			kind = KindHTTP
		}
		sm := Summary{
			ID: a.ID, Kind: kind, Name: a.Name, Enabled: a.Enabled, OpenIncidentID: a.OpenIncidentID,
			State: targetstate.Current(a.Enabled, time.Duration(a.IntervalSec)*time.Second,
				a.LastStatus, a.LastCheckedAt, b.agora),
			Tags:  tagsDoAlvo(b.tags, a.ID),
			Spark: b.horas[a.ID],
		}
		if !b.filtro.accepts(sm) {
			continue
		}
		sm.LastCheckedAt, sm.LastLatencyMS = ultimoCheck(a)
		slices.SortFunc(sm.Spark, func(x, y SparkHour) int { return x.Bucket.Compare(y.Bucket) })
		sm.Uptime24h = uptime24h(b.corrente[a.ID], sm.Spark)
		out = append(out, sm)
	}
	return out
}
