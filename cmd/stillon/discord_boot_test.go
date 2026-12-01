package main

import (
	"context"
	"strings"
	"testing"

	"github.com/BipoXDXD/stillon/internal/config"
)

// comDiscordLigado liga as seis variáveis da vinculação num Config de teste,
// com IDs no formato do Discord e o convite dado.
func comDiscordLigado(cfg *config.Config, convite string) {
	cfg.DiscordOAuthClientID = "400000000000000001"
	cfg.DiscordOAuthClientSecret = "segredo-sintetico-do-cliente"
	cfg.DiscordBotToken = "credencial-sintetica-do-bot"
	cfg.DiscordGuildID = "600000000000000001"
	cfg.DiscordVerifiedRoleID = "700000000000000001"
	cfg.DiscordInviteURL = convite
}

// O convite inválido derruba o boot da API antes do banco, nomeando a
// variável e sem repetir o valor. O DSN inválido prova a ordem: se a
// validação viesse depois, o erro seria o da conexão.
func TestBootRecusaConviteDiscordInvalido(t *testing.T) {
	const canario = "canario-do-convite-777"
	for _, papel := range []config.Role{config.RoleAPI, config.RoleAll} {
		t.Run(string(papel), func(t *testing.T) {
			cfg := configDeTeste(t, papel, "postgres://ninguem@127.0.0.1:1/nada?connect_timeout=1")
			comDiscordLigado(cfg, "https://evil.test/"+canario)
			err := run(context.Background(), cfg)
			if err == nil || !strings.Contains(err.Error(), "DISCORD_INVITE_URL") {
				t.Fatalf("run = %v, queria o erro nomeando DISCORD_INVITE_URL", err)
			}
			if strings.Contains(err.Error(), canario) {
				t.Errorf("o erro repete o valor do convite: %v", err)
			}
		})
	}
}

// Ligada, a vinculação sai com o cliente real, o convite normalizado e o
// redirect de PUBLIC_BASE_URL; desligada, sem cliente nenhum.
func TestDiscordDoBootMontaAsOpcoes(t *testing.T) {
	cfg := configDeTeste(t, config.RoleAPI, "postgres://x")
	opts, api, err := discordDoBoot(cfg)
	if err != nil || opts.Enabled || api != nil {
		t.Fatalf("desligada: opts %+v, api %v, err %v; queria zero, nil, nil", opts, api, err)
	}

	cfg.PublicBaseURL = "https://stillon.example/"
	comDiscordLigado(cfg, "https://DISCORD.gg/stillon")
	opts, api, err = discordDoBoot(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if api == nil {
		t.Error("ligada sem o cliente do Discord")
	}
	if !opts.Enabled || opts.ClientID != cfg.DiscordOAuthClientID || opts.GuildID != cfg.DiscordGuildID ||
		opts.RoleID != cfg.DiscordVerifiedRoleID {
		t.Errorf("opções %+v não batem com a configuração", opts)
	}
	if quer := "https://stillon.example/api/v1/oauth/discord/callback"; opts.RedirectURL != quer {
		t.Errorf("RedirectURL = %q, queria %q", opts.RedirectURL, quer)
	}
	if quer := "https://discord.gg/stillon"; opts.InviteURL.String() != quer {
		t.Errorf("convite %q, queria %q", opts.InviteURL, quer)
	}
}
