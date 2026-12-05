package discordlink

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/discordapi"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// membroFalso é o membro no servidor falso.
type membroFalso struct {
	existe, pendente bool
	cargos           []string
}

// chamada é uma chamada ao Discord falso: GET (membro), PUT ou DELETE (cargo).
type chamada struct{ op, guild, user, role string }

// discordFalso é o servidor do Discord dos testes do worker. PUT e DELETE
// mudam o membro, como o Discord faria; os ganchos seguram ou fazem falhar
// uma chamada.
type discordFalso struct {
	mu       sync.Mutex
	membros  map[string]*membroFalso
	chamadas []chamada
	// antesDoMembro roda a cada GET, com o número da chamada (desde 1); um
	// erro é a resposta do GET.
	antesDoMembro func(ctx context.Context, n int) error
	// antesDoPut e antesDoDelete fazem o mesmo para os efeitos.
	antesDoPut, antesDoDelete func(ctx context.Context) error
}

func novoDiscord() *discordFalso { return &discordFalso{membros: map[string]*membroFalso{}} }

func (f *discordFalso) IdentityFromCode(context.Context, string, string, string) (discordapi.Identity, error) {
	return discordapi.Identity{}, errors.New("não usado")
}

func (f *discordFalso) registrar(c chamada) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chamadas = append(f.chamadas, c)
	n := 0
	for _, x := range f.chamadas {
		if x.op == c.op {
			n++
		}
	}
	return n
}

func (f *discordFalso) Member(ctx context.Context, guildID, userID string) (discordapi.Member, error) {
	n := f.registrar(chamada{op: "GET", guild: guildID, user: userID})
	if f.antesDoMembro != nil {
		if err := f.antesDoMembro(ctx, n); err != nil {
			return discordapi.Member{}, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.membros[userID]
	if !ok || !m.existe {
		return discordapi.Member{}, nil
	}
	return discordapi.Member{Exists: true, Pending: m.pendente, Roles: slices.Clone(m.cargos)}, nil
}

func (f *discordFalso) AddRole(ctx context.Context, guildID, userID, roleID string) error {
	f.registrar(chamada{op: "PUT", guild: guildID, user: userID, role: roleID})
	if f.antesDoPut != nil {
		if err := f.antesDoPut(ctx); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.membros[userID]; ok && m.existe && !slices.Contains(m.cargos, roleID) {
		m.cargos = append(m.cargos, roleID)
	}
	return nil
}

func (f *discordFalso) RemoveRole(ctx context.Context, guildID, userID, roleID string) error {
	f.registrar(chamada{op: "DELETE", guild: guildID, user: userID, role: roleID})
	if f.antesDoDelete != nil {
		if err := f.antesDoDelete(ctx); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.membros[userID]; ok {
		m.cargos = slices.DeleteFunc(m.cargos, func(r string) bool { return r == roleID })
	}
	return nil
}

func (f *discordFalso) membro(discordID string, existe, pendente bool, cargos ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.membros[discordID] = &membroFalso{existe: existe, pendente: pendente, cargos: cargos}
}

func (f *discordFalso) ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.chamadas {
		out = append(out, c.op)
	}
	return out
}

func (f *discordFalso) contar(op string) int {
	n := 0
	for _, o := range f.ops() {
		if o == op {
			n++
		}
	}
	return n
}

func (f *discordFalso) todas() []chamada {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.chamadas)
}

func novoWorker(t *testing.T, pool *pgxpool.Pool, api API) (*Worker, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(agora)
	return NewWorker(pool, api, clk), clk
}

func rodada(t *testing.T, w *Worker) {
	t.Helper()
	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

// semente é uma linha de discord_links gravada por fora da RLS. Os zeros
// viram o padrão: present, unknown, agendada para agora, servidor e cargo
// fixos.
type semente struct {
	discordID, desired, observed, guild, role string
	next, paused, confirmed                   *time.Time
	attempts                                  int
	lastFailure                               *string
	semAgenda                                 bool
}

func semear(t *testing.T, u uuid.UUID, s semente) uuid.UUID {
	t.Helper()
	if s.desired == "" {
		s.desired = "present"
	}
	if s.observed == "" {
		s.observed = "unknown"
	}
	if s.guild == "" {
		s.guild = servidor
	}
	if s.role == "" {
		s.role = cargo
	}
	if s.next == nil && !s.semAgenda {
		s.next = &agora
	}
	id := uuid.Must(uuid.NewV7())
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, observed,
		                           confirmed_at, next_attempt_at, last_failure, paused_at, attempts, created_at, updated_at)
		VALUES ($1, $2, $3, 'Fulano', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)`,
		id, s.discordID, u, s.guild, s.role, s.desired, s.observed, s.confirmed, s.next, s.lastFailure, s.paused,
		s.attempts, agora.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	return id
}

// lerLinha relê o vínculo da conta por fora da RLS; false sem linha.
func lerLinha(t *testing.T, u uuid.UUID) (linha, bool) {
	t.Helper()
	var l linha
	err := testdb.Admin(t).QueryRow(context.Background(), `
		SELECT id, discord_id, user_id, display_name, guild_id, role_id, desired, observed, confirmed_at,
		       next_attempt_at, last_failure, paused_at, attempts, created_at, updated_at
		  FROM discord_links WHERE user_id = $1`, u).Scan(&l.ID, &l.DiscordID, &l.UserID, &l.DisplayName,
		&l.GuildID, &l.RoleID, &l.Desired, &l.Observed, &l.ConfirmedAt, &l.NextAttemptAt, &l.LastFailure,
		&l.PausedAt, &l.Attempts, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return linha{}, false
		}
		t.Fatal(err)
	}
	return l, true
}

func exigirLinha(t *testing.T, u uuid.UUID) linha {
	t.Helper()
	l, ok := lerLinha(t, u)
	if !ok {
		t.Fatal("o vínculo sumiu")
	}
	return l
}

// esperarEntrada espera o falso entrar na chamada segurada; a rodada que
// termina antes (ou não chega lá em 10 s) reprova o teste.
func esperarEntrada(t *testing.T, entrou <-chan struct{}, fim <-chan error) {
	t.Helper()
	select {
	case <-entrou:
	case err := <-fim:
		t.Fatalf("a rodada terminou sem chegar à chamada segurada: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("a rodada não chegou à chamada segurada")
	}
}

func mesmoInstante(a *time.Time, b time.Time) bool { return a != nil && a.Equal(b) }

// exigirLockDoWorkerLivre disputa a chave por outra sessão, sem reutilizar o pool do worker.
func exigirLockDoWorkerLivre(t *testing.T) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), testdb.DSN(t))
	if err != nil {
		t.Fatalf("conectar a sessão independente da lock: %v", err)
	}
	defer func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Errorf("fechar a sessão independente da lock: %v", err)
		}
	}()
	var pegou bool
	if err := conn.QueryRow(t.Context(), `SELECT pg_try_advisory_lock(hashtextextended('stillon.discord_worker', 0))`).Scan(&pegou); err != nil {
		t.Fatalf("disputar a lock do worker: %v", err)
	}
	if !pegou {
		t.Fatal("a sessão independente não adquiriu a lock do worker")
	}
	var soltou bool
	if err := conn.QueryRow(t.Context(), `SELECT pg_advisory_unlock(hashtextextended('stillon.discord_worker', 0))`).Scan(&soltou); err != nil {
		t.Fatalf("soltar a lock na sessão independente: %v", err)
	}
	if !soltou {
		t.Fatal("a sessão independente não soltou a lock do worker")
	}
}

// locksDoWorker conta as advisory locks de sessão no banco do teste.
func locksDoWorker(t *testing.T) int {
	t.Helper()
	return contarAdmin(t, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
}

func auditorias(t *testing.T, acao string) int {
	t.Helper()
	return contarAdmin(t, `SELECT count(*) FROM audit_log WHERE action = $1`, acao)
}

// capturarLogDoWorker troca o slog padrão por um buffer até o fim do teste.
func capturarLogDoWorker(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	antes := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{w: &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(antes) })
	return &buf
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// Duas rodadas ao mesmo tempo: a segunda não pega a advisory lock e sai sem
// chamar o Discord. A lock é solta no fim; se o unlock falha, a conexão fecha
// em vez de voltar ao pool com a lock.
func TestRodadasConcorrentesUmaSoChamaOCliente(t *testing.T) {
	t.Run("só uma chama", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, cargo)
		entrou, soltar := make(chan struct{}), make(chan struct{})
		// Só a primeira chamada fica presa; um sync.Once prenderia também a
		// segunda, que espera o Do em curso.
		var primeira atomic.Bool
		api.antesDoMembro = func(context.Context, int) error {
			if primeira.CompareAndSwap(false, true) {
				entrou <- struct{}{}
				<-soltar
			}
			return nil
		}
		w, _ := novoWorker(t, pool, api)
		fim := make(chan error, 1)
		go func() { fim <- w.RunOnce(context.Background()) }()
		esperarEntrada(t, entrou, fim)
		if err := w.RunOnce(context.Background()); err != nil {
			t.Errorf("a segunda rodada: %v", err)
		}
		if n := api.contar("GET"); n != 1 {
			t.Errorf("%d GETs com a lock tomada, queria 1", n)
		}
		close(soltar)
		if err := <-fim; err != nil {
			t.Fatalf("a primeira rodada: %v", err)
		}
		if n := locksDoWorker(t); n != 0 {
			t.Errorf("%d advisory locks depois da rodada, queria 0", n)
		}
	})
	t.Run("unlock falho fecha a conexão", func(t *testing.T) {
		pool := testdb.New(t)
		w, _ := novoWorker(t, pool, novoDiscord())
		w.sqlDesbloqueio = `SELECT 1/0`
		if err := w.RunOnce(context.Background()); err == nil {
			t.Error("RunOnce com unlock falho deu nil")
		}
		if n := locksDoWorker(t); n != 0 {
			t.Errorf("%d advisory locks depois do unlock falho, queria 0 (a conexão tinha de fechar)", n)
		}
	})
}

// Cada decisão da rodada, uma linha por subteste.
func TestDecisoesDaRodada(t *testing.T) {
	t.Run("membro ausente aguarda participação", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA})
		api := novoDiscord()
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		l := exigirLinha(t, u)
		if l.Observed != "awaiting_member" || l.NextAttemptAt != nil {
			t.Errorf("observed %q, next %v; queria awaiting_member sem agenda", l.Observed, l.NextAttemptAt)
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("chamadas %v, queria só o GET", got)
		}
	})
	t.Run("triagem pendente aguarda", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA})
		api := novoDiscord()
		api.membro(discordIDDeA, true, true)
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		l := exigirLinha(t, u)
		if l.Observed != "awaiting_screening" || l.NextAttemptAt != nil {
			t.Errorf("observed %q, next %v; queria awaiting_screening sem agenda", l.Observed, l.NextAttemptAt)
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("chamadas %v, queria só o GET", got)
		}
	})
	t.Run("cargo presente confirma sem PUT", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, cargo)
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if l := exigirLinha(t, u); l.Observed != "present" {
			t.Errorf("observed %q, queria present", l.Observed)
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("chamadas %v, queria só o GET", got)
		}
	})
	t.Run("sem cargo, PUT e releitura", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, "999999999999999999")
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if l := exigirLinha(t, u); l.Observed != "present" || !mesmoInstante(l.ConfirmedAt, agora) {
			t.Errorf("observed %q, confirmed_at %v; queria present agora", l.Observed, l.ConfirmedAt)
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET", "PUT", "GET"}) {
			t.Errorf("chamadas %v, queria GET, PUT, GET", got)
		}
	})
	t.Run("remoção com membro ausente apaga", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, desired: "absent"})
		api := novoDiscord()
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if _, ok := lerLinha(t, u); ok {
			t.Error("a linha ficou")
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("chamadas %v, queria só o GET", got)
		}
	})
	t.Run("remoção com cargo fora apaga", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, desired: "absent"})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false)
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if _, ok := lerLinha(t, u); ok {
			t.Error("a linha ficou")
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("chamadas %v, queria só o GET", got)
		}
	})
	t.Run("remoção com cargo faz DELETE, relê e apaga", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, desired: "absent"})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, cargo)
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if _, ok := lerLinha(t, u); ok {
			t.Error("a linha ficou")
		}
		if got := api.ops(); !slices.Equal(got, []string{"GET", "DELETE", "GET"}) {
			t.Errorf("chamadas %v, queria GET, DELETE, GET", got)
		}
	})
	t.Run("not_found no DELETE conta como cargo fora", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, desired: "absent"})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, cargo)
		api.antesDoDelete = func(context.Context) error {
			return &discordapi.Failure{Kind: discordapi.FailureNotFound}
		}
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if _, ok := lerLinha(t, u); ok {
			t.Error("a linha ficou com o 404 do DELETE")
		}
	})
}

// Confirmar zera a agenda: a rodada seguinte não relê a linha.
func TestConfirmacaoZeraAgenda(t *testing.T) {
	pool := testdb.New(t)
	u := novoUsuario(t, pool)
	falha := "server"
	semear(t, u, semente{discordID: discordIDDeA, attempts: 3, lastFailure: &falha})
	api := novoDiscord()
	api.membro(discordIDDeA, true, false, cargo)
	w, clk := novoWorker(t, pool, api)
	rodada(t, w)
	clk.Advance(time.Minute)
	rodada(t, w)
	if n := api.contar("GET"); n != 1 {
		t.Errorf("%d GETs em duas rodadas, queria 1", n)
	}
	l := exigirLinha(t, u)
	if l.NextAttemptAt != nil || l.Attempts != 0 || l.LastFailure != nil || !mesmoInstante(l.ConfirmedAt, agora) {
		t.Errorf("next %v, attempts %d, last_failure %v, confirmed_at %v; queria nil, 0, nil, agora",
			l.NextAttemptAt, l.Attempts, l.LastFailure, l.ConfirmedAt)
	}
}

// O desvínculo commitado durante o PUT vence: a gravação da confirmação não
// acha a linha present, e a rodada seguinte retira o cargo e apaga a linha.
func TestDesvinculoDuranteConcessaoTerminaSemCargo(t *testing.T) {
	pool := testdb.New(t)
	p := novoPrincipal(t, pool)
	semear(t, p.UserID, semente{discordID: discordIDDeA})
	api := novoDiscord()
	api.membro(discordIDDeA, true, false)
	entrou, soltar := make(chan struct{}), make(chan struct{})
	var once sync.Once
	api.antesDoPut = func(context.Context) error {
		once.Do(func() { entrou <- struct{}{}; <-soltar })
		return nil
	}
	w, clk := novoWorker(t, pool, api)
	svc := NewService(pool, opcoes(t), api, clk, chaveDeIP)

	fim := make(chan error, 1)
	go func() { fim <- w.RunOnce(context.Background()) }()
	esperarEntrada(t, entrou, fim)
	if _, err := svc.Unlink(context.Background(), p); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	close(soltar)
	if err := <-fim; err != nil {
		t.Fatalf("rodada: %v", err)
	}
	if l := exigirLinha(t, p.UserID); l.Desired != "absent" || l.Observed == "present" {
		t.Fatalf("depois do PUT: desired %q, observed %q; queria absent sem confirmação", l.Desired, l.Observed)
	}

	clk.Advance(time.Second)
	rodada(t, w)
	if n := api.contar("DELETE"); n != 1 {
		t.Errorf("%d DELETEs, queria 1", n)
	}
	if _, ok := lerLinha(t, p.UserID); ok {
		t.Error("a linha ficou depois da remoção")
	}
}

// A remoção usa a guild e o cargo gravados na linha, nunca os da
// configuração atual.
func TestWorkerUsaGuildECargoDaLinha(t *testing.T) {
	const servidorB, cargoB = "200000000000000009", "300000000000000009"
	pool := testdb.New(t)
	p := novoPrincipal(t, pool)
	semear(t, p.UserID, semente{discordID: discordIDDeA, observed: "present", semAgenda: true})
	api := novoDiscord()
	api.membro(discordIDDeA, true, false, cargo, cargoB)
	w, clk := novoWorker(t, pool, api)
	opts := opcoes(t)
	opts.GuildID, opts.RoleID = servidorB, cargoB
	svc := NewService(pool, opts, api, clk, chaveDeIP)
	if _, err := svc.Unlink(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	rodada(t, w)
	var deletes int
	for _, c := range api.todas() {
		if c.guild == servidorB || c.role == cargoB {
			t.Errorf("chamada com os ids da configuração: %+v", c)
		}
		if c.op == "DELETE" {
			deletes++
			if c.guild != servidor || c.role != cargo {
				t.Errorf("DELETE com %s/%s, queria os da linha %s/%s", c.guild, c.role, servidor, cargo)
			}
		}
	}
	if deletes != 1 {
		t.Errorf("%d DELETEs, queria 1", deletes)
	}
}

// O prazo próprio limita a espera por conexão; o cancelamento no segundo
// membro libera a lock e permite retomar os vínculos ainda pendentes.
func TestPrazoDaRodadaSoltaALock(t *testing.T) {
	t.Run("prazo_proprio_no_pool", func(t *testing.T) {
		pool := testdb.New(t)
		var retidas []*pgxpool.Conn
		t.Cleanup(func() {
			for _, conn := range retidas {
				conn.Release()
			}
		})
		aquisicao, cancelarAquisicao := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancelarAquisicao()
		for range pool.Config().MaxConns {
			conn, err := pool.Acquire(aquisicao)
			if err != nil {
				t.Fatalf("saturar o pool: %v", err)
			}
			retidas = append(retidas, conn)
		}
		api := novoDiscord()
		w, _ := novoWorker(t, pool, api)
		w.prazoDaRodada = 200 * time.Millisecond
		pai, cancelar := context.WithCancel(context.Background())
		defer cancelar()
		fim := make(chan error, 1)
		go func() { fim <- w.RunOnce(pai) }()

		var err error
		select {
		case err = <-fim:
		case <-time.After(10 * time.Second):
			cancelar()
			err = <-fim
			t.Fatalf("a rodada não terminou com o pool saturado; após cancelar o pai: %v", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("prazo próprio: %v", err)
		}
		if len(api.todas()) != 0 {
			t.Fatal("houve chamada Discord sem vaga no pool")
		}
	})

	t.Run("cancelamento_e_retomada", func(t *testing.T) {
		pool := testdb.New(t)
		ids := []string{discordIDDeA, discordIDDeB, "100000000000000003"}
		usuarios := make([]uuid.UUID, len(ids))
		agendas := make([]time.Time, len(ids))
		api := novoDiscord()
		for i, d := range ids {
			usuarios[i] = novoUsuario(t, pool)
			agendas[i] = agora.Add(time.Duration(i-10) * time.Second)
			semear(t, usuarios[i], semente{discordID: d, next: &agendas[i]})
			api.membro(d, true, false, cargo)
		}
		entrou := make(chan bool, 1)
		api.antesDoMembro = func(ctx context.Context, n int) error {
			if n == 2 {
				_, temPrazo := ctx.Deadline()
				entrou <- temPrazo
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		}
		w, _ := novoWorker(t, pool, api)
		pai, cancelar := context.WithCancel(context.Background())
		fim := make(chan error, 1)
		terminou := false
		t.Cleanup(func() {
			cancelar()
			if !terminou {
				<-fim
			}
		})
		go func() { fim <- w.RunOnce(pai) }()

		var temPrazo bool
		select {
		case temPrazo = <-entrou:
		case err := <-fim:
			terminou = true
			t.Fatalf("a rodada terminou sem chegar ao segundo membro: %v", err)
		case <-time.After(10 * time.Second):
			cancelar()
			err := <-fim
			terminou = true
			t.Fatalf("a rodada não chegou ao segundo membro; após cancelar o pai: %v", err)
		}
		cancelar()
		select {
		case err := <-fim:
			terminou = true
			if err != nil {
				t.Fatalf("rodada cancelada: %v", err)
			}
		case <-time.After(10 * time.Second):
			err := <-fim
			terminou = true
			t.Fatalf("a rodada não terminou após cancelar o pai: %v", err)
		}
		if !temPrazo {
			t.Error("o contexto do segundo membro não tinha o prazo próprio do worker")
		}
		if l := exigirLinha(t, usuarios[0]); l.Observed != "present" || l.Attempts != 0 {
			t.Errorf("primeiro vínculo: observed %q, attempts %d; queria present e zero tentativas", l.Observed, l.Attempts)
		}
		for i, u := range usuarios[1:] {
			l := exigirLinha(t, u)
			if l.Observed != "unknown" || l.Attempts != 0 || !mesmoInstante(l.NextAttemptAt, agendas[i+1]) {
				t.Errorf("vínculo cancelado: observed %q, attempts %d, next %v; queria unknown, zero tentativas e agenda %v",
					l.Observed, l.Attempts, l.NextAttemptAt, agendas[i+1])
			}
		}
		exigirLockDoWorkerLivre(t)

		// Só retire a barreira depois do retorno de RunOnce, incluindo seus defers.
		api.antesDoMembro = nil
		rodada(t, w)
		for _, u := range usuarios {
			if l := exigirLinha(t, u); l.Observed != "present" || l.Attempts != 0 {
				t.Errorf("depois da retomada: observed %q, attempts %d; queria present e zero tentativas", l.Observed, l.Attempts)
			}
		}
	})
}

// 429 grava o prazo e encerra a rodada; a décima falha, 401, 403 e config
// pausam com o prazo do provedor guardado. O log só tem a categoria.
func TestFalhasPausam(t *testing.T) {
	t.Run("429 grava o prazo e encerra a rodada", func(t *testing.T) {
		pool := testdb.New(t)
		log := capturarLogDoWorker(t)
		a, b := novoUsuario(t, pool), novoUsuario(t, pool)
		antes := agora.Add(-time.Minute)
		semear(t, a, semente{discordID: discordIDDeA, next: &antes})
		semear(t, b, semente{discordID: discordIDDeB})
		api := novoDiscord()
		api.antesDoMembro = func(context.Context, int) error {
			return &discordapi.Failure{Kind: discordapi.FailureRateLimited, RetryAfter: 2 * time.Minute}
		}
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		if n := api.contar("GET"); n != 1 {
			t.Errorf("%d GETs depois do 429, queria 1", n)
		}
		la := exigirLinha(t, a)
		if !mesmoInstante(la.NextAttemptAt, agora.Add(2*time.Minute)) || la.Attempts != 1 || la.PausedAt != nil ||
			la.LastFailure == nil || *la.LastFailure != "rate_limited" {
			t.Errorf("depois do 429: next %v, attempts %d, paused %v, last_failure %v",
				la.NextAttemptAt, la.Attempts, la.PausedAt, la.LastFailure)
		}
		if lb := exigirLinha(t, b); lb.Attempts != 0 || !mesmoInstante(lb.NextAttemptAt, agora) {
			t.Errorf("a segunda linha foi tocada: attempts %d, next %v", lb.Attempts, lb.NextAttemptAt)
		}
		saida := log.String()
		if !strings.Contains(saida, "rate_limited") {
			t.Errorf("o log não tem a categoria: %s", saida)
		}
		for _, s := range []string{discordIDDeA, servidor, cargo, a.String()} {
			if strings.Contains(saida, s) {
				t.Errorf("o log tem %q: %s", s, saida)
			}
		}
	})
	t.Run("décima falha pausa com o prazo do provedor", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, attempts: 9})
		api := novoDiscord()
		api.antesDoMembro = func(context.Context, int) error {
			return &discordapi.Failure{Kind: discordapi.FailureRateLimited, RetryAfter: time.Hour}
		}
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		l := exigirLinha(t, u)
		if !mesmoInstante(l.PausedAt, agora) || !mesmoInstante(l.NextAttemptAt, agora.Add(time.Hour)) || l.Attempts != 10 {
			t.Errorf("paused %v, next %v, attempts %d; queria agora, agora+1h, 10", l.PausedAt, l.NextAttemptAt, l.Attempts)
		}
	})
	t.Run("décima falha de servidor pausa", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, attempts: 9})
		api := novoDiscord()
		api.antesDoMembro = func(context.Context, int) error {
			return &discordapi.Failure{Kind: discordapi.FailureServer}
		}
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		l := exigirLinha(t, u)
		if !mesmoInstante(l.PausedAt, agora) || !mesmoInstante(l.NextAttemptAt, agora.Add(15*time.Minute)) {
			t.Errorf("paused %v, next %v; queria agora e agora+15min", l.PausedAt, l.NextAttemptAt)
		}
	})
	t.Run("falha de servidor antes da décima não pausa", func(t *testing.T) {
		pool := testdb.New(t)
		u := novoUsuario(t, pool)
		semear(t, u, semente{discordID: discordIDDeA, attempts: 2})
		api := novoDiscord()
		api.antesDoMembro = func(context.Context, int) error {
			return &discordapi.Failure{Kind: discordapi.FailureTimeout}
		}
		w, _ := novoWorker(t, pool, api)
		rodada(t, w)
		l := exigirLinha(t, u)
		if l.PausedAt != nil || l.Attempts != 3 || !mesmoInstante(l.NextAttemptAt, agora.Add(40*time.Second)) {
			t.Errorf("paused %v, attempts %d, next %v; queria nil, 3, agora+40s", l.PausedAt, l.Attempts, l.NextAttemptAt)
		}
	})
	for _, kind := range []discordapi.FailureKind{discordapi.FailureUnauthorized, discordapi.FailureForbidden,
		discordapi.FailureConfig} {
		t.Run(string(kind)+" pausa na hora", func(t *testing.T) {
			pool := testdb.New(t)
			u := novoUsuario(t, pool)
			semear(t, u, semente{discordID: discordIDDeA})
			api := novoDiscord()
			api.membro(discordIDDeA, true, false)
			api.antesDoPut = func(context.Context) error { return &discordapi.Failure{Kind: kind} }
			w, _ := novoWorker(t, pool, api)
			rodada(t, w)
			l := exigirLinha(t, u)
			if !mesmoInstante(l.PausedAt, agora) || l.Attempts != 1 || l.LastFailure == nil || *l.LastFailure != string(kind) {
				t.Errorf("paused %v, attempts %d, last_failure %v", l.PausedAt, l.Attempts, l.LastFailure)
			}
		})
	}
}

// Verificar participação só agenda o que não tem trabalho; pausado, só depois
// de 15 min da pausa e do prazo guardado.
func TestCheckCondicional(t *testing.T) {
	t.Run("sem trabalho agenda agora", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		semear(t, p.UserID, semente{discordID: discordIDDeA, observed: "present", semAgenda: true})
		svc, _ := novoServico(t, pool, novoDiscord())
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !mesmoInstante(l.NextAttemptAt, agora) {
			t.Errorf("next %v, queria agora", l.NextAttemptAt)
		}
	})
	t.Run("trabalho ativo não muda", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		depois := agora.Add(5 * time.Minute)
		semear(t, p.UserID, semente{discordID: discordIDDeA, next: &depois, attempts: 3})
		antes := exigirLinha(t, p.UserID)
		svc, _ := novoServico(t, pool, novoDiscord())
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !reflect.DeepEqual(l, antes) {
			t.Errorf("a linha mudou:\nantes  %+v\ndepois %+v", antes, l)
		}
	})
	t.Run("pausado retoma só depois de 15 min e do prazo", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		pausa, prazo := agora.Add(-10*time.Minute), agora.Add(-time.Minute)
		falha := "server"
		semear(t, p.UserID, semente{discordID: discordIDDeA, paused: &pausa, next: &prazo, attempts: 10, lastFailure: &falha})
		antes := exigirLinha(t, p.UserID)
		svc, clk := novoServico(t, pool, novoDiscord())
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !reflect.DeepEqual(l, antes) {
			t.Errorf("retomou antes dos 15 min:\nantes  %+v\ndepois %+v", antes, l)
		}
		clk.Advance(5 * time.Minute)
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		l := exigirLinha(t, p.UserID)
		if l.PausedAt != nil || l.Attempts != 0 || !mesmoInstante(l.NextAttemptAt, clk.Now()) {
			t.Errorf("depois dos 15 min: paused %v, attempts %d, next %v", l.PausedAt, l.Attempts, l.NextAttemptAt)
		}
	})
	t.Run("pausado não retoma antes do prazo do provedor", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		pausa, prazo := agora.Add(-time.Hour), agora.Add(time.Hour)
		semear(t, p.UserID, semente{discordID: discordIDDeA, paused: &pausa, next: &prazo, attempts: 10})
		antes := exigirLinha(t, p.UserID)
		svc, _ := novoServico(t, pool, novoDiscord())
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !reflect.DeepEqual(l, antes) {
			t.Errorf("retomou antes do prazo:\nantes  %+v\ndepois %+v", antes, l)
		}
	})
	t.Run("dez checks concorrentes", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		depois := agora.Add(5 * time.Minute)
		semear(t, p.UserID, semente{discordID: discordIDDeA, next: &depois})
		antes := exigirLinha(t, p.UserID)
		svc, _ := novoServico(t, pool, novoDiscord())
		var wg sync.WaitGroup
		erros := make(chan error, 10)
		for range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := svc.Check(context.Background(), p); err != nil {
					erros <- err
				}
			}()
		}
		wg.Wait()
		close(erros)
		for err := range erros {
			t.Error(err)
		}
		if l := exigirLinha(t, p.UserID); !reflect.DeepEqual(l, antes) {
			t.Errorf("a linha mudou:\nantes  %+v\ndepois %+v", antes, l)
		}
		if n := vinculos(t, p.UserID); n != 1 {
			t.Errorf("%d linhas, queria 1", n)
		}
	})
	t.Run("sem vínculo é unlinked", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		svc, _ := novoServico(t, pool, novoDiscord())
		st, err := svc.Check(context.Background(), p)
		if err != nil || st.State != StateUnlinked {
			t.Errorf("Check sem vínculo: %+v, %v", st, err)
		}
		if n := vinculos(t, p.UserID); n != 0 {
			t.Errorf("%d linhas, queria 0", n)
		}
	})
}

// Review Focus 2: quem saiu do servidor depois do cargo confirmado volta a
// aguardar participação na verificação seguinte, com confirmed_at intacto.
func TestMembroQueSaiuVoltaAAguardarParticipacao(t *testing.T) {
	pool := testdb.New(t)
	p := novoPrincipal(t, pool)
	confirmado := agora.Add(-24 * time.Hour)
	semear(t, p.UserID, semente{discordID: discordIDDeA, observed: "present", confirmed: &confirmado, semAgenda: true})
	api := novoDiscord() // o membro saiu: o GET dá Exists falso
	svc, clk := novoServico(t, pool, api)
	w := NewWorker(pool, api, clk)
	if got := status(t, svc, p); got.State != StateConfirmed {
		t.Fatalf("antes: %q, queria confirmed", got.State)
	}
	resposta, err := svc.Check(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	// A resposta do próprio clique, antes de qualquer rodada, já não anuncia
	// o cargo: a reconferência está agendada.
	if resposta.State != StateRolePending || !resposta.Pending() {
		t.Errorf("resposta do Check: %q (pendente %v), queria role_pending com trabalho", resposta.State, resposta.Pending())
	}
	rodada(t, w)
	got := status(t, svc, p)
	if got.State != StateAwaitingMember {
		t.Errorf("depois da verificação: %q, queria awaiting_member", got.State)
	}
	if got.ConfirmedAt == nil || !got.ConfirmedAt.Equal(confirmado) {
		t.Errorf("confirmed_at %v, queria a última confirmação %v", got.ConfirmedAt, confirmado)
	}
}

// Desvincular grava absent, cancela as tentativas abertas, limpa pausa e
// contador, agenda sem antecipar e audita; repetir não muda nada.
func TestUnlink(t *testing.T) {
	t.Run("grava e repete sem efeito", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		pausa, prazo := agora.Add(-time.Minute), agora.Add(time.Hour)
		id := semear(t, p.UserID, semente{discordID: discordIDDeA, paused: &pausa, next: &prazo, attempts: 10})
		st, br := prova("aberta")
		if _, err := testdb.Admin(t).Exec(context.Background(), `
			INSERT INTO discord_oauth_attempts (id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, uuid.New(), p.UserID, p.FamilyID, st, br,
			agora.Add(5*time.Minute), agora); err != nil {
			t.Fatal(err)
		}
		svc, clk := novoServico(t, pool, novoDiscord())
		clk.Advance(time.Second)
		got, err := svc.Unlink(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != StateRemovalPending {
			t.Errorf("estado %q, queria removal_pending", got.State)
		}
		l := exigirLinha(t, p.UserID)
		if l.Desired != "absent" || l.PausedAt != nil || l.Attempts != 0 || !mesmoInstante(l.NextAttemptAt, prazo) {
			t.Errorf("desired %q, paused %v, attempts %d, next %v; queria absent, nil, 0, o prazo guardado",
				l.Desired, l.PausedAt, l.Attempts, l.NextAttemptAt)
		}
		if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts
			WHERE user_id = $1 AND result = 'cancelled' AND consumed_at IS NOT NULL`, p.UserID); n != 1 {
			t.Errorf("%d tentativas canceladas, queria 1", n)
		}
		if n := contarAdmin(t, `SELECT count(*) FROM audit_log WHERE action = 'discord.unlink_requested'
			AND user_id = $1 AND entity_id = $2 AND ip_hash IS NOT NULL`, p.UserID, id); n != 1 {
			t.Errorf("%d auditorias do desvínculo, queria 1", n)
		}

		clk.Advance(time.Minute)
		if _, err := svc.Unlink(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if de := exigirLinha(t, p.UserID); !reflect.DeepEqual(de, l) {
			t.Errorf("repetir mudou a linha:\nantes  %+v\ndepois %+v", l, de)
		}
		if n := auditorias(t, "discord.unlink_requested"); n != 1 {
			t.Errorf("%d auditorias depois de repetir, queria 1", n)
		}
	})
	t.Run("sem prazo agenda agora", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		semear(t, p.UserID, semente{discordID: discordIDDeA, observed: "present", semAgenda: true})
		svc, _ := novoServico(t, pool, novoDiscord())
		if _, err := svc.Unlink(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !mesmoInstante(l.NextAttemptAt, agora) {
			t.Errorf("next %v, queria agora", l.NextAttemptAt)
		}
	})
	t.Run("prazo vencido não é adiado", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		svc, _ := novoServico(t, pool, novoDiscord())
		vencido := agora.Add(-time.Hour)
		semear(t, p.UserID, semente{discordID: discordIDDeA, next: &vencido})
		if _, err := svc.Unlink(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if l := exigirLinha(t, p.UserID); !mesmoInstante(l.NextAttemptAt, agora) {
			t.Errorf("next %v, queria agora", l.NextAttemptAt)
		}
	})
	t.Run("sem vínculo é sucesso", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		svc, _ := novoServico(t, pool, novoDiscord())
		st, err := svc.Unlink(context.Background(), p)
		if err != nil || st.State != StateUnlinked {
			t.Errorf("Unlink sem vínculo: %+v, %v", st, err)
		}
		if n := auditorias(t, "discord.unlink_requested"); n != 0 {
			t.Errorf("%d auditorias sem vínculo, queria 0", n)
		}
	})
}

// A confirmação audita só na transição para present, e a remoção apagada
// também, as duas com IP nulo e na mesma transação da gravação.
func TestCargoConfirmadoGravaAuditoria(t *testing.T) {
	t.Run("transições", func(t *testing.T) {
		pool := testdb.New(t)
		p := novoPrincipal(t, pool)
		id := semear(t, p.UserID, semente{discordID: discordIDDeA})
		api := novoDiscord()
		api.membro(discordIDDeA, true, false, cargo)
		svc, clk := novoServico(t, pool, api)
		w := NewWorker(pool, api, clk)
		confirmacoes := func() int {
			return contarAdmin(t, `SELECT count(*) FROM audit_log WHERE action = 'discord.role_confirmed'
				AND user_id = $1 AND entity_id = $2 AND ip_hash IS NULL`, p.UserID, id)
		}
		rodada(t, w)
		if n := confirmacoes(); n != 1 {
			t.Errorf("%d auditorias da primeira confirmação, queria 1", n)
		}
		// Uma rodada que acha o cargo já presente (observed continua present)
		// não é transição: nada a auditar.
		if _, err := testdb.Admin(t).Exec(context.Background(),
			`UPDATE discord_links SET next_attempt_at = $2 WHERE id = $1`, id, agora); err != nil {
			t.Fatal(err)
		}
		rodada(t, w)
		if n := confirmacoes(); n != 1 {
			t.Errorf("%d auditorias depois da rodada sem transição, queria 1", n)
		}
		// A verificação volta o observado a unknown: a reconfirmação é uma
		// transição nova e é auditada.
		if _, err := svc.Check(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		rodada(t, w)
		if n := api.contar("GET"); n != 3 {
			t.Fatalf("%d GETs, queria 3 (a verificação reagenda)", n)
		}
		if n := confirmacoes(); n != 2 {
			t.Errorf("%d auditorias da confirmação, queria 2 (a reconfirmação depois do Check)", n)
		}
		if _, err := svc.Unlink(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		rodada(t, w)
		if n := contarAdmin(t, `SELECT count(*) FROM audit_log WHERE action = 'discord.unlinked_confirmed'
			AND user_id = $1 AND entity_id = $2 AND ip_hash IS NULL`, p.UserID, id); n != 1 {
			t.Errorf("%d auditorias da remoção, queria 1", n)
		}
	})
	for _, tc := range []struct{ nome, acao, desired string }{
		{"confirmação", "discord.role_confirmed", "present"},
		{"remoção", "discord.unlinked_confirmed", "absent"},
	} {
		t.Run("auditoria falha desfaz a "+tc.nome, func(t *testing.T) {
			pool := testdb.New(t)
			u := novoUsuario(t, pool)
			semear(t, u, semente{discordID: discordIDDeA, desired: tc.desired})
			antes := exigirLinha(t, u)
			if _, err := testdb.Admin(t).Exec(context.Background(), `
				CREATE FUNCTION falhar_auditoria() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'falha injetada'; END $$;
				CREATE TRIGGER falhar_auditoria BEFORE INSERT ON audit_log
				    FOR EACH ROW WHEN (NEW.action = '`+tc.acao+`') EXECUTE FUNCTION falhar_auditoria();`); err != nil {
				t.Fatal(err)
			}
			api := novoDiscord()
			api.membro(discordIDDeA, true, false, cargo)
			if tc.desired == "absent" {
				api.membro(discordIDDeA, false, false)
			}
			w, _ := novoWorker(t, pool, api)
			_ = w.RunOnce(context.Background())
			if l := exigirLinha(t, u); !reflect.DeepEqual(l, antes) {
				t.Errorf("a gravação ficou sem a auditoria:\nantes  %+v\ndepois %+v", antes, l)
			}
		})
	}
}

// A limpeza das tentativas roda no worker: as vencidas há mais de 24 h somem,
// a vencida há menos fica.
func TestLimpezaDasTentativasNoWorker(t *testing.T) {
	pool := testdb.New(t)
	p := novoPrincipal(t, pool)
	for nome, expira := range map[string]time.Time{
		"velha":   agora.Add(-25 * time.Hour),
		"recente": agora.Add(-23 * time.Hour),
	} {
		st, br := prova(nome)
		if _, err := testdb.Admin(t).Exec(context.Background(), `
			INSERT INTO discord_oauth_attempts (id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, uuid.New(), p.UserID, p.FamilyID, st, br, expira,
			expira.Add(-5*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := novoWorker(t, pool, novoDiscord())
	rodada(t, w)
	velha, _ := prova("velha")
	recente, _ := prova("recente")
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts WHERE state_hash = $1`, velha); n != 0 {
		t.Error("a tentativa vencida há 25 h ficou")
	}
	if n := contarAdmin(t, `SELECT count(*) FROM discord_oauth_attempts WHERE state_hash = $1`, recente); n != 1 {
		t.Error("a tentativa vencida há 23 h sumiu")
	}
}

// Check e Unlink conferem a família viva na própria transação, com a trava
// das sessões, como o Complete: com a família revogada depois do middleware,
// dão ErrSessionGone e a linha fica intacta (rollback).
func TestCheckEUnlinkExigemFamiliaVivaNaTransacao(t *testing.T) {
	for _, caso := range []struct {
		nome string
		op   func(*LinkService, context.Context, Principal) (Status, error)
	}{
		{"check", (*LinkService).Check},
		{"unlink", (*LinkService).Unlink},
	} {
		t.Run(caso.nome, func(t *testing.T) {
			pool := testdb.New(t)
			p := novoPrincipal(t, pool)
			semear(t, p.UserID, semente{discordID: discordIDDeA, observed: "present", semAgenda: true})
			antes := exigirLinha(t, p.UserID)
			if _, err := testdb.Admin(t).Exec(context.Background(),
				`UPDATE sessions SET revoked_at = now() WHERE family_id = $1`, p.FamilyID); err != nil {
				t.Fatal(err)
			}
			svc, _ := novoServico(t, pool, novoDiscord())
			if _, err := caso.op(svc, context.Background(), p); !errors.Is(err, ErrSessionGone) {
				t.Fatalf("%s com a família revogada deu %v, queria ErrSessionGone", caso.nome, err)
			}
			if l := exigirLinha(t, p.UserID); !reflect.DeepEqual(l, antes) {
				t.Errorf("a linha mudou:\nantes  %+v\ndepois %+v", antes, l)
			}
			if n := auditorias(t, acaoDesvinculoPedido); n != 0 {
				t.Errorf("%d auditorias do desvínculo, queria 0", n)
			}
		})
	}
}

// Pending: só os estados com trabalho do worker agendado.
func TestStatusPendenteSoComTrabalho(t *testing.T) {
	for estado, quer := range map[State]bool{
		StateRolePending: true, StateRemovalPending: true,
		StateUnavailable: false, StateUnlinked: false, StateAwaitingMember: false,
		StateAwaitingScreening: false, StateConfirmed: false, StatePaused: false,
	} {
		if got := (Status{State: estado}).Pending(); got != quer {
			t.Errorf("%q: Pending %v, queria %v", estado, got, quer)
		}
	}
}
