package storage_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// A 00055 prepara a exclusão de conta (expand): o que a conta criou em projeto
// alheio fica, com user_id NULL (ON DELETE SET NULL), e apagar o titular sem
// apagar antes os projetos dele é recusado (ON DELETE RESTRICT).

// tabelasComCriador são as tabelas de recurso cujo user_id é quem criou a
// linha, e que a 00055 tornou anulável.
var tabelasComCriador = []string{"targets", "heartbeats", "notif_channels", "status_pages"}

// recursosDoMembro cria, em InProjectTx(membro, projeto), um alvo, um
// heartbeat, um canal e a página de status, e devolve os ids por tabela.
func recursosDoMembro(t *testing.T, pool *pgxpool.Pool, membro, projeto uuid.UUID) map[string]uuid.UUID {
	t.Helper()
	ctx := context.Background()
	ids := map[string]uuid.UUID{}
	for _, tabela := range tabelasComCriador {
		ids[tabela] = novoID()
	}
	err := storage.InProjectTx(ctx, pool, membro, projeto, func(q *db.Queries, _ tenancy.ProjectScope) error {
		if err := q.InsertTarget(ctx, db.InsertTargetParams{
			ID: ids["targets"], UserID: membro, ProjectID: projeto, Name: "API", URL: "https://exemplo.com",
			Method: "GET", IntervalSec: 60, TimeoutMS: 5000, ExpectedStatus: 200, Enabled: true,
			NextRunAt: agora, CreatedAt: agora,
		}); err != nil {
			return err
		}
		hb := ids["heartbeats"]
		periodo, token := int32(3600), sha256.Sum256(hb[:])
		if err := q.InsertHeartbeat(ctx, db.InsertHeartbeatParams{
			ID: ids["heartbeats"], UserID: membro, ProjectID: projeto, Name: "backup",
			PingTokenHash: token[:], PeriodSec: &periodo, GraceSec: 60, Enabled: true,
			CreatedAt: agora, DeadlineAt: agora.Add(time.Hour + time.Minute),
		}); err != nil {
			return err
		}
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: ids["notif_channels"], UserID: membro, ProjectID: projeto, Kind: "discord",
			ConfigEnc: []byte{1}, VerifiedAt: &agora, CreatedAt: agora,
		}); err != nil {
			return err
		}
		return q.InsertStatusPage(ctx, db.InsertStatusPageParams{
			ID: ids["status_pages"], UserID: membro, ProjectID: projeto,
			Slug: "equipe-" + ids["status_pages"].String()[:8], Title: "Equipe", Published: true, CreatedAt: agora,
		})
	})
	if err != nil {
		t.Fatalf("criar os recursos do membro: %v", err)
	}
	return ids
}

// erroPG devolve o *pgconn.PgError de err, ou falha o teste.
func erroPG(t *testing.T, err error, quer string) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != quer {
		t.Fatalf("erro = %v; queria SQLSTATE %s", err, quer)
	}
	return pgErr
}

// erroRestrict confere a recusa de uma FK ON DELETE RESTRICT pelo nome da
// restrição. O código muda com a versão: o Postgres 18 devolve
// restrict_violation (23001); o 17, foreign_key_violation (23503).
func erroRestrict(t *testing.T, err error, restricao string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || (pgErr.Code != "23001" && pgErr.Code != "23503") {
		t.Fatalf("erro = %v; queria SQLSTATE 23001 ou 23503", err)
	}
	if pgErr.ConstraintName != restricao {
		t.Errorf("restrição = %q; queria %s", pgErr.ConstraintName, restricao)
	}
}

func TestExcluirUsuarioAnulaUserIDDosRecursos(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, b, "member")
	ids := recursosDoMembro(t, pool, b, p)

	testdb.ApagarProjetosDoTitular(t, b)
	// Pelo pool da aplicação, sem escopo: a ação da FK é um UPDATE feito pelo
	// dono da tabela e não passa pela RLS (nem com FORCE). Se passasse, o
	// UPDATE não veria linha nenhuma e o DELETE daria 23503.
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, b); err != nil {
		t.Fatalf("apagar a conta do membro: %v", err)
	}

	admin := testdb.Admin(t)
	for _, tabela := range tabelasComCriador {
		var criador, projeto *uuid.UUID
		err := admin.QueryRow(ctx, `SELECT user_id, project_id FROM `+tabela+` WHERE id = $1`, ids[tabela]).
			Scan(&criador, &projeto)
		if errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: a linha sumiu com a conta de quem a criou", tabela)
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tabela, err)
		}
		if criador != nil || projeto == nil || *projeto != p {
			t.Errorf("%s: user_id = %v, project_id = %v; queria NULL e %s", tabela, criador, projeto, p)
		}
	}
	var vinculos int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM project_members WHERE user_id = $1`, b).Scan(&vinculos); err != nil {
		t.Fatal(err)
	}
	if vinculos != 0 {
		t.Errorf("project_members do membro apagado = %d; queria 0", vinculos)
	}
}

func TestGuardaUserIDAindaRecusaTroca(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	p := testdb.NovoProjeto(t, a, "Equipe")
	testdb.Membro(t, p, b, "member")
	alvo := recursosDoMembro(t, pool, b, p)["targets"]

	trocar := func(novo *uuid.UUID) error {
		return storage.InProjectPgxTx(ctx, pool, a, p, func(tx pgx.Tx, _ tenancy.ProjectScope) error {
			tag, err := tx.Exec(ctx, `UPDATE targets SET user_id = $1 WHERE id = $2`, novo, alvo)
			if err == nil && tag.RowsAffected() != 1 {
				t.Fatalf("UPDATE afetou %d linhas; queria 1 (a RLS escondeu o alvo?)", tag.RowsAffected())
			}
			return err
		})
	}
	recusado := func(nome string, err error) {
		t.Helper()
		pgErr := erroPG(t, err, "42501")
		if !strings.Contains(pgErr.Message, "não muda") {
			t.Errorf("%s: mensagem = %q; queria a da guarda do user_id", nome, pgErr.Message)
		}
	}

	recusado("trocar por A", trocar(&a))
	recusado("anular com o criador vivo", trocar(nil))

	testdb.ApagarUsuario(t, b)
	recusado("NULL para A depois da exclusão", trocar(&a))
}

func TestApagarTitularDiretoRecusa(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := novoUsuario(t, pool)
	projeto := testdb.ProjetoPadrao(t, a)
	alvo := novoAlvo(t, pool, a, agora)
	admin := testdb.Admin(t)

	// ON DELETE RESTRICT confere na hora, sem esperar o fim do comando.
	_, err := admin.Exec(ctx, `DELETE FROM users WHERE id = $1`, a)
	erroRestrict(t, err, "projects_titular_id_fkey")

	var projetos, alvos int
	if err := admin.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM projects WHERE id = $1), (SELECT count(*) FROM targets WHERE id = $2)`,
		projeto, alvo).Scan(&projetos, &alvos); err != nil {
		t.Fatal(err)
	}
	if projetos != 1 || alvos != 1 {
		t.Errorf("projetos = %d, alvos = %d; queria 1 e 1 (a recusa não leva nada)", projetos, alvos)
	}
}

// estadoDaExclusaoExpand descreve o que a 00055 muda: a nulidade das quatro
// colunas, a definição das cinco FKs, o corpo das duas funções e as políticas
// de projects.
func estadoDaExclusaoExpand(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `
		SELECT concat_ws(E'\n',
		  (SELECT string_agg(attrelid::regclass || '.user_id notnull=' || attnotnull, ', ' ORDER BY attrelid::regclass::text)
		     FROM pg_attribute
		    WHERE attname = 'user_id'
		      AND attrelid IN ('targets'::regclass, 'heartbeats'::regclass,
		                       'notif_channels'::regclass, 'status_pages'::regclass)),
		  (SELECT string_agg(conname || ': ' || pg_get_constraintdef(oid), E'\n' ORDER BY conname)
		     FROM pg_constraint
		    WHERE conname IN ('targets_user_id_fkey', 'heartbeats_user_id_fkey', 'notif_channels_user_id_fkey',
		                      'status_pages_user_id_fkey', 'projects_titular_id_fkey')),
		  (SELECT string_agg(proname || ' [' || coalesce(array_to_string(proconfig, ','), '') || ']: ' || prosrc, E'\n' ORDER BY proname)
		     FROM pg_proc
		    WHERE proname IN ('guard_user_id_imutavel', 'guardar_notificacao_no_projeto')),
		  (SELECT string_agg(polname, ', ' ORDER BY polname)
		     FROM pg_policy WHERE polrelid = 'projects'::regclass))`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDownDaExclusaoExpand(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, "exclusao_de_conta_expand")

	abrir := func(t *testing.T) (string, *pgxpool.Pool) {
		t.Helper()
		dsn := testdb.EmptyDatabase(t)
		if err := storage.MigrateUpTo(ctx, dsn, versao-1); err != nil {
			t.Fatal(err)
		}
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return dsn, pool
	}

	t.Run("sem nulos", func(t *testing.T) {
		dsn, pool := abrir(t)
		antes := estadoDaExclusaoExpand(t, pool)
		if err := storage.MigrateUpTo(ctx, dsn, versao); err != nil {
			t.Fatal(err)
		}
		if depois := estadoDaExclusaoExpand(t, pool); depois == antes {
			t.Fatalf("a %d não mudou nada do que o teste compara:\n%s", versao, depois)
		}
		if err := storage.MigrateDownTo(ctx, dsn, versao-1); err != nil {
			t.Fatalf("down da %d: %v", versao, err)
		}
		if voltou := estadoDaExclusaoExpand(t, pool); voltou != antes {
			t.Errorf("depois do down:\n%s\n\nqueria:\n%s", voltou, antes)
		}
		if err := storage.MigrateUpTo(ctx, dsn, versao); err != nil {
			t.Fatalf("subir de novo a %d: %v", versao, err)
		}
	})

	t.Run("com nulo", func(t *testing.T) {
		dsn, pool := abrir(t)
		if err := storage.MigrateUpTo(ctx, dsn, versao); err != nil {
			t.Fatal(err)
		}
		// O dsn é do papel da aplicação, sob FORCE RLS: grava como
		// superusuário, no mesmo banco vazio.
		comoAdmin, err := url.Parse(testdb.AdminDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		doBanco, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		comoAdmin.Path = doBanco.Path
		admin, err := pgx.Connect(ctx, comoAdmin.String())
		if err != nil {
			t.Fatal(err)
		}
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, `
			INSERT INTO targets (id, user_id, name, url, method, interval_sec, timeout_ms,
			                     expected_status, enabled, next_run_at, created_at)
			VALUES ($1, NULL, 'órfão', 'https://exemplo.com', 'GET', 60, 5000, 200, true, $2, $2)`,
			novoID(), agora); err != nil {
			t.Fatalf("gravar alvo sem criador: %v", err)
		}

		err = storage.MigrateDownTo(ctx, dsn, versao-1)
		if err == nil || !strings.Contains(err.Error(), "contains null values") {
			t.Fatalf("down com um alvo sem criador: %v; queria contains null values", err)
		}
		var notNull bool
		if err := pool.QueryRow(ctx, `
			SELECT attnotnull FROM pg_attribute WHERE attrelid = 'targets'::regclass AND attname = 'user_id'`).
			Scan(&notNull); err != nil {
			t.Fatal(err)
		}
		if notNull {
			t.Error("targets.user_id ficou NOT NULL depois do down recusado; queria a transação inteira desfeita")
		}
	})
}
