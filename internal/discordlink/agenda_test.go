package discordlink

import (
	"testing"
	"time"
)

// Backoff local: 10 s × 2^(n−1), com teto de 15 min. attempt < 1 vale 1, e um
// attempt enorme não estoura o deslocamento.
func TestNextAttemptTabela(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		quer    time.Duration
	}{
		{-3, 10 * time.Second},
		{0, 10 * time.Second},
		{1, 10 * time.Second},
		{2, 20 * time.Second},
		{3, 40 * time.Second},
		{4, 80 * time.Second},
		{5, 160 * time.Second},
		{6, 320 * time.Second},
		{7, 640 * time.Second},
		{8, 15 * time.Minute},
		{9, 15 * time.Minute},
		{10, 15 * time.Minute},
		{11, 15 * time.Minute},
		{12, 15 * time.Minute},
		{100, 15 * time.Minute},
	} {
		if got := nextAttempt(agora, tc.attempt, 0).Sub(agora); got != tc.quer {
			t.Errorf("attempt %d: atraso %v, queria %v", tc.attempt, got, tc.quer)
		}
	}
}

// O prazo do provedor vale quando é maior que o backoff local, e nunca o
// encurta.
func TestNextAttemptPreservesProviderWait(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		espera  time.Duration
		quer    time.Duration
	}{
		{1, 20 * time.Minute, 20 * time.Minute},
		{8, 5 * time.Second, 15 * time.Minute},
		{1, 48 * time.Hour, 24 * time.Hour},
	} {
		if got := nextAttempt(agora, tc.attempt, tc.espera).Sub(agora); got != tc.quer {
			t.Errorf("attempt %d com espera %v: atraso %v, queria %v", tc.attempt, tc.espera, got, tc.quer)
		}
	}
}

// RetryAt só aparece quando há um prazo que a pessoa espera: a pausa (quando
// Verificar participação volta a valer) ou uma falha com nova tentativa
// agendada. Um vínculo recém-agendado para agora, confirmado ou aguardando
// participação não tem prazo para mostrar.
func TestRetryAtSoComPrazoQueAPessoaEspera(t *testing.T) {
	ptr := func(t time.Time) *time.Time { return &t }
	falha := "server"
	for _, tc := range []struct {
		nome string
		l    linha
		quer *time.Time
	}{
		{"agendado sem falha", linha{Desired: "present", Observed: "unknown", NextAttemptAt: ptr(agora)}, nil},
		{"confirmado", linha{Desired: "present", Observed: "present"}, nil},
		{"com falha", linha{Desired: "present", NextAttemptAt: ptr(agora.Add(time.Minute)), LastFailure: &falha},
			ptr(agora.Add(time.Minute))},
		{"remoção com falha", linha{Desired: "absent", NextAttemptAt: ptr(agora.Add(time.Hour)), LastFailure: &falha},
			ptr(agora.Add(time.Hour))},
		{"pausado com prazo curto", linha{PausedAt: ptr(agora), NextAttemptAt: ptr(agora.Add(time.Minute)), LastFailure: &falha},
			ptr(agora.Add(15 * time.Minute))},
		{"pausado com prazo longo", linha{PausedAt: ptr(agora), NextAttemptAt: ptr(agora.Add(time.Hour)), LastFailure: &falha},
			ptr(agora.Add(time.Hour))},
	} {
		got := retryAtDaLinha(tc.l)
		if (got == nil) != (tc.quer == nil) || (got != nil && !got.Equal(*tc.quer)) {
			t.Errorf("%s: RetryAt %v, queria %v", tc.nome, got, tc.quer)
		}
	}
}
