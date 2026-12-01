package httpapi_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

func rotaNoPadrao(t *testing.T, userID uuid.UUID, sufixo string) string {
	t.Helper()
	return "/api/v1/projects/" + testdb.ProjetoPadrao(t, userID).String() + sufixo
}
