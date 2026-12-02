package httpapi_test

import (
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

func rotaDoProjeto(p uuid.UUID) string { return "/api/v1/projects/" + p.String() }

func comNome(nome string) map[string]string { return map[string]string{"name": nome} }

// contarComoAdmin conta por fora da RLS.
func contarComoAdmin(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := testdb.Admin(t).QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func projetoExiste(t *testing.T, p uuid.UUID) bool {
	t.Helper()
	return contarComoAdmin(t, `SELECT count(*) FROM projects WHERE id = $1`, p) == 1
}

// recursosSemeados são os ids que semearRecursos gravou num projeto.
type recursosSemeados struct {
	alvo, heartbeat, canal, incidente uuid.UUID
}

// semearRecursos grava, por fora da RLS, no projeto: alvo com check e
// incidente, heartbeat com evento, canal com notificação pendente e um
// convite pendente; com slug, também a página de status (status_pages.user_id
// é UNIQUE: um dono, uma página).
func semearRecursos(t *testing.T, dono, projeto uuid.UUID, slug string) recursosSemeados {
	t.Helper()
	ctx := context.Background()
	agora := time.Now().UTC().Truncate(time.Second)
	r := recursosSemeados{alvo: uuid.Must(uuid.NewV7()), heartbeat: uuid.Must(uuid.NewV7()),
		canal: uuid.Must(uuid.NewV7()), incidente: uuid.Must(uuid.NewV7())}
	ping := sha256.Sum256(r.heartbeat[:])
	convite := sha256.Sum256(r.canal[:])
	passos := []struct {
		sql  string
		args []any
	}{
		{`SELECT ensure_checks_partition($1::date)`, []any{agora}},
		{`INSERT INTO targets (id, user_id, project_id, name, url, method, interval_sec, timeout_ms,
		                       expected_status, enabled, next_run_at, created_at)
		  VALUES ($1, $2, $3, 'API', 'https://exemplo.com', 'GET', 60, 5000, 200, true, $4, $4)`,
			[]any{r.alvo, dono, projeto, agora}},
		{`INSERT INTO checks (id, target_id, checked_at, status, latency_ms, status_code)
		  VALUES ($1, $2, $3, 'up', 12, 200)`, []any{uuid.Must(uuid.NewV7()), r.alvo, agora}},
		{`INSERT INTO incidents (id, target_id, started_at, cause) VALUES ($1, $2, $3, 'timeout')`,
			[]any{r.incidente, r.alvo, agora}},
		{`INSERT INTO heartbeats (id, user_id, project_id, name, ping_token_hash, period_sec, grace_sec,
		                          enabled, created_at, deadline_at, description, ping_resumes)
		  VALUES ($1, $2, $3, 'backup', $4, 3600, 300, true, $5, $5, '', false)`,
			[]any{r.heartbeat, dono, projeto, ping[:], agora}},
		{`INSERT INTO heartbeat_events (id, heartbeat_id, at, kind) VALUES ($1, $2, $3, 'success')`,
			[]any{uuid.Must(uuid.NewV7()), r.heartbeat, agora}},
		{`INSERT INTO notif_channels (id, user_id, project_id, kind, config_enc, verified_at, created_at)
		  VALUES ($1, $2, $3, 'discord', '\x01', $4, $4)`, []any{r.canal, dono, projeto, agora}},
		{`INSERT INTO notifications (id, incident_id, channel_id, event, next_attempt_at, created_at)
		  VALUES ($1, $2, $3, 'opened', $4, $4)`, []any{uuid.Must(uuid.NewV7()), r.incidente, r.canal, agora}},
		{`INSERT INTO project_invitations (id, project_id, email, role, token_hash, created_at, expires_at)
		  VALUES ($1, $2, $3, 'viewer', $4, $5, $5::timestamptz + interval '7 days')`,
			[]any{uuid.Must(uuid.NewV7()), projeto, "convite-" + projeto.String() + "@exemplo.com", convite[:], agora}},
	}
	if slug != "" {
		passos = append(passos, struct {
			sql  string
			args []any
		}{`INSERT INTO status_pages (id, user_id, project_id, slug, title, published, created_at)
		   VALUES ($1, $2, $3, $4, 'Status', true, $5)`, []any{uuid.Must(uuid.NewV7()), dono, projeto, slug, agora}})
	}
	for _, p := range passos {
		if _, err := testdb.Admin(t).Exec(ctx, p.sql, p.args...); err != nil {
			t.Fatalf("semear %s: %v", p.sql, err)
		}
	}
	return r
}

// contagemDoProjeto conta, por fora da RLS, as linhas do projeto em cada
// tabela; as filhas (checks, eventos, notificações, incidentes) pelos ids
// semeados, que continuam valendo depois de a linha mãe sumir.
func contagemDoProjeto(t *testing.T, projeto uuid.UUID, r recursosSemeados) map[string]int {
	t.Helper()
	porProjeto := []string{"targets", "heartbeats", "notif_channels", "status_pages", "project_invitations", "project_members"}
	c := map[string]int{}
	for _, tabela := range porProjeto {
		c[tabela] = contarComoAdmin(t, `SELECT count(*) FROM `+tabela+` WHERE project_id = $1`, projeto)
	}
	c["checks"] = contarComoAdmin(t, `SELECT count(*) FROM checks WHERE target_id = $1`, r.alvo)
	c["incidents"] = contarComoAdmin(t, `SELECT count(*) FROM incidents WHERE id = $1`, r.incidente)
	c["heartbeat_events"] = contarComoAdmin(t, `SELECT count(*) FROM heartbeat_events WHERE heartbeat_id = $1`, r.heartbeat)
	c["notifications"] = contarComoAdmin(t, `SELECT count(*) FROM notifications WHERE channel_id = $1`, r.canal)
	return c
}

// Excluir é de owner, e não só do titular: viewer, member e manager recebem
// 403 e o projeto fica; um segundo owner exclui.
func TestExcluirProjetoSoOwner(t *testing.T) {
	a := newAPI(t)
	p := testdb.NovoProjeto(t, a.userID, "Equipe")
	papeis := map[string]uuid.UUID{}
	for _, papel := range []string{"viewer", "member", "manager", "owner"} {
		papeis[papel] = outroUsuario(t, a)
		testdb.Membro(t, p, papeis[papel], papel)
	}

	var casos []casoDeRota
	for _, papel := range []string{"viewer", "member", "manager"} {
		casos = append(casos, casoDeRota{papel + " exclui", http.MethodDelete, rotaDoProjeto(p), tokenDe(t, a, papeis[papel]),
			comNome("Equipe"), http.StatusForbidden, "forbidden", nil})
	}
	conferirCasos(t, a, casos)
	if !projetoExiste(t, p) {
		t.Fatal("o projeto sumiu depois das recusas")
	}

	conferirCasos(t, a, []casoDeRota{
		{"owner que não é o titular exclui", http.MethodDelete, rotaDoProjeto(p), tokenDe(t, a, papeis["owner"]),
			comNome("Equipe"), http.StatusNoContent, "", nil},
	})
	if projetoExiste(t, p) {
		t.Error("o projeto continua depois do 204")
	}
}

// Depois do 7.3 (D4 = A), o Projeto padrão pode ser excluído pelo owner como
// qualquer outro projeto: os recursos dele somem em cascata, os de outros
// projetos ficam, e audit_log registra a exclusão.
// Sabotagem: manter a checagem de is_default em pgstore.Store.Delete.
func TestExcluirProjetoPadraoPermitido(t *testing.T) {
	a := newAPI(t)
	p0 := testdb.ProjetoPadrao(t, a.userID)
	p1 := testdb.NovoProjeto(t, a.userID, "Outro")
	r0 := semearRecursos(t, a.userID, p0, "padrao-"+p0.String()[:8])
	r1 := semearRecursos(t, a.userID, p1, "outro-"+p1.String()[:8])
	antesP1 := contagemDoProjeto(t, p1, r1)

	conferirCasos(t, a, []casoDeRota{
		{"titular exclui o padrão", http.MethodDelete, rotaDoProjeto(p0), tokenDe(t, a, a.userID),
			comNome(tenancy.DefaultProjectName), http.StatusNoContent, "", nil},
	})
	if projetoExiste(t, p0) {
		t.Fatal("o Projeto padrão continua depois do 204")
	}
	if n := contarComoAdmin(t, `SELECT count(*) FROM targets WHERE id = $1`, r0.alvo); n != 0 {
		t.Errorf("alvo do Projeto padrão excluído ainda tem %d linha(s)", n)
	}
	if depoisP1 := contagemDoProjeto(t, p1, r1); !maps.Equal(antesP1, depoisP1) {
		t.Errorf("os recursos de p1 mudaram: antes %v, depois %v", antesP1, depoisP1)
	}
	if n := contarComoAdmin(t, `SELECT count(*) FROM audit_log
		 WHERE action = 'project.deleted' AND entity = 'project' AND entity_id = $1 AND user_id = $2`,
		p0, a.userID); n != 1 {
		t.Errorf("audit_log tem %d project.deleted do padrão, queria 1", n)
	}
}

// Depois de excluir o Projeto padrão, nada o recria automaticamente: GET
// /projects devolve só os restantes (ou lista vazia se era o único), e a vaga
// na cota de projetos volta a ficar livre.
// Sabotagem: chamar storage.CriarProjetoPadraoNaTx dentro de List.
func TestSemProjetoPadraoNadaORecria(t *testing.T) {
	t.Run("com outro projeto e no teto", func(t *testing.T) {
		a := newAPI(t)
		tok := tokenDe(t, a, a.userID)
		p0 := testdb.ProjetoPadrao(t, a.userID)
		p1 := testdb.NovoProjeto(t, a.userID, "Extra 1")
		for i := 3; i <= tenancy.LimitesDe(false).Projetos; i++ {
			testdb.NovoProjeto(t, a.userID, "Extra")
		}

		conferirCasos(t, a, []casoDeRota{
			{"exclui o padrão", http.MethodDelete, rotaDoProjeto(p0), tok, comNome(tenancy.DefaultProjectName),
				http.StatusNoContent, "", nil},
		})
		resp := chamar(t, a, http.MethodGet, rotaDeProjetos, tok, nil)
		var lista struct {
			Items []struct {
				ID        string `json:"id"`
				IsDefault bool   `json:"is_default"`
			} `json:"items"`
		}
		lerCorpo(t, resp, &lista)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /projects deu %d, queria 200", resp.StatusCode)
		}
		if len(lista.Items) != tenancy.LimitesDe(false).Projetos-1 {
			t.Fatalf("GET /projects trouxe %d projetos, queria %d", len(lista.Items), tenancy.LimitesDe(false).Projetos-1)
		}
		for _, item := range lista.Items {
			if item.ID == p0.String() || item.IsDefault {
				t.Errorf("o Projeto padrão voltou em GET /projects: %+v", item)
			}
		}
		if !slicesContainsID(lista.Items, p1.String()) {
			t.Errorf("p1 (%s) sumiu de GET /projects", p1)
		}
		if n := contarComoAdmin(t, `SELECT count(*) FROM projects WHERE titular_id = $1 AND is_default`, a.userID); n != 0 {
			t.Errorf("admin ainda conta %d Projeto padrão depois de excluir", n)
		}
		conferirCasos(t, a, []casoDeRota{
			{"vaga do padrão liberada", http.MethodPost, rotaDeProjetos, tok, comNome("Novo após padrão"),
				http.StatusCreated, "", nil},
		})
	})

	t.Run("único projeto", func(t *testing.T) {
		a := newAPI(t)
		b := outroUsuario(t, a)
		tokB := tokenDe(t, a, b)
		p0 := testdb.ProjetoPadrao(t, b)

		conferirCasos(t, a, []casoDeRota{
			{"exclui único padrão", http.MethodDelete, rotaDoProjeto(p0), tokB, comNome(tenancy.DefaultProjectName),
				http.StatusNoContent, "", nil},
		})
		status, corpo := lerCru(t, a, http.MethodGet, rotaDeProjetos, tokB, nil)
		if status != http.StatusOK || corpo != `{"items":[]}`+"\n" && corpo != `{"items":[]}` {
			t.Errorf("GET /projects sem nenhum projeto = %d %q, queria 200 {\"items\":[]}", status, corpo)
		}
		if n := contarComoAdmin(t, `SELECT count(*) FROM projects WHERE titular_id = $1`, b); n != 0 {
			t.Errorf("B ainda tem %d projeto(s) depois de excluir o único", n)
		}
	})
}

func slicesContainsID(items []struct {
	ID        string `json:"id"`
	IsDefault bool   `json:"is_default"`
}, id string) bool {
	for _, it := range items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// A confirmação é o nome gravado, com caixa exata; o espaço das pontas não
// conta.
func TestExcluirProjetoExigeNomeConfirmado(t *testing.T) {
	a := newAPI(t)
	p := testdb.NovoProjeto(t, a.userID, "Equipe")
	token := tokenDe(t, a, a.userID)

	conferirCasos(t, a, []casoDeRota{
		{"caixa diferente", http.MethodDelete, rotaDoProjeto(p), token, comNome("equipe"),
			http.StatusBadRequest, "validation_failed", []string{"name:mismatch"}},
		{"vazio", http.MethodDelete, rotaDoProjeto(p), token, comNome(""),
			http.StatusBadRequest, "validation_failed", []string{"name:mismatch"}},
	})
	if !projetoExiste(t, p) {
		t.Fatal("o projeto sumiu com a confirmação errada")
	}
	conferirCasos(t, a, []casoDeRota{
		{"nome com espaço nas pontas", http.MethodDelete, rotaDoProjeto(p), token, comNome("  Equipe  "),
			http.StatusNoContent, "", nil},
	})
	if projetoExiste(t, p) {
		t.Error("o projeto continua depois do 204")
	}
}

// A exclusão leva o projeto inteiro (recursos, filhos, convites e vínculos) e
// deixa o Projeto padrão do titular como estava; a auditoria registra quem
// excluiu o quê.
func TestExcluirProjetoLevaRecursosEConvites(t *testing.T) {
	a := newAPI(t)
	padrao := testdb.ProjetoPadrao(t, a.userID)
	rPadrao := semearRecursos(t, a.userID, padrao, "")
	p := testdb.NovoProjeto(t, a.userID, "Equipe")
	testdb.Membro(t, p, outroUsuario(t, a), "member")
	rp := semearRecursos(t, a.userID, p, "equipe-"+p.String()[:8])
	antesPadrao := contagemDoProjeto(t, padrao, rPadrao)
	for tabela, n := range contagemDoProjeto(t, p, rp) {
		if n == 0 {
			t.Fatalf("a semente não gravou %s no projeto", tabela)
		}
	}

	conferirCasos(t, a, []casoDeRota{
		{"titular exclui", http.MethodDelete, rotaDoProjeto(p), tokenDe(t, a, a.userID), comNome("Equipe"),
			http.StatusNoContent, "", nil},
	})

	if projetoExiste(t, p) {
		t.Fatal("o projeto continua depois do 204")
	}
	for tabela, n := range contagemDoProjeto(t, p, rp) {
		if n != 0 {
			t.Errorf("%s ainda tem %d linha(s) do projeto excluído", tabela, n)
		}
	}
	if depois := contagemDoProjeto(t, padrao, rPadrao); !maps.Equal(antesPadrao, depois) {
		t.Errorf("os recursos do Projeto padrão mudaram: antes %v, depois %v", antesPadrao, depois)
	}
	if n := contarComoAdmin(t, `SELECT count(*) FROM audit_log
		 WHERE action = 'project.deleted' AND entity = 'project' AND entity_id = $1 AND user_id = $2`,
		p, a.userID); n != 1 {
		t.Errorf("audit_log tem %d project.deleted do projeto por A, queria 1", n)
	}
}

// Quem não é membro recebe o mesmo 404 de um projeto que não existe.
func TestExcluirProjetoDeOutroInquilino404(t *testing.T) {
	a := newAPI(t)
	p := testdb.NovoProjeto(t, a.userID, "Equipe")
	tokenC := tokenDe(t, a, outroUsuario(t, a))

	esperarVagaNoLimite(a)
	status, alheio := lerCru(t, a, http.MethodDelete, rotaDoProjeto(p), tokenC, comNome("Equipe"))
	esperarVagaNoLimite(a)
	statusInexistente, inexistente := lerCru(t, a, http.MethodDelete, rotaDoProjeto(uuid.New()), tokenC, comNome("Equipe"))
	if status != http.StatusNotFound || statusInexistente != http.StatusNotFound {
		t.Fatalf("projeto alheio deu %d e inexistente %d, queria 404 nos dois: %s", status, statusInexistente, alheio)
	}
	if codigo, _ := erroDe(t, alheio); codigo != "not_found" {
		t.Errorf("o código do projeto alheio = %q, queria not_found", codigo)
	}
	if semTrace(t, alheio) != semTrace(t, inexistente) {
		t.Errorf("o projeto alheio responde diferente do inexistente:\n%s\n%s", alheio, inexistente)
	}
	if !projetoExiste(t, p) {
		t.Error("o projeto sumiu pela mão de quem não é membro")
	}
}

// Excluir um projeto devolve a vaga na cota de projetos do titular.
func TestExcluirProjetoLiberaCota(t *testing.T) {
	a := newAPI(t)
	token := tokenDe(t, a, a.userID)
	testdb.ProjetoPadrao(t, a.userID)
	var ultimo uuid.UUID
	for i := 2; i <= tenancy.LimitesDe(false).Projetos; i++ {
		ultimo = testdb.NovoProjeto(t, a.userID, "Extra")
	}

	conferirCasos(t, a, []casoDeRota{
		{"cria no teto", http.MethodPost, rotaDeProjetos, token, comNome("Um a mais"),
			http.StatusConflict, "project_limit_reached", nil},
		{"exclui um", http.MethodDelete, rotaDoProjeto(ultimo), token, comNome("Extra"),
			http.StatusNoContent, "", nil},
		{"cria na vaga", http.MethodPost, rotaDeProjetos, token, comNome("Um a mais"),
			http.StatusCreated, "", nil},
	})
}

// A transferência pendente não impede a exclusão; a proposta some com o
// projeto, e quem a recebeu não tem mais o que aceitar.
func TestExcluirProjetoComTransferenciaPendente(t *testing.T) {
	a := newAPI(t)
	p := testdb.NovoProjeto(t, a.userID, "Equipe")
	o := outroUsuario(t, a)
	testdb.Membro(t, p, o, "owner")
	tokenA, tokenO := tokenDe(t, a, a.userID), tokenDe(t, a, o)

	conferirCasos(t, a, []casoDeRota{
		{"A propõe a O", http.MethodPost, rotaDoProjeto(p) + "/titular-transfer", tokenA, para(o),
			http.StatusAccepted, "", nil},
		{"A exclui", http.MethodDelete, rotaDoProjeto(p), tokenA, comNome("Equipe"),
			http.StatusNoContent, "", nil},
		{"O aceita depois", http.MethodPost, rotaDoProjeto(p) + "/titular-transfer/accept", tokenO, nil,
			http.StatusNotFound, "not_found", nil},
	})
	if projetoExiste(t, p) {
		t.Error("o projeto continua depois do 204")
	}
}
