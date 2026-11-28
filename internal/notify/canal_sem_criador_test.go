package notify

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/incident"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// Quem criou o canal excluiu a conta: o canal fica no projeto com user_id NULL
// (00055), e a falha definitiva vai para a auditoria com user_id NULL. Um
// user_id inventado daria 23503 na FK de audit_log e a auditoria não entraria.
func TestDispatcherComCanalSemCriador(t *testing.T) {
	log := &logSeguro{}
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(antigo) })

	b := novaBancada(t, nil)
	ctx := context.Background()
	criador := uuid.Must(uuid.NewV7())
	if _, err := b.pool.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, 'x')`,
		criador, criador.String()+"@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	projeto := testdb.ProjetoPadrao(t, b.dono)
	testdb.Membro(t, projeto, criador, "member")

	canal := uuid.Must(uuid.NewV7())
	sealed, err := sealConfig(b.box, canal, webhookDeTeste)
	if err != nil {
		t.Fatal(err)
	}
	agora := b.clk.Now()
	err = storage.InProjectTx(ctx, b.pool, criador, projeto, func(q *db.Queries, _ tenancy.ProjectScope) error {
		return q.InsertChannel(ctx, db.InsertChannelParams{
			ID: canal, UserID: criador, ProjectID: projeto, Kind: string(KindDiscord), ConfigEnc: sealed,
			VerifiedAt: &agora, CreatedAt: agora,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	id := b.enfileirarPara(t, canal, incident.EventOpened)
	testdb.ApagarUsuario(t, criador)

	b.canal.respostas = []error{&SendError{Reason: ReasonRejected, Permanent: true}}
	b.despachar(t, 1)

	if s := b.estado(t, id).Status; s != string(statusFailed) {
		t.Errorf("status = %q; queria %q", s, statusFailed)
	}
	var n int
	if err := testdb.Admin(t).QueryRow(ctx, `
		SELECT count(*) FROM audit_log
		 WHERE action = 'notification.failed' AND entity = 'notif_channel' AND entity_id = $1 AND user_id IS NULL`,
		canal).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("auditorias notification.failed sem user_id = %d; queria 1", n)
	}
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("o desfecho do canal sem criador virou erro no log:\n%s", log)
	}
}
