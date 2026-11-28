//go:build e2e

package discordapi

import (
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"

	"github.com/BipoXDXD/stillon/internal/prober/safedial"
)

// variavelOrigemE2E só existe no build com -tags e2e. O checar-imagem.sh
// procura este nome no binário da imagem e reprova se o achar.
const variavelOrigemE2E = "STILLON_E2E_DISCORD_ORIGEM"

var origemE2E = regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`)

// origemDiscord, no build E2E, aponta para o Discord falso da pilha de
// teste, e só aceita loopback IPv4 com porta: qualquer outra coisa encerra o
// processo antes de o cliente existir.
func origemDiscord() string {
	o := os.Getenv(variavelOrigemE2E)
	if !origemE2E.MatchString(o) {
		fmt.Fprintf(os.Stderr, "%s precisa ser http://127.0.0.1:<porta>\n", variavelOrigemE2E)
		os.Exit(2)
	}
	if _, err := netip.ParseAddrPort(strings.TrimPrefix(o, "http://")); err != nil {
		fmt.Fprintf(os.Stderr, "%s com porta inválida\n", variavelOrigemE2E)
		os.Exit(2)
	}
	return o
}

// clienteHTTP libera no safedial só a porta exata do Discord falso.
func clienteHTTP(origem string) *http.Client {
	return safedial.NewClientAllowing(prazoPorChamada, netip.MustParseAddrPort(strings.TrimPrefix(origem, "http://")))
}
