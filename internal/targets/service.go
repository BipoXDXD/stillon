package targets

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/crypto"
	"github.com/BipoXDXD/stillon/internal/rollupcut"
	"github.com/BipoXDXD/stillon/internal/storage"
	"github.com/BipoXDXD/stillon/internal/storage/db"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

// Service é o CRUD de alvos. Todo método recebe o escopo de projeto logo
// depois de ctx e roda sob storage.InProjectTx, que confere a pertença e liga
// a RLS para aquele projeto: as queries filtram por project_id E a política
// filtra de novo. A permissão vale pelo papel lido NA transação (o escopo que
// InProjectTx entrega), nunca pelo que quem chamou trouxe.
type Service struct {
	pool *pgxpool.Pool
	box  *crypto.Box
	clk  clock.Clock
	// depoisDeContar existe para os testes concorrentes: roda no máximo uma
	// vez por Create ou Update, depois de todas as contagens daquela chamada e
	// antes das decisões de teto.
	depoisDeContar func()
	// tetoPorHost é o máximo de alvos do dono com regra de conteúdo num mesmo
	// host de destino.
	tetoPorHost int
	// aoInvalidarPagina é acionado após commit bem-sucedido de Update ou Delete
	// que possa alterar a página pública publicada do projeto.
	aoInvalidarPagina func(...string)
}

// Opcao ajusta o Service na criação.
type Opcao func(*Service)

// ComTetoDeRegrasPorHost troca o teto de alvos com regra de conteúdo por host
// (CONTENT_RULES_PER_HOST); sem ela, vale DefaultContentRulesPerHost.
func ComTetoDeRegrasPorHost(n int) Opcao {
	return func(s *Service) { s.tetoPorHost = n }
}

// ComAoInvalidarPaginaPublica registra o callback chamado após o commit quando
// um Update relevante ou Delete afeta um projeto com página pública publicada.
func ComAoInvalidarPaginaPublica(fn func(...string)) Opcao {
	return func(s *Service) { s.aoInvalidarPagina = fn }
}

func NewService(pool *pgxpool.Pool, box *crypto.Box, clk clock.Clock, opcoes ...Opcao) *Service {
	s := &Service{pool: pool, box: box, clk: clk, tetoPorHost: DefaultContentRulesPerHost}
	for _, o := range opcoes {
		o(s)
	}
	return s
}

// Create valida, cifra os headers e grava o alvo com as tags, tudo numa
// transação que primeiro confere o papel (PermEditMonitors) e os tetos.
// tenancy.ErrForbidden, tenancy.ErrProjectNotFound, ErrLimitReached,
// ErrContentHostLimit e o *ValidationError do intervalo mínimo do plano saem
// sem embrulho; qualquer outra falha de gravação vira "gravar alvo". O alvo
// nasce no projeto do escopo, com user_id = quem criou. Sem interval_sec no
// cadastro, vale o padrão do plano do titular (lido na transação).
func (s *Service) Create(ctx context.Context, scope tenancy.ProjectScope, in Input) (Target, error) {
	f := camposDoCadastro(in)
	if verr := validate(&f); verr != nil {
		return Target{}, verr
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Target{}, fmt.Errorf("gerar id do alvo: %w", err)
	}
	sealed, err := SealHeaders(s.box, id, f.Headers)
	if err != nil {
		return Target{}, err
	}

	// O alvo nasce vencido: a primeira sonda sai no próximo tick, e quem
	// cadastrou vê o estado em segundos, não depois de um intervalo inteiro.
	now := s.clk.Now()
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if err := s.recusarAlvoAcimaDosTetos(ctx, q, atual.ProjectID, &f, in.IntervalSec != 0); err != nil {
			return err
		}
		if err := inserirAlvo(ctx, q, atual, f.insertTargetParams(atual, id, sealed, in.Enabled, in.TLSWarn, now), f.Tags); err != nil {
			return err
		}
		return storage.RecordProjectAudit(ctx, q, atual, now, "target.created", "target", id)
	})
	var verr *ValidationError
	if errors.Is(err, ErrLimitReached) || errors.Is(err, ErrContentHostLimit) || errors.As(err, &verr) || erroDeEscopo(err) {
		return Target{}, err
	}
	if err != nil {
		return Target{}, fmt.Errorf("gravar alvo: %w", err)
	}
	return f.comoTarget(id, in.Enabled, in.TLSWarn, now), nil
}

// CloneSuffix marca o nome da cópia.
const CloneSuffix = " (cópia)"

// Clone grava um alvo novo com a configuração do original (nome com o sufixo,
// tipo, URL, método, cadência, prazo, status esperado, limiar, aviso TLS,
// headers re-selados para o novo ID, tags, regra de conteúdo, campos DNS e
// enabled). Não copia checks, incidentes, target_health nem leitura de TLS:
// a cópia nasce vencida (next_run_at = now) como uma criação (PermEditMonitors),
// no projeto do escopo e com user_id = quem duplicou, sujeita às cotas do
// titular e ao intervalo mínimo do plano.
func (s *Service) Clone(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID) (Target, error) {
	novoID, err := uuid.NewV7()
	if err != nil {
		return Target{}, fmt.Errorf("gerar id do alvo: %w", err)
	}
	now := s.clk.Now()
	var out Target
	err = storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		original, err := q.GetTarget(ctx, db.GetTargetParams{ProjectID: atual.ProjectID, ID: id})
		if err != nil {
			return naoAchado(err)
		}
		tags, err := lerTags(ctx, q, atual.ProjectID, id)
		if err != nil {
			return err
		}
		var headers map[string]string
		var sealed []byte
		if len(original.HeadersEnc) > 0 {
			headers, err = OpenHeaders(s.box, original.ID, original.HeadersEnc)
			if err != nil {
				return err
			}
			sealed, err = SealHeaders(s.box, novoID, headers)
			if err != nil {
				return err
			}
		}
		f := fieldsDaLinha(original, headers, tags)
		f.Name = cloneName(original.Name)
		if err := s.recusarAlvoAcimaDosTetos(ctx, q, atual.ProjectID, &f, true); err != nil {
			return err
		}
		if err := inserirAlvo(ctx, q, atual, f.insertTargetParams(atual, novoID, sealed, original.Enabled, original.TlsWarn, now), f.Tags); err != nil {
			return err
		}
		if err := storage.RecordProjectAudit(ctx, q, atual, now, "target.cloned", "target", novoID); err != nil {
			return err
		}
		out = f.comoTarget(novoID, original.Enabled, original.TlsWarn, now)
		return nil
	})
	var verr *ValidationError
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrLimitReached) || errors.Is(err, ErrContentHostLimit) || errors.As(err, &verr) || erroDeEscopo(err) {
		return Target{}, err
	}
	if err != nil {
		return Target{}, fmt.Errorf("duplicar alvo: %w", err)
	}
	return out, nil
}

// cloneName põe o sufixo e corta o nome por runa para a cópia caber em
// maxNameRunes, removendo sobras soltas no ponto de corte (espaços, Cf e
// marcas combinantes órfãs).
func cloneName(name string) string {
	caben := maxNameRunes - utf8.RuneCountInString(CloneSuffix)
	if runas := []rune(name); len(runas) > caben {
		name = strings.TrimRightFunc(string(runas[:caben]), soltoNoFim)
	}
	return name + CloneSuffix
}

func soltoNoFim(r rune) bool {
	return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || unicode.In(r, unicode.Mn, unicode.Me)
}

// camposDoCadastro traz o cadastro para os campos do alvo, com os padrões no
// lugar do que veio zerado (zero nunca é válido em nenhum deles). O intervalo
// padrão daqui só serve a validate (o timeout se confere contra ele); o
// gravado é o do plano do titular, que recusarAlvoAcimaDosTetos põe no lugar
// e nunca é menor que este, então o timeout continua cabendo.
func camposDoCadastro(in Input) fields {
	tlsWarnDays := in.TLSWarnDays
	if !in.SetTLSWarnDays && tlsWarnDays == 0 {
		tlsWarnDays = DefaultTLSWarnDays
	}
	return fields{
		Kind:                cmp.Or(in.Kind, KindHTTP),
		Name:                in.Name,
		URL:                 in.URL,
		Method:              cmp.Or(in.Method, DefaultMethod),
		IntervalSec:         cmp.Or(in.IntervalSec, DefaultIntervalSec),
		TimeoutMS:           cmp.Or(in.TimeoutMS, DefaultTimeoutMS),
		ExpectedStatus:      cmp.Or(in.ExpectedStatus, DefaultExpectedStatus),
		DegradedThresholdMS: in.DegradedThresholdMS,
		SetTLSWarnDays:      in.SetTLSWarnDays,
		TLSWarnDays:         tlsWarnDays,
		Headers:             in.Headers,
		Tags:                in.Tags,
		ContentRule:         in.ContentRule,
		DNSRecordType:       in.DNSRecordType,
		DNSExpected:         in.DNSExpected,
	}
}

// recusarAlvoAcimaDosTetos aplica o plano do titular e conta e decide sob a
// trava dele: sem ela, dois POST simultâneos passariam os dois pela contagem.
// Sem intervalo no cadastro (intervaloVeio falso), grava o padrão do plano.
// O intervalo abaixo do mínimo é 400 antes de qualquer 409, como no PATCH.
// As contagens vêm todas antes do gancho depoisDeContar e das decisões, e o
// teto de alvos (do titular, somando os projetos dele) tem precedência sobre
// o teto de regras por host.
func (s *Service) recusarAlvoAcimaDosTetos(ctx context.Context, q *db.Queries, projectID uuid.UUID, f *fields, intervaloVeio bool) error {
	l, err := travarAlvosDoTitular(ctx, q, projectID)
	if err != nil {
		return err
	}
	if !intervaloVeio {
		f.IntervalSec = max(DefaultIntervalSec, l.IntervaloMinimoSec)
	}
	if verr := conferirIntervaloDoPlano(f.IntervalSec, l); verr != nil {
		return verr
	}
	n, err := q.CountTitularTargets(ctx, projectID)
	if err != nil {
		return fmt.Errorf("contar alvos: %w", err)
	}
	noHost, err := regrasNoHostDoNovoAlvo(ctx, q, projectID, *f)
	if err != nil {
		return err
	}
	if s.depoisDeContar != nil {
		s.depoisDeContar()
	}
	if n >= l.Alvos {
		return ErrLimitReached
	}
	if f.ContentRule != nil && noHost >= s.tetoPorHost {
		return ErrContentHostLimit
	}
	return nil
}

// travarAlvosDoTitular toma a trava das cotas de alvos do titular do projeto
// e devolve os limites do plano dele (nunca os de quem age). A chave é a do
// binário anterior (que travava pelo usuário, o titular e único membro):
// durante a release os dois contam em fila.
func travarAlvosDoTitular(ctx context.Context, q *db.Queries, projectID uuid.UUID) (tenancy.Limites, error) {
	t, err := q.ProjectTitularPlan(ctx, projectID)
	if err != nil {
		return tenancy.Limites{}, fmt.Errorf("ler o titular do projeto: %w", err)
	}
	if err := q.LockTitularTargets(ctx, t.TitularID); err != nil {
		return tenancy.Limites{}, fmt.Errorf("travar alvos do titular: %w", err)
	}
	return tenancy.LimitesDe(t.TitularIsOperator), nil
}

// regrasNoHostDoNovoAlvo conta os alvos do titular com regra no host do alvo
// novo. Sem regra o teto por host não se aplica, e a contagem nem é feita.
func regrasNoHostDoNovoAlvo(ctx context.Context, q *db.Queries, projectID uuid.UUID, f fields) (int, error) {
	if f.ContentRule == nil {
		return 0, nil
	}
	return contarRegrasNoHost(ctx, q, projectID, hostDaRegra(f.URL), uuid.Nil)
}

// inserirAlvo grava a linha do alvo e, em seguida, as tags dele, no projeto
// do escopo.
func inserirAlvo(ctx context.Context, q *db.Queries, sc tenancy.ProjectScope, p db.InsertTargetParams, tags []string) error {
	if err := q.InsertTarget(ctx, p); err != nil {
		return err
	}
	return q.InsertTargetTags(ctx, db.InsertTargetTagsParams{Tags: tags, ProjectID: sc.ProjectID, TargetID: p.ID})
}

// Get lê um alvo do projeto (PermRead). Alvo de outro projeto é ErrNotFound.
func (s *Service) Get(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID) (Target, error) {
	var out Target
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		row, err := q.GetTarget(ctx, db.GetTargetParams{ProjectID: atual.ProjectID, ID: id})
		if err != nil {
			return naoAchado(err)
		}
		if out, err = s.toTarget(row); err != nil {
			return err
		}
		if out.Tags, err = lerTags(ctx, q, atual.ProjectID, id); err != nil {
			return err
		}
		out.TLS, err = lerValidade(ctx, q, atual.ProjectID, id)
		return err
	})
	return out, err
}

// List é uma página dos alvos do projeto (PermRead), do mais novo para o mais
// antigo.
func (s *Service) List(ctx context.Context, scope tenancy.ProjectScope, before *uuid.UUID, limit int32) ([]Target, error) {
	if limit < 1 || limit > MaxPageSize {
		limit = DefaultPageSize
	}
	var out []Target
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		rows, err := q.ListTargets(ctx, db.ListTargetsParams{ProjectID: atual.ProjectID, Before: before, MaxRows: limit})
		if err != nil {
			return fmt.Errorf("listar alvos: %w", err)
		}
		tags, err := tagsDoProjeto(ctx, q, atual.ProjectID)
		if err != nil {
			return err
		}
		validades, err := validadesDoProjeto(ctx, q, atual.ProjectID)
		if err != nil {
			return err
		}
		out = make([]Target, 0, len(rows))
		for _, r := range rows {
			t, err := s.toTarget(r)
			if err != nil {
				return err
			}
			t.Tags = tagsDoAlvo(tags, t.ID)
			t.TLS = validades[t.ID]
			out = append(out, t)
		}
		return nil
	})
	return out, err
}

// Update lê com FOR UPDATE, aplica o patch, valida o alvo RESULTANTE e grava,
// tudo na mesma transação: dois PATCH simultâneos não se atropelam, e um
// timeout que cabia no intervalo antigo não passa despercebido no novo.
//
// Ordem: papel (403), trava do titular, linha (404), validação (400, com o
// intervalo mínimo do plano do titular quando o intervalo muda), teto de
// regras por host (409) e só então as escritas (histerese, alvo, validade do
// certificado). A recusa vem antes de toda escrita para não depender do
// rollback, e depois da linha para o alheio continuar 404.
func (s *Service) Update(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID, p Patch) (Target, error) {
	var out Target
	var slug string
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		var mudouEstadoOuCadencia bool
		var err error
		out, mudouEstadoOuCadencia, err = s.editarAlvo(ctx, q, atual, id, p)
		if err != nil {
			return err
		}
		if mudouEstadoOuCadencia && s.aoInvalidarPagina != nil {
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		return storage.RecordProjectAudit(ctx, q, atual, s.clk.Now(), "target.updated", "target", id)
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return out, err
}

// editarAlvo é o corpo transacional do Update, na ordem que o doc dele fixa.
// As cotas (trava e regras por host) são do titular do projeto, somando os
// projetos dele; a linha, a histerese, a validade e as tags são do projeto.
// O booleano indica mudança relevante à projeção pública (enabled ou interval_sec).
func (s *Service) editarAlvo(ctx context.Context, q *db.Queries, sc tenancy.ProjectScope, id uuid.UUID, p Patch) (Target, bool, error) {
	row, f, l, err := s.lerParaEditar(ctx, q, sc, id)
	if err != nil {
		return Target{}, false, err
	}
	e := novaEdicao(row, f, p)
	if verr := validate(&e.f); verr != nil {
		return Target{}, false, verr
	}
	// Só quando o intervalo muda (ruling R3): o alvo legado abaixo do mínimo
	// continua editável, mesmo pelo cliente que reenvia o objeto inteiro.
	if p.IntervalSec != nil && *p.IntervalSec != row.IntervalSec {
		if verr := conferirIntervaloDoPlano(e.f.IntervalSec, l); verr != nil {
			return Target{}, false, verr
		}
	}
	if err := s.recusarRegraAcimaDoTeto(ctx, q, sc.ProjectID, e); err != nil {
		return Target{}, false, err
	}
	if err := zerarHistereseSeMudouOCriterio(ctx, q, sc.ProjectID, e); err != nil {
		return Target{}, false, err
	}
	if err := s.gravarAlvo(ctx, q, sc.ProjectID, e); err != nil {
		return Target{}, false, err
	}
	validade, err := acompanharDestinoETags(ctx, q, sc.ProjectID, e, p)
	if err != nil {
		return Target{}, false, err
	}
	out := e.f.comoTarget(row.ID, e.enabled, e.tlsWarn, row.CreatedAt)
	out.TLS = validade
	mudouEstadoOuCadencia := e.enabled != row.Enabled || e.f.IntervalSec != row.IntervalSec
	return out, mudouEstadoOuCadencia, nil
}

// lerParaEditar toma a trava do titular e lê a linha com FOR UPDATE, os
// headers abertos, as tags e os limites do plano do titular. A mesma ordem de
// travas do Create (consultiva, depois a linha): dois PATCH simultâneos que
// poriam regra no mesmo host contam em fila. Linha de outro projeto é
// ErrNotFound.
func (s *Service) lerParaEditar(ctx context.Context, q *db.Queries, sc tenancy.ProjectScope, id uuid.UUID) (db.Target, fields, tenancy.Limites, error) {
	l, err := travarAlvosDoTitular(ctx, q, sc.ProjectID)
	if err != nil {
		return db.Target{}, fields{}, tenancy.Limites{}, err
	}
	row, err := q.GetTargetForUpdate(ctx, db.GetTargetForUpdateParams{ProjectID: sc.ProjectID, ID: id})
	if err != nil {
		return db.Target{}, fields{}, tenancy.Limites{}, naoAchado(err)
	}
	headers, err := OpenHeaders(s.box, row.ID, row.HeadersEnc)
	if err != nil {
		return db.Target{}, fields{}, tenancy.Limites{}, err
	}
	tags, err := lerTags(ctx, q, sc.ProjectID, row.ID)
	if err != nil {
		return db.Target{}, fields{}, tenancy.Limites{}, err
	}
	return row, fieldsDaLinha(row, headers, tags), l, nil
}

// edicao é o PATCH já aplicado à linha gravada, ainda sem nenhuma escrita:
// os campos de depois, a regra que valia antes e as três decisões que o PATCH
// toma à parte dos campos (enabled, aviso de certificado e se a sonda mudou).
type edicao struct {
	row          db.Target
	regraGravada *ContentRule
	f            fields
	enabled      bool
	tlsWarn      bool
	mudouASonda  bool
}

func novaEdicao(row db.Target, f fields, p Patch) edicao {
	e := edicao{row: row, regraGravada: f.ContentRule, f: f, enabled: row.Enabled, tlsWarn: p.tlsWarnDepois(row.TlsWarn)}
	e.mudouASonda = p.apply(&e.f, &e.enabled)
	return e
}

// recusarRegraAcimaDoTeto devolve ErrContentHostLimit quando a edição poria
// uma regra num host que já está no teto. Só conta quando a edição aumenta o
// host; a recusa vem antes de toda escrita para não depender do rollback.
func (s *Service) recusarRegraAcimaDoTeto(ctx context.Context, q *db.Queries, projectID uuid.UUID, e edicao) error {
	if !aumentaOHost(e.regraGravada, e.row.URL, e.f.ContentRule, e.f.URL) {
		return nil
	}
	outros, err := contarRegrasNoHost(ctx, q, projectID, hostDaRegra(e.f.URL), e.row.ID)
	if err != nil {
		return err
	}
	if s.depoisDeContar != nil {
		s.depoisDeContar()
	}
	if outros >= s.tetoPorHost {
		return ErrContentHostLimit
	}
	return nil
}

// zerarHistereseSeMudouOCriterio: outra URL ou outro método é outro serviço,
// e outra regra é outro critério de saúde. As falhas do anterior não somam com
// as do novo; o incidente aberto fica e fecha pelos sucessos do novo.
func zerarHistereseSeMudouOCriterio(ctx context.Context, q *db.Queries, projectID uuid.UUID, e edicao) error {
	if !mudouOCriterioDeSaudeAlvo(e.row, e.regraGravada, e.f) {
		return nil
	}
	if err := q.ResetTargetHealth(ctx, db.ResetTargetHealthParams{ProjectID: projectID, TargetID: e.row.ID}); err != nil {
		return fmt.Errorf("zerar histerese do alvo: %w", err)
	}
	return nil
}

// gravarAlvo cifra os headers e grava a linha. A próxima sonda sai agora só
// quando mudou o que é sondado; senão o agendamento anterior fica.
func (s *Service) gravarAlvo(ctx context.Context, q *db.Queries, projectID uuid.UUID, e edicao) error {
	sealed, err := SealHeaders(s.box, e.row.ID, e.f.Headers)
	if err != nil {
		return err
	}
	proximo := e.row.NextRunAt
	if e.mudouASonda {
		proximo = s.clk.Now()
	}
	err = q.UpdateTarget(ctx, e.f.updateTargetParams(projectID, e.row.ID, sealed, e.enabled, proximo, e.tlsWarn))
	if err != nil {
		return fmt.Errorf("atualizar alvo: %w", err)
	}
	return nil
}

// acompanharDestinoETags faz o que vem depois do UPDATE: outra origem
// (esquema, host ou porta) é outro certificado, e a leitura anterior sai junto
// com a troca; devolve a validade que ficou e, se o PATCH mandou tags, troca-as.
func acompanharDestinoETags(ctx context.Context, q *db.Queries, projectID uuid.UUID, e edicao, p Patch) (*CertificateReading, error) {
	if TargetKind(e.row.Kind) != e.f.Kind || mudouDeDestino(e.row.URL, e.f.URL) {
		err := q.DeleteTargetTLSOfProject(ctx, db.DeleteTargetTLSOfProjectParams{ProjectID: projectID, TargetID: e.row.ID})
		if err != nil {
			return nil, fmt.Errorf("apagar validade do certificado: %w", err)
		}
	}
	validade, err := lerValidade(ctx, q, projectID, e.row.ID)
	if err != nil {
		return nil, err
	}
	if p.SetTags {
		if err := trocarTags(ctx, q, projectID, e.row.ID, e.f.Tags); err != nil {
			return nil, err
		}
	}
	return validade, nil
}

// fieldsDaLinha monta os campos editáveis do alvo a partir da linha gravada,
// dos headers já abertos e das tags lidas. urlGravada guarda a URL de agora
// para a validação reconhecer o que o PATCH não mexeu.
func fieldsDaLinha(row db.Target, headers map[string]string, tags []string) fields {
	return fields{
		Kind: TargetKind(row.Kind),
		Name: row.Name, URL: row.URL, Method: row.Method,
		IntervalSec: row.IntervalSec, TimeoutMS: row.TimeoutMS, ExpectedStatus: row.ExpectedStatus,
		DegradedThresholdMS: row.DegradedThresholdMS, TLSWarnDays: int32(row.TlsWarnDays),
		Headers: headers, Tags: tags,
		ContentRule:   RuleFromColumns(row.ContentMode, row.ContentValue, row.ContentJsonPointer),
		DNSRecordType: row.DnsRecordType,
		DNSExpected:   row.DnsExpected,
		urlGravada:    row.URL,
	}
}

// comoTarget é a visão pública dos campos. Só nomes de header saem, nunca os
// valores; a leitura do certificado (TLS) quem chama acrescenta.
func (f fields) comoTarget(id uuid.UUID, enabled, tlsWarn bool, criadoEm time.Time) Target {
	return Target{
		ID: id, Kind: f.Kind, Name: f.Name, URL: f.URL, Method: f.Method,
		IntervalSec: f.IntervalSec, TimeoutMS: f.TimeoutMS, ExpectedStatus: f.ExpectedStatus,
		DegradedThresholdMS: f.DegradedThresholdMS, Enabled: enabled, TLSWarn: tlsWarn,
		TLSWarnDays:   f.TLSWarnDays,
		HeaderNames:   headerNames(f.Headers),
		Tags:          f.Tags,
		ContentRule:   f.ContentRule,
		DNSRecordType: f.DNSRecordType,
		DNSExpected:   f.DNSExpected,
		CreatedAt:     criadoEm,
	}
}

// insertTargetParams são as colunas do INSERT do alvo: os campos já validados,
// os headers cifrados e o que o cadastro decide à parte. O alvo nasce vencido:
// a próxima sonda e a criação são o mesmo instante. Nasce no projeto do
// escopo, e user_id guarda quem o criou. project_id é uuid.UUID: um escopo
// sem projeto daria uuid.Nil, que a FK para projects(id) recusa.
// tlsWarnDaysInt16 converte os dias permitidos (7, 14 ou 30) sem estreitamento
// implícito que dispare G115 no gosec.
func tlsWarnDaysInt16(dias int32) int16 {
	switch dias {
	case 7:
		return 7
	case 14:
		return 14
	default:
		return 30
	}
}

func (f fields) insertTargetParams(sc tenancy.ProjectScope, id uuid.UUID, sealed []byte, enabled, tlsWarn bool, now time.Time) db.InsertTargetParams {
	modo, valor, ponteiro := colunasDaRegra(f.ContentRule)
	return db.InsertTargetParams{
		ID: id, ProjectID: sc.ProjectID, UserID: sc.UserID, Name: f.Name, URL: f.URL, Method: f.Method,
		IntervalSec: f.IntervalSec, TimeoutMS: f.TimeoutMS, ExpectedStatus: f.ExpectedStatus,
		HeadersEnc: sealed, DegradedThresholdMS: f.DegradedThresholdMS,
		Enabled: enabled, NextRunAt: now, CreatedAt: now, TlsWarn: tlsWarn, TlsWarnDays: tlsWarnDaysInt16(f.TLSWarnDays),
		ContentMode: modo, ContentValue: valor, ContentJsonPointer: ponteiro,
		Kind: string(f.Kind), DnsRecordType: f.DNSRecordType, DnsExpected: f.DNSExpected,
	}
}

// updateTargetParams são as colunas do UPDATE do alvo: os campos já
// validados, os headers cifrados e os três valores que o PATCH decide à parte.
func (f fields) updateTargetParams(projectID, id uuid.UUID, sealed []byte, enabled bool, proximo time.Time, tlsWarn bool) db.UpdateTargetParams {
	modo, valor, ponteiro := colunasDaRegra(f.ContentRule)
	return db.UpdateTargetParams{
		ProjectID: projectID, ID: id, Name: f.Name, URL: f.URL, Method: f.Method,
		IntervalSec: f.IntervalSec, TimeoutMS: f.TimeoutMS, ExpectedStatus: f.ExpectedStatus,
		HeadersEnc: sealed, DegradedThresholdMS: f.DegradedThresholdMS,
		Enabled: enabled, NextRunAt: proximo, TlsWarn: tlsWarn, TlsWarnDays: tlsWarnDaysInt16(f.TLSWarnDays),
		ContentMode: modo, ContentValue: valor, ContentJsonPointer: ponteiro,
		Kind: string(f.Kind), DnsRecordType: f.DNSRecordType, DnsExpected: f.DNSExpected,
	}
}

// tlsWarnDepois é o aviso de certificado que vale depois do PATCH: o enviado,
// ou o atual quando o PATCH não falou dele.
func (p Patch) tlsWarnDepois(atual bool) bool {
	if p.TLSWarn != nil {
		return *p.TLSWarn
	}
	return atual
}

// mudouOCriterioDeSaude diz se o PATCH trocou o que define "saudável": outra
// URL ou outro método é outro serviço, e outra regra é outro critério. Quem
// decide isso zera a histerese, porque as falhas do anterior não somam com as
// do novo.
func mudouOCriterioDeSaude(urlAntes, metodoAntes string, regraAntes *ContentRule, depois fields) bool {
	return depois.URL != urlAntes || depois.Method != metodoAntes || !depois.ContentRule.Equal(regraAntes)
}

func mudouOCriterioDeSaudeAlvo(antes db.Target, regraAntes *ContentRule, depois fields) bool {
	return depois.Kind != TargetKind(cmp.Or(antes.Kind, string(KindHTTP))) ||
		mudouOCriterioDeSaude(antes.URL, antes.Method, regraAntes, depois) ||
		!ptrStringEqual(depois.DNSRecordType, antes.DnsRecordType) ||
		!ptrStringEqual(depois.DNSExpected, antes.DnsExpected)
}

func ptrStringEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// contarRegrasNoHost conta os alvos com regra do titular de projectID, em
// todos os projetos dele, cujo hostDaRegra é host, sem contar exceto
// (uuid.Nil no Create). Só conta: quem chama compara com o teto. Pede a
// trava do titular já tomada (travarAlvosDoTitular).
func contarRegrasNoHost(ctx context.Context, q *db.Queries, projectID uuid.UUID, host string, exceto uuid.UUID) (int, error) {
	linhas, err := q.ListTitularContentRuleTargetURLs(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("contar regras no host: %w", err)
	}
	n := 0
	for _, l := range linhas {
		if l.ID != exceto && hostDaRegra(l.URL) == host {
			n++
		}
	}
	return n, nil
}

// aumentaOHost diz se o PATCH põe uma regra num host onde o alvo não contava:
// o teto barra o aumento, não o estado. Trocar valor, modo, caminho,
// porta ou esquema no mesmo host, pausar ou tirar a regra nunca aumenta. É de
// propósito outra pergunta que mudouDeDestino, que olha a origem inteira.
func aumentaOHost(regraAntes *ContentRule, urlAntes string, regraDepois *ContentRule, urlDepois string) bool {
	if regraDepois == nil {
		return false
	}
	return regraAntes == nil || hostDaRegra(urlAntes) != hostDaRegra(urlDepois)
}

// apply devolve true quando a mudança altera O QUE é sondado.
//
// Uma URL de outra origem sem headers no mesmo PATCH apaga os headers: eles são
// credenciais daquele destino, e levá-los a outro host é o mesmo vazamento que o
// sondador já evita num redirecionamento.
func (p Patch) apply(f *fields, enabled *bool) bool {
	antes := *f
	p.aplicarCampos(f)
	p.aplicarHeaders(f, antes.URL)
	sobrescrever(enabled, p.Enabled)
	return p.mudouASonda(antes, *f)
}

// aplicarCampos grava em f os campos que o PATCH mandou: ponteiro nil é
// ausente e não altera; nos campos que aceitam limpar, a flag Set* manda e o
// valor nil limpa.
func (p Patch) aplicarCampos(f *fields) {
	sobrescrever(&f.Kind, p.Kind)
	if p.Kind != nil && strings.TrimSpace(string(*p.Kind)) == "" {
		f.kindExplicitamenteVazio = true
	}
	sobrescrever(&f.Name, p.Name)
	sobrescrever(&f.URL, p.URL)
	sobrescrever(&f.Method, p.Method)
	sobrescrever(&f.IntervalSec, p.IntervalSec)
	sobrescrever(&f.TimeoutMS, p.TimeoutMS)
	sobrescrever(&f.ExpectedStatus, p.ExpectedStatus)
	if p.TLSWarnDays != nil {
		f.SetTLSWarnDays = true
		f.TLSWarnDays = *p.TLSWarnDays
	}
	if p.SetDegradedThreshold {
		f.DegradedThresholdMS = p.DegradedThresholdMS
	}
	if p.SetTags {
		f.Tags = p.Tags
	}
	if p.SetContentRule {
		f.ContentRule = p.ContentRule
	} else if p.Kind != nil && *p.Kind != KindHTTP {
		f.ContentRule = nil
	}
	if p.SetDNSRecordType {
		f.DNSRecordType = p.DNSRecordType
	} else if p.Kind != nil && *p.Kind != KindDNS {
		f.DNSRecordType = nil
	}
	if p.SetDNSExpected {
		f.DNSExpected = p.DNSExpected
	} else if p.Kind != nil && *p.Kind != KindDNS {
		f.DNSExpected = nil
	}
}

// aplicarHeaders troca os headers quando o PATCH os mandou; sem eles, uma URL
// de outra origem (urlAntes é a de antes do PATCH) apaga os que existiam.
func (p Patch) aplicarHeaders(f *fields, urlAntes string) {
	if p.SetHeaders {
		f.Headers = p.Headers
	} else if (f.Kind != "" && f.Kind != KindHTTP) || mudouDeDestino(urlAntes, f.URL) {
		f.Headers = nil
	}
}

// mudouASonda diz se o PATCH alterou o que a sonda faz: destino, método,
// cadência, prazo, status esperado, headers ou regra. Nome, tags, limiar,
// enabled e aviso de certificado não contam.
func (p Patch) mudouASonda(antes, depois fields) bool {
	return cmp.Or(depois.Kind, KindHTTP) != cmp.Or(antes.Kind, KindHTTP) ||
		depois.URL != antes.URL || depois.Method != antes.Method ||
		depois.IntervalSec != antes.IntervalSec || depois.TimeoutMS != antes.TimeoutMS ||
		depois.ExpectedStatus != antes.ExpectedStatus || p.SetHeaders ||
		!depois.ContentRule.Equal(antes.ContentRule) ||
		!ptrStringEqual(depois.DNSRecordType, antes.DNSRecordType) ||
		!ptrStringEqual(depois.DNSExpected, antes.DNSExpected)
}

// sobrescrever copia *novo para *destino quando o PATCH mandou o campo.
func sobrescrever[T any](destino, novo *T) {
	if novo != nil {
		*destino = *novo
	}
}

// Delete apaga um alvo do projeto (PermEditMonitors). Alvo de outro projeto é
// ErrNotFound.
func (s *Service) Delete(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID) error {
	var slug string
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermEditMonitors); err != nil {
			return err
		}
		if s.aoInvalidarPagina != nil {
			var err error
			slug, err = slugPublicadaDoProjeto(ctx, q, atual.ProjectID)
			if err != nil {
				return err
			}
		}
		n, err := q.DeleteTarget(ctx, db.DeleteTargetParams{ProjectID: atual.ProjectID, ID: id})
		if err != nil {
			return fmt.Errorf("apagar alvo: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return storage.RecordProjectAudit(ctx, q, atual, s.clk.Now(), "target.deleted", "target", id)
	})
	if err == nil && slug != "" && s.aoInvalidarPagina != nil {
		s.aoInvalidarPagina(slug)
	}
	return err
}

// slugPublicadaDoProjeto devolve o slug da status page do projeto quando ela
// existe e está publicada; ausência de página retorna "".
func slugPublicadaDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) (string, error) {
	page, err := q.GetStatusPage(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("consultar status page para invalidar cache: %w", err)
	}
	if !page.Published {
		return "", nil
	}
	return page.Slug, nil
}

// Checks devolve a série de um alvo no intervalo [from, to). Até
// MaxChecksWindow, os checks brutos; acima, a série horária (serieHoraria).
// Busca o alvo antes, e não só a série, porque uma lista vazia não
// distinguiria "alvo de outro projeto" de "alvo sem sondas": o primeiro
// precisa ser 404. Pede PermRead.
func (s *Service) Checks(ctx context.Context, scope tenancy.ProjectScope, id uuid.UUID, from, to time.Time) (Series, error) {
	if !from.Before(to) {
		return Series{}, &ValidationError{Fields: []FieldError{{Field: "from", Reason: ReasonInvalid}}}
	}
	if to.Sub(from) > MaxRollupWindow {
		return Series{}, &ValidationError{Fields: []FieldError{{Field: "from", Reason: ReasonOutOfRange}}}
	}
	out := Series{Resolution: ResolutionRaw}
	if to.Sub(from) > MaxChecksWindow {
		out.Resolution = Resolution1h
	}
	err := storage.InProjectScopeTx(ctx, s.pool, scope, func(q *db.Queries, atual tenancy.ProjectScope) error {
		if err := atual.Require(tenancy.PermRead); err != nil {
			return err
		}
		if _, err := q.GetTarget(ctx, db.GetTargetParams{ProjectID: atual.ProjectID, ID: id}); err != nil {
			return naoAchado(err)
		}
		if out.Resolution == Resolution1h {
			janela, err := rollupcut.NovaJanela(from, to, s.clk.Now())
			if err != nil {
				return fmt.Errorf("janela da série: %w", err)
			}
			out.Rollups, err = serieHoraria(ctx, q, atual.ProjectID, id, janela)
			return err
		}
		rows, err := q.ListChecks(ctx, db.ListChecksParams{ProjectID: atual.ProjectID, TargetID: id, FromAt: from, ToAt: to})
		if err != nil {
			return fmt.Errorf("listar checks: %w", err)
		}
		out.Checks = make([]Check, 0, len(rows))
		for _, r := range rows {
			out.Checks = append(out.Checks, Check{
				CheckedAt: r.CheckedAt, Status: r.Status, LatencyMS: r.LatencyMS,
				StatusCode: r.StatusCode, ErrorKind: r.ErrorKind,
				DNSMS: r.DnsMS, TCPMS: r.TcpMS, TLSMS: r.TlsMS, TTFBMS: r.TtfbMS,
			})
		}
		return nil
	})
	return out, err
}

// serieHoraria lê as horas da janela [Desde, Ate), com o início já arredondado
// para baixo até a hora cheia, para que a hora que o contém entre. Como o
// resumo e a página pública, junta os rollups até o corte de rollupcut e os
// checks brutos dele em diante, agregados por hora com a fórmula dos rollups:
// ler só os rollups deixava a série cega à queda em curso. O corte é lido antes das duas
// consultas, para nenhuma hora contar duas vezes. Os buckets saem em UTC: são
// horas cheias em UTC por definição, e o pgx devolveria o fuso local do
// processo.
func serieHoraria(ctx context.Context, q *db.Queries, projectID, id uuid.UUID, j rollupcut.Janela) ([]Rollup, error) {
	marca, err := q.LatestProjectRollupBucket(ctx, db.LatestProjectRollupBucketParams{Before: j.Hora(), ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("marca d'água dos rollups: %w", err)
	}
	corte := j.Corte(marca)

	rollups, err := q.ListRollups(ctx, db.ListRollupsParams{
		ProjectID: projectID, TargetID: id, FromAt: j.Desde(), ToAt: minTime(corte, j.Ate()),
	})
	if err != nil {
		return nil, fmt.Errorf("listar rollups: %w", err)
	}
	brutos, err := q.ListRawHours(ctx, db.ListRawHoursParams{ProjectID: projectID, TargetID: &id, FromAt: corte, ToAt: j.Ate()})
	if err != nil {
		return nil, fmt.Errorf("listar horas brutas: %w", err)
	}
	out := make([]Rollup, 0, len(rollups)+len(brutos))
	for _, r := range rollups {
		out = append(out, Rollup{
			Bucket: r.Bucket.UTC(), Total: r.Total, OK: r.Ok,
			P50: r.P50, P95: r.P95, P99: r.P99, Max: r.Max,
		})
	}
	for _, r := range brutos {
		out = append(out, horaBruta(r))
	}
	return out, nil
}

// horaBruta converte uma hora agregada dos checks brutos. Sem sucesso na hora
// (ok = 0), a consulta devolve as latências como 0; aqui elas viram nil, como
// no rollup. A série do detalhe e o spark do resumo passam por aqui.
func horaBruta(r db.ListRawHoursRow) Rollup {
	hora := Rollup{Bucket: r.Bucket.UTC(), Total: r.Total, OK: r.Ok}
	if r.Ok > 0 {
		hora.P50, hora.P95, hora.P99, hora.Max = &r.P50, &r.P95, &r.P99, &r.Max
	}
	return hora
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Service) toTarget(row db.Target) (Target, error) {
	h, err := OpenHeaders(s.box, row.ID, row.HeadersEnc)
	if err != nil {
		return Target{}, err
	}
	return fieldsDaLinha(row, h, nil).comoTarget(row.ID, row.Enabled, row.TlsWarn, row.CreatedAt), nil
}

// lerValidade devolve nil quando o sondador ainda não leu um certificado do
// alvo. Os instantes saem em UTC: o pgx devolveria o fuso local do processo.
func lerValidade(ctx context.Context, q *db.Queries, projectID, targetID uuid.UUID) (*CertificateReading, error) {
	r, err := q.GetTargetTLSOfProject(ctx, db.GetTargetTLSOfProjectParams{ProjectID: projectID, TargetID: targetID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ler validade do certificado: %w", err)
	}
	return &CertificateReading{NotAfter: r.NotAfter.UTC(), ObservedAt: r.ObservedAt.UTC()}, nil
}

// validadesDoProjeto lê as validades de todos os alvos do projeto numa
// consulta só, para a lista não fazer uma por alvo.
func validadesDoProjeto(ctx context.Context, q *db.Queries, projectID uuid.UUID) (map[uuid.UUID]*CertificateReading, error) {
	linhas, err := q.ListTargetTLSOfProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("ler validades do projeto: %w", err)
	}
	validades := make(map[uuid.UUID]*CertificateReading, len(linhas))
	for _, l := range linhas {
		validades[l.TargetID] = &CertificateReading{NotAfter: l.NotAfter.UTC(), ObservedAt: l.ObservedAt.UTC()}
	}
	return validades, nil
}

// naoAchado traduz a ausência de linha. Sob a RLS, "não existe" e "é de
// outro projeto" são indistinguíveis de propósito: os dois viram 404.
func naoAchado(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("buscar alvo: %w", err)
}

// erroDeEscopo diz se err é a recusa do escopo de projeto (sem pertença ou
// papel sem a permissão), que sai sem embrulho para quem chama traduzir.
func erroDeEscopo(err error) bool {
	return errors.Is(err, tenancy.ErrForbidden) || errors.Is(err, tenancy.ErrProjectNotFound)
}
