//go:build !e2e

package discordapi

import (
	"net/http"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

// origemDiscord é constante no binário comum: nenhuma variável de ambiente
// desvia o token do bot ou o client secret para outro endereço.
func origemDiscord() string { return "https://discord.com" }

// clienteHTTP usa o safedial, como o envio de e-mail: o host é fixo e
// confiável, e o processo não ganha um cliente sem guarda.
func clienteHTTP(string) *http.Client { return safedial.NewClient(prazoPorChamada) }
