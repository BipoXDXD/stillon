package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/config"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// tentativaVencida grava, por fora da RLS, uma tentativa OAuth vencida há
// dois dias: a primeira rodada do worker apaga (limpeza das tentativas).
func tentativaVencida(t *testing.T) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	admin := testdb.Admin(t)
	dono, id := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	if _, err := admin.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		dono, dono.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	estado, navegador := make([]byte, 32), make([]byte, 32)
	copy(estado, id[:])
	copy(navegador, dono[:])
	vencida := time.Now().Add(-48 * time.Hour)
	if _, err := admin.Exec(ctx, `
		INSERT INTO discord_oauth_attempts (id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)`, id, dono, uuid.New(), estado, navegador, vencida); err != nil {
		t.Fatal(err)
	}
	return id
}

func tentativaExiste(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM discord_oauth_attempts WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// O worker do Discord sobe com o papel API (e a vinculação ligada): a
// primeira rodada, logo no início, apaga a tentativa vencida. O papel prober
// não sobe o worker: depois do mesmo tempo, a tentativa continua lá.
func TestWorkerDoDiscordSoSobeNoPapelAPI(t *testing.T) {
	for _, caso := range []struct {
		papel  config.Role
		apagar bool
	}{
		{config.RoleAPI, true},
		{config.RoleProber, false},
	} {
		t.Run(string(caso.papel), func(t *testing.T) {
			testdb.New(t)
			id := tentativaVencida(t)
			cfg := configDeTeste(t, caso.papel, testdb.DSN(t))
			cfg.HTTPAddr, cfg.MetricsAddr, cfg.ShutdownGrace = portaLivre(t), portaLivre(t), time.Second
			cfg.PublicBaseURL = "https://stillon.example/"
			comDiscordLigado(cfg, "https://discord.gg/stillon")
			runCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fim := make(chan error, 1)
			go func() { fim <- run(runCtx, cfg) }()

			prazo := time.Now().Add(5 * time.Second)
			for tentativaExiste(t, id) && time.Now().Before(prazo) {
				time.Sleep(50 * time.Millisecond)
			}
			if apagou := !tentativaExiste(t, id); apagou != caso.apagar {
				t.Errorf("papel %s: tentativa vencida apagada = %v, queria %v", caso.papel, apagou, caso.apagar)
			}
			cancel()
			if err := <-fim; err != nil {
				t.Errorf("run: %v", err)
			}
		})
	}
}
