package prober

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/semaphore"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/observability"
	"github.com/BipoXDXD/stillon/internal/prober/safedial"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/targetstate"
)

// MaxInFlight é o teto global de sondas simultâneas (spec §6.2). Sem ele,
// 500 alvos lentos seriam 500 goroutines presas em I/O de rede.
const MaxInFlight int32 = 64

const tickEvery = time.Second

// tickTimeout é o prazo de um Tick inteiro (reivindicar e medir a fila),
// espera por conexão do pool incluída: uma consulta presa não segura o
// despacho de todos os alvos, e o Tick seguinte tenta de novo.
// Fica ACIMA de tickEvery de propósito: o Ticker descarta os
// disparos perdidos, então um Tick lento só atrasa o seguinte, enquanto um
// prazo abaixo de 1 s transformaria um banco lento, mas vivo (pool disputado
// pelas gravações das sondas), num sondador parado.
const tickTimeout = 5 * time.Second

// reconcileEvery é o intervalo da reconciliação das métricas. Uma
// transição de incidente também dispara uma, sem esperar o intervalo.
const reconcileEvery = 30 * time.Second

// reconcileTimeout é o prazo de uma reconciliação. Ela divide o laço de Run
// com o Tick, então o prazo é curto: presa, ela custa no máximo alguns
// despachos, em vez de parar o sondador.
const reconcileTimeout = 5 * time.Second

// PersistTimeout é o prazo próprio de cada gravação de check. Uma sonda que
// termina no limite do grace de Stop ainda grava com este prazo, então Stop
// pode levar até grace + PersistTimeout. Exportado para que o wiring
// desconte esse tempo do orçamento de shutdown.
const PersistTimeout = 5 * time.Second

var errShutdown = errors.New("encerramento do sondador")

type Scheduler struct {
	pool        *pgxpool.Pool
	box         *crypto.Box
	clk         clock.Clock
	metrics     *Metrics
	client      *http.Client
	tcpDialer   *safedial.Dialer
	dnsResolver DNSResolver
	sem         *semaphore.Weighted
	max         int32
	detector    incident.Detector

	// Prazos das rodadas; campos para que os testes os encurtem.
	tickTimeout      time.Duration
	reconcileTimeout time.Duration

	// transicao avisa o laço de Run que um incidente abriu ou fechou, para
	// que incidents_open não espere a próxima reconciliação periódica.
	// Buffer de 1: avisos que chegam com um já pendente se fundem nele.
	transicao chan struct{}

	emVoo sync.WaitGroup
	// sondas é o contexto de TODAS as sondas, separado do ctx de Run. O
	// SIGTERM encerra o despacho na hora; as sondas em voo só são abortadas
	// quando o prazo de Stop acaba.
	sondas  context.Context
	abortar context.CancelCauseFunc

	// depoisDeLerValidade existe para o teste de sondas concorrentes do mesmo
	// alvo: roda entre ler a validade guardada e decidir se a substitui.
	depoisDeLerValidade func()

	// avisos grava os avisos de abertura e fechamento dos incidentes de alvo;
	// é sempre enfileirar, e só o teste da guarda do banco o troca. O
	// heartbeat não passa por aqui: chama enfileirar direto.
	avisos enfileirador

	// teto é o teto de requisições por host de destino; só o Tick o usa.
	teto *tetoPorHost
}

// avisoListaDaHospedagemVazia é a mensagem estável do aviso de boot, para
// busca e alerta no log.
const avisoListaDaHospedagemVazia = "lista da hospedagem vazia: a sonda alcança o IP público da própria máquina"

// New monta o agendador com o cliente de produção, guardado pelo safedial.
// Não há como passar outro cliente por aqui: TestNewUsesTheSSRFGuardedClient
// trava isso. hospedagem são as faixas da própria máquina
// (PROBE_BLOCKED_CIDRS), recusadas como as da lista fixa.
//
// A lista vazia não impede o sondador de subir (em produção o config.Load
// já recusa a lista vazia; o aviso cobre o dev): ela vira um aviso, uma vez
// por processo, e o gauge probe_blocked_cidrs em 0. New só é chamado no boot
// dos papéis que sondam.
func New(pool *pgxpool.Pool, box *crypto.Box, clk clock.Clock, m *Metrics, hospedagem []netip.Prefix) *Scheduler {
	m.blockedCIDRs.Set(float64(len(hospedagem)))
	if len(hospedagem) == 0 {
		slog.Warn(avisoListaDaHospedagemVazia, "var", "PROBE_BLOCKED_CIDRS")
	}
	s := newScheduler(pool, box, clk, m, safedial.NewClientBlocking(0, hospedagem), MaxInFlight)
	s.tcpDialer = safedial.NewDialer(hospedagem)
	return s
}

func newScheduler(pool *pgxpool.Pool, box *crypto.Box, clk clock.Clock, m *Metrics, client *http.Client, max int32) *Scheduler {
	sondas, abortar := context.WithCancelCause(context.Background())
	return &Scheduler{
		pool: pool, box: box, clk: clk, metrics: m, client: client,
		tcpDialer: safedial.NewDialer(nil), dnsResolver: net.DefaultResolver,
		sem: semaphore.NewWeighted(int64(max)), max: max,
		detector: incident.Default, transicao: make(chan struct{}, 1),
		sondas: sondas, abortar: abortar,
		tickTimeout: tickTimeout, reconcileTimeout: reconcileTimeout,
		avisos: enfileirar,
		teto:   novoTetoPorHost(RequisicoesPorHostPorMinuto, RajadaPorHost),
	}
}

// Run despacha a cada segundo até ctx acabar, e então chama Stop(grace).
// Reconcilia as métricas ao subir, a cada reconcileEvery e a cada
// transição de incidente.
func (s *Scheduler) Run(ctx context.Context, grace time.Duration) error {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	r := time.NewTicker(reconcileEvery)
	defer r.Stop()
	s.reconciliar(ctx)
	for {
		select {
		case <-ctx.Done():
			s.Stop(grace)
			return nil
		case <-t.C:
			if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				slog.Error("despachar sondas", "erro", err)
			}
		case <-r.C:
			s.reconciliar(ctx)
		case <-s.transicao:
			s.reconciliar(ctx)
		}
	}
}

func (s *Scheduler) reconciliar(ctx context.Context) {
	if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
		slog.Error("reconciliar métricas", "erro", err)
	}
}

// Reconcile apaga as séries de latência de alvos que não existem mais e
// atualiza incidents_open e o gauge heartbeat_events. A contagem de
// heartbeat_events não aborta o ciclo: se falhar, o gauge guarda o último
// valor e o erro só vai ao log.
//
// forget só roda sozinho quando o alvo some com uma sonda em voo. Apagar um
// alvo parado não passa pelo sondador, e com --role=api e --role=prober
// separados nem poderia: sem esta reconciliação, a série do alvo apagado
// vivia até o restart.
func (s *Scheduler) Reconcile(ctx context.Context) error {
	desligando := ctx // o recebido: o filho abaixo também acaba no prazo próprio
	ctx, cancel := context.WithTimeout(ctx, s.reconcileTimeout)
	defer cancel()
	vistos := s.metrics.alvosVistos()
	var existentes []uuid.UUID
	var abertos int64
	err := storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
		var err error
		if len(vistos) > 0 {
			if existentes, err = q.ExistingTargetIDs(ctx, vistos); err != nil {
				return err
			}
		}
		abertos, err = q.CountOpenIncidents(ctx)
		return err
	})
	if err != nil {
		return fmt.Errorf("reconciliar métricas: %w", err)
	}
	vivos := make(map[uuid.UUID]struct{}, len(existentes))
	for _, id := range existentes {
		vivos[id] = struct{}{}
	}
	for _, id := range vistos {
		if _, ok := vivos[id]; !ok {
			s.metrics.forget(id)
		}
	}
	s.metrics.incidentsOpen.Set(float64(abertos))

	// O tamanho do log é só uma métrica: se a contagem falhar, o ciclo já
	// cumpriu o que importa. O gauge fica com o último valor bom (um 0 falso
	// esconderia um log cheio) e o erro vai ao log, exceto no desligamento
	// (como em reconciliar), mas não no prazo próprio do ciclo.
	if eventos, err := contarEventosDeHeartbeat(ctx, s.pool); err != nil {
		if desligando.Err() == nil {
			slog.Error("contar eventos de heartbeat", "erro", err)
		}
	} else {
		s.metrics.heartbeatEvents.Set(float64(eventos))
	}
	return nil
}

// contarEventosDeHeartbeat devolve o tamanho exato do log de sinais, numa
// transação própria e curta para o JIT desligado não valer para mais nada.
func contarEventosDeHeartbeat(ctx context.Context, b storage.Beginner) (int64, error) {
	var total int64
	err := storage.InProberTx(ctx, b, func(q *db.Queries) error {
		var err error
		total, err = contarEventosSemJIT(ctx, q)
		return err
	})
	return total, err
}

// contarEventosSemJIT roda o count com o JIT desligado (SET LOCAL, que só vale
// dentro da transação de q). Sob a RLS a tabela inteira é lida em Seq Scan e
// conferida linha a linha contra heartbeats; o JIT entra a partir de uns 17 mil
// registros e passa a ser a maior parte do tempo da consulta, a cada 30 s. Sem
// ele o count continua exato e custa uma fração.
func contarEventosSemJIT(ctx context.Context, q *db.Queries) (int64, error) {
	if err := q.SetLocalJitOff(ctx); err != nil {
		return 0, err
	}
	return q.CountHeartbeatEvents(ctx)
}

// Tick reivindica até "vagas livres" alvos vencidos e dispara uma goroutine
// por alvo, exceto os que o teto por host adia. Devolve quantos disparou. O
// Tick inteiro tem o prazo tickTimeout; as sondas disparadas não herdam esse
// prazo.
func (s *Scheduler) Tick(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, s.tickTimeout)
	defer cancel()
	now := s.clk.Now()

	// As vagas vêm ANTES da reivindicação. Reivindicar grava o próximo
	// next_run_at; um alvo reivindicado sem vaga ficaria um intervalo
	// inteiro sem ser sondado.
	var vagas int32
	for vagas < s.max && s.sem.TryAcquire(1) {
		vagas++
	}

	var alvos []db.ClaimDueTargetsRow
	if vagas > 0 {
		err := storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
			var err error
			alvos, err = q.ClaimDueTargets(ctx, db.ClaimDueTargetsParams{Now: now, MaxRows: vagas})
			return err
		})
		if err != nil {
			// Todas as vagas voltam, e não só as que sobraram: um commit que
			// falha chega aqui com alvos já lidos, e nenhum deles foi
			// disparado.
			s.sem.Release(int64(vagas))
			return 0, fmt.Errorf("reivindicar alvos: %w", err)
		}
		// Guarda do semáforo. A CTE MATERIALIZED da reivindicação já impede
		// um lote maior que vagas; este corte fica porque o custo de errar
		// é derrubar o processo. Sem ele, a sobra ficaria
		// negativa, nada voltaria ao semáforo e cada goroutine faria
		// Release(1) de uma vaga que nunca foi tomada: o teto de 64 seria
		// furado e viria o panic "semaphore: released more than held", que
		// derruba o processo (em --role=all, a API junto). Os excedentes já
		// tiveram o next_run_at empurrado pela reivindicação, então só perdem
		// um intervalo.
		if len(alvos) > int(vagas) {
			slog.Error("reivindicação devolveu mais alvos que vagas; os excedentes ficam para o próximo intervalo",
				"vagas", vagas, "alvos", len(alvos))
			alvos = alvos[:vagas]
		}
		// A conta é em int: converter len() para int32 seria o G115 do gosec.
		if sobra := int(vagas) - len(alvos); sobra > 0 {
			s.sem.Release(int64(sobra))
		}
	}

	// O teto por host vem depois da reivindicação: é ela que diz quais alvos
	// sairiam agora. O adiado não vira check nem incidente, devolve a vaga na
	// hora e volta para quando a ficha do host chega
	// (TestHostThrottleDefersWithoutCheckOrIncident). Os adiados do mesmo host
	// saem escalonados, uma ficha depois do outro: no mesmo instante, todos
	// voltariam juntos a cada segundo, com um UPDATE por alvo e tomando as
	// vagas dos outros projetos (TestHostThrottleSpreadsDeferredWithinTick).
	var adiados []db.PostponeTargetParams
	naFila := map[string]int{}
	disparados := 0
	for _, a := range alvos {
		if host, espera, ok := s.reservarHost(a.URL, now); !ok {
			espera += time.Duration(naFila[host]) * s.teto.passo()
			naFila[host]++
			s.sem.Release(1)
			s.metrics.hostThrottled.Inc()
			adiados = append(adiados, db.PostponeTargetParams{ID: a.ID, NextRunAt: now.Add(espera)})
			continue
		}
		disparados++
		s.emVoo.Add(1)
		s.metrics.inflight.Inc()
		go func() {
			defer s.emVoo.Done()
			defer s.sem.Release(1)
			defer s.metrics.inflight.Dec()
			// Registrado por último, roda primeiro: segura o panic de uma
			// sonda, e os três defers acima rodam depois dele como numa
			// saída normal, devolvendo a vaga e o inflight. Sem isto, um
			// panic numa sonda derruba o processo inteiro. O log leva o alvo,
			// a pilha e o valor descrito sem dados, nunca a requisição.
			defer func() {
				if r := recover(); r != nil {
					slog.Error("panic na sonda", "target_id", a.ID,
						"panic", observability.DescreverPanic(r), "stack", string(debug.Stack()))
				}
			}()
			s.sondar(a, now)
		}()
	}

	var erros []error
	if err := adiar(ctx, s.pool, adiados); err != nil {
		// A reivindicação já empurrou o next_run_at: o adiado que não foi
		// gravado só perde um intervalo.
		erros = append(erros, fmt.Errorf("adiar %d alvos pelo teto por host: %w", len(adiados), err))
	}
	if err := s.medirFila(ctx, now); err != nil {
		erros = append(erros, fmt.Errorf("medir fila: %w", err))
	}
	return disparados, errors.Join(erros...)
}

// reservarHost gasta uma ficha do host de destino do alvo e devolve o host
// canônico, a chave do balde. URL que não abre ou host que não canonicaliza
// segue sem teto: a sonda o recusa adiante, como antes do teto. Os saltos de
// redirect não passam por aqui.
func (s *Scheduler) reservarHost(alvo string, agora time.Time) (host string, espera time.Duration, ok bool) {
	u, err := url.Parse(alvo)
	if err != nil {
		return "", 0, true
	}
	host, canonico := hostCanonico(u.Hostname())
	if !canonico {
		return "", 0, true
	}
	espera, ok = s.teto.Reservar(host, agora)
	return host, espera, ok
}

// adiar grava o next_run_at dos alvos que o teto por host segurou.
func adiar(ctx context.Context, b storage.Beginner, adiados []db.PostponeTargetParams) error {
	if len(adiados) == 0 {
		return nil
	}
	return storage.InProberTx(ctx, b, func(q *db.Queries) error {
		for _, p := range adiados {
			if err := q.PostponeTarget(ctx, p); err != nil {
				return err
			}
		}
		return nil
	})
}

// Stop espera as sondas em voo por até grace. Depois disso, aborta as que
// sobraram e espera que terminem, o que é rápido, porque o http.Client
// respeita o cancelamento. Sonda abortada não é gravada.
//
// Não chame Tick durante nem depois de Stop: Run para de despachar antes de
// chamá-lo.
func (s *Scheduler) Stop(grace time.Duration) {
	terminaram := make(chan struct{})
	go func() {
		s.emVoo.Wait()
		close(terminaram)
	}()
	select {
	case <-terminaram:
	case <-time.After(grace):
		s.abortar(errShutdown)
		<-terminaram
	}
}

func (s *Scheduler) sondar(a db.ClaimDueTargetsRow, checkedAt time.Time) {
	// Antes de abrir os headers: este alvo não vai à rede. Grava down, e não
	// só o log, para o dono ver que o monitoramento parou. A URL fica fora do
	// log, como em toda parte.
	if safedial.HostInstavelNoIDNA(a.URL) {
		slog.Warn("alvo recusado: o domínio do host depende da tabela do IDNA", "target_id", a.ID)
		res := Result{Status: StatusDown, ErrorKind: KindBlocked}
		s.metrics.observe(a.ID, res)
		s.gravar(a, checkedAt, res)
		return
	}

	spec, err := s.especificar(a)
	if err != nil {
		// Headers que não abrem são defeito NOSSO (chave trocada, linha
		// adulterada), não queda do alvo. Gravar down acusaria o alvo.
		slog.Error("preparar sonda", "target_id", a.ID, "erro", err)
		return
	}

	var res Result
	switch spec.Kind {
	case targets.KindTCP:
		res = ProbeTCP(s.sondas, s.tcpDialer, spec)
	case targets.KindDNS:
		res = ProbeDNS(s.sondas, s.dnsResolver, spec)
	default:
		res = Probe(s.sondas, s.client, spec)
	}

	// O shutdown se reconhece pela CAUSA do contexto, nunca
	// pelo erro da sonda: com WithCancelCause, o erro devolvido é a própria
	// causa, e errors.Is(err, context.Canceled) é false.
	if errors.Is(context.Cause(s.sondas), errShutdown) {
		return
	}
	s.metrics.observe(a.ID, res)
	s.gravar(a, checkedAt, res)
}

func (s *Scheduler) especificar(a db.ClaimDueTargetsRow) (Spec, error) {
	kind := targets.TargetKind(cmp.Or(a.Kind, string(targets.KindHTTP)))
	spec := Spec{
		Kind:           kind,
		URL:            a.URL,
		Method:         a.Method,
		Timeout:        time.Duration(a.TimeoutMS) * time.Millisecond,
		ExpectedStatus: int(a.ExpectedStatus),
	}
	if a.DnsRecordType != nil {
		spec.DNSRecordType = *a.DnsRecordType
	}
	if a.DnsExpected != nil {
		spec.DNSExpected = *a.DnsExpected
	}
	if a.DegradedThresholdMS != nil {
		spec.DegradedThreshold = time.Duration(*a.DegradedThresholdMS) * time.Millisecond
	}
	if kind == targets.KindHTTP {
		headers, err := targets.OpenHeaders(s.box, a.ID, a.HeadersEnc)
		if err != nil {
			return Spec{}, err
		}
		spec.Headers = headers
		if spec.Content, err = regraDaSonda(a.ContentMode, a.ContentValue, a.ContentJsonPointer); err != nil {
			return Spec{}, err
		}
	}
	return spec, nil
}

// regraDaSonda prepara para a sonda a regra das três colunas de targets; sem
// regra, nil. O cadastro e o CHECK de targets só deixam gravar ponteiro que
// ParseJSONPointer aceita, então o erro é defeito nosso, e quem chama o trata
// como os headers que não abrem: log, sem gravar down.
func regraDaSonda(mode, value, pointer *string) (*RegraDaSonda, error) {
	regra := targets.RuleFromColumns(mode, value, pointer)
	if regra == nil {
		return nil, nil
	}
	r := &RegraDaSonda{Mode: regra.Mode, Value: []byte(regra.Value)}
	if regra.JSONPointer != "" {
		tokens, err := targets.ParseJSONPointer(regra.JSONPointer)
		if err != nil {
			return nil, fmt.Errorf("ler o ponteiro JSON da regra: %w", err)
		}
		r.Pointer = tokens
	}
	return r, nil
}

// gravar persiste o check, avalia a histerese e guarda a validade do
// certificado na MESMA transação: ou o check e o estado do alvo ficam
// gravados juntos, ou nenhum dos dois.
func (s *Scheduler) gravar(a db.ClaimDueTargetsRow, em time.Time, res Result) {
	// Contexto próprio: a sonda terminou, e o resultado vale mesmo com o
	// processo encerrando.
	ctx, cancel := context.WithTimeout(context.Background(), PersistTimeout)
	defer cancel()

	id, err := uuid.NewV7()
	if err != nil {
		slog.Error("gerar id de check", "erro", err)
		return
	}
	p := paramsDoCheck(id, a.ID, em, res)

	var acao incident.Action
	err = storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
		if err := conferirSonda(ctx, q, a); err != nil {
			return err
		}
		if err := q.InsertCheck(ctx, p); err != nil {
			return err
		}
		var emOrdem bool
		var err error
		if acao, emOrdem, err = s.avaliar(ctx, q, a, em, res); err != nil {
			return err
		}
		// O check atrasado que o detector ignorou também não mexe na
		// validade: o certificado lido antes de uma renovação voltaria por
		// cima do renovado, com o observed_at velho. Se o atrasado trazia um
		// certificado pior (trocado por um que vence antes), a próxima sonda
		// em ordem lê o mesmo certificado e o grava.
		if res.CertNotAfter.IsZero() || !emOrdem {
			return nil
		}
		// Depois de avaliar: é a trava da histerese que serializa duas sondas
		// do mesmo alvo; a do alvo (FOR KEY SHARE) não as serializa.
		return s.guardarValidade(ctx, q, a, em, res.CertNotAfter)
	})
	s.registrarDesfecho(ctx, a.ID, err, acao)
}

// paramsDoCheck monta a linha de checks de uma sonda: StatusCode e ErrorKind
// ficam nil quando a sonda não os tem (sem resposta, ou não é down), e a
// latência é limitada à faixa do int32.
func paramsDoCheck(id, alvoID uuid.UUID, em time.Time, res Result) db.InsertCheckParams {
	p := db.InsertCheckParams{
		ID: id, TargetID: alvoID, CheckedAt: em,
		Status: string(res.Status), LatencyMS: int32Limitado(res.Latency.Milliseconds()),
		DnsMS: res.DNSMS, TcpMS: res.TCPMS, TlsMS: res.TLSMS, TtfbMS: res.TTFBMS,
	}
	if res.StatusCode != 0 {
		code := int32Limitado(int64(res.StatusCode))
		p.StatusCode = &code
	}
	if res.ErrorKind != "" {
		kind := string(res.ErrorKind)
		p.ErrorKind = &kind
	}
	return p
}

// registrarDesfecho dá o destino ao erro da transação de gravar: sonda velha,
// alvo pausado ou apagado são descartes esperados (log info ou métrica
// esquecida), e só o resto é erro. No sucesso, uma transição de incidente
// acorda o despachante de avisos sem bloquear a sonda.
func (s *Scheduler) registrarDesfecho(ctx context.Context, alvoID uuid.UUID, err error, acao incident.Action) {
	switch {
	case errors.Is(err, errSondaVelha):
		// O dono trocou a URL, o método ou a regra com a sonda em voo. Não é
		// erro: o resultado julga outra coisa.
		slog.Info("sonda descartada: o alvo mudou de URL, método ou regra de conteúdo durante a sonda", "target_id", alvoID)
	case errors.Is(err, errAlvoPausado):
		// Um alvo pausado não abre incidente: sem sonda, nada o fecharia, e o
		// aviso chegaria depois de o dono dizer que não quer monitorar.
		slog.Info("sonda descartada: o alvo foi pausado durante a sonda", "target_id", alvoID)
	case errors.Is(err, errAlvoSumido):
		// O dono apagou o alvo com a sonda em voo, visto pela trava do alvo.
		s.metrics.forget(alvoID)
	case err == nil:
		if acao != incident.ActionNone {
			select {
			case s.transicao <- struct{}{}:
			default:
			}
		}
	case pareceAlvoSumido(err) && s.alvoApagado(ctx, alvoID):
		// O dono apagou o alvo com a sonda em voo.
		// Não é erro, é o dono tendo mudado de ideia.
		s.metrics.forget(alvoID)
	default:
		// Com o alvo vivo, o 42501 ou o 23503 veio de outra tabela (um canal
		// apagado durante o enfileiramento, um GRANT ou uma RLS que
		// regrediu), e o rollback levou check, histerese e incidente: é erro.
		slog.Error("gravar check", "target_id", alvoID, "erro", err)
	}
}

// guardarValidade aplica a regra do pior certificado (substituirValidade) à
// validade lida em em e grava em target_tls só quando ela muda a linha.
// Precisa rodar com a trava da histerese do alvo já tomada.
func (s *Scheduler) guardarValidade(ctx context.Context, q *db.Queries, a db.ClaimDueTargetsRow, em, lida time.Time) error {
	var guardada *validadeGuardada
	atual, err := q.GetTargetTLS(ctx, a.ID)
	switch {
	case err == nil:
		guardada = &validadeGuardada{NotAfter: atual.NotAfter, ObservedAt: atual.ObservedAt}
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("ler validade do certificado: %w", err)
	}
	if s.depoisDeLerValidade != nil {
		s.depoisDeLerValidade()
	}

	intervalo := time.Duration(a.IntervalSec) * time.Second
	nova, mudou := substituirValidade(guardada, lida, em, intervalo)
	if !mudou {
		return nil
	}
	if err := q.SaveTargetTLS(ctx, db.SaveTargetTLSParams{
		TargetID: a.ID, NotAfter: nova.NotAfter, ObservedAt: nova.ObservedAt,
	}); err != nil {
		return fmt.Errorf("gravar validade do certificado: %w", err)
	}
	return nil
}

var (
	errSondaVelha  = errors.New("o alvo mudou de URL, método ou regra de conteúdo durante a sonda")
	errAlvoPausado = errors.New("o alvo foi pausado durante a sonda")
	errAlvoSumido  = errors.New("o alvo foi apagado durante a sonda")
)

// conferirSonda é o fencing da gravação: trava a linha do alvo e confere se
// ele segue ligado e se a URL, o método e a regra de conteúdo ainda são os da
// reivindicação. Um PATCH aberto é esperado, e o que vale é o que ele gravou.
// Uma troca de ida e volta (A, B, A) passa: a sonda foi de fato sobre o alvo
// atual, e a histerese zerada recomeça por um resultado dela.
func conferirSonda(ctx context.Context, q *db.Queries, a db.ClaimDueTargetsRow) error {
	atual, err := q.LockTargetProbeSpec(ctx, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAlvoSumido
	}
	if err != nil {
		return fmt.Errorf("conferir o alvo da sonda: %w", err)
	}
	if !atual.Enabled {
		return errAlvoPausado
	}
	regraDaReivindicacao := targets.RuleFromColumns(a.ContentMode, a.ContentValue, a.ContentJsonPointer)
	regraAtual := targets.RuleFromColumns(atual.ContentMode, atual.ContentValue, atual.ContentJsonPointer)
	if cmp.Or(atual.Kind, string(targets.KindHTTP)) != cmp.Or(a.Kind, string(targets.KindHTTP)) ||
		atual.URL != a.URL || atual.Method != a.Method || !regraAtual.Equal(regraDaReivindicacao) ||
		!ptrStringEqual(atual.DnsRecordType, a.DnsRecordType) ||
		!ptrStringEqual(atual.DnsExpected, a.DnsExpected) {
		return errSondaVelha
	}
	return nil
}

func ptrStringEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// avaliar aplica o check à histerese do alvo (spec §7) e, numa transição,
// abre ou fecha o incidente e enfileira as notificações (spec §8).
//
// A linha de target_health é travada antes de ler o incidente aberto: duas
// sondas do mesmo alvo gravando ao mesmo tempo passam aqui
// uma de cada vez, e a segunda vê o estado que a primeira gravou.
func (s *Scheduler) avaliar(ctx context.Context, q *db.Queries, a db.ClaimDueTargetsRow, em time.Time, res Result) (acao incident.Action, emOrdem bool, err error) {
	if err := q.EnsureTargetHealth(ctx, a.ID); err != nil {
		return incident.ActionNone, false, fmt.Errorf("criar histerese do alvo: %w", err)
	}
	h, err := q.LockTargetHealth(ctx, a.ID)
	if err != nil {
		return incident.ActionNone, false, fmt.Errorf("travar histerese do alvo: %w", err)
	}
	aberto, err := q.GetOpenIncident(ctx, a.ID)
	temAberto := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return incident.ActionNone, false, fmt.Errorf("buscar incidente aberto: %w", err)
	}

	anterior := recomecarAposLacuna(incident.State{
		ConsecutiveFailures:  h.ConsecutiveFailures,
		ConsecutiveSuccesses: h.ConsecutiveSuccesses,
		StreakSince:          storage.TimeOrZero(h.StreakSince),
		LastCheckedAt:        storage.TimeOrZero(h.LastCheckedAt),
		Open:                 temAberto,
	}, em, a.IntervalSec)
	emOrdem = anterior.Aceita(em)
	if emOrdem && res.Status == StatusDown {
		emManutencao, err := q.HasActiveMaintenanceForTarget(ctx, db.HasActiveMaintenanceForTargetParams{
			TargetID: a.ID,
			At:       em,
		})
		if err != nil {
			return incident.ActionNone, false, fmt.Errorf("verificar manutenção ativa do alvo: %w", err)
		}
		if emManutencao {
			if err := q.SaveTargetHealth(ctx, db.SaveTargetHealthParams{
				TargetID:             a.ID,
				ConsecutiveFailures:  0,
				ConsecutiveSuccesses: 0,
				StreakSince:          nil,
				LastCheckedAt:        em,
			}); err != nil {
				return incident.ActionNone, false, fmt.Errorf("gravar histerese do alvo: %w", err)
			}
			return incident.ActionNone, emOrdem, nil
		}
	}
	estado, acao := s.detector.Evaluate(anterior, paraDetector(em, res))

	// Depois de qualquer Evaluate os dois instantes estão preenchidos: um
	// check fora de ordem só é ignorado quando já houve um antes dele.
	desde := estado.StreakSince
	if err := q.SaveTargetHealth(ctx, db.SaveTargetHealthParams{
		TargetID:             a.ID,
		ConsecutiveFailures:  estado.ConsecutiveFailures,
		ConsecutiveSuccesses: estado.ConsecutiveSuccesses,
		StreakSince:          &desde,
		LastCheckedAt:        estado.LastCheckedAt,
	}); err != nil {
		return incident.ActionNone, false, fmt.Errorf("gravar histerese do alvo: %w", err)
	}

	switch acao {
	case incident.ActionOpen:
		id, err := uuid.NewV7()
		if err != nil {
			return acao, emOrdem, fmt.Errorf("gerar id de incidente: %w", err)
		}
		// Abrir só acontece num check down, que sempre tem error_kind.
		if err := q.OpenIncident(ctx, db.OpenIncidentParams{
			ID: id, TargetID: a.ID, StartedAt: estado.StreakSince, Cause: string(res.ErrorKind),
		}); err != nil {
			return acao, emOrdem, fmt.Errorf("abrir incidente: %w", err)
		}
		return acao, emOrdem, avisarAbertura(ctx, q, s.avisos, id, em)
	case incident.ActionClose:
		if _, err := q.ResolveIncident(ctx, db.ResolveIncidentParams{ID: aberto.ID, ResolvedAt: estado.StreakSince}); err != nil {
			return acao, emOrdem, fmt.Errorf("resolver incidente: %w", err)
		}
		return acao, emOrdem, avisarFechamento(ctx, q, s.avisos, aberto.ID, em)
	}
	return acao, emOrdem, nil
}

// lacunaMaxima é o maior intervalo entre dois checks em que as sequências
// ainda se somam: o mesmo prazo em que o último check deixa de dizer algo
// sobre o presente (targetstate.StaleIntervals), para o painel e a histerese
// não discordarem sobre quando um alvo ficou sem dados.
func lacunaMaxima(intervalSec int32) time.Duration {
	return targetstate.StaleIntervals * time.Duration(intervalSec) * time.Second
}

// recomecarAposLacuna zera os dois contadores quando o check chega depois de
// lacunaMaxima do último. Sem isso, um alvo com duas falhas
// que ficou pausado (ou cujo sondador ficou fora do ar) uma semana abriria
// incidente na primeira falha de volta, com started_at de uma semana atrás.
// Open fica como veio do banco (é a linha em incidents que manda), e
// LastCheckedAt também, para que a guarda de check fora de ordem do detector
// continue valendo. O detector segue puro: a regra depende do intervalo do
// alvo, que ele não conhece. Intervalo não positivo (a CHECK do banco não
// deixa) desliga a regra, em vez de zerar a cada check.
func recomecarAposLacuna(s incident.State, em time.Time, intervalSec int32) incident.State {
	if intervalSec <= 0 || s.LastCheckedAt.IsZero() || em.Sub(s.LastCheckedAt) <= lacunaMaxima(intervalSec) {
		return s
	}
	s.ConsecutiveFailures = 0
	s.ConsecutiveSuccesses = 0
	return s
}

// paraDetector traduz o resultado da sonda para o detector. Só down conta
// como falha; degraded conta como SUCESSO: zera a sequência de falhas e,
// somado a outros sucessos, fecha o incidente (spec §7.2).
func paraDetector(em time.Time, r Result) incident.ProbeResult {
	return incident.ProbeResult{Down: r.Status == StatusDown, At: em}
}

func (s *Scheduler) medirFila(ctx context.Context, now time.Time) error {
	return storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
		n, err := q.CountDueTargets(ctx, now)
		if err != nil {
			return err
		}
		s.metrics.queueDepth.Set(float64(n))
		return nil
	})
}

// alvoApagado relê targets para confirmar que o alvo sumiu. Se a releitura
// falha, a resposta é não: o erro original vai ao log como erro.
func (s *Scheduler) alvoApagado(ctx context.Context, id uuid.UUID) bool {
	var existentes []uuid.UUID
	err := storage.InProberTx(ctx, s.pool, func(q *db.Queries) error {
		var err error
		existentes, err = q.ExistingTargetIDs(ctx, []uuid.UUID{id})
		return err
	})
	if err != nil {
		slog.Error("conferir se o alvo sumiu", "target_id", id, "erro", err)
		return false
	}
	return len(existentes) == 0
}

// pareceAlvoSumido reconhece os códigos do INSERT de check para alvo
// apagado. O 42501 é a RLS de checks (o EXISTS no alvo falha) e chega ANTES
// da FK; o 23503 é a FK, mantida para o caso de a política um dia mudar
// (TestCheckForVanishedTargetFailsWithRLSCode). Os mesmos códigos vêm também
// do enfileiramento dos avisos, por isso quem chama confirma com alvoApagado.
func pareceAlvoSumido(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "42501" || pgErr.Code == "23503")
}

// int32Limitado converte com teto explícito, que é o que o gosec (G115)
// exige. Latência e status code cabem com folga; o teto é garantia.
func int32Limitado(v int64) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < 0 {
		return 0
	}
	return int32(v)
}
