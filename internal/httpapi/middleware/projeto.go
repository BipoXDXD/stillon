package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/observability"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type projectKey struct{}

// ResolvedorDeProjeto confere a pertença do usuário e devolve o escopo dele.
// tenancy.Service o implementa; os testes passam um falso.
type ResolvedorDeProjeto interface {
	// Scope devolve tenancy.ErrProjectNotFound para não membro, projeto
	// inexistente e suspensão: os três têm de ser indistinguíveis.
	Scope(ctx context.Context, userID, projectID uuid.UUID) (tenancy.ProjectScope, error)
}

// Projeto recupera o escopo que ProjetoDoCaminho pôs no contexto. Mesmo
// contrato de UserID: false quando a rota não passou por ele.
func Projeto(ctx context.Context) (tenancy.ProjectScope, bool) {
	sc, ok := ctx.Value(projectKey{}).(tenancy.ProjectScope)
	return sc, ok
}

// ProjetoDoCaminho resolve o {projectID} da rota. Vem depois de Authn.
//
// Id malformado, UUID nulo, projeto inexistente e projeto de que o usuário não
// é membro dão o MESMO 404 not_found: um 403, ou um 404 diferente, diria a
// quem não é membro que o projeto existe. O UUID nulo para aqui porque o
// resolvedor o recusa como defeito de chamada (storage.ErrNoProject), que
// viraria 500.
func ProjetoDoCaminho(res ResolvedorDeProjeto) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if key, ok := APIKey(r.Context()); ok {
				projectID, err := uuid.Parse(r.PathValue("projectID"))
				if err != nil || projectID == uuid.Nil || projectID != key.ProjectID {
					apierr.WriteError(w, r, apierr.CodeNotFound)
					return
				}
				if key.Scope == apikeys.ScopeRead && r.Method != http.MethodGet && r.Method != http.MethodHead {
					apierr.WriteError(w, r, apierr.CodeForbidden)
					return
				}
				role := tenancy.RoleViewer
				if key.Scope == apikeys.ScopeWrite {
					role = tenancy.RoleMember
				}
				sc := tenancy.ProjectScope{
					ProjectID: key.ProjectID,
					APIKeyID:  key.ID,
					Role:      role,
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), projectKey{}, sc)))
				return
			}
			userID, ok := UserID(r.Context())
			if !ok {
				apierr.WriteError(w, r, apierr.CodeUnauthorized)
				return
			}
			projectID, err := uuid.Parse(r.PathValue("projectID"))
			if err != nil || projectID == uuid.Nil {
				apierr.WriteError(w, r, apierr.CodeNotFound)
				return
			}
			sc, err := res.Scope(r.Context(), userID, projectID)
			// Sem pertença é 404; outra falha é 500 com o erro real só no log
			// (o envelope nunca leva o motivo).
			switch {
			case errors.Is(err, tenancy.ErrProjectNotFound):
				apierr.WriteError(w, r, apierr.CodeNotFound)
			case err != nil:
				slog.Error("resolver projeto da rota", "erro", err, "trace_id", observability.TraceID(r.Context()))
				apierr.WriteError(w, r, apierr.CodeInternal)
			default:
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), projectKey{}, sc)))
			}
		})
	}
}
