package storage_test

import (
	"context"
	"crypto/sha256"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

type capturaBeginner struct {
	pool *pgxpool.Pool
	tx   pgx.Tx
}

func (b *capturaBeginner) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	b.tx = tx
	return tx, nil
}

// TestInAPIKeyAuthTxIsolaChaveEProjetoSemWhere prova que o escopo
// app.scope = 'apikey_auth' nunca vira wildcard: sem WHERE, SELECT em
// project_api_keys vê no máximo 1 chave (a do tokenHash) e SELECT em projects
// vê no máximo o projeto dono dessa chave — nunca projetos de terceiros.
func TestInAPIKeyAuthTxIsolaChaveEProjetoSemWhere(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	admin := testdb.Admin(t)

	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Must(uuid.NewV7())
	for _, u := range []struct {
		id    uuid.UUID
		email string
	}{
		{userA, "a-" + userA.String()[:8] + "@exemplo.com"},
		{userB, "b-" + userB.String()[:8] + "@exemplo.com"},
	} {
		if _, err := admin.Exec(ctx,
			`INSERT INTO users (id, email, password_hash, email_verified_at) VALUES ($1, $2, 'x', now())`,
			u.id, u.email,
		); err != nil {
			t.Fatal(err)
		}
	}
	projA := testdb.ProjetoPadrao(t, userA)
	projB := testdb.ProjetoPadrao(t, userB)

	hashA := sha256.Sum256([]byte("stillon_pk_chave_projeto_A"))
	hashB := sha256.Sum256([]byte("stillon_pk_chave_projeto_B"))
	unknownHash := sha256.Sum256([]byte("stillon_pk_chave_inexistente"))

	for _, k := range []struct {
		proj uuid.UUID
		hash []byte
	}{
		{projA, hashA[:]},
		{projB, hashB[:]},
	} {
		if _, err := admin.Exec(ctx, `
			INSERT INTO project_api_keys (id, project_id, name, prefix, key_hash, scope, created_at)
			VALUES ($1, $2, 'Key', 'stillon_pk_test', $3, 'read', now())`,
			uuid.Must(uuid.NewV7()), k.proj, k.hash,
		); err != nil {
			t.Fatal(err)
		}
	}

	b := &capturaBeginner{pool: pool}
	var keyCount, projCount int
	var seenProj uuid.UUID
	if err := storage.InAPIKeyAuthTx(ctx, b, hashA[:], func(*db.Queries) error {
		if err := b.tx.QueryRow(ctx, `SELECT count(*) FROM project_api_keys`).Scan(&keyCount); err != nil {
			return err
		}
		if err := b.tx.QueryRow(ctx, `SELECT count(*) FROM projects`).Scan(&projCount); err != nil {
			return err
		}
		return b.tx.QueryRow(ctx, `SELECT id FROM projects`).Scan(&seenProj)
	}); err != nil {
		t.Fatalf("InAPIKeyAuthTx(hashA): %v", err)
	}
	if keyCount != 1 {
		t.Fatalf("SELECT count(*) FROM project_api_keys = %d, queria 1", keyCount)
	}
	if projCount != 1 || seenProj != projA {
		t.Fatalf("projects visíveis = (%d, %s), queria (1, %s)", projCount, seenProj, projA)
	}

	// Token inexistente não enxerga nenhuma chave nem nenhum projeto.
	if err := storage.InAPIKeyAuthTx(ctx, b, unknownHash[:], func(*db.Queries) error {
		if err := b.tx.QueryRow(ctx, `SELECT count(*) FROM project_api_keys`).Scan(&keyCount); err != nil {
			return err
		}
		return b.tx.QueryRow(ctx, `SELECT count(*) FROM projects`).Scan(&projCount)
	}); err != nil {
		t.Fatalf("InAPIKeyAuthTx(unknownHash): %v", err)
	}
	if keyCount != 0 || projCount != 0 {
		t.Fatalf("hash desconhecido viu (%d keys, %d projects), queria (0, 0)", keyCount, projCount)
	}

	// app.scope = 'apikey_auth' sozinho (sem hash nem id) também vê 0 linhas.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('app.scope', 'apikey_auth', true)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM project_api_keys`).Scan(&keyCount); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects`).Scan(&projCount); err != nil {
		t.Fatal(err)
	}
	if keyCount != 0 || projCount != 0 {
		t.Fatalf("apikey_auth sem hash viu (%d keys, %d projects), queria (0, 0)", keyCount, projCount)
	}
}
