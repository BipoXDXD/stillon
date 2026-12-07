package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
)

type auditListPayload struct {
	Items []struct {
		ID           string  `json:"id"`
		Action       string  `json:"action"`
		Entity       *string `json:"entity"`
		EntityID     *string `json:"entity_id"`
		ActorType    string  `json:"actor_type"`
		ActorEmail   *string `json:"actor_email"`
		APIKeyID     *string `json:"api_key_id"`
		APIKeyName   *string `json:"api_key_name"`
		APIKeyPrefix *string `json:"api_key_prefix"`
		At           string  `json:"at"`
	} `json:"items"`
	NextCursor string `json:"next_cursor"`
}

func TestProjectAuditLogs_RolesAPIKeysFiltersPaginationAndIsolation_Integration(t *testing.T) {
	a := newAPI(t)
	donoToken := tokenDe(t, a, a.userID)
	projA := testdb.ProjetoPadrao(t, a.userID).String()

	managerID := outroUsuario(t, a)
	testdb.Membro(t, uuid.MustParse(projA), managerID, "manager")
	managerToken := tokenDe(t, a, managerID)

	memberID := outroUsuario(t, a)
	testdb.Membro(t, uuid.MustParse(projA), memberID, "member")
	memberToken := tokenDe(t, a, memberID)

	viewerID := outroUsuario(t, a)
	testdb.Membro(t, uuid.MustParse(projA), viewerID, "viewer")
	viewerToken := tokenDe(t, a, viewerID)

	outroID := outroUsuario(t, a)
	projB := testdb.ProjetoPadrao(t, outroID).String()
	outroToken := tokenDe(t, a, outroID)

	// Dono cria uma chave write e um alvo via sessão humana.
	chaveID, writeToken := criarChaveViaAPI(t, a, projA, donoToken, "Bot Deploy", "write")
	_, readToken := criarChaveViaAPI(t, a, projA, donoToken, "Leitor CI", "read")

	a.clk.Advance(time.Second)
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/targets", donoToken, alvoValido); st != http.StatusCreated {
		t.Fatalf("POST target (owner) deu %d: %s", st, corpo)
	}

	// API Key cria uma manutenção no projeto A.
	a.clk.Advance(time.Second)
	esperarVagaNoLimite(a)
	stMW, corpoMW := pedirComHeader(t, a, http.MethodPost, "/api/v1/projects/"+projA+"/maintenances", writeToken, "", false, map[string]any{
		"title":     "Janela Audit",
		"message":   "Manutencao via API key.",
		"starts_at": a.clk.Now().Add(time.Hour),
		"ends_at":   a.clk.Now().Add(2 * time.Hour),
		"scope":     "all",
	})
	if stMW != http.StatusCreated {
		t.Fatalf("POST maintenance (api key) deu %d: %s", stMW, corpoMW)
	}

	// Outro projeto cria seu próprio alvo para testar isolamento cruzado.
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodPost, "/api/v1/projects/"+projB+"/targets", outroToken, alvoValido); st != http.StatusCreated {
		t.Fatalf("POST target (projB) deu %d: %s", st, corpo)
	}

	rotaA := "/api/v1/projects/" + projA + "/audit-logs"

	// owner e manager enxergam o histórico completo sem ip_hash.
	for papel, tok := range map[string]string{"owner": donoToken, "manager": managerToken} {
		esperarVagaNoLimite(a)
		st, corpo := lerCru(t, a, http.MethodGet, rotaA, tok, nil)
		if st != http.StatusOK {
			t.Fatalf("%s GET audit-logs deu %d: %s", papel, st, corpo)
		}
		if strings.Contains(corpo, "ip_hash") {
			t.Fatalf("%s recebeu ip_hash na resposta: %s", papel, corpo)
		}
		var res auditListPayload
		if err := json.Unmarshal([]byte(corpo), &res); err != nil {
			t.Fatalf("%s JSON inválido: %v (%s)", papel, err, corpo)
		}
		if len(res.Items) < 4 {
			t.Fatalf("%s recebeu %d eventos, queria >= 4: %+v", papel, len(res.Items), res.Items)
		}

		var viuHumano, viuChave bool
		for _, it := range res.Items {
			if it.Action == "target.created" && it.ActorType == "user" {
				viuHumano = true
				if it.ActorEmail == nil || *it.ActorEmail == "" {
					t.Errorf("evento humano sem actor_email: %+v", it)
				}
			}
			if it.Action == "maintenance.created" && it.ActorType == "api_key" {
				viuChave = true
				if it.APIKeyID == nil || *it.APIKeyID != chaveID {
					t.Errorf("api_key_id = %v, queria %s", it.APIKeyID, chaveID)
				}
				if it.APIKeyPrefix == nil || !strings.HasPrefix(*it.APIKeyPrefix, "stillon_pk_") {
					t.Errorf("api_key_prefix inesperado: %v", it.APIKeyPrefix)
				}
				if it.APIKeyName == nil || *it.APIKeyName != "Bot Deploy" {
					t.Errorf("api_key_name = %v, queria Bot Deploy", it.APIKeyName)
				}
			}
		}
		if !viuHumano || !viuChave {
			t.Errorf("%s faltou ator humano (%v) ou chave (%v) em %+v", papel, viuHumano, viuChave, res.Items)
		}
	}

	// Filtros action e entity.
	esperarVagaNoLimite(a)
	stFiltro, corpoFiltro := lerCru(t, a, http.MethodGet, rotaA+"?action=maintenance.created&entity=maintenance_window", donoToken, nil)
	if stFiltro != http.StatusOK {
		t.Fatalf("filtro audit-logs deu %d: %s", stFiltro, corpoFiltro)
	}
	var filtrado auditListPayload
	if err := json.Unmarshal([]byte(corpoFiltro), &filtrado); err != nil {
		t.Fatal(err)
	}
	if len(filtrado.Items) != 1 || filtrado.Items[0].Action != "maintenance.created" {
		t.Fatalf("filtro inesperado: %+v", filtrado.Items)
	}

	// Paginação por cursor sem duplicatas.
	esperarVagaNoLimite(a)
	stP1, corpoP1 := lerCru(t, a, http.MethodGet, rotaA+"?limit=2", donoToken, nil)
	if stP1 != http.StatusOK {
		t.Fatalf("página 1 deu %d: %s", stP1, corpoP1)
	}
	var p1 auditListPayload
	if err := json.Unmarshal([]byte(corpoP1), &p1); err != nil {
		t.Fatal(err)
	}
	if len(p1.Items) != 2 || p1.NextCursor == "" {
		t.Fatalf("página 1 inválida: len=%d cursor=%q", len(p1.Items), p1.NextCursor)
	}
	esperarVagaNoLimite(a)
	stP2, corpoP2 := lerCru(t, a, http.MethodGet, rotaA+"?limit=2&cursor="+p1.NextCursor, donoToken, nil)
	if stP2 != http.StatusOK {
		t.Fatalf("página 2 deu %d: %s", stP2, corpoP2)
	}
	var p2 auditListPayload
	if err := json.Unmarshal([]byte(corpoP2), &p2); err != nil {
		t.Fatal(err)
	}
	if len(p2.Items) == 0 {
		t.Fatalf("página 2 vazia")
	}
	vistos := map[string]bool{}
	for _, it := range p1.Items {
		vistos[it.ID] = true
	}
	for _, it := range p2.Items {
		if vistos[it.ID] {
			t.Fatalf("cursor repetiu item %s entre páginas", it.ID)
		}
	}

	// member e viewer recebem 403 forbidden.
	for papel, tok := range map[string]string{"member": memberToken, "viewer": viewerToken} {
		esperarVagaNoLimite(a)
		st, corpo := lerCru(t, a, http.MethodGet, rotaA, tok, nil)
		if code, _ := erroDe(t, corpo); st != http.StatusForbidden || code != "forbidden" {
			t.Errorf("%s GET audit-logs deu %d (%s), queria 403 forbidden", papel, st, corpo)
		}
	}

	// API keys nunca acessam audit-logs (401 unauthorized).
	for nome, tok := range map[string]string{"read": readToken, "write": writeToken} {
		esperarVagaNoLimite(a)
		st, corpo := lerCru(t, a, http.MethodGet, rotaA, tok, nil)
		if st != http.StatusUnauthorized {
			t.Errorf("API key (%s) GET audit-logs deu %d (%s), queria 401", nome, st, corpo)
		}
	}

	// Usuário de outro projeto recebe 404 sem vazar existência ou dados.
	esperarVagaNoLimite(a)
	if st, corpo := lerCru(t, a, http.MethodGet, rotaA, outroToken, nil); st != http.StatusNotFound {
		t.Errorf("outro projeto GET audit-logs deu %d (%s), queria 404", st, corpo)
	}
}
