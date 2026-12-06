package middleware

import (
	"net/http"
	"strings"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/apikeys"
)

// CustomHeaderName é o header que toda mutação precisa enviar.
const CustomHeaderName = "X-Requested-With"

// RequireCustomHeader é a segunda camada anti-CSRF da spec §5.3.
//
// O refresh vive em cookie SameSite=Strict, o que já cobre o caso principal.
// Este header cobre o resto: um <form> em site hostil consegue disparar POST
// com o cookie junto, mas não consegue definir header customizado sem passar
// pelo preflight de CORS — que a origem hostil não passa.
// O valor stillon é o contrato publicado dos clientes, não um segredo CSRF.
//
// Exceção explícita para clientes programáticos com API Key (CLI/Terraform):
// se e somente se a requisição usar Authorization: Bearer stillon_pk_... E NÃO
// enviar cabeçalho Cookie, a mutação é permitida sem X-Requested-With.
func RequireCustomHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if permiteAPIKeySemCookie(r) {
				break
			}
			if r.Header.Get(CustomHeaderName) != "stillon" {
				apierr.WriteError(w, r, apierr.CodeForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func permiteAPIKeySemCookie(r *http.Request) bool {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !apikeys.IsAPIKeyToken(raw) {
		return false
	}
	return len(r.Header.Values("Cookie")) == 0
}
