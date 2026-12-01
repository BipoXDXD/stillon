// Package discordapi fala com a API do Discord: a troca do code do OAuth pela
// identidade e as operações de bot sobre o cargo de verificado. Nenhum token
// sai do pacote, e nenhum erro carrega corpo, URL, cabeçalho ou segredo.
package discordapi

import "time"

// Identity é o que sobra do OAuth: o DiscordID canônico e o nome de exibição
// já normalizado. Os tokens do Discord são descartados na própria chamada.
type Identity struct {
	ID, DisplayName string
}

// Member é a leitura do membro no servidor. Exists falso é o 404 com o código
// 10007 (Unknown Member), não qualquer 404.
type Member struct {
	Exists, Pending bool
	Roles           []string
}

// FailureKind é a categoria de uma falha do Discord. É tudo o que o erro diz.
type FailureKind string

const (
	FailureRateLimited     FailureKind = "rate_limited"
	FailureUnauthorized    FailureKind = "unauthorized"
	FailureForbidden       FailureKind = "forbidden"
	FailureNotFound        FailureKind = "not_found" // 10007 no PUT/DELETE do cargo
	FailureConfig          FailureKind = "config"    // 10004, 10011 ou ID fora do formato
	FailureServer          FailureKind = "server"
	FailureTimeout         FailureKind = "timeout"
	FailureInvalidResponse FailureKind = "invalid_response"
)

// Failure é o único erro que o cliente devolve. RetryAfter só vale para
// FailureRateLimited: o maior entre o cabeçalho e o corpo, arredondado para
// cima, com teto de 24 h, e 0 quando os dois faltam.
type Failure struct {
	Kind       FailureKind
	RetryAfter time.Duration
}

// Error devolve só a categoria, de propósito: o erro chega a log e a
// last_failure, e nada da resposta pode ir junto.
func (e *Failure) Error() string { return "discord: " + string(e.Kind) }
