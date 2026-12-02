package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/observability"
)

// userStoreFake implementa apenas o método de auth.UserStore exercitado por
// tentarRehashCom; qualquer outra chamada falha explicitamente via nil
// interface.
type userStoreFake struct {
	auth.UserStore

	chamadasRehash int
	ultimoUserID   uuid.UUID
	ultimoOldHash  string
	ultimoNewHash  string

	rehashTrocou bool
	rehashErr    error
}

func (f *userStoreFake) RehashPassword(_ context.Context, userID uuid.UUID, oldHash, newHash string) (bool, error) {
	f.chamadasRehash++
	f.ultimoUserID = userID
	f.ultimoOldHash = oldHash
	f.ultimoNewHash = newHash
	return f.rehashTrocou, f.rehashErr
}

// capturarLogsJSON substitui slog.Default por um handler JSON em memória e
// restaura o logger original em t.Cleanup. Por mexer em estado global, os
// testes que a chamam não devem usar t.Parallel.
func capturarLogsJSON(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(original) })
	return &buf
}

func decodificarLogsJSON(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var linhas []map[string]any
	for linha := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if linha == "" {
			continue
		}
		var reg map[string]any
		if err := json.Unmarshal([]byte(linha), &reg); err != nil {
			t.Fatalf("linha de log não é JSON válido (%v): %q", err, linha)
		}
		linhas = append(linhas, reg)
	}
	return linhas
}

func TestTentarRehash(t *testing.T) {
	const (
		hashAtual = "$argon2id$v=19$m=19456,t=2,p=1$saltantigo$hashantigosegredo"
		hashNovo  = "$argon2id$v=19$m=65536,t=3,p=1$saltnovo$hashnovosegredo"
		senha     = "senha-super-secreta-nao-pode-vazar"
		traceID   = "trace-rehash-411"
	)
	userID := uuid.MustParse("11111111-2222-3333-4444-555555555555")

	t.Run("falha de gerarHash com contexto ativo registra ERROR sem vazar senha ou hash e não chama RehashPassword", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{}
		h := &AuthHandlers{users: store}
		ctx := observability.WithTraceID(context.Background(), traceID)

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return "", auth.ErrArgon2Busy
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 0 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 0", store.chamadasRehash)
		}

		logs := decodificarLogsJSON(t, buf)
		if len(logs) != 1 {
			t.Fatalf("esperava 1 registro de log, veio %d: %s", len(logs), buf.String())
		}
		reg := logs[0]
		if reg["level"] != "ERROR" {
			t.Errorf("level = %v, esperava ERROR", reg["level"])
		}
		if reg["msg"] != "calcular novo hash de senha" {
			t.Errorf("msg = %v, esperava %q", reg["msg"], "calcular novo hash de senha")
		}
		if reg["user_id"] != userID.String() {
			t.Errorf("user_id = %v, esperava %q", reg["user_id"], userID.String())
		}
		if reg["trace_id"] != traceID {
			t.Errorf("trace_id = %v, esperava %q", reg["trace_id"], traceID)
		}
		if strings.Contains(buf.String(), senha) || strings.Contains(buf.String(), hashAtual) || strings.Contains(buf.String(), hashNovo) {
			t.Errorf("log vazou senha ou hash: %s", buf.String())
		}
	})

	t.Run("falha de gerarHash com context.Canceled e ctx cancelado registra INFO cliente desistiu", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{}
		h := &AuthHandlers{users: store}
		ctx, cancela := context.WithCancel(observability.WithTraceID(context.Background(), traceID))
		cancela()

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return "", fmt.Errorf("argon2: %w", context.Canceled)
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 0 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 0", store.chamadasRehash)
		}

		logs := decodificarLogsJSON(t, buf)
		if len(logs) != 1 {
			t.Fatalf("esperava 1 registro de log, veio %d: %s", len(logs), buf.String())
		}
		reg := logs[0]
		if reg["level"] != "INFO" {
			t.Errorf("level = %v, esperava INFO", reg["level"])
		}
		msg, _ := reg["msg"].(string)
		if !strings.Contains(msg, "cliente desistiu") || !strings.Contains(msg, "calcular novo hash de senha") {
			t.Errorf("msg = %q, esperava conter operação e \"cliente desistiu\"", msg)
		}
		if reg["user_id"] != userID.String() {
			t.Errorf("user_id = %v, esperava %q", reg["user_id"], userID.String())
		}
		if reg["trace_id"] != traceID {
			t.Errorf("trace_id = %v, esperava %q", reg["trace_id"], traceID)
		}
	})

	t.Run("falha de gerarHash com context.Canceled e ctx ainda ativo registra ERROR", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{}
		h := &AuthHandlers{users: store}
		ctx := observability.WithTraceID(context.Background(), traceID)

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return "", fmt.Errorf("subrotina cancelada: %w", context.Canceled)
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 0 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 0", store.chamadasRehash)
		}

		logs := decodificarLogsJSON(t, buf)
		if len(logs) != 1 {
			t.Fatalf("esperava 1 registro de log, veio %d: %s", len(logs), buf.String())
		}
		if logs[0]["level"] != "ERROR" {
			t.Errorf("level = %v, esperava ERROR", logs[0]["level"])
		}
	})

	t.Run("falha de RehashPassword com contexto ativo registra ERROR sem vazar senha ou hash", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{rehashErr: errors.New("conexão recusada")}
		h := &AuthHandlers{users: store}
		ctx := observability.WithTraceID(context.Background(), traceID)

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return hashNovo, nil
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 1 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 1", store.chamadasRehash)
		}
		if store.ultimoUserID != userID || store.ultimoOldHash != hashAtual || store.ultimoNewHash != hashNovo {
			t.Errorf("argumentos de RehashPassword = (%s, %q, %q), esperava (%s, %q, %q)",
				store.ultimoUserID, store.ultimoOldHash, store.ultimoNewHash, userID, hashAtual, hashNovo)
		}

		logs := decodificarLogsJSON(t, buf)
		if len(logs) != 1 {
			t.Fatalf("esperava 1 registro de log, veio %d: %s", len(logs), buf.String())
		}
		reg := logs[0]
		if reg["level"] != "ERROR" {
			t.Errorf("level = %v, esperava ERROR", reg["level"])
		}
		if reg["msg"] != "regravar hash de senha" {
			t.Errorf("msg = %v, esperava %q", reg["msg"], "regravar hash de senha")
		}
		if reg["user_id"] != userID.String() {
			t.Errorf("user_id = %v, esperava %q", reg["user_id"], userID.String())
		}
		if reg["trace_id"] != traceID {
			t.Errorf("trace_id = %v, esperava %q", reg["trace_id"], traceID)
		}
		if strings.Contains(buf.String(), senha) || strings.Contains(buf.String(), hashAtual) || strings.Contains(buf.String(), hashNovo) {
			t.Errorf("log vazou senha ou hash: %s", buf.String())
		}
	})

	t.Run("falha de RehashPassword com context.Canceled e ctx cancelado registra INFO", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{rehashErr: fmt.Errorf("exec: %w", context.Canceled)}
		h := &AuthHandlers{users: store}
		ctx, cancela := context.WithCancel(observability.WithTraceID(context.Background(), traceID))
		cancela()

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return hashNovo, nil
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 1 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 1", store.chamadasRehash)
		}

		logs := decodificarLogsJSON(t, buf)
		if len(logs) != 1 {
			t.Fatalf("esperava 1 registro de log, veio %d: %s", len(logs), buf.String())
		}
		reg := logs[0]
		if reg["level"] != "INFO" {
			t.Errorf("level = %v, esperava INFO", reg["level"])
		}
		msg, _ := reg["msg"].(string)
		if !strings.Contains(msg, "cliente desistiu") || !strings.Contains(msg, "regravar hash de senha") {
			t.Errorf("msg = %q, esperava conter operação e \"cliente desistiu\"", msg)
		}
		if reg["user_id"] != userID.String() {
			t.Errorf("user_id = %v, esperava %q", reg["user_id"], userID.String())
		}
		if reg["trace_id"] != traceID {
			t.Errorf("trace_id = %v, esperava %q", reg["trace_id"], traceID)
		}
	})

	t.Run("RehashPassword retornando (false, nil) mantém hashAtual e não registra log", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{rehashTrocou: false, rehashErr: nil}
		h := &AuthHandlers{users: store}
		ctx := observability.WithTraceID(context.Background(), traceID)

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return hashNovo, nil
		})

		if got != hashAtual {
			t.Fatalf("retorno = %q, esperava %q", got, hashAtual)
		}
		if store.chamadasRehash != 1 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 1", store.chamadasRehash)
		}
		if logs := decodificarLogsJSON(t, buf); len(logs) != 0 {
			t.Fatalf("esperava zero logs, veio %d: %s", len(logs), buf.String())
		}
	})

	t.Run("RehashPassword retornando (true, nil) devolve novo hash e não registra log", func(t *testing.T) {
		buf := capturarLogsJSON(t)
		store := &userStoreFake{rehashTrocou: true, rehashErr: nil}
		h := &AuthHandlers{users: store}
		ctx := observability.WithTraceID(context.Background(), traceID)

		got := h.tentarRehashCom(ctx, userID, hashAtual, senha, func(context.Context, string) (string, error) {
			return hashNovo, nil
		})

		if got != hashNovo {
			t.Fatalf("retorno = %q, esperava %q", got, hashNovo)
		}
		if store.chamadasRehash != 1 {
			t.Fatalf("RehashPassword foi chamado %d vezes, esperava 1", store.chamadasRehash)
		}
		if logs := decodificarLogsJSON(t, buf); len(logs) != 0 {
			t.Fatalf("esperava zero logs, veio %d: %s", len(logs), buf.String())
		}
	})
}

func TestTentarRehashDelegaParaHashPassword(t *testing.T) {
	const (
		hashAtual = "$argon2id$v=19$m=19456,t=2,p=1$saltantigo$hashantigosegredo"
		senha     = "senha-super-secreta-nao-pode-vazar"
		traceID   = "trace-rehash-delega"
	)
	userID := uuid.MustParse("11111111-2222-3333-4444-555555555555")

	buf := capturarLogsJSON(t)
	store := &userStoreFake{rehashTrocou: true}
	h := &AuthHandlers{users: store}
	ctx := observability.WithTraceID(context.Background(), traceID)

	got := h.tentarRehash(ctx, userID, hashAtual, senha)

	if got == hashAtual || !strings.HasPrefix(got, "$argon2id$") {
		t.Fatalf("retorno = %q, esperava novo hash argon2id diferente de %q", got, hashAtual)
	}
	if store.chamadasRehash != 1 {
		t.Fatalf("RehashPassword foi chamado %d vezes, esperava 1", store.chamadasRehash)
	}
	if store.ultimoNewHash != got {
		t.Errorf("newHash gravado = %q, esperava %q", store.ultimoNewHash, got)
	}
	if logs := decodificarLogsJSON(t, buf); len(logs) != 0 {
		t.Fatalf("esperava zero logs, veio %d: %s", len(logs), buf.String())
	}
}
