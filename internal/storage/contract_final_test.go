package storage_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/storage"
)

const (
	t4SufixoPreparo = "contract_preparar_projeto_obrigatorio"
	t4SufixoFinal   = "contract_projeto_obrigatorio"
)

// O catálogo é contrato de release: nenhuma linha pode voltar a nascer sem
// projeto, e as barreiras de isolamento e unicidade existentes permanecem.
// Sabotagem: omitir o SET NOT NULL de status_pages na C+1.
func TestContractCatalogo(t *testing.T) {
	versao := versaoDaMigration(t, t4SufixoFinal)
	_, admin, _ := bancoNaVersao(t, versao)
	ctx := context.Background()

	for _, tabela := range tabelasDeRecurso {
		t.Run(tabela, func(t *testing.T) {
			t.Run("projeto obrigatório", func(t *testing.T) {
				var obrigatorio bool
				if err := admin.QueryRow(ctx, `SELECT attnotnull FROM pg_attribute
					WHERE attrelid = $1::regclass AND attname = 'project_id' AND NOT attisdropped`, tabela).
					Scan(&obrigatorio); err != nil {
					t.Fatal(err)
				}
				if !obrigatorio {
					t.Error("project_id continua anulável depois da C+1")
				}
			})
			t.Run("CHECK provisório removido", func(t *testing.T) {
				if n := contar(t, admin, `SELECT count(*) FROM pg_constraint
					WHERE conrelid = $1::regclass AND conname = $2`, tabela, tabela+"_project_id_presente"); n != 0 {
					t.Errorf("CHECKs provisórios = %d, queria 0", n)
				}
			})
			t.Run("projeto imutável", func(t *testing.T) {
				if n := contar(t, admin, `SELECT count(*) FROM pg_trigger
					WHERE tgrelid = $1::regclass AND tgname = $2 AND NOT tgisinternal
					  AND tgfoid = 'guard_project_id_imutavel'::regproc`, tabela, tabela+"_project_id_imutavel"); n != 1 {
					t.Errorf("gatilhos de imutabilidade = %d, queria 1", n)
				}
			})
			t.Run("criador documentado", func(t *testing.T) {
				var comentario string
				if err := admin.QueryRow(ctx, `SELECT coalesce(col_description(attrelid, attnum), '')
					FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'user_id'`, tabela).
					Scan(&comentario); err != nil {
					t.Fatal(err)
				}
				if strings.TrimSpace(comentario) == "" {
					t.Error("user_id sem comentário sobre o criador")
				}
			})
		})
	}
	t.Run("uma página por projeto", func(t *testing.T) {
		var unico bool
		if err := admin.QueryRow(ctx, `SELECT indisunique AND indisvalid FROM pg_index
			WHERE indexrelid = 'status_pages_project_key'::regclass AND indrelid = 'status_pages'::regclass`).
			Scan(&unico); err != nil {
			t.Fatal(err)
		}
		if !unico {
			t.Error("status_pages_project_key não é um índice único válido")
		}
	})
	t.Run("cota legada removida", func(t *testing.T) {
		var ausente bool
		if err := admin.QueryRow(ctx, `SELECT to_regprocedure('cota_canais_do_titular(uuid)') IS NULL`).Scan(&ausente); err != nil {
			t.Fatal(err)
		}
		if !ausente {
			t.Error("cota_canais_do_titular ainda existe")
		}
		if n := contar(t, admin, `SELECT count(*) FROM pg_policy
			WHERE polrelid = 'notif_channels'::regclass AND polname = 'notif_channels_cota_select'`); n != 1 {
			t.Errorf("políticas de cota em notif_channels = %d, queria 1 (usada por uso_do_titular e cota_do_receptor)", n)
		}
	})
	t.Run("guarda somente por projeto", func(t *testing.T) {
		var corpo string
		if err := admin.QueryRow(ctx, `SELECT prosrc FROM pg_proc
			WHERE oid = 'guardar_notificacao_no_projeto'::regproc`).Scan(&corpo); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(corpo, "user_id") {
			t.Error("a guarda das notificações ainda usa o criador como fallback")
		}
	})
}

// O VALIDATE não conflita com ROW EXCLUSIVE, mas SET NOT NULL precisa de
// ACCESS EXCLUSIVE. Tudo que o VALIDATE fez tem de voltar no rollback.
// Sabotagem: tirar o SET LOCAL lock_timeout da C+1.
func TestContractDesistePorLockSemEfeitoParcial(t *testing.T) {
	preparo := versaoDaMigration(t, t4SufixoPreparo)
	final := versaoDaMigration(t, t4SufixoFinal)
	pool, admin, dsn := bancoNaVersao(t, preparo)
	ctx := context.Background()
	t4ConferirPreparo(t, admin)

	sondador, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer sondador.Rollback(ctx)
	if _, err := sondador.Exec(ctx, `LOCK targets IN ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	// Sem lock_timeout, vence o contexto e o SQLSTATE não é 55P03.
	ctxMigracao, cancelar := context.WithTimeout(ctx, 20*time.Second)
	defer cancelar()
	inicio := time.Now()
	err = storage.MigrateUpTo(ctxMigracao, dsn, final)
	gasto := time.Since(inicio)
	if liberar := sondador.Rollback(ctx); liberar != nil {
		t.Fatalf("soltar a trava do sondador: %v", liberar)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("migration com targets ocupada: %v, queria lock_not_available (55P03)", err)
	}
	if gasto >= 15*time.Second {
		t.Errorf("a migration levou %v para desistir; queria menos de 15 s", gasto)
	}
	if versao := versaoDoBanco(t, pool); versao != preparo {
		t.Errorf("versão depois da recusa = %d, queria C (%d)", versao, preparo)
	}
	t4ConferirPreparo(t, admin)
	if err := storage.MigrateUpTo(ctx, dsn, final); err != nil {
		t.Fatalf("repetir a migration depois de soltar a trava: %v", err)
	}
	if versao := versaoDoBanco(t, pool); versao != final {
		t.Errorf("versão depois da nova tentativa = %d, queria C+1 (%d)", versao, final)
	}
}

func t4ConferirPreparo(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	for _, tabela := range tabelasDeRecurso {
		var obrigatorio, validado, force bool
		if err := admin.QueryRow(context.Background(), `
			SELECT a.attnotnull, c.convalidated, r.relforcerowsecurity
			  FROM pg_attribute a JOIN pg_class r ON r.oid = a.attrelid
			  JOIN pg_constraint c ON c.conrelid = r.oid AND c.conname = $2
			 WHERE r.oid = $1::regclass AND a.attname = 'project_id'`, tabela, tabela+"_project_id_presente").
			Scan(&obrigatorio, &validado, &force); err != nil {
			t.Fatalf("catálogo de %s na C: %v", tabela, err)
		}
		if obrigatorio || validado || !force {
			t.Errorf("%s na C: notnull=%v CHECK validado=%v FORCE=%v; queria false, false, true",
				tabela, obrigatorio, validado, force)
		}
	}
}

// Colhe o catálogo real que o Down da C+1 deverá restaurar. Esta entrada
// para na C e não depende de a migration final já existir.
func TestContractCapturaDownNaC(t *testing.T) {
	preparo := versaoDaMigration(t, t4SufixoPreparo)
	_, admin, _ := bancoNaVersao(t, preparo)
	t4ConferirPreparo(t, admin)
	t.Logf("versao_c=%d catalogo_down_na_c=%s", preparo, t4CatalogoNaC(t, admin))
}

// O ciclo atravessa as duas migrations, sem refazer tokens usados fora do
// banco, mover recursos entre projetos ou perder linhas.
// Sabotagem: rehash de ping_token_hash no Up da C+1.
func TestContractDesceESobe(t *testing.T) {
	preparo := versaoDaMigration(t, t4SufixoPreparo)
	final := versaoDaMigration(t, t4SufixoFinal)
	pool, admin, dsn := bancoNaVersao(t, versaoDaMigration(t, "totp_bloqueio_progressivo"))
	usuarios := []legado{semearLegado(t, pool, "contract-a"), semearLegado(t, pool, "contract-b")}
	contagens := contagensDeRecursos(t, admin)
	ctx := context.Background()
	if err := storage.MigrateUpTo(ctx, dsn, preparo); err != nil {
		t.Fatalf("subir os dados legados até a C: %v", err)
	}
	t4ConferirPreparo(t, admin)
	catalogo := t4CatalogoNaC(t, admin)
	dados := t4FotografarRecursos(t, admin)
	t4ConferirLegado(t, admin, usuarios)

	for _, etapa := range []struct {
		nome   string
		versao int64
		descer bool
	}{
		{"primeira C+1", final, false},
		{"Down da C+1 para C", preparo, true},
		{"Down da C para C−1", preparo - 1, true},
		{"Up novamente para C+1", final, false},
	} {
		t.Run(etapa.nome, func(t *testing.T) {
			var err error
			if etapa.descer {
				err = storage.MigrateDownTo(ctx, dsn, etapa.versao)
			} else {
				err = storage.MigrateUpTo(ctx, dsn, etapa.versao)
			}
			if err != nil {
				t.Fatalf("migrar para %d: %v", etapa.versao, err)
			}
			if versao := versaoDoBanco(t, pool); versao != etapa.versao {
				t.Fatalf("versão = %d, queria %d", versao, etapa.versao)
			}
			if depois := contagensDeRecursos(t, admin); !mapasIguais(contagens, depois) {
				t.Errorf("contagens mudaram: antes %v, depois %v", contagens, depois)
			}
			if depois := t4FotografarRecursos(t, admin); !reflect.DeepEqual(dados, depois) {
				t.Error("IDs, projetos, hashes ou slugs mudaram no ciclo de migrations")
			}
			t4ConferirLegado(t, admin, usuarios)
			if etapa.versao == preparo {
				t4ConferirPreparo(t, admin)
				if depois := t4CatalogoNaC(t, admin); depois != catalogo {
					t.Errorf("Down da C+1 não restaurou o catálogo da C:\nantes %s\ndepois %s", catalogo, depois)
				}
			}
		})
		if t.Failed() {
			return
		}
	}
}

// As definições vêm do catálogo da C do próprio banco, inclusive permissões
// da função de cota e expressões da política. Não são reconstruídas do Up.
func t4CatalogoNaC(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	if n := contar(t, admin, `SELECT count(*) FROM pg_policy
		WHERE polrelid = 'notif_channels'::regclass AND polname = 'notif_channels_cota_select'`); n != 1 {
		t.Fatalf("políticas de cota na C = %d, queria 1", n)
	}
	var catalogo string
	if err := admin.QueryRow(context.Background(), `SELECT jsonb_build_object(
		'guarda', pg_get_functiondef('guardar_notificacao_no_projeto'::regproc),
		'acl_guarda', (SELECT proacl::text FROM pg_proc WHERE oid = 'guardar_notificacao_no_projeto'::regproc),
		'comentario_guarda', obj_description('guardar_notificacao_no_projeto'::regproc, 'pg_proc'),
		'cota', pg_get_functiondef('cota_canais_do_titular(uuid)'::regprocedure),
		'acl_cota', (SELECT proacl::text FROM pg_proc WHERE oid = 'cota_canais_do_titular(uuid)'::regprocedure),
		'comentario_cota', obj_description('cota_canais_do_titular(uuid)'::regprocedure, 'pg_proc'),
		'politica', (SELECT jsonb_build_object('comando', polcmd, 'permissiva', polpermissive,
			'papeis', polroles::text, 'using', pg_get_expr(polqual, polrelid),
			'check', pg_get_expr(polwithcheck, polrelid), 'comentario', obj_description(oid, 'pg_policy')) FROM pg_policy
			WHERE polrelid = 'notif_channels'::regclass AND polname = 'notif_channels_cota_select'),
		'comentarios', (SELECT jsonb_object_agg(attrelid::regclass::text, col_description(attrelid, attnum))
			FROM pg_attribute WHERE attrelid IN ('targets'::regclass, 'heartbeats'::regclass,
			'notif_channels'::regclass, 'status_pages'::regclass) AND attname = 'user_id')
	)::text`).Scan(&catalogo); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(catalogo, "recurso_id") {
		t.Fatal("a guarda da C não contém recurso_id, do corpo vigente do 6.2")
	}
	return catalogo
}

func t4FotografarRecursos(t *testing.T, admin *pgxpool.Pool) map[string]string {
	t.Helper()
	fotos := map[string]string{}
	for tabela, campos := range map[string]string{
		"targets":        "id, user_id, project_id",
		"heartbeats":     "id, user_id, project_id, encode(ping_token_hash, 'hex') AS ping_hash",
		"notif_channels": "id, user_id, project_id, encode(verify_token_hash, 'hex') AS verify_hash",
		"status_pages":   "id, user_id, project_id, slug",
	} {
		var foto string
		// Tabela e campos são exclusivamente os literais acima.
		if err := admin.QueryRow(context.Background(), `SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY r.id), '[]'::jsonb)::text
			FROM (SELECT `+campos+` FROM `+tabela+`) r`).Scan(&foto); err != nil {
			t.Fatalf("fotografar %s: %v", tabela, err)
		}
		fotos[tabela] = foto
	}
	return fotos
}

func t4ConferirLegado(t *testing.T, admin *pgxpool.Pool, usuarios []legado) {
	t.Helper()
	for _, usuario := range usuarios {
		var ping, verifica []byte
		var slug string
		if err := admin.QueryRow(context.Background(), `
			SELECT h.ping_token_hash, c.verify_token_hash, p.slug
			  FROM heartbeats h JOIN notif_channels c ON c.id = $2
			  JOIN status_pages p ON p.id = $3 WHERE h.id = $1`, usuario.heartbeat, usuario.canal, usuario.pagina).
			Scan(&ping, &verifica, &slug); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ping, usuario.pingHash) || !bytes.Equal(verifica, usuario.verifyHash) || slug != usuario.slug {
			t.Errorf("segredos ou slug do usuário %s mudaram no contract", usuario.dono)
		}
	}
}
