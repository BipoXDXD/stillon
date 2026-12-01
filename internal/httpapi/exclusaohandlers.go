package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/account"
	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/auth"
	"github.com/BipoXDXD/stillon/internal/discordlink"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
)

// Excluidor é a exclusão de conta: *account.Exclusao em produção. Obrigatório.
type Excluidor interface {
	Previa(ctx context.Context, userID uuid.UUID) (account.PreviaDaExclusao, error)
	Excluir(ctx context.Context, userID, familyID uuid.UUID, senha, codigo string) error
}

// ExclusaoHandlers serve GET /api/v1/me/deletion-preview e DELETE /api/v1/me.
// discord responde se a conta tem vínculo Discord; lê o banco mesmo com a
// função desligada.
type ExclusaoHandlers struct {
	svc          Excluidor
	discord      *discordlink.LinkService
	secureCookie bool
	provas       *provasDaFamilia
}

func NewExclusaoHandlers(svc Excluidor, discord *discordlink.LinkService, secureCookie bool, provas *provasDaFamilia) *ExclusaoHandlers {
	return &ExclusaoHandlers{svc: svc, discord: discord, secureCookie: secureCookie, provas: provas}
}

type projetoBloqueanteResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	IsDefault       bool   `json:"is_default"`
	TransferPending bool   `json:"transfer_pending"`
}

type projetoApagadoResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// previaResponse sai com os dois arrays sempre presentes ([] e nunca null nem
// ausentes): o painel lê o tamanho sem conferir a existência.
type previaResponse struct {
	Operator         bool                        `json:"operator"`
	BlockingProjects []projetoBloqueanteResponse `json:"blocking_projects"`
	ProjectsToDelete []projetoApagadoResponse    `json:"projects_to_delete"`
}

type excluirContaRequest struct {
	Password string `json:"password"`
	TOTPCode string `json:"totp_code"`
}

// Previa é GET /me/deletion-preview: o que a exclusão faria agora. A conta
// que sumiu é sessão morta (401 unauthorized), como nas outras rotas
// protegidas.
func (h *ExclusaoHandlers) Previa(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
		return
	}
	previa, err := h.svc.Previa(r.Context(), userID)
	switch {
	case errors.Is(err, account.ErrSessionGone):
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
		return
	case err != nil:
		erroInterno(w, r, "prévia da exclusão de conta", err)
		return
	}
	resp := previaResponse{
		Operator:         previa.Operador,
		BlockingProjects: make([]projetoBloqueanteResponse, 0, len(previa.Bloqueantes)),
		ProjectsToDelete: make([]projetoApagadoResponse, 0, len(previa.Apagados)),
	}
	for _, p := range previa.Bloqueantes {
		resp.BlockingProjects = append(resp.BlockingProjects, projetoBloqueanteResponse{
			ID: p.ID.String(), Name: p.Nome, IsDefault: p.Padrao, TransferPending: p.TransferenciaPendente,
		})
	}
	for _, p := range previa.Apagados {
		resp.ProjectsToDelete = append(resp.ProjectsToDelete, projetoApagadoResponse{ID: p.ID.String(), Name: p.Nome})
	}
	apierr.WriteJSON(w, http.StatusOK, resp)
}

// Excluir é DELETE /me: 204, o cookie de refresh apagado e a conta fora.
//
// O molde é o ChangePassword: a senha (e o código, com o 2FA ligado) errada
// conta no contador de provas da família, e a quinta derruba a família. O
// bloqueio (titular de projeto compartilhado) e a conta do operador são 409 e
// não contam prova: o Release devolve a reserva. O 409 do bloqueio não traz a
// lista; o painel a lê na prévia.
//
// O vínculo Discord (vivo ou com a remoção pendente) é 409
// discord_link_active ANTES da reserva: não gasta senha, código nem
// contador. O vínculo criado depois dessa pergunta bate na FK dentro da
// transação e volta como ErrVinculoDiscordAtivo, o mesmo 409.
func (h *ExclusaoHandlers) Excluir(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	familyID, okF := middleware.FamilyID(r.Context())
	if !ok || !okF {
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
		return
	}
	var req excluirContaRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	vinculado, err := h.discord.HasLink(r.Context(), userID)
	if err != nil {
		erroInterno(w, r, "excluir conta: ler o vínculo Discord", err)
		return
	}
	if vinculado {
		apierr.WriteError(w, r, apierr.CodeDiscordLinkActive)
		return
	}
	res := h.provas.reservar(w, r, userID, familyID)
	if res == nil {
		return
	}
	defer res.Release()

	err = h.svc.Excluir(r.Context(), userID, familyID, req.Password, req.TOTPCode)
	var bloqueada account.ErroDeExclusaoBloqueada
	switch {
	case errors.Is(err, account.ErrSessionGone):
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
	case errors.Is(err, account.ErrInvalidCredentials):
		h.provas.errou(w, r, res, userID, apierr.CodeInvalidCredentials)
	case errors.As(err, &bloqueada):
		apierr.WriteError(w, r, apierr.CodeAccountDeletionBlocked)
	case errors.Is(err, account.ErrContaDoOperador):
		apierr.WriteError(w, r, apierr.CodeOperatorAccount)
	case errors.Is(err, account.ErrVinculoDiscordAtivo):
		apierr.WriteError(w, r, apierr.CodeDiscordLinkActive)
	case errors.Is(err, auth.ErrArgon2Busy):
		argon2Ocupado(w, r, "excluir conta")
	case err != nil:
		erroInterno(w, r, "excluir conta", err)
	default:
		res.Succeed()
		apagarCookieDeRefresh(w, h.secureCookie)
		w.WriteHeader(http.StatusNoContent)
	}
}
