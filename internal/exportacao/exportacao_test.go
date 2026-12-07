package exportacao_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/apikeys"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/exportacao"
	"github.com/BipoXDXD/stillon/internal/maintenance"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/storage/testdb"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// ipDoPedido é o ip_hash que o handler calcula e a exportação grava em
// account.exported.
var ipDoPedido = crypto.HashIP(bytes.Repeat([]byte{5}, 32), "198.51.100.23")

// agora é o relógio do cenário: generated_at tem de sair dele, nunca do
// relógio da máquina.
var agora = time.Date(2026, 11, 28, 12, 34, 56, 789000000, time.UTC)

// Os segredos semeados. Nenhum deles pode aparecer nos bytes da exportação,
// nem cru nem na forma em que o banco o guarda (hash, ciphertext).
const (
	urlDoWebhook           = "https://discord.com/api/webhooks/123/segredo"
	urlDoSlack             = "https://hooks.slack.com/services/T01234567/B89ABCDEF/tok-slack-secreto-1234"
	valorDoHeader       = "Bearer segredo-xyz"
	tokenDePing         = "ping-token-segredo-abc"
	segredoTOTP         = "JBSWY3DPEHPK3PXP-segredo-totp"
	codigoDeRecuperacao = "rec-code-segredo-9f8e"
	hashDaSenha            = "$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNlZ3JlZG8$hashsegredodasenha"
	nomeAlheio             = "Projeto-Alheio"
	urlWebhookGenerico     = "https://hooks.exemplo.com/notify/tok-webhook-secreto"
	segredoWebhook         = "whsec_segredo_hmac_exportacao_teste_12345"
	tokenChaveAtiva        = "stillon_pk_ativa_segredo_nao_pode_vazar_0001"
	tokenChaveRevogada     = "stillon_pk_revogada_segredo_nao_pode_vazar_0002"
	tituloManutencaoAlheia = "Manutencao-Alheia"
	corpoUpdateAlheio      = "Update-Alheio-Sigiloso"
	nomeChaveAlheia        = "Chave-Alheia"
	segredoWebhookAlheio   = "whsec_alheio_segredo_9999"
	emailAssinanteAtivo    = "assinante.ativo@terceiro.com"
	emailAssinantePendente = "assinante.pendente@terceiro.com"
	auditAlheioIDStr       = "00000000-0000-4000-8000-00000000a1e0"

	// O vínculo Discord da dona e o de outra conta. Saem o DiscordID e o nome
	// dela; o servidor, o cargo, a falha e o vínculo alheio, nunca.
	snowflakeDaDona  = "123456789012345678"
	nomeNoDiscord    = "Dona no Discord"
	servidorDaDona   = "611111111111111111"
	cargoDaDona      = "722222222222222222"
	falhaDoVinculo   = "falha-de-cargo-recusada"
	snowflakeDoOutro = "987654321098765432"
	servidorDoOutro  = "633333333333333333"
)

func novaCaixa(t *testing.T) *crypto.Box {
	t.Helper()
	box, err := crypto.NewBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func novoID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func novoUsuario(t *testing.T, pool *pgxpool.Pool, email string) uuid.UUID {
	t.Helper()
	id := novoID(t)
	if err := db.New(pool).InsertUser(context.Background(), db.InsertUserParams{
		ID: id, Email: email, PasswordHash: hashDaSenha, CreatedAt: agora.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// cenario guarda o que os testes conferem e os segredos em todas as formas
// em que o banco os guarda.
type cenario struct {
	pool      *pgxpool.Pool
	box       *crypto.Box
	dona      uuid.UUID
	padrao    uuid.UUID // Projeto padrão da dona (titular)
	coOwner   uuid.UUID // owner, mas não titular
	editor    uuid.UUID // member: só em memberships
	alheio    uuid.UUID // sem vínculo nenhum
	proibidos map[string]string
}

func montar(t *testing.T) cenario {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	box := novaCaixa(t)
	admin := testdb.Admin(t)

	dona := novoUsuario(t, pool, "dona@exemplo.com")
	outro := novoUsuario(t, pool, "outro@exemplo.com")
	c := cenario{pool: pool, box: box, dona: dona, proibidos: map[string]string{}}

	// Conta: segredo TOTP cifrado, aceite dos termos, código de recuperação.
	totpEnc, err := box.Seal([]byte(segredoTOTP), crypto.AAD("users", "totp_secret_enc", dona))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `UPDATE users SET totp_secret_enc = $2, totp_confirmed_at = $3,
		terms_version = '2026-11-28', terms_accepted_at = $3 WHERE id = $1`, dona, totpEnc, agora.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	hashRec := crypto.HashToken(codigoDeRecuperacao)
	if _, err := admin.Exec(ctx, `INSERT INTO totp_recovery_codes (id, user_id, code_hash, created_at)
		VALUES ($1, $2, $3, now())`, novoID(t), dona, hashRec); err != nil {
		t.Fatal(err)
	}

	// Sessão com ip_hash e hash de token.
	ipHash := crypto.HashIP(bytes.Repeat([]byte{9}, 32), "203.0.113.7")
	tokenHash := crypto.HashToken("token-de-sessao-segredo")
	testdb.FamiliaSintetica(t, dona, agora.Add(-time.Minute), agora.Add(time.Hour), tokenHash, ipHash)

	// Auditoria da conta com ip_hash.
	entidade := "target"
	if err := storage.InUserTx(ctx, pool, dona, func(q *db.Queries) error {
		return q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID: novoID(t), UserID: &dona, Action: "target.create", Entity: &entidade, EntityID: &dona,
			IpHash: ipHash, At: agora.Add(-time.Minute),
		})
	}); err != nil {
		t.Fatal(err)
	}

	// Projetos.
	c.padrao = testdb.ProjetoPadrao(t, dona)
	c.coOwner = testdb.NovoProjeto(t, outro, "Projeto-CoOwner")
	testdb.Membro(t, c.coOwner, dona, "owner")
	c.editor = testdb.NovoProjeto(t, outro, "Projeto-Editor")
	testdb.Membro(t, c.editor, dona, "member")
	c.alheio = testdb.NovoProjeto(t, outro, nomeAlheio)

	// Recursos do Projeto padrão: alvo com header, heartbeat com token de
	// ping, canal Discord com a URL do webhook e canal de e-mail.
	alvo := novoID(t)
	headersEnc, err := targets.SealHeaders(box, alvo, map[string]string{"Authorization": valorDoHeader})
	if err != nil {
		t.Fatal(err)
	}
	pingHash := crypto.HashToken(tokenDePing)
	discord := novoID(t)
	discordEnc, err := box.Seal([]byte(urlDoWebhook), crypto.AAD("notif_channels", "config_enc", discord))
	if err != nil {
		t.Fatal(err)
	}
	email := novoID(t)
	emailEnc, err := box.Seal([]byte("avisos@exemplo.com"), crypto.AAD("notif_channels", "config_enc", email))
	if err != nil {
		t.Fatal(err)
	}
	webhookID := novoID(t)
	webhookEnc, err := box.Seal([]byte(urlWebhookGenerico), crypto.AAD("notif_channels", "config_enc", webhookID))
	if err != nil {
		t.Fatal(err)
	}
	slackID := novoID(t)
	slackEnc, err := box.Seal([]byte(urlDoSlack), crypto.AAD("notif_channels", "config_enc", slackID))
	if err != nil {
		t.Fatal(err)
	}
	webhookAAD := append(crypto.AAD("notif_channels", "signing_secret_enc", webhookID), c.padrao[:]...)
	webhookSecEnc, err := box.Seal([]byte(segredoWebhook), webhookAAD)
	if err != nil {
		t.Fatal(err)
	}
	hashChaveAtiva := sha256.Sum256([]byte(tokenChaveAtiva))
	hashChaveRevogada := sha256.Sum256([]byte(tokenChaveRevogada))
	manutID := novoID(t)
	chaveAtivaID := novoID(t)
	revogadaID := novoID(t)
	paginaID := novoID(t)
	verificado := agora.Add(-time.Hour)
	err = storage.InProjectTx(ctx, pool, dona, c.padrao, func(q *db.Queries, _ tenancy.ProjectScope) error {
		if err := q.InsertTarget(ctx, db.InsertTargetParams{
			ID: alvo, UserID: dona, Name: "API", URL: "https://api.exemplo.com/health", Method: "GET",
			IntervalSec: 60, TimeoutMS: 5000, ExpectedStatus: 200, HeadersEnc: headersEnc, Enabled: true,
			NextRunAt: agora, CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		hbID := novoID(t)
		if err := q.InsertStatusPage(ctx, db.InsertStatusPageParams{
			ID: paginaID, UserID: dona, ProjectID: c.padrao, Slug: "status-dona", Title: "Status Dona",
			Published: true, AllowSubscriptions: true, CreatedAt: agora.Add(-time.Hour),
		}); err != nil {
			return err
		}
		if err := q.InsertStatusPageItem(ctx, db.InsertStatusPageItemParams{
			StatusPageID: paginaID, TargetID: alvo, DisplayName: "API Principal", GroupName: "Core", Position: 0,
		}); err != nil {
			return err
		}
		periodo := int32(300)
		if err := q.InsertHeartbeat(ctx, db.InsertHeartbeatParams{
			ID: hbID, UserID: dona, Name: "Backup", PingTokenHash: pingHash, PeriodSec: &periodo,
			GraceSec: 60, Enabled: true, CreatedAt: agora.Add(-time.Hour), DeadlineAt: agora.Add(time.Hour),
			ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: discord, UserID: dona, Kind: "discord", ConfigEnc: discordEnc, VerifiedAt: &verificado,
			CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		if _, err := q.UpdateChannelRouting(ctx, db.UpdateChannelRoutingParams{
			ProjectID: c.padrao, ID: discord, RouteScope: "filtered",
			RouteEvents: []string{"opened", "resolved"},
		}); err != nil {
			return err
		}
		if err := q.InsertChannelTags(ctx, db.InsertChannelTagsParams{
			ProjectID: c.padrao, ChannelID: discord, Tags: []string{"critico"},
		}); err != nil {
			return err
		}
		if err := q.InsertChannelTargets(ctx, db.InsertChannelTargetsParams{
			ProjectID: c.padrao, ChannelID: discord, TargetIds: []uuid.UUID{alvo},
		}); err != nil {
			return err
		}
		if err := q.InsertChannelHeartbeats(ctx, db.InsertChannelHeartbeatsParams{
			ProjectID: c.padrao, ChannelID: discord, HeartbeatIds: []uuid.UUID{hbID},
		}); err != nil {
			return err
		}
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: email, UserID: dona, Kind: "email", ConfigEnc: emailEnc, VerifiedAt: &verificado,
			CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: webhookID, UserID: dona, Kind: "webhook", ConfigEnc: webhookEnc, SigningSecretEnc: webhookSecEnc,
			VerifiedAt: &verificado, CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: slackID, UserID: dona, Kind: "slack", ConfigEnc: slackEnc,
			VerifiedAt: &verificado, CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		}); err != nil {
			return err
		}
		if err := q.InsertMaintenanceWindow(ctx, db.InsertMaintenanceWindowParams{
			ID: manutID, ProjectID: c.padrao, Title: "Manutencao Banco", Message: "Troca de disco",
			StartsAt: agora.Add(time.Hour), EndsAt: agora.Add(2 * time.Hour), Scope: maintenance.ScopeTargets,
			CreatedBy: dona, CreatedAt: agora.Add(-time.Hour),
		}); err != nil {
			return err
		}
		if err := q.InsertMaintenanceWindowTarget(ctx, db.InsertMaintenanceWindowTargetParams{
			MaintenanceID: manutID, TargetID: alvo,
		}); err != nil {
			return err
		}
		if _, err := q.InsertStatusUpdate(ctx, db.InsertStatusUpdateParams{
			ID: novoID(t), ProjectID: c.padrao, MaintenanceID: &manutID, Status: "scheduled",
			Body: "Janela agendada para madrugada.", CreatedBy: dona, CreatedAt: agora.Add(-30 * time.Minute),
		}); err != nil {
			return err
		}
		if _, err := q.InsertChaveProjeto(ctx, db.InsertChaveProjetoParams{
			ID: chaveAtivaID, ProjectID: c.padrao, Name: "Deploy CI", Prefix: tokenChaveAtiva[:apikeys.PrefixLen],
			KeyHash: hashChaveAtiva[:], Scope: string(apikeys.ScopeWrite), CreatedBy: dona, CreatedAt: agora.Add(-2 * time.Hour),
		}); err != nil {
			return err
		}
		if _, err := q.InsertChaveProjeto(ctx, db.InsertChaveProjetoParams{
			ID: revogadaID, ProjectID: c.padrao, Name: "Chave Antiga", Prefix: tokenChaveRevogada[:apikeys.PrefixLen],
			KeyHash: hashChaveRevogada[:], Scope: string(apikeys.ScopeRead), CreatedBy: dona, CreatedAt: agora.Add(-3 * time.Hour),
		}); err != nil {
			return err
		}
		if _, err := q.RevokeChaveProjeto(ctx, db.RevokeChaveProjetoParams{
			Now: agora.Add(-time.Hour), ProjectID: c.padrao, ID: revogadaID,
		}); err != nil {
			return err
		}
		entTarget := "target"
		return q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID: novoID(t), UserID: &dona, ProjectID: &c.padrao, Action: "target.created",
			Entity: &entTarget, EntityID: &alvo,
			IpHash: []byte{9, 9, 9}, At: agora.Add(-20 * time.Minute),
		})
	})
	if err != nil {
		t.Fatalf("semear o Projeto padrão: %v", err)
	}
	if err := storage.InProjectScopeTx(ctx, pool, tenancy.ProjectScope{
		ProjectID: c.padrao,
		APIKeyID:  chaveAtivaID,
		Role:      tenancy.RoleMember,
	}, func(q *db.Queries, _ tenancy.ProjectScope) error {
		entMaint := "maintenance"
		return q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID: novoID(t), ProjectID: &c.padrao, ApiKeyID: &chaveAtivaID, Action: "maintenance.created",
			Entity: &entMaint, EntityID: &manutID,
			IpHash: []byte{8, 8, 8}, At: agora.Add(-10 * time.Minute),
		})
	}); err != nil {
		t.Fatalf("semear auditoria da API Key: %v", err)
	}

	subAtivoID := novoID(t)
	subPendID := novoID(t)
	subAtivoEnc, err := box.Seal([]byte(emailAssinanteAtivo), crypto.AAD("status_page_subscribers", "email_enc", subAtivoID))
	if err != nil {
		t.Fatal(err)
	}
	subPendEnc, err := box.Seal([]byte(emailAssinantePendente), crypto.AAD("status_page_subscribers", "email_enc", subPendID))
	if err != nil {
		t.Fatal(err)
	}
	subAtivoHash := sha256.Sum256([]byte(emailAssinanteAtivo))
	subPendHash := sha256.Sum256([]byte(emailAssinantePendente))
	if _, err := admin.Exec(ctx, `
		INSERT INTO status_page_subscribers (id, status_page_id, email_enc, email_hash, confirmed_at, confirm_token_hash, confirm_expires_at, unsub_token_hash, unsub_token_enc, created_at)
		VALUES ($1, $2, $3, $4, $5, NULL, NULL, $6, '\x01', $5),
		       ($7, $2, $8, $9, NULL, $10, $11, $12, '\x02', $5)`,
		subAtivoID, paginaID, subAtivoEnc, subAtivoHash[:], agora.Add(-time.Minute),
		crypto.HashToken("unsub-ativo"), subPendID, subPendEnc, subPendHash[:],
		crypto.HashToken("confirm-pend"), agora.Add(time.Hour), crypto.HashToken("unsub-pend")); err != nil {
		t.Fatalf("semear assinantes: %v", err)
	}

	// Recursos em projeto alheio: nunca podem vazar para a exportação da dona.
	webhookAlheioID := novoID(t)
	webhookAlheioEnc, err := box.Seal([]byte("https://alheio.exemplo.com/hook"), crypto.AAD("notif_channels", "config_enc", webhookAlheioID))
	if err != nil {
		t.Fatal(err)
	}
	webhookAlheioSecEnc, err := box.Seal([]byte(segredoWebhookAlheio), append(crypto.AAD("notif_channels", "signing_secret_enc", webhookAlheioID), c.alheio[:]...))
	if err != nil {
		t.Fatal(err)
	}
	manutAlheiaID := novoID(t)
	hashAlheia := sha256.Sum256([]byte("stillon_pk_alheia_segredo_0003"))
	err = storage.InProjectTx(ctx, pool, outro, c.alheio, func(q *db.Queries, _ tenancy.ProjectScope) error {
		if err := q.InsertChannel(ctx, db.InsertChannelParams{
			ID: webhookAlheioID, UserID: outro, Kind: "webhook", ConfigEnc: webhookAlheioEnc, SigningSecretEnc: webhookAlheioSecEnc,
			VerifiedAt: &verificado, CreatedAt: agora.Add(-time.Hour), ProjectID: c.alheio,
		}); err != nil {
			return err
		}
		if err := q.InsertMaintenanceWindow(ctx, db.InsertMaintenanceWindowParams{
			ID: manutAlheiaID, ProjectID: c.alheio, Title: tituloManutencaoAlheia, Message: "Alheia",
			StartsAt: agora.Add(time.Hour), EndsAt: agora.Add(2 * time.Hour), Scope: maintenance.ScopeAll,
			CreatedBy: outro, CreatedAt: agora.Add(-time.Hour),
		}); err != nil {
			return err
		}
		if _, err := q.InsertStatusUpdate(ctx, db.InsertStatusUpdateParams{
			ID: novoID(t), ProjectID: c.alheio, MaintenanceID: &manutAlheiaID, Status: "scheduled",
			Body: corpoUpdateAlheio, CreatedBy: outro, CreatedAt: agora.Add(-30 * time.Minute),
		}); err != nil {
			return err
		}
		if _, err := q.InsertChaveProjeto(ctx, db.InsertChaveProjetoParams{
			ID: novoID(t), ProjectID: c.alheio, Name: nomeChaveAlheia, Prefix: "stillon_pk_alh",
			KeyHash: hashAlheia[:], Scope: string(apikeys.ScopeRead), CreatedBy: outro, CreatedAt: agora.Add(-time.Hour),
		}); err != nil {
			return err
		}
		entAlheio := "target"
		return q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID: uuid.MustParse(auditAlheioIDStr), UserID: &outro, ProjectID: &c.alheio, Action: "target.created",
			Entity: &entAlheio, EntityID: &manutAlheiaID, At: agora.Add(-15 * time.Minute),
		})
	})
	if err != nil {
		t.Fatalf("semear projeto alheio: %v", err)
	}

	// Vínculos Discord, por fora da RLS: o da dona com cargo confirmado e uma
	// falha registrada, e o de outra conta.
	if _, err := admin.Exec(ctx, `
		INSERT INTO discord_links (id, discord_id, user_id, display_name, guild_id, role_id, desired, observed,
		                           confirmed_at, last_failure, attempts, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'present', 'present', $7, $8, 2, $9, $7),
		       ($10, $11, $12, 'Outro no Discord', $13, $6, 'present', 'unknown', NULL, NULL, 0, $9, $9)`,
		novoID(t), snowflakeDaDona, dona, nomeNoDiscord, servidorDaDona, cargoDaDona, agora.Add(-time.Minute),
		falhaDoVinculo, agora.Add(-2*time.Hour), novoID(t), snowflakeDoOutro, outro, servidorDoOutro); err != nil {
		t.Fatal(err)
	}

	for nome, b := range map[string][]byte{
		"segredo TOTP cifrado": totpEnc, "hash do código de recuperação": hashRec, "ip_hash": ipHash,
		"hash do token de sessão": tokenHash, "hash do token de ping": pingHash,
		"URL do webhook cifrada": discordEnc, "URL do slack cifrada": slackEnc, "headers cifrados": headersEnc,
		"URL do webhook genérico cifrada": webhookEnc, "segredo do webhook cifrado": webhookSecEnc,
		"hash da chave ativa": hashChaveAtiva[:], "hash da chave revogada": hashChaveRevogada[:],
		"email assinante ativo cifrado": subAtivoEnc, "email assinante pendente cifrado": subPendEnc,
		"email_hash assinante ativo": subAtivoHash[:], "email_hash assinante pendente": subPendHash[:],
	} {
		c.proibidos[nome+" (hex)"] = hex.EncodeToString(b)
		c.proibidos[nome+" (base64)"] = base64.StdEncoding.EncodeToString(b)
	}
	for nome, s := range map[string]string{
		"URL do webhook": urlDoWebhook, "token do webhook": "segredo", "URL do Slack": urlDoSlack, "token do Slack": "tok-slack-secreto-1234", "valor do header": valorDoHeader,
		"URL do webhook genérico": urlWebhookGenerico, "token do webhook genérico": "tok-webhook-secreto",
		"segredo HMAC do webhook": segredoWebhook, "token da chave ativa": tokenChaveAtiva, "token da chave revogada": tokenChaveRevogada,
		"manutenção alheia": tituloManutencaoAlheia, "update alheio": corpoUpdateAlheio, "chave alheia": nomeChaveAlheia,
		"segredo webhook alheio": segredoWebhookAlheio,
		"email assinante ativo": emailAssinanteAtivo, "email assinante pendente": emailAssinantePendente,
		"token de ping": tokenDePing, "segredo TOTP": segredoTOTP, "código de recuperação": codigoDeRecuperacao,
		"hash da senha": hashDaSenha, "projeto alheio": nomeAlheio,
		"servidor do Discord": servidorDaDona, "cargo do Discord": cargoDaDona, "falha do vínculo": falhaDoVinculo,
		"DiscordID alheio": snowflakeDoOutro, "servidor alheio": servidorDoOutro, "nome alheio no Discord": "Outro no Discord",
	} {
		c.proibidos[nome] = s
	}
	return c
}

func exportar(t *testing.T, c cenario) []byte {
	t.Helper()
	var buf bytes.Buffer
	exportarEm(t, c, &buf)
	return buf.Bytes()
}

func exportarEm(t *testing.T, c cenario, w io.Writer) {
	t.Helper()
	if err := exportacao.Novo(c.pool, c.box, clock.NewFake(agora)).Escrever(context.Background(), c.dona, ipDoPedido, w); err != nil {
		t.Fatalf("exportar: %v", err)
	}
}

func decodificar(t *testing.T, b []byte) map[string]json.RawMessage {
	t.Helper()
	var topo map[string]json.RawMessage
	if err := json.Unmarshal(b, &topo); err != nil {
		t.Fatalf("a exportação não é um JSON válido: %v\n%s", err, b)
	}
	return topo
}

func TestExportacaoTemFormatoVersionado(t *testing.T) {
	topo := decodificar(t, exportar(t, montar(t)))
	var cab struct {
		Format      string    `json:"format"`
		Version     *int      `json:"version"`
		GeneratedAt time.Time `json:"generated_at"`
	}
	b, _ := json.Marshal(topo)
	if err := json.Unmarshal(b, &cab); err != nil {
		t.Fatal(err)
	}
	if cab.Format != "stillon-export" {
		t.Errorf("format = %q, esperado stillon-export", cab.Format)
	}
	if cab.Version == nil || *cab.Version != 1 {
		t.Errorf("version = %v, esperado 1", cab.Version)
	}
	if !cab.GeneratedAt.Equal(agora) {
		t.Errorf("generated_at = %v, esperado o relógio do cenário %v", cab.GeneratedAt, agora)
	}
}

func chaves(m map[string]json.RawMessage) []string {
	return slices.Sorted(maps.Keys(m))
}

func TestExportacaoChavesDaVersao1(t *testing.T) {
	topo := decodificar(t, exportar(t, montar(t)))
	esperadas := []string{"account", "audit", "discord", "format", "generated_at", "memberships", "projects", "sessions", "version"}
	if got := chaves(topo); !slices.Equal(got, esperadas) {
		t.Errorf("chaves de topo = %v, esperado %v", got, esperadas)
	}
	var discord map[string]json.RawMessage
	if err := json.Unmarshal(topo["discord"], &discord); err != nil || discord == nil {
		t.Fatalf("discord = %s (%v): esperado o objeto do vínculo", topo["discord"], err)
	}
	esperadasDiscord := []string{"discord_id", "display_name", "linked_at", "removal_pending", "role_confirmed_at"}
	if got := chaves(discord); !slices.Equal(got, esperadasDiscord) {
		t.Errorf("chaves de discord = %v, esperado %v", got, esperadasDiscord)
	}
	var projetos []map[string]json.RawMessage
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil || len(projetos) == 0 {
		t.Fatalf("projects = %s (%v): esperado ao menos um projeto", topo["projects"], err)
	}
	esperadasProj := []string{"api_keys", "audit_logs", "channels", "created_at", "heartbeats", "id", "incidents", "invitations",
		"is_default", "maintenances", "members", "name", "rollups", "status_pages", "status_updates", "targets"}
	if got := chaves(projetos[0]); !slices.Equal(got, esperadasProj) {
		t.Errorf("chaves de projects[0] = %v, esperado %v", got, esperadasProj)
	}
}

// O vínculo sai com os valores da linha: desired absent é removal_pending.
// Sem vínculo, a chave continua, com null.
func TestExportacaoDoVinculoDiscord(t *testing.T) {
	c := montar(t)
	admin := testdb.Admin(t)
	ctx := context.Background()
	if _, err := admin.Exec(ctx, `UPDATE discord_links SET desired = 'absent' WHERE user_id = $1`, c.dona); err != nil {
		t.Fatal(err)
	}
	var v struct {
		DiscordID       string     `json:"discord_id"`
		DisplayName     string     `json:"display_name"`
		LinkedAt        time.Time  `json:"linked_at"`
		RemovalPending  bool       `json:"removal_pending"`
		RoleConfirmedAt *time.Time `json:"role_confirmed_at"`
	}
	if err := json.Unmarshal(decodificar(t, exportar(t, c))["discord"], &v); err != nil {
		t.Fatal(err)
	}
	if v.DiscordID != snowflakeDaDona || v.DisplayName != nomeNoDiscord || !v.RemovalPending ||
		!v.LinkedAt.Equal(agora.Add(-2*time.Hour)) || v.RoleConfirmedAt == nil || !v.RoleConfirmedAt.Equal(agora.Add(-time.Minute)) {
		t.Errorf("discord = %+v: esperado o vínculo da dona com a remoção pendente", v)
	}

	if _, err := admin.Exec(ctx, `DELETE FROM discord_links WHERE user_id = $1`, c.dona); err != nil {
		t.Fatal(err)
	}
	topo := decodificar(t, exportar(t, c))
	if got, ok := topo["discord"]; !ok || string(got) != "null" {
		t.Errorf("discord sem vínculo = %s (presente: %v), esperado null", got, ok)
	}
}

func TestExportacaoIncluiProjetosOndeEOwner(t *testing.T) {
	c := montar(t)
	topo := decodificar(t, exportar(t, c))
	var projetos []struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil {
		t.Fatal(err)
	}
	var pertencas []struct {
		ProjectID uuid.UUID `json:"project_id"`
		Role      string    `json:"role"`
		IsTitular bool      `json:"is_titular"`
	}
	if err := json.Unmarshal(topo["memberships"], &pertencas); err != nil {
		t.Fatal(err)
	}
	ids := make([]uuid.UUID, 0, len(projetos))
	for _, p := range projetos {
		ids = append(ids, p.ID)
	}
	if !slices.Contains(ids, c.padrao) || !slices.Contains(ids, c.coOwner) {
		t.Errorf("projects = %v: esperado o Projeto padrão %s e o de owner não titular %s", ids, c.padrao, c.coOwner)
	}
	if slices.Contains(ids, c.editor) {
		t.Errorf("projects traz o projeto %s em que ela é member: só owner entra em projects", c.editor)
	}
	papeis := map[uuid.UUID]string{}
	for _, m := range pertencas {
		papeis[m.ProjectID] = m.Role
	}
	if papeis[c.editor] != "member" || papeis[c.coOwner] != "owner" || papeis[c.padrao] != "owner" {
		t.Errorf("memberships = %+v: esperado o padrão e o co-owner como owner e o editor como member", pertencas)
	}
	if _, ok := papeis[c.alheio]; ok {
		t.Errorf("memberships traz o projeto alheio %s", c.alheio)
	}
}

func TestExportacaoNaoVazaSegredoNemProjetoAlheio(t *testing.T) {
	c := montar(t)
	saida := exportar(t, c)
	decodificar(t, saida) // JSON inteiro e válido
	for nome, s := range c.proibidos {
		if strings.Contains(string(saida), s) {
			t.Errorf("a exportação contém %s (%q)", nome, s)
		}
	}
	// Prova de que a exportação leu os recursos semeados: sem o hint do
	// webhook e o nome do header, a ausência dos segredos não provaria nada.
	for _, esperado := range []string{
		"webhook …123", "hooks.exemplo.com/…", "slack …CDEF", "Authorization", "[omitido]", "avisos@exemplo.com", "Backup",
		snowflakeDaDona, nomeNoDiscord,
		"Manutencao Banco", "Janela agendada para madrugada.", "Deploy CI", "Chave Antiga",
		tokenChaveAtiva[:apikeys.PrefixLen], tokenChaveRevogada[:apikeys.PrefixLen],
	} {
		if !strings.Contains(string(saida), esperado) {
			t.Errorf("a exportação não contém %q: o recurso semeado não foi lido", esperado)
		}
	}
}

func TestExportacaoIncluiManutencoesUpdatesEChavesAPI(t *testing.T) {
	c := montar(t)
	var projetos []struct {
		ID           uuid.UUID `json:"id"`
		Maintenances []struct {
			ID        uuid.UUID   `json:"id"`
			Title     string      `json:"title"`
			Message   string      `json:"message"`
			Scope     string      `json:"scope"`
			TargetIDs []uuid.UUID `json:"target_ids"`
		} `json:"maintenances"`
		StatusUpdates []struct {
			ID            uuid.UUID  `json:"id"`
			IncidentID    *uuid.UUID `json:"incident_id"`
			MaintenanceID *uuid.UUID `json:"maintenance_id"`
			Status        string     `json:"status"`
			Body          string     `json:"body"`
		} `json:"status_updates"`
		APIKeys []struct {
			ID         uuid.UUID  `json:"id"`
			Name       string     `json:"name"`
			Prefix     string     `json:"prefix"`
			Scope      string     `json:"scope"`
			LastUsedAt *time.Time `json:"last_used_at"`
			RevokedAt  *time.Time `json:"revoked_at"`
		} `json:"api_keys"`
		Channels []struct {
			Kind    string `json:"kind"`
			Routing *struct {
				Scope        string      `json:"scope"`
				Events       []string    `json:"events"`
				Tags         []string    `json:"tags"`
				TargetIDs    []uuid.UUID `json:"target_ids"`
				HeartbeatIDs []uuid.UUID `json:"heartbeat_ids"`
			} `json:"routing"`
		} `json:"channels"`
		AuditLogs []struct {
			ID           uuid.UUID `json:"id"`
			Action       string    `json:"action"`
			Entity       string    `json:"entity"`
			ActorType    string    `json:"actor_type"`
			ActorEmail   string    `json:"actor_email,omitempty"`
			APIKeyPrefix string    `json:"api_key_prefix,omitempty"`
		} `json:"audit_logs"`
	}
	bruto := exportar(t, c)
	if bytes.Contains(bruto, []byte(`"ip_hash"`)) || bytes.Contains(bruto, []byte(auditAlheioIDStr)) {
		t.Fatalf("exportação vazou ip_hash ou audit_log alheio: %s", string(bruto))
	}
	topo := decodificar(t, bruto)
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil {
		t.Fatal(err)
	}
	for _, p := range projetos {
		if p.Maintenances == nil || p.StatusUpdates == nil || p.APIKeys == nil || p.AuditLogs == nil {
			t.Fatalf("slices nil no projeto %s: maint=%v updates=%v keys=%v audit=%v", p.ID, p.Maintenances == nil, p.StatusUpdates == nil, p.APIKeys == nil, p.AuditLogs == nil)
		}
		if p.ID != c.padrao {
			continue
		}
		if len(p.Maintenances) != 1 || p.Maintenances[0].Title != "Manutencao Banco" || len(p.Maintenances[0].TargetIDs) != 1 {
			t.Errorf("maintenances inesperadas: %+v", p.Maintenances)
		}
		if len(p.StatusUpdates) != 1 || p.StatusUpdates[0].Body != "Janela agendada para madrugada." || p.StatusUpdates[0].MaintenanceID == nil {
			t.Errorf("status_updates inesperados: %+v", p.StatusUpdates)
		}
		if len(p.APIKeys) != 2 {
			t.Fatalf("api_keys = %d, queria 2 (ativa + revogada)", len(p.APIKeys))
		}
		var ativas, revogadas int
		for _, k := range p.APIKeys {
			if k.RevokedAt != nil {
				revogadas++
			} else {
				ativas++
			}
		}
		if ativas != 1 || revogadas != 1 {
			t.Errorf("esperava 1 chave ativa e 1 revogada, veio ativas=%d revogadas=%d", ativas, revogadas)
		}
		var discordVisto bool
		for _, ch := range p.Channels {
			if ch.Routing == nil {
				t.Fatalf("canal %s veio sem routing", ch.Kind)
			}
			if ch.Kind == "discord" {
				discordVisto = true
				if ch.Routing.Scope != "filtered" || !slices.Equal(ch.Routing.Tags, []string{"critico"}) ||
					len(ch.Routing.TargetIDs) != 1 || len(ch.Routing.HeartbeatIDs) != 1 ||
					!slices.Equal(ch.Routing.Events, []string{"opened", "resolved"}) {
					t.Errorf("routing do discord inesperado: %+v", ch.Routing)
				}
			}
		}
		if !discordVisto {
			t.Error("canal discord não encontrado em projects[0].channels")
		}
		if len(p.AuditLogs) != 2 {
			t.Fatalf("audit_logs = %d, queria 2 (usuário + api_key): %+v", len(p.AuditLogs), p.AuditLogs)
		}
		if p.AuditLogs[0].ActorType != "api_key" || p.AuditLogs[0].APIKeyPrefix != tokenChaveAtiva[:apikeys.PrefixLen] {
			t.Errorf("primeiro audit_log inesperado: %+v", p.AuditLogs[0])
		}
		if p.AuditLogs[1].ActorType != "user" || p.AuditLogs[1].ActorEmail == "" {
			t.Errorf("segundo audit_log inesperado: %+v", p.AuditLogs[1])
		}
	}
}

func TestExportacaoIncluiStatusPageV3SemEmailDeAssinante(t *testing.T) {
	c := montar(t)
	topo := decodificar(t, exportar(t, c))
	var projetos []struct {
		ID          uuid.UUID `json:"id"`
		StatusPages []struct {
			Slug                  string `json:"slug"`
			AllowSubscriptions    bool   `json:"allow_subscriptions"`
			ActiveSubscriberCount int64  `json:"active_subscriber_count"`
			Items                 []struct {
				DisplayName string `json:"display_name"`
				GroupName   string `json:"group_name"`
			} `json:"items"`
		} `json:"status_pages"`
	}
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil {
		t.Fatal(err)
	}
	for _, p := range projetos {
		if p.ID != c.padrao {
			continue
		}
		if len(p.StatusPages) != 1 {
			t.Fatalf("status_pages = %d, queria 1", len(p.StatusPages))
		}
		sp := p.StatusPages[0]
		if sp.Slug != "status-dona" || !sp.AllowSubscriptions || sp.ActiveSubscriberCount != 1 {
			t.Errorf("status_page inesperada: %+v", sp)
		}
		if len(sp.Items) != 1 || sp.Items[0].DisplayName != "API Principal" || sp.Items[0].GroupName != "Core" {
			t.Errorf("items inesperados: %+v", sp.Items)
		}
	}
}

// Um alvo cujos headers não decifram (chave trocada, linha adulterada) sai com
// headers vazios, como os canais, em vez de derrubar a exportação inteira.
func TestExportacaoDegradaHeaderQueNaoDecifra(t *testing.T) {
	c := montar(t)
	ctx := context.Background()
	quebrado := novoID(t)
	// Selado para outro alvo: a AAD não bate e o Open recusa.
	alheio, err := targets.SealHeaders(c.box, novoID(t), map[string]string{"X-Token": "segredo-do-outro"})
	if err != nil {
		t.Fatal(err)
	}
	err = storage.InProjectTx(ctx, c.pool, c.dona, c.padrao, func(q *db.Queries, _ tenancy.ProjectScope) error {
		return q.InsertTarget(ctx, db.InsertTargetParams{
			ID: quebrado, UserID: c.dona, Name: "Quebrado", URL: "https://quebrado.exemplo.com", Method: "GET",
			IntervalSec: 60, TimeoutMS: 5000, ExpectedStatus: 200, HeadersEnc: alheio, Enabled: true,
			NextRunAt: agora, CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
		})
	})
	if err != nil {
		t.Fatalf("semear o alvo quebrado: %v", err)
	}

	topo := decodificar(t, exportar(t, c))
	var projetos []struct {
		ID      uuid.UUID `json:"id"`
		Targets []struct {
			ID      uuid.UUID          `json:"id"`
			Headers *map[string]string `json:"headers"`
		} `json:"targets"`
	}
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil {
		t.Fatal(err)
	}
	achou := false
	for _, p := range projetos {
		for _, a := range p.Targets {
			if a.ID != quebrado {
				continue
			}
			achou = true
			if a.Headers == nil || len(*a.Headers) != 0 {
				t.Errorf("headers do alvo quebrado = %v, esperado {}", a.Headers)
			}
		}
	}
	if !achou {
		t.Errorf("o alvo quebrado %s não saiu na exportação", quebrado)
	}
}

// Toda exportação fica na auditoria da conta (account.exported), com o
// instante do relógio injetado.
func TestExportacaoRegistraNaAuditoria(t *testing.T) {
	c := montar(t)
	exportar(t, c)
	admin := testdb.Admin(t)
	var n int
	var em time.Time
	if err := admin.QueryRow(context.Background(), `SELECT count(*), max(at) FROM audit_log
		WHERE user_id = $1 AND action = 'account.exported'`, c.dona).Scan(&n, &em); err != nil {
		t.Fatal(err)
	}
	if n != 1 || !em.Equal(agora) {
		t.Errorf("account.exported = %d em %v, queria 1 em %v", n, em, agora)
	}
	// O ip_hash da origem fica no registro, como nas outras auditorias da conta.
	var ip []byte
	if err := admin.QueryRow(context.Background(), `SELECT ip_hash FROM audit_log
		WHERE user_id = $1 AND action = 'account.exported'`, c.dona).Scan(&ip); err != nil {
		t.Fatal(err)
	}
	if ip == nil || !bytes.Equal(ip, ipDoPedido) {
		t.Errorf("ip_hash de account.exported = %x, queria %x", ip, ipDoPedido)
	}
}

// semearRollups põe n horas de rollup no alvo, terminando antes de agora.
func semearRollups(t *testing.T, alvo uuid.UUID, n int) {
	t.Helper()
	inicio := agora.Truncate(time.Hour).Add(-time.Duration(n) * time.Hour)
	for i := range n {
		if _, err := testdb.Admin(t).Exec(context.Background(), `INSERT INTO check_rollup_1h
			(target_id, bucket, total, ok, p50, p95, p99, max) VALUES ($1, $2, 60, 59, 100, 200, 300, 400)`,
			alvo, inicio.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

// escritaVigiada chama vigia antes de cada escrita, com o que já saiu.
type escritaVigiada struct {
	buf   bytes.Buffer
	vigia func(saiu []byte)
}

func (e *escritaVigiada) Write(p []byte) (int, error) {
	e.vigia(e.buf.Bytes())
	return e.buf.Write(p)
}

// Os rollups saem alvo a alvo: os de um alvo são lidos só depois que os do
// anterior já foram escritos, cada leitura numa transação curta. A prova: no
// instante em que o primeiro rollup sai, os rollups do outro alvo são
// apagados por fora; quem lê alvo a alvo não os leva, e quem carregasse o
// projeto inteiro antes de escrever os levaria. Durante toda a escrita,
// nenhuma conexão deste banco fica "idle in transaction".
func TestExportacaoLeRollupsAlvoAAlvoSemTransacaoAberta(t *testing.T) {
	c := montar(t)
	ctx := context.Background()
	admin := testdb.Admin(t)
	alvos := []uuid.UUID{novoID(t), novoID(t)}
	err := storage.InProjectTx(ctx, c.pool, c.dona, c.padrao, func(q *db.Queries, _ tenancy.ProjectScope) error {
		for i, id := range alvos {
			if err := q.InsertTarget(ctx, db.InsertTargetParams{
				ID: id, UserID: c.dona, Name: fmt.Sprintf("Alvo-%d", i), URL: "https://exemplo.com", Method: "GET",
				IntervalSec: 60, TimeoutMS: 5000, ExpectedStatus: 200, Enabled: true,
				NextRunAt: agora, CreatedAt: agora.Add(-time.Hour), ProjectID: c.padrao,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("semear os alvos: %v", err)
	}
	for _, id := range alvos {
		semearRollups(t, id, 3)
	}

	var primeiro, apagado uuid.UUID
	escritas, abertas := 0, 0
	w := &escritaVigiada{}
	w.vigia = func(saiu []byte) {
		escritas++
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid()
			  AND state LIKE 'idle in transaction%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		abertas += n
		if primeiro != uuid.Nil {
			return
		}
		i := bytes.Index(saiu, []byte(`"rollups":[{`))
		if i < 0 {
			return
		}
		const chave = `"target_id":"`
		j := bytes.Index(saiu[i:], []byte(chave))
		if j < 0 || len(saiu) < i+j+len(chave)+36 {
			return // o primeiro rollup ainda não saiu inteiro
		}
		id, err := uuid.ParseBytes(saiu[i+j+len(chave) : i+j+len(chave)+36])
		if err != nil {
			t.Fatal(err)
		}
		primeiro = id
		apagado = alvos[0]
		if id == alvos[0] {
			apagado = alvos[1]
		}
		if _, err := admin.Exec(ctx, `DELETE FROM check_rollup_1h WHERE target_id = $1`, apagado); err != nil {
			t.Fatal(err)
		}
	}
	exportarEm(t, c, w)

	topo := decodificar(t, w.buf.Bytes())
	var projetos []struct {
		ID      uuid.UUID `json:"id"`
		Rollups []struct {
			TargetID uuid.UUID `json:"target_id"`
			Bucket   time.Time `json:"bucket"`
			Total    int       `json:"total"`
			OK       int       `json:"ok"`
			P99      *int      `json:"p99"`
		} `json:"rollups"`
	}
	if err := json.Unmarshal(topo["projects"], &projetos); err != nil {
		t.Fatal(err)
	}
	porAlvo := map[uuid.UUID]int{}
	for _, p := range projetos {
		for _, r := range p.Rollups {
			if r.Total != 60 || r.OK != 59 || r.P99 == nil || *r.P99 != 300 || r.Bucket.IsZero() {
				t.Errorf("rollup fora do formato: %+v", r)
			}
			porAlvo[r.TargetID]++
		}
	}
	if primeiro == uuid.Nil {
		t.Fatalf("nenhum rollup saiu: %s", w.buf.Bytes())
	}
	if porAlvo[primeiro] != 3 {
		t.Errorf("rollups do alvo %s = %d, queria 3", primeiro, porAlvo[primeiro])
	}
	if porAlvo[apagado] != 0 {
		t.Errorf("rollups do alvo %s = %d, queria 0: os rollups foram lidos antes de o primeiro alvo sair", apagado, porAlvo[apagado])
	}
	if escritas == 0 || abertas != 0 {
		t.Errorf("%d transações abertas vistas em %d escritas, queria 0", abertas, escritas)
	}
}
