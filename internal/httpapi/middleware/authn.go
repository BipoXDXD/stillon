package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/observability"
)

type userKey struct{}

type familyKey struct{}

type apiKeyContextKey struct{}

// APIKeyAuthenticator valida uma API key bruta enviada no header Authorization.
type APIKeyAuthenticator interface {
	Authenticate(ctx context.Context, rawToken string) (apikeys.AuthenticatedKey, error)
}

// UserID recupera o usuário autenticado. O segundo retorno é false quando a
// rota não passou por Authn — um handler protegido deve tratar isso como 401,
// nunca assumir presença.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userKey{}).(uuid.UUID)
	return id, ok
}

// FamilyID recupera a família de sessão do access token (o claim sid). Mesmo
// contrato de UserID: false quando a rota não passou por Authn.
func FamilyID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(familyKey{}).(uuid.UUID)
	return id, ok
}

// APIKey recupera a API Key autenticada no contexto, quando a requisição usou
// Bearer stillon_pk_...
func APIKey(ctx context.Context) (apikeys.AuthenticatedKey, bool) {
	k, ok := ctx.Value(apiKeyContextKey{}).(apikeys.AuthenticatedKey)
	return k, ok
}

// Authn exige um access token válido no header Authorization.
//
// O envelope vem de apierr, e não de httpapi, porque httpapi importa este
// pacote em routes.go — o caminho inverso fecharia um ciclo de importação.
func Authn(jwtSecret []byte, clk clock.Clock) func(http.Handler) http.Handler {
	return AuthnWithAPIKeys(jwtSecret, clk, nil)
}

// AuthnWithAPIKeys autentica access token JWT ou API Key de projeto (Bearer stillon_pk_...).
func AuthnWithAPIKeys(jwtSecret []byte, clk clock.Clock, keys APIKeyAuthenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || raw == "" {
				apierr.WriteError(w, r, apierr.CodeUnauthorized)
				return
			}

			if apikeys.IsAPIKeyToken(raw) {
				if keys == nil {
					apierr.WriteError(w, r, apierr.CodeUnauthorized)
					return
				}
				key, err := keys.Authenticate(r.Context(), raw)
				if errors.Is(err, apikeys.ErrInvalidToken) {
					apierr.WriteError(w, r, apierr.CodeUnauthorized)
					return
				}
				if err != nil {
					slog.Error("autenticar api key", "erro", err, "trace_id", observability.TraceID(r.Context()))
					apierr.WriteError(w, r, apierr.CodeInternal)
					return
				}
				ctx := context.WithValue(r.Context(), apiKeyContextKey{}, key)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			claims, err := auth.ParseAccessToken(jwtSecret, raw, clk.Now())
			if err != nil {
				apierr.WriteError(w, r, apierr.CodeUnauthorized)
				return
			}

			ctx := context.WithValue(r.Context(), userKey{}, claims.UserID)
			ctx = context.WithValue(ctx, familyKey{}, claims.FamilyID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
