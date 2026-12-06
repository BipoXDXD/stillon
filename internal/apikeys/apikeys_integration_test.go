package apikeys_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func seedUser(t *testing.T, operator bool) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	email := fmt.Sprintf("u-%s@exemplo.com", id.String())
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO users (id, email, password_hash, email_verified_at, is_operator)
		VALUES ($1, $2, 'x', now(), $3)`,
		id, email, operator,
	); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAPIKeyServiceLifecycleQuotaAndRLS(t *testing.T) {
	pool := testdb.New(t)
	clk := clock.NewFake(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	svc := apikeys.NewService(pool, clk)
	ctx := context.Background()

	ownerID := seedUser(t, false)
	projID := testdb.ProjetoPadrao(t, ownerID)
	otherID := seedUser(t, false)
	testdb.Membro(t, projID, otherID, "manager")

	ownerScope := tenancy.ProjectScope{UserID: ownerID, ProjectID: projID, Role: tenancy.RoleOwner}
	managerScope := tenancy.ProjectScope{UserID: otherID, ProjectID: projID, Role: tenancy.RoleManager}

	// Non-owner cannot list, create or revoke.
	if _, err := svc.List(ctx, managerScope); !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("List manager = %v, want ErrForbidden", err)
	}
	if _, _, err := svc.Create(ctx, managerScope, "CI", "read"); !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("Create manager = %v, want ErrForbidden", err)
	}

	created, rawToken, err := svc.Create(ctx, ownerScope, "Deploy CI", "write")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(rawToken, apikeys.TokenPrefix) || len(rawToken) <= apikeys.PrefixLen {
		t.Fatalf("token inesperado: %q", rawToken)
	}
	if created.Prefix != rawToken[:apikeys.PrefixLen] {
		t.Fatalf("prefix = %q, want %q", created.Prefix, rawToken[:apikeys.PrefixLen])
	}

	// Verify only SHA-256 hash is persisted in DB.
	var storedHash []byte
	if err := testdb.Admin(t).QueryRow(ctx,
		`SELECT key_hash FROM project_api_keys WHERE id = $1`, created.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(rawToken))
	if hex.EncodeToString(storedHash) != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash armazenado diverge do SHA-256")
	}

	// List returns masked key, never raw token.
	listed, err := svc.List(ctx, ownerScope)
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = (%d, %v), want 1 item", len(listed), err)
	}
	if listed[0].LastUsedAt != nil {
		t.Fatalf("esperava LastUsedAt nil antes do primeiro uso")
	}

	// Authenticate returns scope & project and updates last_used_at.
	clk.Advance(5 * time.Minute)
	authKey, err := svc.Authenticate(ctx, rawToken)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if authKey.ID != created.ID || authKey.ProjectID != projID || authKey.Scope != apikeys.ScopeWrite || !authKey.EmailVerified {
		t.Fatalf("authKey inesperado: %+v", authKey)
	}
	listed, err = svc.List(ctx, ownerScope)
	if err != nil || listed[0].LastUsedAt == nil {
		t.Fatalf("LastUsedAt deveria estar preenchido após Authenticate")
	}

	// Free quota = 5 active keys. We already have 1; create 4 more, 6th fails.
	for i := 2; i <= 5; i++ {
		if _, _, err := svc.Create(ctx, ownerScope, fmt.Sprintf("Chave %d", i), "read"); err != nil {
			t.Fatalf("Create #%d: %v", i, err)
		}
	}
	if _, _, err := svc.Create(ctx, ownerScope, "Chave 6", "read"); !errors.Is(err, apikeys.ErrLimitReached) {
		t.Fatalf("6a chave deu %v, want ErrLimitReached", err)
	}

	// Revoke frees quota and immediately invalidates Authenticate.
	if err := svc.Revoke(ctx, managerScope, created.ID); !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("Revoke manager = %v, want ErrForbidden", err)
	}
	if err := svc.Revoke(ctx, ownerScope, created.ID); err != nil {
		t.Fatalf("Revoke owner: %v", err)
	}
	if _, err := svc.Authenticate(ctx, rawToken); !errors.Is(err, apikeys.ErrInvalidToken) {
		t.Fatalf("Authenticate revogada = %v, want ErrInvalidToken", err)
	}
	if err := svc.Revoke(ctx, ownerScope, created.ID); !errors.Is(err, apikeys.ErrNotFound) {
		t.Fatalf("segunda Revoke = %v, want ErrNotFound", err)
	}

	// Creating after revoke works again under quota 5.
	if _, _, err := svc.Create(ctx, ownerScope, "Reposicao", "read"); err != nil {
		t.Fatalf("Create após revogação: %v", err)
	}

	// Operator quota allows more than 5.
	opID := seedUser(t, true)
	opProj := testdb.ProjetoPadrao(t, opID)
	opScope := tenancy.ProjectScope{UserID: opID, ProjectID: opProj, Role: tenancy.RoleOwner}
	for i := 1; i <= 6; i++ {
		if _, _, err := svc.Create(ctx, opScope, fmt.Sprintf("Op %d", i), "read"); err != nil {
			t.Fatalf("Operador chave #%d: %v", i, err)
		}
	}
}
