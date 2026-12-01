package discordlink

import "time"

const (
	// atrasoInicial é o backoff da primeira falha; dobra a cada falha seguinte.
	atrasoInicial = 10 * time.Second
	// atrasoMaximo é o teto do backoff local.
	atrasoMaximo = 15 * time.Minute
	// esperaMaximaDoProvedor é o teto do Retry-After, contra valor absurdo.
	esperaMaximaDoProvedor = 24 * time.Hour
	// carenciaDaPausa é quanto a pausa dura antes de Verificar participação
	// poder retomá-la (a query DiscordLinkCheck repete o valor).
	carenciaDaPausa = 15 * time.Minute
)

// nextAttempt é o prazo da próxima tentativa depois da falha número attempt
// (attempt < 1 vale 1): o maior entre o backoff local, min(15 min, 10 s ×
// 2^(attempt−1)), e a espera pedida pelo provedor, com teto de 24 h. Nunca
// devolve now: o mínimo é 10 s.
func nextAttempt(now time.Time, attempt int, providerWait time.Duration) time.Time {
	if attempt < 1 {
		attempt = 1
	}
	atraso := atrasoMaximo
	// 10 s × 2^7 já passa de 15 min: daí em diante o deslocamento estouraria.
	if attempt <= 7 {
		atraso = min(atrasoMaximo, atrasoInicial<<(attempt-1))
	}
	return now.Add(max(atraso, min(providerWait, esperaMaximaDoProvedor)))
}

// retryAtDaLinha é o prazo que o painel mostra, só quando a pessoa espera por
// ele: pausado, quando Verificar participação volta a valer (15 min depois da
// pausa e não antes do prazo guardado); com uma falha pendente, a próxima
// tentativa. Um vínculo recém-agendado, confirmado ou aguardando participação
// não tem prazo a mostrar: next_attempt_at nele é agenda interna.
func retryAtDaLinha(l linha) *time.Time {
	switch {
	case l.PausedAt != nil:
		r := l.PausedAt.Add(carenciaDaPausa)
		if l.NextAttemptAt != nil && l.NextAttemptAt.After(r) {
			r = *l.NextAttemptAt
		}
		return &r
	case l.LastFailure != nil && l.NextAttemptAt != nil:
		r := *l.NextAttemptAt
		return &r
	default:
		return nil
	}
}
