package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

// A exclusão de conta pela API (PR 6.3): GET /me/deletion-preview e DELETE /me.

// excluirConta manda DELETE /api/v1/me pelo cliente c (o jar recebe o
// Set-Cookie) e devolve a resposta e o corpo bruto.
func excluirConta(t *testing.T, a *api, c *http.Client, token string, corpo map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, a.srv.URL+"/api/v1/me", jsonBody(t, corpo))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "stillon")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	bruto, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(bruto)
}

// previaDaExclusao lê GET /me/deletion-preview e devolve o status e o corpo bruto.
func previaDaExclusao(t *testing.T, a *api, token string) (int, string) {
	t.Helper()
	resp := chamar(t, a, http.MethodGet, "/api/v1/me/deletion-preview", token, nil)
	defer resp.Body.Close()
	bruto, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(bruto)
}

type previaJSON struct {
	Operator         bool `json:"operator"`
	BlockingProjects []struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		IsDefault       bool   `json:"is_default"`
		TransferPending bool   `json:"transfer_pending"`
	} `json:"blocking_projects"`
	ProjectsToDelete []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"projects_to_delete"`
}

func codigoDoCorpoBruto(t *testing.T, corpo string) string {
	t.Helper()
	var env envelope
	if err := json.Unmarshal([]byte(corpo), &env); err != nil {
		return "(sem envelope)"
	}
	return env.Error.Code
}

// provasDaFamiliaNoBanco soma as provas erradas e as reservas abertas da
// família: depois de uma resposta, as duas têm de estar em zero se nada contou.
func provasDaFamiliaNoBanco(t *testing.T, familia uuid.UUID) int {
	t.Helper()
	return contarComoAdmin(t, `SELECT COALESCE(sum(errors + reserved), 0) FROM session_family_proofs WHERE family_id = $1`, familia)
}

// bloqueanteVisto é um item de blocking_projects, por id.
type bloqueanteVisto struct {
	nome             string
	padrao, pendente bool
}

// Sabotagem: não apagar o cookie no 204.
func TestExcluirContaPelaAPI(t *testing.T) {
	a := newAPI(t)
	c, token := entrar(t, a)
	refresh, err := url.Parse(a.srv.URL + "/api/v1/auth/refresh")
	if err != nil {
		t.Fatal(err)
	}
	var antigo string
	for _, ck := range c.Jar.Cookies(refresh) {
		if ck.Name == "stillon_refresh" {
			antigo = ck.Value
		}
	}
	if antigo == "" {
		t.Fatal("o login não deixou o cookie de refresh no jar")
	}

	resp, corpo := excluirConta(t, a, c, token, map[string]string{"password": testPass})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /me: %d %s, queria 204", resp.StatusCode, corpo)
	}
	apagado := false
	for _, linha := range resp.Header.Values("Set-Cookie") {
		if strings.HasPrefix(linha, "stillon_refresh=;") && strings.Contains(linha, "Max-Age=0") {
			apagado = true
		}
	}
	if !apagado {
		t.Errorf("Set-Cookie = %q, queria stillon_refresh vazio com Max-Age=0", resp.Header.Values("Set-Cookie"))
	}

	me := chamar(t, a, http.MethodGet, "/api/v1/me", token, nil)
	codigo := codigoDoErro(t, me)
	me.Body.Close()
	if me.StatusCode != http.StatusUnauthorized || codigo != "unauthorized" {
		t.Errorf("GET /me com o mesmo access token: %d %s, queria 401 unauthorized", me.StatusCode, codigo)
	}

	req, err := http.NewRequest(http.MethodPost, refresh.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "stillon")
	req.AddCookie(&http.Cookie{Name: "stillon_refresh", Value: antigo})
	renovado, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	renovado.Body.Close()
	if renovado.StatusCode != http.StatusUnauthorized {
		t.Errorf("refresh com o cookie antigo: %d, queria 401", renovado.StatusCode)
	}

	if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 0 {
		t.Error("a conta continua no banco")
	}
	avisado := false
	for _, e := range a.conta.todos() {
		if e.para == testEmail {
			avisado = true
		}
	}
	if !avisado {
		t.Errorf("o mailer não recebeu o aviso para %s: %+v", testEmail, a.conta.todos())
	}
}

// Com o 2FA ligado, a senha certa e o código errado são uma prova errada da
// família (401, e a conta fica); com o código certo, a conta sai.
// Sabotagem: o handler passar "" no lugar de totp_code ao Excluir.
func TestExcluirContaComDoisFatoresPelaAPI(t *testing.T) {
	a := newAPI(t)
	token, _, familia := familiaComRefresh(t, a)
	segredo := ligarPelaSessao(t, a, token)

	resp, corpo := excluirConta(t, a, http.DefaultClient, token,
		map[string]string{"password": testPass, "totp_code": codigoErradoPara(t, a, segredo)})
	if codigo := codigoDoCorpoBruto(t, corpo); resp.StatusCode != http.StatusUnauthorized || codigo != "invalid_credentials" {
		t.Fatalf("DELETE /me com o código errado: %d %s, queria 401 invalid_credentials", resp.StatusCode, corpo)
	}
	if n := contarComoAdmin(t, `SELECT COALESCE(sum(errors), 0) FROM session_family_proofs WHERE family_id = $1`, familia); n != 1 {
		t.Errorf("o código errado contou %d provas erradas na família, queria 1", n)
	}
	if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 1 {
		t.Fatal("a conta sumiu com o código errado")
	}

	resp, corpo = excluirConta(t, a, http.DefaultClient, token,
		map[string]string{"password": testPass, "totp_code": codigoDe(t, a, segredo)})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /me com o código certo: %d %s, queria 204", resp.StatusCode, corpo)
	}
	if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 0 {
		t.Error("a conta continua no banco")
	}
}

// Sabotagem: mapear o bloqueio para 500, ou chamar errou nele.
func TestExcluirContaBloqueada409(t *testing.T) {
	a := newAPI(t)
	token, _, familia := familiaComRefresh(t, a)
	equipe := testdb.NovoProjeto(t, a.userID, "Equipe")
	testdb.Membro(t, equipe, segundoUsuario(t, a), "viewer")

	resp, corpo := excluirConta(t, a, http.DefaultClient, token, map[string]string{"password": testPass})
	if codigo := codigoDoCorpoBruto(t, corpo); resp.StatusCode != http.StatusConflict || codigo != "account_deletion_blocked" {
		t.Fatalf("DELETE /me com Equipe compartilhada: %d %s, queria 409 account_deletion_blocked", resp.StatusCode, corpo)
	}
	if strings.Contains(corpo, "Equipe") || strings.Contains(corpo, equipe.String()) {
		t.Errorf("o 409 traz o projeto: %s", corpo)
	}
	if n := provasDaFamiliaNoBanco(t, familia); n != 0 {
		t.Errorf("o 409 contou %d provas na família, queria 0", n)
	}

	st, bruto := previaDaExclusao(t, a, token)
	if st != http.StatusOK {
		t.Fatalf("prévia: %d %s", st, bruto)
	}
	var p previaJSON
	if err := json.Unmarshal([]byte(bruto), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.BlockingProjects) != 1 || p.BlockingProjects[0].Name != "Equipe" || p.BlockingProjects[0].ID != equipe.String() {
		t.Errorf("blocking_projects = %+v, queria só Equipe", p.BlockingProjects)
	}
	if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 1 {
		t.Error("a conta sumiu")
	}
}

// Sabotagem: mapear a conta do operador para 500.
func TestExcluirContaDoOperador409(t *testing.T) {
	a := newAPI(t)
	token := tokenDe(t, a, a.userID)
	testdb.Operador(t, a.userID)

	resp, corpo := excluirConta(t, a, http.DefaultClient, token, map[string]string{"password": testPass})
	if codigo := codigoDoCorpoBruto(t, corpo); resp.StatusCode != http.StatusConflict || codigo != "operator_account" {
		t.Fatalf("DELETE /me do operador: %d %s, queria 409 operator_account", resp.StatusCode, corpo)
	}
	if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 1 {
		t.Error("a conta do operador sumiu")
	}
}

// Sabotagem: omitempty nos arrays (o vazio some do JSON).
func TestPreviaDaExclusaoPelaAPI(t *testing.T) {
	t.Run("sem projeto compartilhado", func(t *testing.T) {
		a := newAPI(t)
		token := tokenDe(t, a, a.userID)
		padrao := testdb.ProjetoPadrao(t, a.userID)
		st, bruto := previaDaExclusao(t, a, token)
		if st != http.StatusOK {
			t.Fatalf("prévia: %d %s", st, bruto)
		}
		if !strings.Contains(bruto, `"blocking_projects":[]`) {
			t.Errorf("corpo = %s, queria \"blocking_projects\":[] literal", bruto)
		}
		var p previaJSON
		if err := json.Unmarshal([]byte(bruto), &p); err != nil {
			t.Fatal(err)
		}
		if p.Operator || len(p.ProjectsToDelete) != 1 || p.ProjectsToDelete[0].ID != padrao.String() || p.ProjectsToDelete[0].Name == "" {
			t.Errorf("prévia = %+v, queria só o Projeto padrão em projects_to_delete", p)
		}
	})
	t.Run("com bloqueantes e apagados", func(t *testing.T) {
		a := newAPI(t)
		token := tokenDe(t, a, a.userID)
		outro := segundoUsuario(t, a)
		padrao := testdb.ProjetoPadrao(t, a.userID)
		testdb.Membro(t, padrao, outro, "viewer")
		equipe := testdb.NovoProjeto(t, a.userID, "Equipe")
		testdb.Membro(t, equipe, outro, "owner")
		solo := testdb.NovoProjeto(t, a.userID, "Solo")
		proposta := chamar(t, a, http.MethodPost, "/api/v1/projects/"+equipe.String()+"/titular-transfer", token,
			map[string]string{"user_id": outro.String()})
		proposta.Body.Close()
		if proposta.StatusCode >= 300 {
			t.Fatalf("propor a transferência: %d", proposta.StatusCode)
		}

		st, bruto := previaDaExclusao(t, a, token)
		if st != http.StatusOK {
			t.Fatalf("prévia: %d %s", st, bruto)
		}
		var p previaJSON
		if err := json.Unmarshal([]byte(bruto), &p); err != nil {
			t.Fatal(err)
		}
		bloq := map[string]bloqueanteVisto{}
		for _, b := range p.BlockingProjects {
			bloq[b.ID] = bloqueanteVisto{b.Name, b.IsDefault, b.TransferPending}
		}
		if len(bloq) != 2 {
			t.Fatalf("blocking_projects = %+v, queria o padrão e Equipe", p.BlockingProjects)
		}
		if b := bloq[padrao.String()]; !b.padrao || b.pendente || b.nome == "" {
			t.Errorf("padrão em blocking_projects = %+v, queria is_default sem transfer_pending", b)
		}
		if b := bloq[equipe.String()]; b.nome != "Equipe" || b.padrao || !b.pendente {
			t.Errorf("Equipe em blocking_projects = %+v, queria transfer_pending sem is_default", b)
		}
		if len(p.ProjectsToDelete) != 1 || p.ProjectsToDelete[0].ID != solo.String() || p.ProjectsToDelete[0].Name != "Solo" {
			t.Errorf("projects_to_delete = %+v, queria só Solo", p.ProjectsToDelete)
		}
	})
}

// Com vínculo Discord vivo (present) ou com a remoção do cargo pendente
// (absent), DELETE /me é 409 discord_link_active ANTES da prova: o contador
// da família não muda, o código de recuperação não é gasto e nada é apagado.
// Sabotagem: perguntar HasLink depois da senha e do segundo fator (o 409 sai
// pela FK, mas o código de recuperação já foi consumido).
func TestExcluirContaComVinculoDiscordDa409(t *testing.T) {
	for _, desired := range []string{"present", "absent"} {
		t.Run(desired, func(t *testing.T) {
			a := newAPI(t)
			token, _, familia := familiaComRefresh(t, a)
			ligarPelaSessao(t, a, token)
			solo := testdb.NovoProjeto(t, a.userID, "Solo")
			vincularPorFora(t, a, a.userID, "123456789012345678", "Dono no Discord")
			if _, err := testdb.Admin(t).Exec(context.Background(),
				`UPDATE discord_links SET desired = $2 WHERE user_id = $1`, a.userID, desired); err != nil {
				t.Fatal(err)
			}
			codigos := contarComoAdmin(t, `SELECT count(*) FROM totp_recovery_codes WHERE user_id = $1`, a.userID)

			resp, corpo := excluirConta(t, a, http.DefaultClient, token,
				map[string]string{"password": testPass, "totp_code": a.recuperacao[0]})
			if codigo := codigoDoCorpoBruto(t, corpo); resp.StatusCode != http.StatusConflict || codigo != "discord_link_active" {
				t.Fatalf("DELETE /me com vínculo %s: %d %s, queria 409 discord_link_active", desired, resp.StatusCode, corpo)
			}
			if n := provasDaFamiliaNoBanco(t, familia); n != 0 {
				t.Errorf("o 409 contou %d provas na família, queria 0", n)
			}
			if n := contarComoAdmin(t, `SELECT count(*) FROM totp_recovery_codes WHERE user_id = $1`, a.userID); n != codigos {
				t.Errorf("códigos de recuperação: %d, eram %d: o 409 gastou a prova", n, codigos)
			}
			if contarComoAdmin(t, `SELECT count(*) FROM users WHERE id = $1`, a.userID) != 1 {
				t.Error("a conta sumiu com o vínculo Discord")
			}
			if contarComoAdmin(t, `SELECT count(*) FROM projects WHERE id = $1`, solo) != 1 {
				t.Error("o projeto só dela sumiu com o vínculo Discord")
			}
		})
	}
}
