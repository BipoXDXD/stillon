package storage_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
)

const t3SufixoContractPreparo = "contract_preparar_projeto_obrigatorio"

// A pré-condição precisa poder rodar antes de existir a C. Na base atual,
// vinculacao_discord é a última migration aplicada (C−1), sem lookup da C.
func TestContractPreflightNaMigrationAtual(t *testing.T) {
	versao := versaoDaMigration(t, "vinculacao_discord")
	pool, _, _ := bancoNaVersao(t, versao)
	if atual := versaoDoBanco(t, pool); atual != versao {
		t.Fatalf("pré-condição na versão %d, queria %d", atual, versao)
	}
	t.Logf("pré-condição na migration atual %d, antes de criar a C", versao)
	t3ExigirRLSForcada(t, pool)
	t3ExigirPapelDonoDosRecursos(t, pool)
}

// Apagar o legado ou contar sob FORCE RLS não prepara o contract: perde a
// linha ou deixa a migration passar sem enxergá-la. As duas sabotagens
// precisam falhar, pelo DSN do dono das tabelas, sem efeito parcial.
func TestContractRecusaLinhaSemProjeto(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, t3SufixoContractPreparo)
	pool, admin, dsn := bancoNaVersao(t, versao-1)
	t3ExigirRLSForcada(t, pool)
	t3ExigirPapelDonoDosRecursos(t, pool)
	dono, alvo := novoUsuario(t, pool), novoID()
	if n := contar(t, admin, `SELECT count(*) FROM projects WHERE titular_id = $1`, dono); n != 0 {
		t.Fatalf("o usuário novo tem %d projetos; a preparação exige nenhum", n)
	}
	if err := t3InserirAlvoSemProjeto(ctx, admin, alvo, dono); err != nil {
		t.Fatalf("preparar alvo legado sem projeto: %v", err)
	}
	if n := contar(t, admin, `SELECT count(*) FROM targets WHERE id = $1 AND project_id IS NULL`, alvo); n != 1 {
		t.Fatalf("a preparação tem %d alvos sem projeto, queria 1", n)
	}
	// Sem escopo, o dono sob FORCE não enxerga a linha que o admin gravou.
	if n := contar(t, pool, `SELECT count(*) FROM targets WHERE id = $1`, alvo); n != 0 {
		t.Fatalf("o papel da aplicação viu %d alvos sem escopo; a prova de FORCE está inválida", n)
	}

	err := storage.MigrateUpTo(ctx, dsn, versao)
	if err == nil {
		t.Error("a C aceitou uma linha sem project_id; queria recusa com tabela e contagem")
	} else if !strings.Contains(err.Error(), "targets") || !strings.Contains(err.Error(), "1 linha") {
		t.Errorf("recusa da C = %v; queria targets e 1 linha", err)
	}
	if atual := versaoDoBanco(t, pool); atual != versao-1 {
		t.Errorf("versão depois da recusa = %d, queria %d", atual, versao-1)
	}
	if n := contar(t, admin, `SELECT count(*) FROM targets WHERE id = $1 AND user_id = $2 AND project_id IS NULL`, alvo, dono); n != 1 {
		t.Errorf("depois da recusa restam %d alvos legados do dono, queria 1 sem project_id", n)
	}
	t3ExigirRLSForcada(t, pool)
}

// Manter o gatilho de targets faria o INSERT passar, porque o usuário tem
// Projeto padrão. Parar na C também distingue CHECK de NOT NULL da C+1.
func TestPreenchimentoDoProjetoSumiu(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, t3SufixoContractPreparo)
	pool, admin, _ := bancoNaVersao(t, versao)
	t3ConferirPreenchimento(t, pool, false)
	dono, alvo := novoUsuario(t, pool), novoID()
	projetoPadraoDe(t, pool, dono)
	err := t3InserirAlvoSemProjeto(ctx, admin, alvo, dono)
	var erroPG *pgconn.PgError
	if !errors.As(err, &erroPG) || erroPG.Code != "23514" || erroPG.ConstraintName != "targets_project_id_presente" {
		t.Errorf("INSERT sem project_id na C = %v; queria 23514 em targets_project_id_presente", err)
	}
	if n := contar(t, admin, `SELECT count(*) FROM targets WHERE id = $1`, alvo); n != 0 {
		t.Errorf("o INSERT recusado deixou %d alvos, queria 0", n)
	}
}

// O legado precisa nascer antes dos projetos: semearLegado usa o SQL e o
// escopo da versão antiga. Depois do backfill, só a C desce e sobe; perder
// os gatilhos no Down ou apagar recursos em qualquer direção falha aqui.
func TestContractPreparoDesceESobe(t *testing.T) {
	ctx := context.Background()
	versao := versaoDaMigration(t, t3SufixoContractPreparo)
	pool, admin, dsn := bancoNaVersao(t, versaoDaMigration(t, "totp_bloqueio_progressivo"))
	semearLegado(t, pool, "contract-preparo-a")
	semearLegado(t, pool, "contract-preparo-b")
	contagens := map[string]int{"checks": 4, "targets": 2, "heartbeats": 2, "notif_channels": 2, "status_pages": 2}
	if obtidas := contagensDeRecursos(t, admin); !mapasIguais(obtidas, contagens) {
		t.Fatalf("sementes = %v, queria %v", obtidas, contagens)
	}
	if err := storage.MigrateUpTo(ctx, dsn, versao-1); err != nil {
		t.Fatalf("levar o legado até a C−1: %v", err)
	}
	t3ExigirRLSForcada(t, pool)
	t3ConferirPreenchimento(t, pool, true)
	preenchimentoAnterior := t3DefinicoesDoPreenchimento(t, pool)

	for _, etapa := range []struct {
		nome string
		sobe bool
	}{
		{"primeiro Up da C", true},
		{"Down da C", false},
		{"segundo Up da C", true},
	} {
		destino := versao
		if etapa.sobe {
			if err := storage.MigrateUpTo(ctx, dsn, destino); err != nil {
				t.Fatalf("%s: %v", etapa.nome, err)
			}
		} else {
			destino--
			if err := storage.MigrateDownTo(ctx, dsn, destino); err != nil {
				t.Fatalf("%s: %v", etapa.nome, err)
			}
		}
		if atual := versaoDoBanco(t, pool); atual != destino {
			t.Errorf("%s deixou a versão %d, queria %d", etapa.nome, atual, destino)
		}
		if obtidas := contagensDeRecursos(t, admin); !mapasIguais(obtidas, contagens) {
			t.Errorf("%s: contagens = %v, queria %v", etapa.nome, obtidas, contagens)
		}
		t3ExigirRLSForcada(t, pool)
		t3ConferirPreenchimento(t, pool, !etapa.sobe)
		if !etapa.sobe {
			if voltou := t3DefinicoesDoPreenchimento(t, pool); !maps.Equal(voltou, preenchimentoAnterior) {
				t.Errorf("o Down não restaurou as definições da função e dos gatilhos da C−1")
			}
		}
	}
}

func t3InserirAlvoSemProjeto(ctx context.Context, admin *pgxpool.Pool, alvo, dono uuid.UUID) error {
	_, err := admin.Exec(ctx, `
		INSERT INTO targets (id, user_id, name, url, method, interval_sec, timeout_ms, expected_status, next_run_at)
		VALUES ($1, $2, 'legado sem projeto', 'https://exemplo.com', 'GET', 300, 5000, 200, $3)`, alvo, dono, agora)
	return err
}

func t3ExigirRLSForcada(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, tabela := range tabelasDeRecurso {
		var ligada, forcada bool
		if err := pool.QueryRow(context.Background(), `
			SELECT relrowsecurity, relforcerowsecurity FROM pg_class
			 WHERE relnamespace = 'public'::regnamespace AND relname = $1`, tabela).Scan(&ligada, &forcada); err != nil {
			t.Fatal(err)
		}
		if !ligada || !forcada {
			t.Fatalf("%s: RLS ligada=%v forçada=%v; queria ambas true", tabela, ligada, forcada)
		}
		t.Logf("%s: RLS ligada=%v forçada=%v", tabela, ligada, forcada)
	}
}

func t3ExigirPapelDonoDosRecursos(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, tabela := range tabelasDeRecurso {
		var papel, dono string
		var super, bypass bool
		if err := pool.QueryRow(context.Background(), `
			SELECT r.rolname, r.rolsuper, r.rolbypassrls, pg_get_userbyid(c.relowner)
			  FROM pg_roles r, pg_class c
			 WHERE r.rolname = current_user
			   AND c.relnamespace = 'public'::regnamespace AND c.relname = $1`, tabela).
			Scan(&papel, &super, &bypass, &dono); err != nil {
			t.Fatal(err)
		}
		if super || bypass || dono != papel {
			t.Fatalf("%s: papel=%s super=%v BYPASSRLS=%v dono=%s; queria dono sem privilégios que atravessem RLS", tabela, papel, super, bypass, dono)
		}
		t.Logf("%s: papel=%s super=%v BYPASSRLS=%v dono=%s", tabela, papel, super, bypass, dono)
	}
}

func t3ConferirPreenchimento(t *testing.T, pool *pgxpool.Pool, presente bool) {
	t.Helper()
	quer := 0
	if presente {
		quer = 1
	}
	for _, tabela := range tabelasDeRecurso {
		n := contar(t, pool, `SELECT count(*) FROM pg_trigger
			WHERE tgrelid = $1::regclass AND tgname = $2 AND NOT tgisinternal`, "public."+tabela, tabela+"_project_id_padrao")
		if n != quer {
			t.Errorf("%s_project_id_padrao: %d gatilhos, queria %d", tabela, n, quer)
		}
	}
	if !presente {
		if n := contar(t, pool, `SELECT count(*) FROM pg_trigger WHERE tgname LIKE '%_project_id_padrao' AND NOT tgisinternal`); n != 0 {
			t.Errorf("a C deixou %d gatilhos com sufixo _project_id_padrao, queria 0", n)
		}
	}
	n := contar(t, pool, `SELECT count(*) FROM pg_proc
		WHERE pronamespace = 'public'::regnamespace AND proname = 'preencher_project_id_padrao'`)
	if n != quer {
		t.Errorf("preencher_project_id_padrao: %d funções, queria %d", n, quer)
	}
}

func t3DefinicoesDoPreenchimento(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	ctx := context.Background()
	definicoes := map[string]string{}
	var funcao string
	// O Down recria a função com outro OID. O parâmetro resolve o nome a
	// cada chamada, sem reutilizar o OID de uma literal preparada antes da C.
	if err := pool.QueryRow(ctx, `SELECT pg_get_functiondef(($1::text)::regprocedure)`, "public.preencher_project_id_padrao()").Scan(&funcao); err != nil {
		t.Fatal(err)
	}
	definicoes["preencher_project_id_padrao"] = funcao
	for _, tabela := range tabelasDeRecurso {
		var gatilho string
		if err := pool.QueryRow(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger
			WHERE tgrelid = $1::regclass AND tgname = $2 AND NOT tgisinternal`, "public."+tabela, tabela+"_project_id_padrao").Scan(&gatilho); err != nil {
			t.Fatal(err)
		}
		definicoes[tabela] = gatilho
	}
	return definicoes
}
