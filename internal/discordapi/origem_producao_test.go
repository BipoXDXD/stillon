//go:build !e2e

package discordapi

import "testing"

// O binário comum fala só com o Discord de verdade: a origem é constante e
// não vem de variável de ambiente.
func TestOrigemDoBinarioComumEFixa(t *testing.T) {
	if got := origemDiscord(); got != "https://discord.com" {
		t.Errorf("origemDiscord() = %q, queria https://discord.com", got)
	}
}
