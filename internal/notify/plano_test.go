package notify

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// encherCanais grava, por fora da RLS e do Create, n canais Discord de dono
// no projeto.
func encherCanais(t *testing.T, dono, projeto uuid.UUID, n int64) {
	t.Helper()
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO notif_channels (id, user_id, project_id, kind, config_enc, verified_at, created_at)
		SELECT gen_random_uuid(), $1, $2, 'discord', '\x01', now(), now()
		  FROM generate_series(1, $3::int) i`, dono, projeto, n); err != nil {
		t.Fatalf("encher %d canais: %v", n, err)
	}
}

// contarCanaisComoAdmin conta, por fora da RLS, os canais do projeto.
func contarCanaisComoAdmin(t *testing.T, projeto uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT count(*) FROM notif_channels WHERE project_id = $1`, projeto).Scan(&n); err != nil {
		t.Fatalf("contar canais do projeto %s: %v", projeto, err)
	}
	return n
}

// O operador fica com o teto de administração por projeto: com um canal a
// menos que ele, o próximo entra; o seguinte dá ErrLimitReached, sem mandar a
// mensagem de teste.
func TestOperatorChannelQuotaIsTenPerProject(t *testing.T) {
	b := novaBancadaCanais(t, true)
	ctx := context.Background()
	testdb.Operador(t, b.dono)
	teto := tenancy.LimitesDe(true).CanaisPorProjeto
	projeto := testdb.ProjetoPadrao(t, b.dono)
	encherCanais(t, b.dono, projeto, teto-1)

	if _, err := b.svc.Create(ctx, b.escopo(t, b.dono), ChannelInput{Kind: KindDiscord, URL: webhookValido}); err != nil {
		t.Fatalf("o %dº canal do operador foi recusado: %v", teto, err)
	}
	if _, err := b.svc.Create(ctx, b.escopo(t, b.dono), ChannelInput{Kind: KindDiscord, URL: webhookValido}); !errors.Is(err, ErrLimitReached) {
		t.Errorf("o %dº canal do operador deu %v, queria ErrLimitReached", teto+1, err)
	}
	if n := b.discord.quantos(); n != 1 {
		t.Errorf("%d mensagens de teste, queria 1: o canal recusado também recebeu", n)
	}
	if n := contarCanaisComoAdmin(t, projeto); n != teto {
		t.Errorf("%d canais depois da recusa, queria %d", n, teto)
	}
}
