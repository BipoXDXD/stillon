package storage_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// fkParaUsers é uma FK que aponta para users: a tabela, a coluna e a ação do
// ON DELETE (confdeltype: c = CASCADE, n = SET NULL, r = RESTRICT).
type fkParaUsers struct {
	Tabela, Coluna, Acao string
}

// TestTodaFKParaUsersTemDestinoDecidido fixa o destino de cada linha que
// aponta para users quando a conta é excluída (account.Exclusao). Uma FK nova
// para users reprova aqui até alguém decidir o que acontece com ela: apagar
// junto (c), ficar sem dono (n) ou impedir a exclusão (r, que o fluxo precisa
// resolver antes do DELETE).
func TestTodaFKParaUsersTemDestinoDecidido(t *testing.T) {
	testdb.New(t)
	esperadas := []fkParaUsers{
		{"account_email_daily_by_user", "user_id", "c"},
		{"account_tokens", "user_id", "c"},
		{"audit_log", "user_id", "n"},
		// 00057 (D.1 do Discord). O RESTRICT do vínculo é de propósito: o
		// handler da exclusão recusa com 409 discord_link_active antes da
		// prova (LinkService.HasLink), e a Exclusao traduz a FK da corrida em
		// ErrVinculoDiscordAtivo. As tentativas de OAuth saem pela cascata.
		{"discord_links", "user_id", "r"},
		{"discord_oauth_attempts", "user_id", "c"},
		{"heartbeats", "user_id", "n"},
		{"maintenance_windows", "created_by", "n"},
		{"notif_channels", "user_id", "n"},
		{"project_api_keys", "created_by", "n"},
		{"project_invitations", "accepted_by", "c"},
		{"project_invitations", "invited_by", "c"},
		{"project_members", "user_id", "c"},
		{"projects", "pending_titular_id", "n"},
		{"projects", "titular_id", "r"},
		{"session_family_proofs", "user_id", "c"},
		{"sessions", "user_id", "c"},
		{"status_pages", "user_id", "n"},
		{"status_updates", "created_by", "n"},
		{"targets", "user_id", "n"},
		{"totp_recovery_codes", "user_id", "c"},
	}
	rows, err := testdb.Admin(t).Query(context.Background(), `
		SELECT c.conrelid::regclass::text, a.attname, c.confdeltype::text
		  FROM pg_constraint c
		  JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		 WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var achadas []fkParaUsers
	for rows.Next() {
		var fk fkParaUsers
		if err := rows.Scan(&fk.Tabela, &fk.Coluna, &fk.Acao); err != nil {
			t.Fatal(err)
		}
		achadas = append(achadas, fk)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	ordem := func(a, b fkParaUsers) int {
		return strings.Compare(a.Tabela+"."+a.Coluna, b.Tabela+"."+b.Coluna)
	}
	slices.SortFunc(achadas, ordem)
	slices.SortFunc(esperadas, ordem)
	if !slices.Equal(achadas, esperadas) {
		t.Errorf("FKs para users:\n achadas   %v\n esperadas %v", achadas, esperadas)
	}
}
