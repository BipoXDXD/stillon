package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// encherAlvosComoAdmin grava n alvos de 60 s no projeto, por fora da RLS e do
// Create.
func encherAlvosComoAdmin(t *testing.T, titular, projeto uuid.UUID, n int) {
	t.Helper()
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms,
		                     expected_status, next_run_at)
		SELECT gen_random_uuid(), $1, $2, 'alvo ' || i, 'https://exemplo.com/' || i, 'GET', 60, 10000, 200, now()
		  FROM generate_series(1, $3::int) i`, titular, projeto, n); err != nil {
		t.Fatalf("encher %d alvos: %v", n, err)
	}
}

// erroDoCorpo lê o código e os campos do envelope de erro.
func erroDoCorpo(t *testing.T, resp *http.Response) (string, []string) {
	t.Helper()
	cru, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Error struct {
			Code   string `json:"code"`
			Fields []struct {
				Field  string `json:"field"`
				Reason string `json:"reason"`
			} `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal(cru, &env); err != nil {
		t.Fatalf("envelope ilegível: %v %s", err, cru)
	}
	campos := make([]string, 0, len(env.Error.Fields))
	for _, f := range env.Error.Fields {
		campos = append(campos, f.Field+":"+f.Reason)
	}
	return env.Error.Code, campos
}

// As duas rotas de criação dão os mesmos erros do plano grátis: 409 com o
// teto cheio, 400 com intervalo abaixo do mínimo, e 400 antes do 409 quando
// os dois valem.
func TestTargetQuotaErrorsOnBothRoutes(t *testing.T) {
	curto := maps.Clone(alvoValido)
	curto["interval_sec"] = 60

	casos := []struct {
		nome          string
		alvos         int
		corpo         any
		status        int
		codigo, campo string
	}{
		{"teto cheio", 20, alvoValido, http.StatusConflict, "target_limit_reached", ""},
		{"intervalo curto", 19, curto, http.StatusBadRequest, "validation_failed", "interval_sec:out_of_range"},
		{"validação antes da cota", 20, curto, http.StatusBadRequest, "validation_failed", "interval_sec:out_of_range"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			a := newAPI(t)
			tok := tokenDe(t, a, a.userID)
			padrao := testdb.ProjetoPadrao(t, a.userID)
			encherAlvosComoAdmin(t, a.userID, padrao, c.alvos)

			for _, caminho := range []string{"/api/v1/targets", "/api/v1/projects/" + padrao.String() + "/targets"} { // rota antiga até o 7.3
				resp := chamar(t, a, http.MethodPost, caminho, tok, c.corpo)
				codigo, campos := erroDoCorpo(t, resp)
				resp.Body.Close()
				if resp.StatusCode != c.status || codigo != c.codigo {
					t.Errorf("POST %s: %d/%s, queria %d/%s", caminho, resp.StatusCode, codigo, c.status, c.codigo)
				}
				if c.campo != "" && (len(campos) != 1 || campos[0] != c.campo) {
					t.Errorf("POST %s: campos %v, queria [%s]", caminho, campos, c.campo)
				}
			}
			if n := contarNoProjetoComoAdmin(t, "targets", padrao); n != int64(c.alvos) {
				t.Errorf("%d alvos depois das recusas, queria %d", n, c.alvos)
			}
		})
	}
}

// Canais contam por projeto (spec §Cotas): com A, o Projeto padrão do titular
// grátis, no teto, o POST em A dá 409 sem mandar o e-mail de verificação (a
// pré-conferência conta igual), e o POST em B, outro projeto dele, dá 201.
func TestChannelQuotaIsPerProject(t *testing.T) {
	a := newAPI(t)
	tok := tokenDe(t, a, a.userID)
	projetoA := testdb.ProjetoPadrao(t, a.userID)
	projetoB := testdb.NovoProjeto(t, a.userID, "B")
	teto := tenancy.LimitesDe(false).CanaisPorProjeto
	if _, err := testdb.Admin(t).Exec(context.Background(), `
		INSERT INTO notif_channels (id, user_id, project_id, kind, config_enc, verified_at, created_at)
		SELECT gen_random_uuid(), $1, $2, 'discord', '\x01', now(), now()
		  FROM generate_series(1, $3::int) i`, a.userID, projetoA, teto); err != nil {
		t.Fatalf("encher A: %v", err)
	}

	resp := chamar(t, a, http.MethodPost, "/api/v1/projects/"+projetoA.String()+"/channels", tok,
		map[string]string{"kind": "email", "email": "pessoa@exemplo.com"})
	codigo, _ := erroDoCorpo(t, resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict || codigo != "channel_limit_reached" {
		t.Errorf("POST em A no teto: %d/%s, queria 409/channel_limit_reached", resp.StatusCode, codigo)
	}
	a.email.mu.Lock()
	enviados := len(a.email.links)
	a.email.mu.Unlock()
	if enviados != 0 {
		t.Errorf("com A no teto, %d e-mail(s) de verificação saíram", enviados)
	}
	if n := contarNoProjetoComoAdmin(t, "notif_channels", projetoA); n != teto {
		t.Errorf("%d canais em A depois da recusa, queria %d", n, teto)
	}

	resp = chamar(t, a, http.MethodPost, "/api/v1/projects/"+projetoB.String()+"/channels", tok,
		map[string]string{"kind": "discord", "url": webhookDeTeste})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("POST em B com A no teto: %d, queria 201", resp.StatusCode)
	}
	if n := contarNoProjetoComoAdmin(t, "notif_channels", projetoB); n != 1 {
		t.Errorf("%d canais em B, queria 1", n)
	}
}
