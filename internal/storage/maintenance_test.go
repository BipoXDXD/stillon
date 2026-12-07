package storage_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// hora devolve 2026-09-22 às h:m UTC.
func hora(h, m int) time.Time { return time.Date(2026, 9, 22, h, m, 0, 0, time.UTC) }

func checkEm(t *testing.T, pool *pgxpool.Pool, alvo uuid.UUID, em time.Time, status string, latencia int32) {
	t.Helper()
	ctx := context.Background()
	p := db.InsertCheckParams{ID: novoID(), TargetID: alvo, CheckedAt: em, Status: status, LatencyMS: latencia}
	if status == "down" {
		k := "timeout"
		p.ErrorKind = &k
	}
	if err := storage.InProberTx(ctx, pool, func(q *db.Queries) error { return q.InsertCheck(ctx, p) }); err != nil {
		t.Fatalf("gravar check: %v", err)
	}
}

func rollupsDe(t *testing.T, pool *pgxpool.Pool, dono, alvo uuid.UUID) []db.ListRollupsRow {
	t.Helper()
	ctx := context.Background()
	var rows []db.ListRollupsRow
	err := emProjetoTx(t, pool, dono, func(q *db.Queries) error {
		var err error
		rows, err = q.ListRollups(ctx, db.ListRollupsParams{
			ProjectID: testdb.ProjetoDoAlvo(t, alvo), TargetID: alvo, FromAt: hora(0, 0).AddDate(0, 0, -90), ToAt: hora(0, 0).AddDate(0, 0, 90),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func consolidar(t *testing.T, pool *pgxpool.Pool, em time.Time) {
	t.Helper()
	if _, err := storage.ConsolidateRollups(context.Background(), pool, em); err != nil {
		t.Fatal(err)
	}
}

func valor(p *int32) int32 {
	if p == nil {
		return -1
	}
	return *p
}

// Só horas cheias entram; a hora corrente fica para a próxima rodada. ok
// conta os que não foram down, e as latências são só deles.
func TestConsolidateRollupsAggregatesClosedHours(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, hora(10, 5), "up", 100)
	checkEm(t, pool, alvo, hora(10, 20), "degraded", 300)
	checkEm(t, pool, alvo, hora(10, 40), "down", 5000)
	checkEm(t, pool, alvo, hora(11, 10), "up", 50) // hora corrente

	consolidar(t, pool, hora(11, 30))

	rs := rollupsDe(t, pool, dono, alvo)
	if len(rs) != 1 {
		t.Fatalf("%d rollups, queria 1 (só a hora das 10)", len(rs))
	}
	r := rs[0]
	if !r.Bucket.Equal(hora(10, 0)) || r.Total != 3 || r.Ok != 2 ||
		valor(r.P50) != 100 || valor(r.P95) != 300 || valor(r.Max) != 300 {
		t.Errorf("rollup = %+v p50=%d p95=%d max=%d; queria 10:00, 3 checks, 2 ok, p50 100, p95 e max 300 (o down fora das latências)",
			r, valor(r.P50), valor(r.P95), valor(r.Max))
	}
}

// Rodar de novo reescreve os mesmos números, e um check que chegou atrasado
// na hora já consolidada entra na rodada seguinte.
func TestConsolidationIsIdempotentAndPicksUpLateChecks(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, hora(10, 5), "up", 100)
	consolidar(t, pool, hora(11, 0))
	consolidar(t, pool, hora(11, 0))
	if rs := rollupsDe(t, pool, dono, alvo); len(rs) != 1 || rs[0].Total != 1 {
		t.Fatalf("depois de duas rodadas: %+v", rs)
	}

	checkEm(t, pool, alvo, hora(10, 55), "up", 200) // atrasado
	consolidar(t, pool, hora(11, 15))
	if rs := rollupsDe(t, pool, dono, alvo); len(rs) != 1 || rs[0].Total != 2 || rs[0].Ok != 2 {
		t.Errorf("o check atrasado não entrou: %+v", rs)
	}
}

func TestHourWithoutSuccessHasNoLatency(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, hora(10, 5), "down", 5000)
	consolidar(t, pool, hora(11, 0))
	if rs := rollupsDe(t, pool, dono, alvo); len(rs) != 1 || rs[0].Ok != 0 || rs[0].P50 != nil || rs[0].Max != nil {
		t.Errorf("hora só com falhas: %+v", rs)
	}
}

// Depois de um sondador parado por dias, a rodada seguinte consolida o
// buraco inteiro, e não só as últimas horas.
func TestConsolidationCatchesUpAfterAGap(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, hora(1, 5), "up", 100)
	consolidar(t, pool, hora(2, 0))
	checkEm(t, pool, alvo, hora(15, 5), "up", 100)
	checkEm(t, pool, alvo, hora(20, 5), "up", 100)
	consolidar(t, pool, hora(21, 0))
	if rs := rollupsDe(t, pool, dono, alvo); len(rs) != 3 {
		t.Errorf("%d rollups depois do buraco, queria 3 (01h, 15h e 20h)", len(rs))
	}
}

// O host sobe com o relógio
// adiantado (RTC errado antes do NTP), e a manutenção grava um rollup no
// futuro. Quando o relógio volta ao certo, a marca d'água ficava à frente de
// "agora" e a consolidação não fazia nada até o tempo real a alcançar. A
// marca é limitada a "agora": as horas reais seguem sendo consolidadas.
func TestConsolidationSurvivesAWatermarkInTheFuture(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	// Relógio 10 h adiantado: o check e o rollup ficam às 20h.
	checkEm(t, pool, alvo, hora(20, 5), "up", 100)
	consolidar(t, pool, hora(21, 0))

	// O relógio volta ao certo: 11h.
	checkEm(t, pool, alvo, hora(10, 5), "up", 100)
	consolidar(t, pool, hora(11, 0))

	var horas []time.Time
	for _, r := range rollupsDe(t, pool, dono, alvo) {
		horas = append(horas, r.Bucket.UTC())
	}
	if len(horas) != 2 || !horas[0].Equal(hora(10, 0)) {
		t.Errorf("rollups = %v, queria as 10h (a hora real) e as 20h (a do relógio adiantado)", horas)
	}
}

// Com um rollup no futuro, a marca
// d'água limitada a "agora" escondia a última marca real, e uma parada de
// mais de 2 h (app fora, manutenção falhando) perdia para sempre as horas
// antes dela. A marca é a última hora consolidada ANTES de "agora" (max(bucket)
// WHERE bucket < ate): o buraco depois de uma parada é recuperado, com ou sem
// rollup no futuro.
func TestConsolidationCatchesUpAfterAGapWithAWatermarkInTheFuture(t *testing.T) {
	pool := testdb.New(t)
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	// Um rollup às 20h (relógio adiantado numa rodada antiga).
	checkEm(t, pool, alvo, hora(20, 5), "up", 100)
	consolidar(t, pool, hora(21, 0))
	// De volta ao relógio certo: o check das 9h é consolidado às 10h.
	checkEm(t, pool, alvo, hora(9, 5), "up", 100)
	consolidar(t, pool, hora(10, 0))
	// Um check às 10h30, e o app fica parado até as 14h.
	checkEm(t, pool, alvo, hora(10, 30), "up", 100)
	consolidar(t, pool, hora(14, 0))

	var horas []time.Time
	for _, r := range rollupsDe(t, pool, dono, alvo) {
		horas = append(horas, r.Bucket.UTC())
	}
	quer := []time.Time{hora(9, 0), hora(10, 0), hora(20, 0)}
	if !slices.EqualFunc(horas, quer, time.Time.Equal) {
		t.Errorf("rollups = %v, queria %v (a hora das 10h não pode se perder na parada)", horas, quer)
	}
}

// Rollups não atravessam donos: a RLS delega ao alvo.
// No escopo do projeto, vermelho sem a comparação de projeto em
// targets_do_projeto e targets_so_projeto_do_escopo.
func TestRollupsFollowTheTarget(t *testing.T) {
	pool := testdb.New(t)
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	alvo := novoAlvo(t, pool, a, agora)
	if err := storage.EnsureChecksPartitions(context.Background(), pool, agora); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, hora(10, 5), "up", 100)
	consolidar(t, pool, hora(11, 0))
	if n := contarNoProjeto(t, pool, a, "check_rollup_1h"); n != 1 {
		t.Errorf("o dono viu %d rollups, queria 1", n)
	}
	if n := contarNoProjeto(t, pool, b, "check_rollup_1h"); n != 0 {
		t.Errorf("outro usuário viu %d rollups", n)
	}
}

func existeTabela(t *testing.T, pool *pgxpool.Pool, nome string) bool {
	t.Helper()
	var existe bool
	if err := pool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM pg_class WHERE relname = $1)`, nome).Scan(&existe); err != nil {
		t.Fatal(err)
	}
	return existe
}

// A idade cobre o heartbeat que parou de pingar e nunca alcançaria o teto.
func TestRetentionDeletesOldHeartbeatEvents(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	hoje := hora(12, 0)
	hb := novoHeartbeat(t, pool, novoUsuario(t, pool), "a")
	vencido, noLimite := hoje.Add(-storage.HeartbeatEventsRetention-time.Second), hoje.Add(-storage.HeartbeatEventsRetention)
	err := storage.InProberTx(ctx, pool, func(q *db.Queries) error {
		for _, em := range []time.Time{vencido, noLimite} {
			if err := q.InsertHeartbeatEvent(ctx, db.InsertHeartbeatEventParams{ID: novoID(), HeartbeatID: hb, At: em, Kind: "success", Source: "ping"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := storage.ApplyRetention(ctx, pool, hoje)
	if err != nil {
		t.Fatal(err)
	}
	if r.DeletedHeartbeatEvents != 1 {
		t.Errorf("apagou %d eventos, queria 1", r.DeletedHeartbeatEvents)
	}
	if n := contarComoSondador(t, pool, `SELECT count(*) FROM heartbeat_events`); n != 1 {
		t.Errorf("sobraram %d eventos, queria 1", n)
	}
}

// Retenção (spec §12), cada item com o que sai E o que fica: sem o lado do
// que fica, um DELETE sem WHERE passaria.
func TestRetentionRemovesOnlyWhatExpired(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	hoje := hora(12, 0) // 2026-09-22
	dono := novoUsuario(t, pool)
	alvo := novoAlvo(t, pool, dono, agora)

	// Partições de julho a outubro. Corte dos checks: 2026-08-23. Julho
	// termina antes (sai); agosto termina depois (fica).
	for _, mes := range []time.Time{hora(0, 0).AddDate(0, -2, 0), hora(0, 0).AddDate(0, -1, 0), hoje} {
		if err := storage.EnsureChecksPartitions(ctx, pool, mes); err != nil {
			t.Fatal(err)
		}
	}

	// Rollups: um de 14 meses atrás (sai), um de 12 (fica).
	for _, meses := range []int{-14, -12} {
		b := hoje.AddDate(0, meses, 0)
		if _, err := pool.Exec(ctx, `SELECT ensure_checks_partition($1::date)`, b); err != nil {
			t.Fatal(err)
		}
		checkEm(t, pool, alvo, b.Add(5*time.Minute), "up", 10)
		consolidarJanela(t, pool, b, b.Add(time.Hour))
	}

	// Incidentes resolvidos: 14 meses (sai), 12 meses (fica), antes do aberto.
	incidenteResolvidoEm(t, pool, alvo, hoje.AddDate(0, -14, 0))
	incidenteResolvidoEm(t, pool, alvo, hoje.AddDate(0, -12, 0))

	// Notificações: entregue velha (sai), pendente velha (fica), entregue nova (fica).
	inc := novoIncidente(t, pool, alvo)
	velhaEntregue := notificacaoEm(t, pool, inc, novoCanal(t, pool, dono, nil, time.Time{}), hoje.AddDate(0, 0, -40))
	velhaPendente := notificacaoEm(t, pool, inc, novoCanal(t, pool, dono, nil, time.Time{}), hoje.AddDate(0, 0, -40))
	novaEntregue := notificacaoEm(t, pool, inc, novoCanal(t, pool, dono, nil, time.Time{}), hoje.AddDate(0, 0, -10))
	marcarEntregue(t, velhaEntregue, hoje)
	marcarEntregue(t, novaEntregue, hoje)

	// Auditoria: 13 meses (sai), 11 (fica). Sessões: vencida há 8 dias
	// (sai), há 6 (fica).
	for _, meses := range []int{-13, -11} {
		if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO audit_log (id, user_id, action, at) VALUES ($1, $2, 'x', $3)`,
			novoID(), dono, hoje.AddDate(0, meses, 0)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dias := range []int{-8, -6} {
		if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO sessions (id, user_id, family_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4, $5)`, novoID(), dono, novoID(), novoID().String(), hoje.AddDate(0, 0, dias)); err != nil {
			t.Fatal(err)
		}
	}
	// Limite por IP: ocioso há 25h (sai), ativo há 1h (fica).
	for _, h := range []time.Duration{-25 * time.Hour, -time.Hour} {
		chave := make([]byte, 32)
		copy(chave, novoID().String())
		if _, err := testdb.Admin(t).Exec(ctx,
			`INSERT INTO ip_rate_limits (bucket, key_hash, tokens, last_allowed, updated_at)
			 VALUES ('login', $1, 5, true, $2)`, chave, hoje.Add(h)); err != nil {
			t.Fatal(err)
		}
	}

	r, err := storage.ApplyRetention(ctx, pool, hoje)
	if err != nil {
		t.Fatal(err)
	}
	if r.DroppedPartitions < 1 || r.DeletedRollups != 1 || r.DeletedNotifications != 1 || r.DeletedAudit != 1 || r.DeletedSessions != 1 || r.DeletedIncidents != 1 || r.DeletedIPRateLimits != 1 {
		t.Errorf("relatório = %+v; queria 1 de cada (e ao menos a partição de julho)", r)
	}
	if existeTabela(t, pool, "checks_2026_07") {
		t.Error("a partição de julho sobreviveu ao corte de 30 dias")
	}
	if !existeTabela(t, pool, "checks_2026_08") {
		t.Error("a partição de agosto, que ainda tem checks dentro dos 30 dias, foi apagada")
	}
	rollups := contarComoSondador(t, pool, `SELECT count(*) FROM check_rollup_1h`)
	sessoes := contarComoSondador(t, pool, `SELECT count(*) FROM sessions`)
	auditoria := contarComoSondador(t, pool, `SELECT count(*) FROM audit_log`)
	notifs := contarComoSondador(t, pool, `SELECT count(*) FROM notifications`)
	pendentes := contarComoSondador(t, pool, `SELECT count(*) FROM notifications WHERE status = 'pending'`)
	incidentes := contarComoSondador(t, pool, `SELECT count(*) FROM incidents`)
	limitesIP := contarEmEscopo(t, pool, "app.scope", "ip_rate_limit", "ip_rate_limits")
	if rollups != 1 || sessoes != 1 || auditoria != 1 || notifs != 2 || pendentes != 1 || incidentes != 2 || limitesIP != 1 {
		t.Errorf("sobraram rollups=%d sessões=%d auditoria=%d notificações=%d (pendentes %d) incidentes=%d limitesIP=%d; queria 1, 1, 1, 2 (1 pendente), 2, 1",
			rollups, sessoes, auditoria, notifs, pendentes, incidentes, limitesIP)
	}
	_ = velhaPendente
}

func consolidarJanela(t *testing.T, pool *pgxpool.Pool, de, ate time.Time) {
	t.Helper()
	ctx := context.Background()
	err := storage.InProberTx(ctx, pool, func(q *db.Queries) error {
		_, err := q.ConsolidateRollups(ctx, db.ConsolidateRollupsParams{FromAt: de, ToAt: ate})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// marcarEntregue grava como enviada uma notificação de notificacaoEm. Ela
// nunca foi reivindicada, então não há lease para a cerca de
// MarkNotificationSent: a gravação vai direto, como administrador.
func marcarEntregue(t *testing.T, id uuid.UUID, entregue time.Time) {
	t.Helper()
	tag, err := testdb.Admin(t).Exec(context.Background(),
		`UPDATE notifications SET status = 'sent', sent_at = $2 WHERE id = $1`, id, entregue)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("marcar %s como enviada: %v, %d linhas", id, err, tag.RowsAffected())
	}
}

func notificacaoEm(t *testing.T, pool *pgxpool.Pool, incidente, canal uuid.UUID, em time.Time) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := novoID()
	err := storage.InProberTx(ctx, pool, func(q *db.Queries) error {
		return q.EnqueueNotification(ctx, db.EnqueueNotificationParams{
			ID: id, IncidentID: incidente, ChannelID: canal, Event: "opened", Now: em,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// contarComoSondador conta no escopo do sondador, que enxerga as linhas de
// todos os donos (audit_log e sessions nem têm RLS).
func contarComoSondador(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('app.scope', 'prober', true)`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunMaintenanceRejectsANonPositiveInterval(t *testing.T) {
	err := storage.RunMaintenance(context.Background(), nil, clock.NewFake(agora), 0)
	if !errors.Is(err, storage.ErrMaintenanceInterval) {
		t.Errorf("intervalo 0 deu %v, queria ErrMaintenanceInterval", err)
	}
}

// Sem rollup nenhum (o primeiro deploy), a consolidação volta até o check
// bruto mais velho que as partições ainda podem guardar (61 dias), e não só
// 31: senão a metade mais velha some no DROP sem nunca virar rollup.
func TestFirstConsolidationReachesTheOldestRawChecks(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	dono := novoUsuario(t, pool)
	testdb.ProjetoPadrao(t, dono)
	alvo := novoAlvo(t, pool, dono, agora)
	velho := hora(10, 0).AddDate(0, 0, -60)
	if err := storage.EnsureChecksPartitions(ctx, pool, velho); err != nil {
		t.Fatal(err)
	}
	checkEm(t, pool, alvo, velho.Add(5*time.Minute), "up", 100)
	consolidar(t, pool, hora(12, 0))
	if rs := rollupsDe(t, pool, dono, alvo); len(rs) != 1 || !rs[0].Bucket.Equal(velho) {
		t.Errorf("rollups = %+v, queria a hora de 60 dias atrás", rs)
	}
}

// O DROP da partição vencida pega ACCESS EXCLUSIVE em checks. Com checks
// ocupada, ele desiste em dropLockTimeout (55P03), em vez de enfileirar o
// sondador atrás dele; os DELETEs, numa transação à parte, já valeram. A
// rodada seguinte, com checks livre, apaga a partição.
func TestPartitionDropGivesUpWhenChecksIsBusy(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	hoje := hora(12, 0)
	for _, mes := range []time.Time{hoje.AddDate(0, -2, 0), hoje} {
		if err := storage.EnsureChecksPartitions(ctx, pool, mes); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO audit_log (id, action, at) VALUES ($1, 'teste', $2)`,
		novoID(), hoje.AddDate(-1, -1, 0)); err != nil {
		t.Fatal(err)
	}

	ocupada, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer ocupada.Rollback(ctx)
	if _, err := ocupada.Exec(ctx, `SELECT count(*) FROM checks`); err != nil {
		t.Fatal(err)
	}
	prazo, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	inicio := time.Now()
	// Pelo caminho do job (Maintain): o relatório do que os DELETEs fizeram
	// sobe junto com o erro, para ir ao log.
	r, err := storage.Maintain(prazo, pool, hoje)
	if codigoPG(err) != "55P03" || time.Since(inicio) > 10*time.Second {
		t.Errorf("com checks ocupada, Maintain deu %v em %v; queria 55P03 (lock_timeout) em segundos", err, time.Since(inicio))
	}
	if r.DeletedAudit != 1 || contarComoSondador(t, pool, `SELECT count(*) FROM audit_log`) != 0 {
		t.Errorf("relatório %+v: os DELETEs não valeram, ou não subiram com o erro", r)
	}
	if err := ocupada.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	r, err = storage.ApplyRetention(ctx, pool, hoje)
	if err != nil || r.DroppedPartitions != 1 {
		t.Errorf("com checks livre: %+v, %v; queria 1 partição apagada", r, err)
	}
}

// Com duas réplicas rodando ao mesmo tempo, a advisory lock de sessão
// stillon.apply_retention serializa a retenção: quem chega com a trava tomada
// pula a rodada na hora sem apagar nada, e quem rodou libera a trava ao sair.
func TestRetentionSkipsTheRoundWhileAnotherHoldsTheLock(t *testing.T) {
	pool := testdb.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hoje := hora(12, 0)

	if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO audit_log (id, action, at) VALUES ($1, 'teste', $2)`,
		novoID(), hoje.AddDate(-1, -1, 0)); err != nil {
		t.Fatal(err)
	}

	outra, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outra.Release()

	var tomada bool
	if err := outra.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('stillon.apply_retention', 0))`).Scan(&tomada); err != nil || !tomada {
		t.Fatalf("segurar trava de sessão: tomada=%v, err=%v", tomada, err)
	}
	unlocked := false
	defer func() {
		if !unlocked {
			_, _ = outra.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended('stillon.apply_retention', 0))`)
		}
	}()

	r, err := storage.ApplyRetention(ctx, pool, hoje)
	if err != nil {
		t.Fatalf("retenção com trava tomada: %v; queria pular sem erro", err)
	}
	if r != (storage.MaintenanceReport{}) {
		t.Errorf("relatório com trava tomada = %+v; queria zerado", r)
	}
	if n := contarComoSondador(t, pool, `SELECT count(*) FROM audit_log`); n != 1 {
		t.Errorf("audit_log tem %d linhas; retenção pulada não podia apagar", n)
	}

	if _, err := outra.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('stillon.apply_retention', 0))`); err != nil {
		t.Fatal(err)
	}
	unlocked = true

	r, err = storage.ApplyRetention(ctx, pool, hoje)
	if err != nil || r.DeletedAudit != 1 {
		t.Fatalf("depois de soltar a trava: relatório=%+v, err=%v; queria DeletedAudit=1", r, err)
	}

	// Confere que ApplyRetention liberou a trava de sessão ao terminar.
	var livreDepois bool
	if err := outra.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('stillon.apply_retention', 0))`).Scan(&livreDepois); err != nil || !livreDepois {
		t.Fatalf("trava continuou presa após ApplyRetention: livre=%v, err=%v", livreDepois, err)
	}
	_, _ = outra.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('stillon.apply_retention', 0))`)
}

// Mesmo quando o contexto vence no meio da retenção, o defer desbloqueia com
// context.WithoutCancel(ctx) e não devolve a conexão travada ao pool.
func TestRetentionReleasesAdvisoryLockWhenContextIsCancelled(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	hoje := hora(12, 0)

	if _, err := testdb.Admin(t).Exec(ctx, `INSERT INTO audit_log (id, action, at) VALUES ($1, 'teste', $2)`,
		novoID(), hoje.AddDate(-1, -1, 0)); err != nil {
		t.Fatal(err)
	}

	bloqueio, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bloqueio.Rollback(ctx)
	if _, err := bloqueio.Exec(ctx, `LOCK TABLE audit_log IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	prazo, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_, err = storage.ApplyRetention(prazo, pool, hoje)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("esperado erro de prazo vencido com audit_log travada, veio %v", err)
	}
	if err := bloqueio.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	verif, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer verif.Release()
	var livre bool
	if err := verif.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('stillon.apply_retention', 0))`).Scan(&livre); err != nil || !livre {
		t.Fatalf("trava de retenção ficou presa após cancelamento do contexto: livre=%v, err=%v", livre, err)
	}
	_, _ = verif.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('stillon.apply_retention', 0))`)
}
