package discordlink

import (
	"strings"
	"testing"
)

// O convite vai ao painel como link: só as duas formas oficiais passam, e o
// host sai em minúsculas. Cada recusa diz o motivo, para que remover uma
// validação apareça mesmo quando outra validação também recusaria o valor.
func TestParseInviteURL(t *testing.T) {
	aceitos := []struct{ raw, quer string }{
		{"https://discord.gg/StillOn-01", "https://discord.gg/StillOn-01"},
		{"https://discord.com/invite/abc123", "https://discord.com/invite/abc123"},
		{"https://DISCORD.GG/abc", "https://discord.gg/abc"},
		{"https://Discord.Com/invite/abc", "https://discord.com/invite/abc"},
	}
	for _, c := range aceitos {
		t.Run("aceita "+c.raw, func(t *testing.T) {
			u, err := ParseInviteURL(c.raw)
			if err != nil {
				t.Fatalf("recusado: %v", err)
			}
			if u.String() != c.quer {
				t.Errorf("String() = %q, queria %q", u.String(), c.quer)
			}
		})
	}

	recusados := []struct{ nome, raw, motivo string }{
		{"sem TLS", "http://discord.gg/abc", "https"},
		{"host parecido", "https://discord.gg.exemplo.com/abc", "host"},
		{"credencial", "https://usuario:senha@discord.gg/abc", "credenciais"},
		{"query", "https://discord.gg/abc?ref=1", "query"},
		{"porta", "https://discord.gg:443/abc", "porta"},
		{"fragmento", "https://discord.gg/abc#x", "fragmento"},
		{"discord.com sem /invite/", "https://discord.com/abc", "caminho"},
		{"sem código", "https://discord.gg/", "caminho"},
		{"/invite/ sem código", "https://discord.com/invite/", "caminho"},
		{"host com ponto final", "https://discord.gg./abc", "host"},
		{"IDN", "https://dіscord.gg/abc", "host"}, // "і" cirílico
		{"punycode", "https://xn--dscord-6ve.gg/abc", "host"},
		{"segmento a mais", "https://discord.gg/abc/def", "caminho"},
	}
	for _, c := range recusados {
		t.Run("recusa "+c.nome, func(t *testing.T) {
			u, err := ParseInviteURL(c.raw)
			if err == nil {
				t.Fatalf("aceito como %q", u.String())
			}
			if !strings.Contains(err.Error(), c.motivo) {
				t.Errorf("err = %q, queria o motivo %q", err, c.motivo)
			}
			if strings.Contains(err.Error(), c.raw) {
				t.Errorf("err repete o valor: %q", err)
			}
		})
	}
}
