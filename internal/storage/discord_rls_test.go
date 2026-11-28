package storage_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// Snowflakes sintéticos: 18 dígitos, sem zero à esquerda.
const (
	discordIDDeA     = "100000000000000001"
	discordIDDeB     = "100000000000000002"
	servidorDiscord  = "200000000000000001"
	cargoVerificado  = "300000000000000001"
	escopoDoWorkerDC = "discord_worker"
)

// vinculoDiscord grava o vínculo do dono pelo caminho da aplicação (escopo do
// dono, query gerada).
func vinculoDiscord(t *testing.T, pool *pgxpool.Pool, dono uuid.UUID, discordID string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := novoID()
	err := storage.InUserTx(ctx, pool, dono, func(q *db.Queries) error {
		n, err := q.DiscordLinkInsert(ctx, db.DiscordLinkInsertParams{
			ID: id, DiscordID: discordID, UserID: dono, DisplayName: "Fulano", GuildID: servidorDiscord,
			RoleID: cargoVerificado, Desired: "present", CreatedAt: agora, UpdatedAt: agora,
		})
		if err == nil && n != 1 {
			err = fmt.Errorf("inseriu %d linhas, queria 1", n)
		}
		return err
	})
	if err != nil {
		t.Fatalf("gravar vínculo Discord: %v", err)
	}
	return id
}

// tentativaDiscord grava uma tentativa aberta cuja prova é hashDe("state-"+nome)
// e hashDe("browser-"+nome).
func tentativaDiscord(t *testing.T, pool *pgxpool.Pool, dono uuid.UUID, nome string, expira time.Time) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := novoID()
	err := storage.InUserTx(ctx, pool, dono, func(q *db.Queries) error {
		return q.DiscordAttemptInsert(ctx, db.DiscordAttemptInsertParams{
			ID: id, UserID: dono, FamilyID: novoID(), StateHash: hashDe("state-" + nome),
			BrowserHash: hashDe("browser-" + nome), ExpiresAt: expira, CreatedAt: agora,
		})
	})
	if err != nil {
		t.Fatalf("gravar tentativa Discord: %v", err)
	}
	return id
}

// linhaCrua lê a linha inteira por fora da RLS, como texto, para comparar
// antes e depois.
func linhaCrua(t *testing.T, tabela string, id uuid.UUID) string {
	t.Helper()
	var s string
	// tabela é sempre um literal do próprio teste.
	err := testdb.Admin(t).QueryRow(context.Background(),
		`SELECT coalesce((SELECT x::text FROM `+tabela+` x WHERE x.id = $1), 'sem linha')`, id).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Vermelho com a política do dono sem o filtro de user_id: B passaria a ver e
// a atualizar a linha de A.
func TestRLSVinculoAlheioInvisivel(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	vinculoDiscord(t, pool, a, discordIDDeA)
	tentativaDiscord(t, pool, a, "a", agora.Add(5*time.Minute))

	for _, tabela := range []string{"discord_links", "discord_oauth_attempts"} {
		if n := contarEmEscopo(t, pool, "app.user_id", a.String(), tabela); n != 1 {
			t.Fatalf("A viu %d linhas de %s, queria a 1 dela", n, tabela)
		}
		if n := contarEmEscopo(t, pool, "app.user_id", b.String(), tabela); n != 0 {
			t.Errorf("B viu %d linhas de %s de A", n, tabela)
		}
		var afetadas int64
		err := emEscopo(t, pool, "app.user_id", b.String(), func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE `+tabela+` SET created_at = created_at WHERE user_id = $1`, a)
			afetadas = tag.RowsAffected()
			return err
		})
		if err != nil {
			t.Fatalf("UPDATE em %s no escopo de B: %v", tabela, err)
		}
		if afetadas != 0 {
			t.Errorf("B atualizou %d linhas de %s de A", afetadas, tabela)
		}
	}
}

// Vermelho com a política do dono FOR ALL em discord_links: o dono apagaria o
// vínculo sem o worker tirar o cargo.
func TestDonoNaoApagaVinculo(t *testing.T) {
	pool := testdb.New(t)
	a := novoUsuario(t, pool)
	vinculo := vinculoDiscord(t, pool, a, discordIDDeA)
	tentativa := tentativaDiscord(t, pool, a, "a", agora.Add(5*time.Minute))

	if n := apagarEmEscopo(t, pool, "app.user_id", a.String(), "discord_links", vinculo); n != 0 {
		t.Errorf("o dono apagou %d vínculos, queria 0", n)
	}
	if n := apagarEmEscopo(t, pool, "app.user_id", a.String(), "discord_oauth_attempts", tentativa); n != 0 {
		t.Errorf("o dono apagou %d tentativas, queria 0", n)
	}
	if n := apagarEmEscopo(t, pool, "app.scope", escopoDoWorkerDC, "discord_links", vinculo); n != 1 {
		t.Errorf("o worker apagou %d vínculos, queria 1", n)
	}
}

// O worker não cria nada nem mexe em tentativa; apaga só as vencidas que
// pede. Vermelho sem a política FOR SELECT do worker em discord_oauth_attempts:
// com FORCE RLS, o DELETE ... WHERE lê pela política de SELECT e apaga 0
// linhas em silêncio.
func TestEscopoDoWorkerSoAlcancaDiscordLinks(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := novoUsuario(t, pool)
	viva := tentativaDiscord(t, pool, a, "viva", agora.Add(5*time.Minute))
	vencida := tentativaDiscord(t, pool, a, "vencida", agora.Add(-25*time.Hour))

	inserts := map[string]func(pgx.Tx) error{
		"discord_links": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO discord_links
				(id, discord_id, user_id, display_name, guild_id, role_id, desired, created_at, updated_at)
				VALUES ($1, $2, $3, 'x', $4, $5, 'present', $6, $6)`,
				novoID(), discordIDDeA, a, servidorDiscord, cargoVerificado, agora)
			return err
		},
		"discord_oauth_attempts": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO discord_oauth_attempts
				(id, user_id, family_id, state_hash, browser_hash, expires_at, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $6)`,
				novoID(), a, novoID(), hashDe("s"), hashDe("b"), agora)
			return err
		},
	}
	for tabela, inserir := range inserts {
		if err := emEscopo(t, pool, "app.scope", escopoDoWorkerDC, inserir); codigoPG(err) != "42501" {
			t.Errorf("INSERT do worker em %s deu %v, queria 42501", tabela, err)
		}
	}

	var atualizadas int64
	err := emEscopo(t, pool, "app.scope", escopoDoWorkerDC, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE discord_oauth_attempts SET consumed_at = $1`, agora)
		atualizadas = tag.RowsAffected()
		return err
	})
	if err != nil && codigoPG(err) != "42501" {
		t.Fatalf("UPDATE do worker em tentativas: %v", err)
	}
	if atualizadas != 0 {
		t.Errorf("o worker atualizou %d tentativas, queria 0", atualizadas)
	}

	var apagadas int64
	err = emEscopo(t, pool, "app.scope", escopoDoWorkerDC, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM discord_oauth_attempts WHERE expires_at < $1`, agora.Add(-24*time.Hour))
		apagadas = tag.RowsAffected()
		return err
	})
	if err != nil {
		t.Fatalf("DELETE das vencidas: %v", err)
	}
	if apagadas != 1 {
		t.Errorf("o DELETE das vencidas apagou %d linhas, queria 1", apagadas)
	}
	if linhaCrua(t, "discord_oauth_attempts", vencida) != "sem linha" {
		t.Error("a tentativa vencida continua no banco")
	}
	if linhaCrua(t, "discord_oauth_attempts", viva) == "sem linha" {
		t.Error("o DELETE das vencidas levou a tentativa viva")
	}
}

// Vermelho sem o gatilho guard_discord_links_imutavel: o worker trocaria
// dono, identidade, servidor ou cargo, e o dono trocaria a identidade.
func TestVinculoNaoTrocaDonoNemIdentidade(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a, b := novoUsuario(t, pool), novoUsuario(t, pool)
	vinculo := vinculoDiscord(t, pool, a, discordIDDeA)
	antes := linhaCrua(t, "discord_links", vinculo)

	colunas := []struct{ coluna, valor string }{
		{"user_id", b.String()},
		{"discord_id", discordIDDeB},
		{"guild_id", "200000000000000009"},
		{"role_id", "300000000000000009"},
	}
	escopos := []struct{ guc, valor string }{
		{"app.user_id", a.String()},
		{"app.scope", escopoDoWorkerDC},
	}
	for _, e := range escopos {
		for _, c := range colunas {
			t.Run(e.guc+"/"+c.coluna, func(t *testing.T) {
				err := emEscopo(t, pool, e.guc, e.valor, func(tx pgx.Tx) error {
					// coluna é sempre um literal do próprio teste.
					_, err := tx.Exec(ctx, `UPDATE discord_links SET `+c.coluna+` = $1 WHERE id = $2`, c.valor, vinculo)
					return err
				})
				if codigoPG(err) != "42501" {
					t.Errorf("UPDATE de %s deu %v, queria 42501", c.coluna, err)
				}
				if depois := linhaCrua(t, "discord_links", vinculo); depois != antes {
					t.Errorf("a linha mudou:\nantes  %s\ndepois %s", antes, depois)
				}
			})
		}
	}
}

// As GUCs do callback e do worker são SET LOCAL: numa conexão reusada, a
// transação seguinte não as herda. Vermelho com set_config(..., false).
func TestScopeDiscordSobreviveAoReusoDaConexao(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := novoUsuario(t, pool)
	vinculoDiscord(t, pool, a, discordIDDeA)
	tentativaDiscord(t, pool, a, "a", agora.Add(5*time.Minute))

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()

	var dono uuid.UUID
	err = storage.InDiscordCallbackTx(ctx, conn, hashDe("state-a"), hashDe("browser-a"),
		func(_ *db.Queries, owner uuid.UUID) error {
			dono = owner
			return nil
		})
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	if dono != a {
		t.Fatalf("o callback achou o dono %s, queria %s", dono, a)
	}

	var vinculos int
	err = storage.InDiscordWorkerTx(ctx, conn, func(q *db.Queries) error {
		_, err := q.DiscordLinkByUser(ctx, a)
		if err != nil {
			return fmt.Errorf("o worker não viu o vínculo: %w", err)
		}
		vinculos = 1
		return nil
	})
	if err != nil || vinculos != 1 {
		t.Fatalf("worker: %v", err)
	}

	for _, guc := range []string{"app.discord_state_hash", "app.discord_browser_hash", "app.user_id", "app.scope"} {
		var valor string
		if err := conn.QueryRow(ctx, `SELECT coalesce(current_setting($1, true), '')`, guc).Scan(&valor); err != nil {
			t.Fatal(err)
		}
		if valor != "" {
			t.Errorf("%s vazou para a conexão reusada: %q", guc, valor)
		}
	}
	for _, tabela := range []string{"discord_links", "discord_oauth_attempts"} {
		var n int
		// tabela é sempre um literal do próprio teste.
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM `+tabela).Scan(&n); err != nil {
			t.Fatalf("consulta sem escopo em %s numa conexão reusada: %v", tabela, err)
		}
		if n != 0 {
			t.Errorf("sem escopo viu %d linhas de %s", n, tabela)
		}
	}
}
