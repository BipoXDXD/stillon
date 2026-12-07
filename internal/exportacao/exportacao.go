// Package exportacao escreve os dados da conta em JSON versionado
// ("stillon-export", versão 1): a conta, as sessões vivas, a auditoria, o
// vínculo com o Discord (ou null), os vínculos com projetos e, dos projetos
// em que a pessoa é owner, os recursos.
//
// Nunca entram: hash de senha, segredo TOTP, códigos de recuperação, hashes
// de token, key_hash de API keys, ip_hash, a URL do webhook (vai só o hint),
// segredos de assinatura de webhook (signing_secret_enc), os valores dos
// headers (vão só os nomes, com o valor "[omitido]"), o token de ping e os
// checks brutos. Do vínculo Discord saem só o DiscordID, o nome e as datas:
// nunca o servidor, o cargo, a falha do worker nem o contador. Os DTOs são
// deste pacote: um campo novo numa query não entra na exportação sem passar
// por aqui.
package exportacao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/notify"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

const (
	// Formato e Versao identificam o arquivo. Mudar o formato de um campo ou
	// tirar uma chave pede versão nova.
	Formato = "stillon-export"
	Versao  = 1

	// AcaoDeAuditoria é o registro que cada exportação deixa em audit_log.
	AcaoDeAuditoria = "account.exported"

	omitido = "[omitido]"
	// pagina é o tamanho de cada leitura paginada (alvos, heartbeats,
	// incidentes).
	pagina int32 = 100
)

// ErrUsuarioInexistente: o usuário pedido não existe mais.
var ErrUsuarioInexistente = errors.New("usuário inexistente")

// errDeixouDeSerOwner: a pessoa perdeu o papel de owner (ou a pertença) no
// meio da escrita de um projeto. O começo dele já saiu, então a exportação
// falha em vez de terminar sem o resto.
var errDeixouDeSerOwner = errors.New("deixou de ser owner do projeto durante a exportação")

// Servico lê e escreve a exportação. box abre os headers dos alvos (só os
// nomes saem) e o destino dos canais (sai o hint e, do e-mail, o endereço).
type Servico struct {
	pool *pgxpool.Pool
	box  *crypto.Box
	clk  clock.Clock
}

func Novo(pool *pgxpool.Pool, box *crypto.Box, clk clock.Clock) *Servico {
	return &Servico{pool: pool, box: box, clk: clk}
}

type conta struct {
	ID              uuid.UUID  `json:"id"`
	Email           string     `json:"email"`
	EmailVerified   bool       `json:"email_verified"`
	TOTPEnabled     bool       `json:"totp_enabled"`
	CreatedAt       time.Time  `json:"created_at"`
	TermsVersion    *string    `json:"terms_version"`
	TermsAcceptedAt *time.Time `json:"terms_accepted_at"`
}

// vinculoDiscord é o vínculo da conta com o Discord. RemovalPending: ela
// desvinculou e o cargo ainda não foi retirado.
type vinculoDiscord struct {
	DiscordID       string     `json:"discord_id"`
	DisplayName     string     `json:"display_name"`
	LinkedAt        time.Time  `json:"linked_at"`
	RoleConfirmedAt *time.Time `json:"role_confirmed_at"`
	RemovalPending  bool       `json:"removal_pending"`
}

type sessao struct {
	ID         uuid.UUID `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type auditoria struct {
	Action   string     `json:"action"`
	Entity   *string    `json:"entity"`
	EntityID *uuid.UUID `json:"entity_id"`
	At       time.Time  `json:"at"`
}

type pertenca struct {
	ProjectID   uuid.UUID `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Role        string    `json:"role"`
	IsTitular   bool      `json:"is_titular"`
}

type projeto struct {
	ID            uuid.UUID             `json:"id"`
	Name          string                `json:"name"`
	IsDefault     bool                  `json:"is_default"`
	CreatedAt     time.Time             `json:"created_at"`
	Members       []membro              `json:"members"`
	Invitations   []convite             `json:"invitations"`
	Targets       []alvo                `json:"targets"`
	Heartbeats    []heartbeat           `json:"heartbeats"`
	Channels      []canal               `json:"channels"`
	StatusPages   []paginaDeStatus      `json:"status_pages"`
	Incidents     []incidente           `json:"incidents"`
	Maintenances  []manutencao          `json:"maintenances"`
	StatusUpdates []atualizacaoDeStatus `json:"status_updates"`
	ChavesProjeto []chaveProjeto        `json:"api_keys"`
	AuditLogs     []auditoriaProjeto    `json:"audit_logs"`
	// "rollups" fecha o objeto e não mora aqui: escreverProjeto o emite alvo
	// a alvo, sem guardar o histórico do projeto inteiro na memória.
}

type membro struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type convite struct {
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
}

type alvo struct {
	ID                  uuid.UUID         `json:"id"`
	Kind                string            `json:"kind"`
	Name                string            `json:"name"`
	URL                 string            `json:"url"`
	Method              string            `json:"method"`
	IntervalSec         int32             `json:"interval_sec"`
	TimeoutMS           int32             `json:"timeout_ms"`
	ExpectedStatus      int32             `json:"expected_status"`
	Headers             map[string]string `json:"headers"`
	DegradedThresholdMS *int32            `json:"degraded_threshold_ms"`
	Enabled             bool              `json:"enabled"`
	CreatedAt           time.Time         `json:"created_at"`
	TLSWarn             bool              `json:"tls_warn"`
	TLSWarnDays         int16             `json:"tls_warn_days"`
	ContentMode         *string           `json:"content_mode"`
	ContentValue        *string           `json:"content_value"`
	ContentJSONPointer  *string           `json:"content_json_pointer"`
	DNSRecordType       *string           `json:"dns_record_type"`
	DNSExpected         *string           `json:"dns_expected"`
	Tags                []string          `json:"tags"`
}

type heartbeat struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	PeriodSec   *int32     `json:"period_sec"`
	CronExpr    *string    `json:"cron_expr"`
	Timezone    *string    `json:"timezone"`
	GraceSec    int32      `json:"grace_sec"`
	Enabled     bool       `json:"enabled"`
	CreatedAt   time.Time  `json:"created_at"`
	LastPingAt  *time.Time `json:"last_ping_at"`
	Tags        []string   `json:"tags"`
}

type roteamentoCanal struct {
	Scope        string      `json:"scope"`
	Events       []string    `json:"events"`
	Tags         []string    `json:"tags"`
	TargetIDs    []uuid.UUID `json:"target_ids"`
	HeartbeatIDs []uuid.UUID `json:"heartbeat_ids"`
}

type canal struct {
	ID      uuid.UUID       `json:"id"`
	Kind    string          `json:"kind"`
	Hint    string          `json:"hint"`
	Email   *string         `json:"email"`
	Enabled bool            `json:"enabled"`
	Routing roteamentoCanal `json:"routing"`
}

type paginaDeStatus struct {
	ID                    uuid.UUID      `json:"id"`
	Slug                  string         `json:"slug"`
	Title                 string         `json:"title"`
	Published             bool           `json:"published"`
	AllowSubscriptions    bool           `json:"allow_subscriptions"`
	ActiveSubscriberCount int64          `json:"active_subscriber_count"`
	CreatedAt             time.Time      `json:"created_at"`
	Items                 []itemDaPagina `json:"items"`
}

type itemDaPagina struct {
	TargetID    uuid.UUID `json:"target_id"`
	DisplayName string    `json:"display_name"`
	GroupName   string    `json:"group_name"`
	Position    int32     `json:"position"`
}

type incidente struct {
	ID          uuid.UUID  `json:"id"`
	TargetID    *uuid.UUID `json:"target_id"`
	HeartbeatID *uuid.UUID `json:"heartbeat_id"`
	StartedAt   time.Time  `json:"started_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	Cause       string     `json:"cause"`
	AckAt       *time.Time `json:"ack_at"`
}

type manutencao struct {
	ID        uuid.UUID   `json:"id"`
	Title     string      `json:"title"`
	Message   string      `json:"message"`
	StartsAt  time.Time   `json:"starts_at"`
	EndsAt    time.Time   `json:"ends_at"`
	Scope     string      `json:"scope"`
	TargetIDs []uuid.UUID `json:"target_ids"`
	CreatedAt time.Time   `json:"created_at"`
}

type atualizacaoDeStatus struct {
	ID            uuid.UUID  `json:"id"`
	IncidentID    *uuid.UUID `json:"incident_id"`
	MaintenanceID *uuid.UUID `json:"maintenance_id"`
	Status        string     `json:"status"`
	Body          string     `json:"body"`
	CreatedAt     time.Time  `json:"created_at"`
}

type chaveProjeto struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      string     `json:"scope"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

type auditoriaProjeto struct {
	ID           uuid.UUID  `json:"id"`
	Action       string     `json:"action"`
	Entity       *string    `json:"entity"`
	EntityID     *uuid.UUID `json:"entity_id"`
	ActorType    string     `json:"actor_type"`
	ActorEmail   *string    `json:"actor_email"`
	APIKeyID     *uuid.UUID `json:"api_key_id"`
	APIKeyPrefix *string    `json:"api_key_prefix"`
	At           time.Time  `json:"at"`
}

type rollup struct {
	TargetID uuid.UUID `json:"target_id"`
	Bucket   time.Time `json:"bucket"`
	Total    int32     `json:"total"`
	OK       int32     `json:"ok"`
	P50      *int32    `json:"p50"`
	P95      *int32    `json:"p95"`
	P99      *int32    `json:"p99"`
	Max      *int32    `json:"max"`
}

// pessoal é o que vem do escopo do usuário, lido antes do primeiro byte.
type pessoal struct {
	conta     conta
	sessoes   []sessao
	auditoria []auditoria
	discord   *vinculoDiscord // nil sem vínculo: sai null
	pertencas []pertenca
	donoDe    []uuid.UUID
	geradoEm  time.Time
}

// Escrever lê e escreve a exportação de userID em w. ipHash é o da origem
// do pedido e vai só para o registro account.exported na auditoria.
//
// Os dados da pessoa são lidos numa transação de usuário antes do primeiro
// byte; cada projeto em que ela é owner é lido depois, no seu próprio
// storage.InProjectTx, e escrito só quando a leitura dele termina. Os rollups
// saem alvo a alvo, cada alvo numa transação curta que reconfere o papel:
// nenhuma transação fica aberta enquanto os bytes vão para a rede, e o
// histórico de um projeto nunca está inteiro na memória. Não há snapshot
// único: um projeto pode refletir um instante um pouco posterior ao da conta.
// O papel vale pelo que cada transação lê: quem deixou de ser owner antes do
// projeto não o leva; quem deixou no meio dele derruba a exportação.
//
// Um erro depois do primeiro byte volta para quem chamou com o JSON
// incompleto em w: o handler aborta a resposta (panic(http.ErrAbortHandler))
// para o download falhar em vez de chegar truncado.
func (s *Servico) Escrever(ctx context.Context, userID uuid.UUID, ipHash []byte, w io.Writer) error {
	p, err := s.lerPessoal(ctx, userID, ipHash)
	if err != nil {
		return err
	}
	e := &escritor{enc: json.NewEncoder(w), w: w}
	e.bruto(`{"format":`)
	e.valor(Formato)
	e.bruto(`,"version":`)
	e.valor(Versao)
	e.bruto(`,"generated_at":`)
	e.valor(p.geradoEm)
	e.bruto(`,"account":`)
	e.valor(p.conta)
	e.bruto(`,"sessions":`)
	e.valor(p.sessoes)
	e.bruto(`,"audit":`)
	e.valor(p.auditoria)
	e.bruto(`,"discord":`)
	e.valor(p.discord)
	e.bruto(`,"memberships":`)
	e.valor(p.pertencas)
	e.bruto(`,"projects":[`)
	primeiro := true
	for _, id := range p.donoDe {
		if e.err != nil {
			return e.err
		}
		proj, ok, err := s.lerProjeto(ctx, userID, id, p.geradoEm)
		if err != nil {
			return fmt.Errorf("exportar o projeto %s: %w", id, err)
		}
		if !ok {
			continue
		}
		if !primeiro {
			e.bruto(",")
		}
		primeiro = false
		if err := s.escreverProjeto(ctx, e, userID, proj, p.geradoEm); err != nil {
			return err
		}
	}
	e.bruto("]}\n")
	return e.err
}

func (s *Servico) lerPessoal(ctx context.Context, userID uuid.UUID, ipHash []byte) (pessoal, error) {
	p := pessoal{geradoEm: s.clk.Now().UTC()}
	// users e audit_log (quando app.project_id está vazio) abrem pelo
	// app.user_id do escopo do usuário; sessions (00029), discord_links e
	// project_members também.
	err := storage.InUserTx(ctx, s.pool, userID, func(q *db.Queries) error {
		r, err := q.GetAccount(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUsuarioInexistente
		}
		if err != nil {
			return fmt.Errorf("ler conta: %w", err)
		}
		p.conta = conta{
			ID: r.ID, Email: r.Email, EmailVerified: r.EmailVerifiedAt != nil, TOTPEnabled: r.TotpEnabled,
			CreatedAt: r.CreatedAt, TermsVersion: r.TermsVersion, TermsAcceptedAt: r.TermsAcceptedAt,
		}

		familias, err := q.ListLiveFamilies(ctx, db.ListLiveFamiliesParams{UserID: userID, Now: p.geradoEm})
		if err != nil {
			return fmt.Errorf("listar sessões: %w", err)
		}
		p.sessoes = make([]sessao, 0, len(familias))
		for _, f := range familias {
			// A ordem (família, linha mais nova) deixa a linha corrente de
			// cada família primeiro: as outras ficam de fora.
			if n := len(p.sessoes); n > 0 && p.sessoes[n-1].ID == f.FamilyID {
				continue
			}
			seg, nseg := f.FamilyID.Time().UnixTime()
			p.sessoes = append(p.sessoes, sessao{
				ID: f.FamilyID, CreatedAt: time.Unix(seg, nseg).UTC(), LastUsedAt: f.CreatedAt, ExpiresAt: f.ExpiresAt,
			})
		}

		registros, err := q.ListAuditOfUser(ctx, &userID)
		if err != nil {
			return fmt.Errorf("listar auditoria: %w", err)
		}
		p.auditoria = make([]auditoria, 0, len(registros))
		for _, a := range registros {
			p.auditoria = append(p.auditoria, auditoria{Action: a.Action, Entity: a.Entity, EntityID: a.EntityID, At: a.At})
		}

		v, err := q.DiscordLinkForExport(ctx, userID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("ler vínculo Discord: %w", err)
		default:
			p.discord = &vinculoDiscord{
				DiscordID: v.DiscordID, DisplayName: v.DisplayName, LinkedAt: v.CreatedAt,
				RoleConfirmedAt: v.ConfirmedAt, RemovalPending: v.Desired == "absent",
			}
		}

		projetos, err := q.ListMyProjects(ctx, userID)
		if err != nil {
			return fmt.Errorf("listar projetos: %w", err)
		}
		p.pertencas = make([]pertenca, 0, len(projetos))
		for _, m := range projetos {
			p.pertencas = append(p.pertencas, pertenca{
				ProjectID: m.ID, ProjectName: m.Name, Role: m.Role, IsTitular: m.IsTitular,
			})
			if m.Role == string(tenancy.RoleOwner) {
				p.donoDe = append(p.donoDe, m.ID)
			}
		}

		// A auditoria fica na transação que lê os dados da conta: nenhum byte
		// sai sem o registro, e um registro não fica sem a leitura. Ela não
		// entra na própria exportação (a lista acima já foi lida).
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id de auditoria: %w", err)
		}
		if err := q.InsertAuditEntry(ctx, db.InsertAuditEntryParams{
			ID: id, UserID: &userID, Action: AcaoDeAuditoria, IpHash: ipHash, At: p.geradoEm,
		}); err != nil {
			return fmt.Errorf("auditar %s: %w", AcaoDeAuditoria, err)
		}
		return nil
	})
	return p, err
}

// escreverProjeto escreve proj e, no fim do objeto, os rollups de cada alvo,
// lidos um alvo por vez (lerRollups) e escritos antes do próximo.
func (s *Servico) escreverProjeto(ctx context.Context, e *escritor, userID uuid.UUID, proj projeto, agora time.Time) error {
	e.objetoAberto(proj)
	e.bruto(`,"rollups":[`)
	primeiro := true
	for _, a := range proj.Targets {
		if e.err != nil {
			return e.err
		}
		rs, err := s.lerRollups(ctx, userID, proj.ID, a.ID, agora)
		if err != nil {
			return fmt.Errorf("exportar o projeto %s: %w", proj.ID, err)
		}
		for _, r := range rs {
			if !primeiro {
				e.bruto(",")
			}
			primeiro = false
			e.valor(r)
		}
	}
	e.bruto("]}")
	return e.err
}

// lerRollups lê os rollups horários de um alvo numa transação curta do
// projeto, que reconfere o papel de owner. Os checks brutos não entram
// (D5-A): o rollup é o histórico que a exportação leva.
func (s *Servico) lerRollups(ctx context.Context, userID, projectID, targetID uuid.UUID, agora time.Time) ([]rollup, error) {
	var out []rollup
	err := storage.InProjectTx(ctx, s.pool, userID, projectID, func(q *db.Queries, esc tenancy.ProjectScope) error {
		if esc.Role != tenancy.RoleOwner {
			return errDeixouDeSerOwner
		}
		hs, err := q.ListRollups(ctx, db.ListRollupsParams{
			ProjectID: projectID, TargetID: targetID, FromAt: time.Unix(0, 0).UTC(), ToAt: agora.Add(time.Hour),
		})
		if err != nil {
			return fmt.Errorf("listar rollups do alvo %s: %w", targetID, err)
		}
		out = make([]rollup, 0, len(hs))
		for _, h := range hs {
			out = append(out, rollup{
				TargetID: targetID, Bucket: h.Bucket, Total: h.Total, OK: h.Ok, P50: h.P50, P95: h.P95, P99: h.P99, Max: h.Max,
			})
		}
		return nil
	})
	if errors.Is(err, tenancy.ErrProjectNotFound) {
		return nil, errDeixouDeSerOwner
	}
	return out, err
}

// lerProjeto lê o projeto numa transação dele, sem os rollups. ok é falso quando a
// pessoa já não é owner (ou já não é membro) quando a transação abre.
func (s *Servico) lerProjeto(ctx context.Context, userID, projectID uuid.UUID, agora time.Time) (projeto, bool, error) {
	var out projeto
	dono := false
	err := storage.InProjectTx(ctx, s.pool, userID, projectID, func(q *db.Queries, esc tenancy.ProjectScope) error {
		if esc.Role != tenancy.RoleOwner {
			return nil
		}
		dono = true
		var err error
		out, err = s.lerRecursos(ctx, q, esc, agora)
		return err
	})
	if errors.Is(err, tenancy.ErrProjectNotFound) {
		return projeto{}, false, nil
	}
	if err != nil {
		return projeto{}, false, err
	}
	return out, dono, nil
}

func (s *Servico) lerRecursos(ctx context.Context, q *db.Queries, esc tenancy.ProjectScope, agora time.Time) (projeto, error) {
	id := esc.ProjectID
	r, err := q.GetMyProject(ctx, db.GetMyProjectParams{UserID: esc.UserID, ProjectID: id})
	if err != nil {
		return projeto{}, fmt.Errorf("ler projeto: %w", err)
	}
	p := projeto{ID: r.ID, Name: r.Name, IsDefault: r.IsDefault, CreatedAt: r.CreatedAt}

	membros, err := q.ListProjectMembers(ctx, id)
	if err != nil {
		return p, fmt.Errorf("listar membros: %w", err)
	}
	p.Members = make([]membro, 0, len(membros))
	for _, m := range membros {
		p.Members = append(p.Members, membro{Email: m.Email, Role: m.Role})
	}

	convites, err := q.ListPendingInvitations(ctx, db.ListPendingInvitationsParams{ProjectID: id, Now: agora})
	if err != nil {
		return p, fmt.Errorf("listar convites: %w", err)
	}
	p.Invitations = make([]convite, 0, len(convites))
	for _, c := range convites {
		p.Invitations = append(p.Invitations, convite{Email: c.Email, Role: c.Role, ExpiresAt: c.ExpiresAt})
	}

	if p.Targets, err = s.lerAlvos(ctx, q, id); err != nil {
		return p, err
	}
	if p.Heartbeats, err = lerHeartbeats(ctx, q, id); err != nil {
		return p, err
	}
	if p.Channels, err = s.lerCanais(ctx, q, id); err != nil {
		return p, err
	}
	if p.StatusPages, err = lerPaginas(ctx, q, id); err != nil {
		return p, err
	}
	if p.Incidents, err = lerIncidentes(ctx, q, id, p.Heartbeats); err != nil {
		return p, err
	}
	if p.Maintenances, err = lerManutencoes(ctx, q, id); err != nil {
		return p, err
	}
	if p.StatusUpdates, err = lerAtualizacoesDeStatus(ctx, q, id); err != nil {
		return p, err
	}
	if p.ChavesProjeto, err = lerChavesProjeto(ctx, q, id); err != nil {
		return p, err
	}
	if p.AuditLogs, err = lerAuditLogsProjeto(ctx, q, id); err != nil {
		return p, err
	}
	return p, nil
}

// lerAlvos lê os alvos; os rollups deles saem depois, em lerRollups.
func (s *Servico) lerAlvos(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]alvo, error) {
	tags := map[uuid.UUID][]string{}
	linhasDeTag, err := q.ListProjectTargetTags(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar tags dos alvos: %w", err)
	}
	for _, t := range linhasDeTag {
		tags[t.TargetID] = append(tags[t.TargetID], t.Tag)
	}

	alvos := []alvo{}
	var antes *uuid.UUID
	for {
		linhas, err := q.ListTargets(ctx, db.ListTargetsParams{ProjectID: projectID, Before: antes, MaxRows: pagina})
		if err != nil {
			return nil, fmt.Errorf("listar alvos: %w", err)
		}
		for _, t := range linhas {
			// Headers que não decifram (chave trocada, linha adulterada) saem
			// vazios, como o destino dos canais, em vez de impedir a
			// exportação inteira.
			headers, err := targets.OpenHeaders(s.box, t.ID, t.HeadersEnc)
			if err != nil {
				slog.Error("alvo com headers ilegíveis na exportação", "target_id", t.ID, "erro", err)
				headers = nil
			}
			nomes := make(map[string]string, len(headers))
			for nome := range headers {
				nomes[nome] = omitido
			}
			a := alvo{
				ID: t.ID, Kind: t.Kind, Name: t.Name, URL: t.URL, Method: t.Method, IntervalSec: t.IntervalSec,
				TimeoutMS: t.TimeoutMS, ExpectedStatus: t.ExpectedStatus, Headers: nomes,
				DegradedThresholdMS: t.DegradedThresholdMS, Enabled: t.Enabled, CreatedAt: t.CreatedAt,
				TLSWarn: t.TlsWarn, TLSWarnDays: t.TlsWarnDays, ContentMode: t.ContentMode, ContentValue: t.ContentValue,
				ContentJSONPointer: t.ContentJsonPointer, DNSRecordType: t.DnsRecordType, DNSExpected: t.DnsExpected,
				Tags: tags[t.ID],
			}
			if a.Tags == nil {
				a.Tags = []string{}
			}
			alvos = append(alvos, a)
		}
		if len(linhas) < int(pagina) {
			return alvos, nil
		}
		antes = &linhas[len(linhas)-1].ID
	}
}

// lerHeartbeats leva a configuração, nunca o hash do token de ping.
func lerHeartbeats(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]heartbeat, error) {
	tags := map[uuid.UUID][]string{}
	linhasDeTag, err := q.ListProjectHeartbeatTags(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar tags dos heartbeats: %w", err)
	}
	for _, t := range linhasDeTag {
		tags[t.HeartbeatID] = append(tags[t.HeartbeatID], t.Tag)
	}
	out := []heartbeat{}
	var antes *uuid.UUID
	for {
		linhas, err := q.ListHeartbeats(ctx, db.ListHeartbeatsParams{ProjectID: projectID, Before: antes, MaxRows: pagina})
		if err != nil {
			return nil, fmt.Errorf("listar heartbeats: %w", err)
		}
		for _, l := range linhas {
			h := l.Heartbeat
			hb := heartbeat{
				ID: h.ID, Name: h.Name, Description: h.Description, PeriodSec: h.PeriodSec, CronExpr: h.CronExpr,
				Timezone: h.Timezone, GraceSec: h.GraceSec, Enabled: h.Enabled, CreatedAt: h.CreatedAt,
				LastPingAt: h.LastPingAt, Tags: tags[h.ID],
			}
			if hb.Tags == nil {
				hb.Tags = []string{}
			}
			out = append(out, hb)
		}
		if len(linhas) < int(pagina) {
			return out, nil
		}
		antes = &linhas[len(linhas)-1].Heartbeat.ID
	}
}

// lerCanais leva o hint do destino e, do e-mail, o endereço; do webhook,
// nunca a URL. Um destino que não decifra (chave trocada, linha adulterada)
// sai sem hint, como na listagem da API, em vez de impedir a exportação.
func (s *Servico) lerCanais(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]canal, error) {
	linhas, err := q.ListChannels(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar canais: %w", err)
	}
	tagRows, err := q.ListProjectChannelTags(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar tags dos canais: %w", err)
	}
	tagsPorCanal := make(map[uuid.UUID][]string, len(tagRows))
	for _, t := range tagRows {
		tagsPorCanal[t.ChannelID] = append(tagsPorCanal[t.ChannelID], t.Tag)
	}
	targetRows, err := q.ListProjectChannelTargets(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar alvos dos canais: %w", err)
	}
	targetsPorCanal := make(map[uuid.UUID][]uuid.UUID, len(targetRows))
	for _, t := range targetRows {
		targetsPorCanal[t.ChannelID] = append(targetsPorCanal[t.ChannelID], t.TargetID)
	}
	hbRows, err := q.ListProjectChannelHeartbeats(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar heartbeats dos canais: %w", err)
	}
	hbsPorCanal := make(map[uuid.UUID][]uuid.UUID, len(hbRows))
	for _, h := range hbRows {
		hbsPorCanal[h.ChannelID] = append(hbsPorCanal[h.ChannelID], h.HeartbeatID)
	}

	out := make([]canal, 0, len(linhas))
	for _, c := range linhas {
		events := append([]string(nil), c.RouteEvents...)
		if events == nil {
			events = []string{}
		}
		tags := tagsPorCanal[c.ID]
		if tags == nil {
			tags = []string{}
		}
		targetIDs := targetsPorCanal[c.ID]
		if targetIDs == nil {
			targetIDs = []uuid.UUID{}
		}
		hbIDs := hbsPorCanal[c.ID]
		if hbIDs == nil {
			hbIDs = []uuid.UUID{}
		}
		item := canal{
			ID:      c.ID,
			Kind:    c.Kind,
			Enabled: c.Enabled,
			Routing: roteamentoCanal{
				Scope:        c.RouteScope,
				Events:       events,
				Tags:         tags,
				TargetIDs:    targetIDs,
				HeartbeatIDs: hbIDs,
			},
		}
		hint, email, err := notify.DestinoExportavel(s.box, c.ID, c.Kind, c.ConfigEnc)
		if err != nil {
			slog.Error("canal com destino ilegível na exportação", "channel_id", c.ID, "erro", err)
		} else {
			item.Hint = hint
			if email != "" {
				item.Email = &email
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// lerPaginas: o projeto tem no máximo uma página de status.
func lerPaginas(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]paginaDeStatus, error) {
	pg, err := q.GetStatusPage(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []paginaDeStatus{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ler página de status: %w", err)
	}
	itens, err := q.ListStatusPageItems(ctx, db.ListStatusPageItemsParams{ProjectID: projectID, PageID: pg.ID})
	if err != nil {
		return nil, fmt.Errorf("listar itens da página de status: %w", err)
	}
	ativos, err := q.CountActiveStatusPageSubscribersByProject(ctx, db.CountActiveStatusPageSubscribersByProjectParams{
		ProjectID: projectID, PageID: pg.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("contar assinantes ativos da página de status: %w", err)
	}
	out := paginaDeStatus{
		ID: pg.ID, Slug: pg.Slug, Title: pg.Title, Published: pg.Published,
		AllowSubscriptions: pg.AllowSubscriptions, ActiveSubscriberCount: ativos,
		CreatedAt: pg.CreatedAt,
		Items:     make([]itemDaPagina, 0, len(itens)),
	}
	for _, i := range itens {
		out.Items = append(out.Items, itemDaPagina{
			TargetID: i.TargetID, DisplayName: i.DisplayName, GroupName: i.GroupName, Position: i.Position,
		})
	}
	return []paginaDeStatus{out}, nil
}

// lerIncidentes junta os incidentes dos alvos e os de cada heartbeat.
func lerIncidentes(ctx context.Context, q *db.Queries, projectID uuid.UUID, hbs []heartbeat) ([]incidente, error) {
	out := []incidente{}
	var antes *uuid.UUID
	for {
		linhas, err := q.ListIncidents(ctx, db.ListIncidentsParams{ProjectID: projectID, Before: antes, MaxRows: pagina})
		if err != nil {
			return nil, fmt.Errorf("listar incidentes: %w", err)
		}
		for _, i := range linhas {
			alvoID := i.TargetID
			out = append(out, incidente{
				ID: i.ID, TargetID: &alvoID, StartedAt: i.StartedAt, ResolvedAt: i.ResolvedAt, Cause: i.Cause, AckAt: i.AckAt,
			})
		}
		if len(linhas) < int(pagina) {
			break
		}
		antes = &linhas[len(linhas)-1].ID
	}
	for _, hb := range hbs {
		antes = nil
		for {
			linhas, err := q.ListHeartbeatIncidents(ctx, db.ListHeartbeatIncidentsParams{
				ProjectID: projectID, HeartbeatID: hb.ID, Before: antes, MaxRows: pagina,
			})
			if err != nil {
				return nil, fmt.Errorf("listar incidentes do heartbeat %s: %w", hb.ID, err)
			}
			for _, i := range linhas {
				hbID := i.HeartbeatID
				out = append(out, incidente{
					ID: i.ID, HeartbeatID: &hbID, StartedAt: i.StartedAt, ResolvedAt: i.ResolvedAt, Cause: i.Cause, AckAt: i.AckAt,
				})
			}
			if len(linhas) < int(pagina) {
				break
			}
			antes = &linhas[len(linhas)-1].ID
		}
	}
	return out, nil
}

func lerManutencoes(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]manutencao, error) {
	linhas, err := q.ListAllMaintenanceWindowsForExport(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar manutenções: %w", err)
	}
	out := make([]manutencao, 0, len(linhas))
	if len(linhas) == 0 {
		return out, nil
	}

	ids := make([]uuid.UUID, 0, len(linhas))
	for _, m := range linhas {
		ids = append(ids, m.ID)
	}
	alvosPorManut := make(map[uuid.UUID][]uuid.UUID, len(ids))
	if len(ids) > 0 {
		alvos, err := q.ListMaintenanceWindowTargets(ctx, db.ListMaintenanceWindowTargetsParams{
			ProjectID:      projectID,
			MaintenanceIds: ids,
		})
		if err != nil {
			return nil, fmt.Errorf("listar alvos das manutenções: %w", err)
		}
		for _, a := range alvos {
			alvosPorManut[a.MaintenanceID] = append(alvosPorManut[a.MaintenanceID], a.TargetID)
		}
	}

	for _, m := range linhas {
		targetIDs := alvosPorManut[m.ID]
		if targetIDs == nil {
			targetIDs = []uuid.UUID{}
		}
		out = append(out, manutencao{
			ID:        m.ID,
			Title:     m.Title,
			Message:   m.Message,
			StartsAt:  m.StartsAt,
			EndsAt:    m.EndsAt,
			Scope:     m.Scope,
			TargetIDs: targetIDs,
			CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

func lerAtualizacoesDeStatus(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]atualizacaoDeStatus, error) {
	linhas, err := q.ListAllStatusUpdatesForExport(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar atualizações de status: %w", err)
	}
	out := make([]atualizacaoDeStatus, 0, len(linhas))
	for _, u := range linhas {
		out = append(out, atualizacaoDeStatus{
			ID:            u.ID,
			IncidentID:    u.IncidentID,
			MaintenanceID: u.MaintenanceID,
			Status:        u.Status,
			Body:          u.Body,
			CreatedAt:     u.CreatedAt,
		})
	}
	return out, nil
}

func lerChavesProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]chaveProjeto, error) {
	linhas, err := q.ListTodasChavesProjeto(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listar chaves do projeto: %w", err)
	}
	out := make([]chaveProjeto, 0, len(linhas))
	for _, k := range linhas {
		out = append(out, chaveProjeto{
			ID:         k.ID,
			Name:       k.Name,
			Prefix:     k.Prefix,
			Scope:      k.Scope,
			CreatedAt:  k.CreatedAt,
			LastUsedAt: k.LastUsedAt,
			RevokedAt:  k.RevokedAt,
		})
	}
	return out, nil
}

func lerAuditLogsProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) ([]auditoriaProjeto, error) {
	out := []auditoriaProjeto{}
	var cursorAt *time.Time
	var cursorID *uuid.UUID
	for {
		linhas, err := q.ListProjectAuditLogs(ctx, db.ListProjectAuditLogsParams{
			ProjectID: projectID,
			CursorAt:  cursorAt,
			CursorID:  cursorID,
			MaxRows:   pagina,
		})
		if err != nil {
			return nil, fmt.Errorf("listar auditoria do projeto: %w", err)
		}
		for _, r := range linhas {
			actorType := "system"
			var actorEmail *string
			switch {
			case r.ApiKeyID != nil:
				actorType = "api_key"
			case r.UserID != nil:
				actorType = "user"
				if r.ActorEmail != "" {
					em := r.ActorEmail
					actorEmail = &em
				}
			}
			out = append(out, auditoriaProjeto{
				ID:           r.ID,
				Action:       r.Action,
				Entity:       r.Entity,
				EntityID:     r.EntityID,
				ActorType:    actorType,
				ActorEmail:   actorEmail,
				APIKeyID:     r.ApiKeyID,
				APIKeyPrefix: r.ApiKeyPrefix,
				At:           r.At,
			})
		}
		if len(linhas) < int(pagina) {
			return out, nil
		}
		ultimo := linhas[len(linhas)-1]
		at := ultimo.At
		id := ultimo.ID
		cursorAt = &at
		cursorID = &id
	}
}

// escritor guarda o primeiro erro de escrita: depois dele, nada mais sai.
type escritor struct {
	enc *json.Encoder
	w   io.Writer
	err error
}

func (e *escritor) bruto(s string) {
	if e.err == nil {
		_, e.err = io.WriteString(e.w, s)
	}
}

// objetoAberto escreve o objeto JSON de v sem o "}" final, para quem chama
// acrescentar chaves depois. v tem de ser uma struct: o Marshal dela sempre
// termina em "}".
func (e *escritor) objetoAberto(v any) {
	if e.err != nil {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		e.err = err
		return
	}
	if len(b) < 2 || b[len(b)-1] != '}' {
		e.err = errors.New("objetoAberto: valor não é um objeto JSON")
		return
	}
	_, e.err = e.w.Write(b[:len(b)-1])
}

// valor escreve v com um json.Encoder (um por seção, com o objeto externo
// escrito à mão). O "\n" que o Encoder acrescenta é espaço entre tokens.
func (e *escritor) valor(v any) {
	if e.err == nil {
		e.err = e.enc.Encode(v)
	}
}
