package middleware_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/observability"
)

var chaveIPDeTeste = []byte("chave-de-ip-sintetica-so-para-teste-32b")

// orcamentoGravado responde o que o teste manda e guarda o que recebeu.
type orcamentoGravado struct {
	espera    time.Duration
	permitido bool
	err       error

	balde  string
	chaves [][]byte
	aCada  time.Duration
	rajada int
}

func (o *orcamentoGravado) Gastar(_ context.Context, balde string, chave []byte, aCada time.Duration, rajada int) (time.Duration, bool, error) {
	o.balde, o.aCada, o.rajada = balde, aCada, rajada
	o.chaves = append(o.chaves, chave)
	return o.espera, o.permitido, o.err
}

var baldeDeTeste = middleware.BaldeIP{Nome: "login", PorMinuto: 10, Rajada: 5}

func pedirComOrcamento(o middleware.Orcamentos, remoto string) (*httptest.ResponseRecorder, bool) {
	chamado := false
	h := middleware.RateLimitIPCompartilhado(o, baldeDeTeste, middleware.Proxies{}, chaveIPDeTeste)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { chamado = true; w.WriteHeader(http.StatusNoContent) }))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = remoto
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, chamado
}

func TestSharedIPLimitPassesTheBucketRule(t *testing.T) {
	o := &orcamentoGravado{permitido: true}

	rec, chamado := pedirComOrcamento(o, "203.0.113.9:1234")

	if !chamado || rec.Code != http.StatusNoContent {
		t.Fatalf("permitido: %d, handler chamado = %v", rec.Code, chamado)
	}
	if o.balde != "login" || o.aCada != 6*time.Second || o.rajada != 5 {
		t.Errorf("regra recebida = (%q, %v, %d), queria (login, 6s, 5)", o.balde, o.aCada, o.rajada)
	}
}

func TestSharedIPLimitRequiresPositiveTokenInterval(t *testing.T) {
	maiorTaxa := min(int64(math.MaxInt), int64(time.Minute/time.Nanosecond))
	b := baldeDeTeste
	b.PorMinuto = int(maiorTaxa)
	o := &orcamentoGravado{permitido: true}
	t.Run("maior taxa válida", func(t *testing.T) {
		h := middleware.RateLimitIPCompartilhado(o, b, middleware.Proxies{}, chaveIPDeTeste)(http.NotFoundHandler())
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if quer := time.Minute / time.Duration(maiorTaxa); o.aCada != quer {
			t.Errorf("intervalo no orçamento = %v, queria %v", o.aCada, quer)
		}
	})

	// Em 32 bits, toda taxa positiva representável produz intervalo positivo.
	if maiorTaxa == int64(math.MaxInt) {
		return
	}
	t.Run("taxa que reduz o intervalo a zero", func(t *testing.T) {
		b.PorMinuto++
		defer func() {
			motivo, _ := recover().(string)
			if !strings.Contains(motivo, "BaldeIP.PorMinuto") {
				t.Errorf("montagem com taxa %d: panic = %q, queria recusa de BaldeIP.PorMinuto", b.PorMinuto, motivo)
			}
		}()
		middleware.RateLimitIPCompartilhado(o, b, middleware.Proxies{}, chaveIPDeTeste)
	})
}

// O orçamento recebe o HMAC da origem, e não o IP: é o que vai para o banco.
// Endereços do mesmo /64 caem na mesma chave.
func TestSharedIPLimitKeysByTheKeyedHashOfTheOrigin(t *testing.T) {
	o := &orcamentoGravado{permitido: true}

	pedirComOrcamento(o, "203.0.113.9:1234")
	pedirComOrcamento(o, "[2001:db8:1:2::a]:1234")
	pedirComOrcamento(o, "[2001:db8:1:2::b]:1234")

	if want := crypto.HashIP(chaveIPDeTeste, "203.0.113.9"); !bytes.Equal(o.chaves[0], want) {
		t.Errorf("chave do IPv4 = %x, queria o HMAC da origem %x", o.chaves[0], want)
	}
	if bytes.Contains(o.chaves[0], []byte("203.0.113.9")) {
		t.Error("o IP foi para o orçamento em claro")
	}
	if !bytes.Equal(o.chaves[1], o.chaves[2]) {
		t.Error("dois endereços do mesmo /64 ganharam chaves diferentes")
	}
}

func TestSharedIPLimitRefusesWithRetryAfterRoundedUp(t *testing.T) {
	o := &orcamentoGravado{espera: 2100 * time.Millisecond}

	rec, chamado := pedirComOrcamento(o, "203.0.113.9:1234")

	if chamado {
		t.Error("o handler rodou com o balde vazio")
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("recusado: %d, queria 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "3" {
		t.Errorf("Retry-After = %q, queria 3", got)
	}
	if !strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Errorf("corpo sem rate_limited: %s", rec.Body.String())
	}
}

// Sem resposta do orçamento, a requisição para (falha fechado), com o erro
// interno genérico, e o log não leva o IP.
func TestSharedIPLimitFailsClosedWithoutLoggingTheIP(t *testing.T) {
	var log bytes.Buffer
	anterior := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(anterior) })
	o := &orcamentoGravado{err: errors.New("banco fora")}

	rec, chamado := pedirComOrcamento(o, "203.0.113.9:1234")

	if chamado {
		t.Error("o handler rodou sem resposta do orçamento")
	}
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
		t.Errorf("sem orçamento: %d %s, queria 500 internal_error", rec.Code, rec.Body.String())
	}
	if !strings.Contains(log.String(), "banco fora") {
		t.Errorf("o erro não foi para o log: %s", log.String())
	}
	if strings.Contains(log.String(), "203.0.113.9") || strings.Contains(rec.Body.String(), "203.0.113.9") {
		t.Error("o IP vazou no log ou na resposta")
	}
}

// A versão em memória é de um processo só: duas instâncias não dividem nada.
// A mesma instância divide o balde entre handlers.
func TestInMemoryBudgetsShareOnlyWithinOneInstance(t *testing.T) {
	ctx := t.Context()
	uma := middleware.NovosOrcamentosEmMemoria(ctx, relogioParado())
	for range baldeDeTeste.Rajada {
		pedirComOrcamento(uma, "203.0.113.9:1234")
	}
	if rec, _ := pedirComOrcamento(uma, "203.0.113.9:1234"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("a mesma instância além da rajada: %d, queria 429", rec.Code)
	}
	if rec, _ := pedirComOrcamento(middleware.NovosOrcamentosEmMemoria(ctx, relogioParado()), "203.0.113.9:1234"); rec.Code != http.StatusNoContent {
		t.Errorf("outra instância: %d, queria 204", rec.Code)
	}
}

func relogioParado() *clock.Fake {
	return clock.NewFake(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC))
}

var (
	chaveJWTDeTeste = []byte("chave-jwt-sintetica-publica-somente-para-teste")
	baldeReenvio    = middleware.BaldeUsuario{Nome: "conta_reenvio", ACada: 10 * time.Minute, Rajada: 3}
	usuarioAna      = uuid.MustParse("01890000-0000-7000-8000-00000000000a")
	usuarioBia      = uuid.MustParse("01890000-0000-7000-8000-00000000000b")
	familiaDeTeste  = uuid.MustParse("01890000-0000-7000-8000-0000000000ff")
	ipCompartilhado = "203.0.113.9:1234"
)

// cadeiaDeUsuario é authn, o balde por usuário em o e um handler que conta as
// chamadas: uma "réplica" da rota.
func cadeiaDeUsuario(t *testing.T, o middleware.Orcamentos, chamadas *int) http.Handler {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*chamadas++
		w.WriteHeader(http.StatusNoContent)
	})
	return middleware.Authn(chaveJWTDeTeste, relogioParado())(
		middleware.RateLimitUserCompartilhado(o, baldeReenvio, chaveIPDeTeste)(next))
}

func pedirComo(t *testing.T, h http.Handler, usuario uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	token, err := auth.NewAccessToken(chaveJWTDeTeste, usuario, familiaDeTeste, relogioParado().Now())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email/resend", nil)
	req.RemoteAddr = ipCompartilhado
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Duas réplicas com o mesmo orçamento: os pedidos do mesmo usuário alternam
// entre elas, e o 4º (além da rajada 3, somada) recebe 429. Com o balde na
// memória de cada cadeia, cada réplica daria a rajada inteira.
func TestSharedUserBucketSpansInstances(t *testing.T) {
	o := middleware.NovosOrcamentosEmMemoria(t.Context(), relogioParado())
	var chamadas int
	replicas := []http.Handler{cadeiaDeUsuario(t, o, &chamadas), cadeiaDeUsuario(t, o, &chamadas)}

	for i := range baldeReenvio.Rajada {
		if rec := pedirComo(t, replicas[i%2], usuarioAna); rec.Code != http.StatusNoContent {
			t.Fatalf("pedido %d da rajada na réplica %d: %d, queria 204", i+1, i%2, rec.Code)
		}
	}
	rec := pedirComo(t, replicas[baldeReenvio.Rajada%2], usuarioAna)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4º pedido na outra réplica: %d, queria 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "600" {
		t.Errorf("Retry-After = %q, queria 600", got)
	}
	if chamadas != baldeReenvio.Rajada {
		t.Errorf("handler chamado %d vezes, queria %d", chamadas, baldeReenvio.Rajada)
	}
}

// Dois usuários atrás do mesmo IP não dividem fichas: a chave é o usuário.
func TestSharedUserBucketKeysByUserNotIP(t *testing.T) {
	o := middleware.NovosOrcamentosEmMemoria(t.Context(), relogioParado())
	var chamadas int
	h := cadeiaDeUsuario(t, o, &chamadas)

	for range baldeReenvio.Rajada {
		pedirComo(t, h, usuarioAna)
	}
	if rec := pedirComo(t, h, usuarioAna); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Ana além da rajada: %d, queria 429", rec.Code)
	}
	if rec := pedirComo(t, h, usuarioBia); rec.Code != http.StatusNoContent {
		t.Errorf("Bia, do mesmo IP, depois da Ana esgotar: %d, queria 204", rec.Code)
	}
}

// O orçamento recebe o nome e a regra do balde, e como chave o HMAC de
// "usuario:<uuid>" com a chave de IP: o UUID não vai em claro para o banco.
func TestSharedUserBucketKeyIsKeyedHashOfUser(t *testing.T) {
	o := &orcamentoGravado{permitido: true}
	var chamadas int

	pedirComo(t, cadeiaDeUsuario(t, o, &chamadas), usuarioAna)

	if o.balde != "conta_reenvio" || o.aCada != 10*time.Minute || o.rajada != 3 {
		t.Errorf("regra recebida = (%q, %v, %d), queria (conta_reenvio, 10m, 3)", o.balde, o.aCada, o.rajada)
	}
	if want := crypto.HashIP(chaveIPDeTeste, "usuario:"+usuarioAna.String()); len(o.chaves) != 1 || !bytes.Equal(o.chaves[0], want) {
		t.Errorf("chaves = %x, queria [%x]", o.chaves, want)
	}
}

// Sem resposta do orçamento, 500 internal e o handler não roda; sem usuário
// no contexto (montado sem authn), 401 e nada é gasto.
func TestSharedUserBucketFailsClosed(t *testing.T) {
	t.Run("orçamento com erro", func(t *testing.T) {
		o := &orcamentoGravado{err: errors.New("banco fora")}
		var chamadas int
		rec := pedirComo(t, cadeiaDeUsuario(t, o, &chamadas), usuarioAna)
		if chamadas != 0 {
			t.Error("o handler rodou sem resposta do orçamento")
		}
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
			t.Errorf("sem orçamento: %d %s, queria 500 internal_error", rec.Code, rec.Body.String())
		}
	})
	t.Run("sem usuário no contexto", func(t *testing.T) {
		o := &orcamentoGravado{permitido: true}
		chamado := false
		h := middleware.RateLimitUserCompartilhado(o, baldeReenvio, chaveIPDeTeste)(
			http.HandlerFunc(func(http.ResponseWriter, *http.Request) { chamado = true }))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/email/resend", nil))
		if chamado || rec.Code != http.StatusUnauthorized {
			t.Errorf("sem usuário: %d, handler chamado = %v; queria 401 sem handler", rec.Code, chamado)
		}
		if len(o.chaves) != 0 {
			t.Errorf("gastou %d fichas sem usuário", len(o.chaves))
		}
	})
}

// Reutilizar o mesmo balde em memória com regra idêntica não entra em pânico
// e compartilha o mesmo orçamento entre chamadas.
func TestInMemoryBudgetsAllowReuseWithIdenticalRuleAndShareBudget(t *testing.T) {
	o := middleware.NovosOrcamentosEmMemoria(t.Context(), relogioParado())

	for i := range 2 {
		_, permitido, err := o.Gastar(t.Context(), "balde_identico", []byte("chave-1"), 10*time.Second, 2)
		if err != nil {
			t.Fatalf("chamada %d retornou erro inesperado: %v", i+1, err)
		}
		if !permitido {
			t.Fatalf("chamada %d deveria ser permitida dentro da rajada 2", i+1)
		}
	}

	_, permitido, err := o.Gastar(t.Context(), "balde_identico", []byte("chave-1"), 10*time.Second, 2)
	if err != nil {
		t.Fatalf("3ª chamada retornou erro inesperado: %v", err)
	}
	if permitido {
		t.Error("3ª chamada deveria respeitar o orçamento compartilhado da rajada 2")
	}
}

// Reutilizar o mesmo nome de balde em memória com intervalo ou rajada diferente
// dispara panic imediato citando o nome do balde.
func TestInMemoryBudgetsPanicOnDivergentRuleForSameBucket(t *testing.T) {
	casos := []struct {
		nome       string
		balde      string
		novaACada  time.Duration
		novaRajada int
	}{
		{
			nome:       "aCada diferente",
			balde:      "balde_acada",
			novaACada:  5 * time.Second,
			novaRajada: 2,
		},
		{
			nome:       "rajada diferente",
			balde:      "balde_rajada",
			novaACada:  10 * time.Second,
			novaRajada: 3,
		},
	}

	for _, tc := range casos {
		t.Run(tc.nome, func(t *testing.T) {
			o := middleware.NovosOrcamentosEmMemoria(t.Context(), relogioParado())
			_, _, err := o.Gastar(t.Context(), tc.balde, []byte("chave"), 10*time.Second, 2)
			if err != nil {
				t.Fatalf("1ª chamada falhou: %v", err)
			}

			defer func() {
				motivo := recover()
				if motivo == nil {
					t.Fatalf("esperava panic ao reutilizar balde %q com regra divergente", tc.balde)
				}
				if !strings.Contains(fmt.Sprint(motivo), tc.balde) {
					t.Errorf("panic = %q, queria que citasse o nome do balde %q", motivo, tc.balde)
				}
			}()
			_, _, _ = o.Gastar(t.Context(), tc.balde, []byte("chave"), tc.novaACada, tc.novaRajada)
		})
	}
}

// Balde em memória exige intervalo e rajada estritamente positivos.
func TestInMemoryBudgetsPanicOnNonPositiveRule(t *testing.T) {
	casos := []struct {
		nome   string
		aCada  time.Duration
		rajada int
	}{
		{nome: "aCada zero", aCada: 0, rajada: 1},
		{nome: "aCada negativo", aCada: -time.Second, rajada: 1},
		{nome: "rajada zero", aCada: time.Second, rajada: 0},
		{nome: "rajada negativa", aCada: time.Second, rajada: -1},
	}

	for _, tc := range casos {
		t.Run(tc.nome, func(t *testing.T) {
			o := middleware.NovosOrcamentosEmMemoria(t.Context(), relogioParado())
			defer func() {
				if recover() == nil {
					t.Fatalf("esperava panic para (%v, %d)", tc.aCada, tc.rajada)
				}
			}()
			_, _, _ = o.Gastar(t.Context(), "balde_invalido", []byte("chave"), tc.aCada, tc.rajada)
		})
	}
}

// Erro context.Canceled com r.Context() cancelado desce para INFO sem vazar IP
// ou UUID e mantém resposta 500 fechada; com r.Context() ativo continua ERROR.
func TestSharedRateLimitLogsContextCanceledAsInfoOnlyWhenClientAborted(t *testing.T) {
	const traceID = "trace-cancelamento-limite"
	const ipCliente = "203.0.113.9"

	type registroJSON struct {
		Level   string `json:"level"`
		Msg     string `json:"msg"`
		Balde   string `json:"balde"`
		TraceID string `json:"trace_id"`
	}

	executar := func(t *testing.T, porUsuario bool, cancelaCtx bool) (*httptest.ResponseRecorder, bool, bytes.Buffer) {
		t.Helper()
		var log bytes.Buffer
		anterior := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		t.Cleanup(func() { slog.SetDefault(anterior) })

		o := &orcamentoGravado{err: fmt.Errorf("consulta orçamento: %w", context.Canceled)}
		chamado := false
		proximo := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			chamado = true
			w.WriteHeader(http.StatusNoContent)
		})

		ctx, cancela := context.WithCancel(observability.WithTraceID(t.Context(), traceID))
		defer cancela()

		var h http.Handler
		var req *http.Request
		if porUsuario {
			h = middleware.Authn(chaveJWTDeTeste, relogioParado())(
				middleware.RateLimitUserCompartilhado(o, baldeReenvio, chaveIPDeTeste)(proximo))
			token, err := auth.NewAccessToken(chaveJWTDeTeste, usuarioAna, familiaDeTeste, relogioParado().Now())
			if err != nil {
				t.Fatal(err)
			}
			req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/email/resend", nil)
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			h = middleware.RateLimitIPCompartilhado(o, baldeDeTeste, middleware.Proxies{}, chaveIPDeTeste)(proximo)
			req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		}
		req.RemoteAddr = ipCliente + ":1234"
		if cancelaCtx {
			cancela()
		}
		req = req.WithContext(ctx)

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec, chamado, log
	}

	casos := []struct {
		nome          string
		porUsuario    bool
		cancelaCtx    bool
		baldeEsperado string
		nivelEsperado string
	}{
		{
			nome:          "IP com cliente cancelado grava INFO",
			porUsuario:    false,
			cancelaCtx:    true,
			baldeEsperado: baldeDeTeste.Nome,
			nivelEsperado: "INFO",
		},
		{
			nome:          "IP com contexto ativo grava ERROR",
			porUsuario:    false,
			cancelaCtx:    false,
			baldeEsperado: baldeDeTeste.Nome,
			nivelEsperado: "ERROR",
		},
		{
			nome:          "usuário com cliente cancelado grava INFO",
			porUsuario:    true,
			cancelaCtx:    true,
			baldeEsperado: baldeReenvio.Nome,
			nivelEsperado: "INFO",
		},
		{
			nome:          "usuário com contexto ativo grava ERROR",
			porUsuario:    true,
			cancelaCtx:    false,
			baldeEsperado: baldeReenvio.Nome,
			nivelEsperado: "ERROR",
		},
	}

	for _, tc := range casos {
		t.Run(tc.nome, func(t *testing.T) {
			rec, chamado, log := executar(t, tc.porUsuario, tc.cancelaCtx)

			if chamado {
				t.Error("o handler rodou apesar do erro no orçamento")
			}
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
				t.Errorf("resposta = %d %s, queria 500 internal_error", rec.Code, rec.Body.String())
			}
			if strings.Contains(log.String(), ipCliente) || strings.Contains(rec.Body.String(), ipCliente) {
				t.Error("o IP vazou no log ou na resposta")
			}
			if strings.Contains(log.String(), usuarioAna.String()) || strings.Contains(rec.Body.String(), usuarioAna.String()) {
				t.Error("o UUID do usuário vazou no log ou na resposta")
			}

			linhas := strings.Split(strings.TrimSpace(log.String()), "\n")
			if len(linhas) != 1 || linhas[0] == "" {
				t.Fatalf("esperava exatamente 1 registro de log, veio: %s", log.String())
			}
			var reg registroJSON
			if err := json.Unmarshal([]byte(linhas[0]), &reg); err != nil {
				t.Fatalf("log inválido %q: %v", linhas[0], err)
			}
			if reg.Level != tc.nivelEsperado {
				t.Errorf("nível do log = %q, queria %q (linha: %s)", reg.Level, tc.nivelEsperado, linhas[0])
			}
			if reg.Balde != tc.baldeEsperado {
				t.Errorf("balde no log = %q, queria %q", reg.Balde, tc.baldeEsperado)
			}
			if reg.TraceID != traceID {
				t.Errorf("trace_id no log = %q, queria %q", reg.TraceID, traceID)
			}
			if tc.cancelaCtx && !strings.Contains(reg.Msg, "cliente desistiu") {
				t.Errorf("mensagem = %q, esperava indicação de cliente desistiu", reg.Msg)
			}
		})
	}
}
