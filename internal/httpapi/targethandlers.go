package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/BipoXDXD/stillon/internal/apierr"
	"github.com/BipoXDXD/stillon/internal/clock"
	"github.com/BipoXDXD/stillon/internal/httpapi/middleware"
	"github.com/BipoXDXD/stillon/internal/targets"
	"github.com/BipoXDXD/stillon/internal/tenancy"
)

type TargetHandlers struct {
	svc *targets.Service
	clk clock.Clock
}

func NewTargetHandlers(svc *targets.Service, clk clock.Clock) *TargetHandlers {
	return &TargetHandlers{svc: svc, clk: clk}
}

type targetRequest struct {
	Kind                optional[string]  `json:"kind"`
	Name                string            `json:"name"`
	URL                 string            `json:"url"`
	Method              string            `json:"method"`
	IntervalSec         int32             `json:"interval_sec"`
	TimeoutMS           int32             `json:"timeout_ms"`
	ExpectedStatus      int32             `json:"expected_status"`
	DegradedThresholdMS optional[int32]   `json:"degraded_threshold_ms"`
	Enabled             *bool             `json:"enabled"`
	TLSWarn             *bool             `json:"tls_warn"`
	TLSWarnDays         optional[int32]   `json:"tls_warn_days"`
	Headers             map[string]string `json:"headers"`
	Tags                []string          `json:"tags"`
	ContentRule         *contentRuleDTO   `json:"content_rule"` // ausente ou null: sem regra
	DNSRecordType       optional[string]  `json:"dns_record_type"`
	DNSExpected         optional[string]  `json:"dns_expected"`
}

// contentRuleDTO é content_rule na entrada. O decoder estrito também vale
// aqui dentro: um campo a mais é 400, e não uma regra diferente da pedida.
// json_pointer ausente fica vazio, que é o certo fora de json_equals; em
// json_equals, o domínio responde content_rule.json_pointer required.
type contentRuleDTO struct {
	Mode        string `json:"mode"`
	Value       string `json:"value"`
	JSONPointer string `json:"json_pointer"`
}

func (d contentRuleDTO) toDomain() *targets.ContentRule {
	return &targets.ContentRule{Mode: targets.ContentMode(d.Mode), Value: d.Value, JSONPointer: d.JSONPointer}
}

type targetPatchRequest struct {
	Kind                optional[string]            `json:"kind"`
	Name                optional[string]            `json:"name"`
	URL                 optional[string]            `json:"url"`
	Method              optional[string]            `json:"method"`
	IntervalSec         optional[int32]             `json:"interval_sec"`
	TimeoutMS           optional[int32]             `json:"timeout_ms"`
	ExpectedStatus      optional[int32]             `json:"expected_status"`
	DegradedThresholdMS optional[int32]             `json:"degraded_threshold_ms"`
	Enabled             optional[bool]              `json:"enabled"`
	TLSWarn             optional[bool]              `json:"tls_warn"`
	TLSWarnDays         optional[int32]             `json:"tls_warn_days"`
	Headers             optional[map[string]string] `json:"headers"`
	Tags                optional[[]string]          `json:"tags"`
	ContentRule         optional[contentRuleDTO]    `json:"content_rule"` // null limpa
	DNSRecordType       optional[string]            `json:"dns_record_type"`
	DNSExpected         optional[string]            `json:"dns_expected"`
}

// targetResponse é o DTO de saída, construído campo a campo. Não existe
// campo para valor de header, então nenhuma mudança futura no domínio o faz
// aparecer aqui por acidente.
type targetResponse struct {
	ID                  string                   `json:"id"`
	Kind                string                   `json:"kind"`
	Name                string                   `json:"name"`
	URL                 string                   `json:"url"`
	Method              string                   `json:"method"`
	IntervalSec         int32                    `json:"interval_sec"`
	TimeoutMS           int32                    `json:"timeout_ms"`
	ExpectedStatus      int32                    `json:"expected_status"`
	DegradedThresholdMS *int32                   `json:"degraded_threshold_ms"`
	Enabled             bool                     `json:"enabled"`
	HeaderNames         []string                 `json:"header_names"`
	Tags                []string                 `json:"tags"`
	TLSWarn             bool                     `json:"tls_warn"`
	TLSWarnDays         int32                    `json:"tls_warn_days"`
	TLS                 *certificateReadingReply `json:"tls"` // null: nenhuma leitura ainda
	ContentRule         *contentRuleResponse     `json:"content_rule"`
	DNSRecordType       *string                  `json:"dns_record_type"`
	DNSExpected         *string                  `json:"dns_expected"`
	CreatedAt           time.Time                `json:"created_at"`
}

// certificateReadingReply é a validade do certificado (spec §7.2). Só de
// saída: o DTO de entrada não tem o campo, e quem o manda recebe 400.
type certificateReadingReply struct {
	NotAfter   time.Time `json:"not_after"`
	ObservedAt time.Time `json:"observed_at"`
}

// contentRuleResponse é content_rule na saída. json_pointer sai sempre, null
// fora de json_equals, para o cliente não adivinhar pela ausência.
type contentRuleResponse struct {
	Mode        string  `json:"mode"`
	Value       string  `json:"value"`
	JSONPointer *string `json:"json_pointer"`
}

func toContentRuleResponse(r *targets.ContentRule) *contentRuleResponse {
	if r == nil {
		return nil
	}
	out := &contentRuleResponse{Mode: string(r.Mode), Value: r.Value}
	if r.JSONPointer != "" {
		p := r.JSONPointer
		out.JSONPointer = &p
	}
	return out
}

type targetListResponse struct {
	Items      []targetResponse `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

type checkResponse struct {
	CheckedAt  time.Time `json:"checked_at"`
	Status     string    `json:"status"`
	LatencyMS  int32     `json:"latency_ms"`
	StatusCode *int32    `json:"status_code"`
	ErrorKind  *string   `json:"error_kind"`
	DNSMS      *int32    `json:"dns_ms"`
	TCPMS      *int32    `json:"tcp_ms"`
	TLSMS      *int32    `json:"tls_ms"`
	TTFBMS     *int32    `json:"ttfb_ms"`
}

// rollupResponse é uma hora da série quando resolution é "1h".
type rollupResponse struct {
	Bucket time.Time `json:"bucket"`
	Total  int32     `json:"total"`
	OK     int32     `json:"ok"`
	P50    *int32    `json:"p50_ms"`
	P95    *int32    `json:"p95_ms"`
	P99    *int32    `json:"p99_ms"`
	Max    *int32    `json:"max_ms"`
}

func toTargetResponse(t targets.Target) targetResponse {
	return targetResponse{
		ID: t.ID.String(), Kind: string(t.Kind), Name: t.Name, URL: t.URL, Method: t.Method,
		IntervalSec: t.IntervalSec, TimeoutMS: t.TimeoutMS, ExpectedStatus: t.ExpectedStatus,
		DegradedThresholdMS: t.DegradedThresholdMS, Enabled: t.Enabled,
		HeaderNames: t.HeaderNames, Tags: t.Tags, TLSWarn: t.TLSWarn, TLSWarnDays: t.TLSWarnDays,
		TLS:           toCertificateReadingReply(t.TLS),
		ContentRule:   toContentRuleResponse(t.ContentRule),
		DNSRecordType: t.DNSRecordType,
		DNSExpected:   t.DNSExpected,
		CreatedAt:     t.CreatedAt,
	}
}

func toCertificateReadingReply(c *targets.CertificateReading) *certificateReadingReply {
	if c == nil {
		return nil
	}
	return &certificateReadingReply{NotAfter: c.NotAfter, ObservedAt: c.ObservedAt}
}

func (h *TargetHandlers) Create(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	var req targetRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	in := targets.Input{
		Kind: targets.KindHTTP,
		Name: req.Name, URL: req.URL, Method: req.Method,
		IntervalSec: req.IntervalSec, TimeoutMS: req.TimeoutMS, ExpectedStatus: req.ExpectedStatus,
		Enabled: true, TLSWarn: true, Headers: req.Headers, Tags: req.Tags,
	}
	if req.Kind.Set {
		if req.Kind.Null {
			campoInvalido(w, r, "kind", targets.ReasonRequired)
			return
		}
		if req.Kind.Value == "" {
			campoInvalido(w, r, "kind", targets.ReasonInvalid)
			return
		}
		in.Kind = targets.TargetKind(req.Kind.Value)
		if req.TLSWarn == nil && in.Kind != targets.KindHTTP {
			in.TLSWarn = false
		}
	}
	if req.DNSRecordType.Set && !req.DNSRecordType.Null {
		v := req.DNSRecordType.Value
		in.DNSRecordType = &v
	}
	if req.DNSExpected.Set && !req.DNSExpected.Null {
		v := req.DNSExpected.Value
		in.DNSExpected = &v
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if req.TLSWarn != nil {
		in.TLSWarn = *req.TLSWarn
	}
	if req.TLSWarnDays.Set {
		if req.TLSWarnDays.Null {
			campoInvalido(w, r, "tls_warn_days", targets.ReasonInvalid)
			return
		}
		in.SetTLSWarnDays = true
		in.TLSWarnDays = req.TLSWarnDays.Value
	}
	if req.ContentRule != nil {
		in.ContentRule = req.ContentRule.toDomain()
	}
	// Ausente → padrão; null → desativado; número → valor (spec §11.5).
	switch {
	case !req.DegradedThresholdMS.Set:
		v := targets.DefaultDegradedThresholdMS
		in.DegradedThresholdMS = &v
	case !req.DegradedThresholdMS.Null:
		v := req.DegradedThresholdMS.Value
		in.DegradedThresholdMS = &v
	}

	t, err := h.svc.Create(r.Context(), sc, in)
	if h.falhou(w, r, "criar alvo", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toTargetResponse(t))
}

func (h *TargetHandlers) Get(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	t, err := h.svc.Get(r.Context(), sc, id)
	if h.falhou(w, r, "buscar alvo", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toTargetResponse(t))
}

func (h *TargetHandlers) List(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	q, ok := consultaPermitida(w, r, parametrosDaPagina)
	if !ok {
		return
	}

	limit, before, ok := paginaDe(w, r, q, targets.DefaultPageSize, targets.MaxPageSize)
	if !ok {
		return
	}

	items, err := h.svc.List(r.Context(), sc, before, limit)
	if h.falhou(w, r, "listar alvos", err) {
		return
	}
	resp := targetListResponse{Items: make([]targetResponse, 0, len(items))}
	for _, t := range items {
		resp.Items = append(resp.Items, toTargetResponse(t))
	}
	resp.NextCursor = proximoCursor(items, limit, func(t targets.Target) uuid.UUID { return t.ID })
	apierr.WriteJSON(w, http.StatusOK, resp)
}

func (h *TargetHandlers) Update(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	var req targetPatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if recusouNulo(w, r, []campoDoPatch{
		{"kind", req.Kind.Null},
		{"name", req.Name.Null}, {"url", req.URL.Null}, {"method", req.Method.Null},
		{"interval_sec", req.IntervalSec.Null}, {"timeout_ms", req.TimeoutMS.Null},
		{"expected_status", req.ExpectedStatus.Null}, {"enabled", req.Enabled.Null},
		{"tls_warn", req.TLSWarn.Null}, {"tls_warn_days", req.TLSWarnDays.Null},
	}) {
		return
	}

	p := targets.Patch{
		Name: req.Name.ponteiro(), URL: req.URL.ponteiro(), Method: req.Method.ponteiro(),
		IntervalSec: req.IntervalSec.ponteiro(), TimeoutMS: req.TimeoutMS.ponteiro(),
		ExpectedStatus: req.ExpectedStatus.ponteiro(), Enabled: req.Enabled.ponteiro(),
		TLSWarn: req.TLSWarn.ponteiro(), TLSWarnDays: req.TLSWarnDays.ponteiro(),
	}
	if req.Kind.Set {
		k := targets.TargetKind(req.Kind.Value)
		p.Kind = &k
	}
	if req.DNSRecordType.Set {
		p.SetDNSRecordType = true
		if !req.DNSRecordType.Null {
			v := req.DNSRecordType.Value
			p.DNSRecordType = &v
		}
	}
	if req.DNSExpected.Set {
		p.SetDNSExpected = true
		if !req.DNSExpected.Null {
			v := req.DNSExpected.Value
			p.DNSExpected = &v
		}
	}
	if req.DegradedThresholdMS.Set {
		p.SetDegradedThreshold = true
		if !req.DegradedThresholdMS.Null {
			v := req.DegradedThresholdMS.Value
			p.DegradedThresholdMS = &v
		}
	}
	if req.Headers.Set {
		p.SetHeaders = true
		p.Headers = req.Headers.Value // null deixa Value nil: limpa
	}
	if req.Tags.Set {
		p.SetTags = true
		p.Tags = req.Tags.Value // null deixa Value nil: limpa
	}
	if req.ContentRule.Set {
		p.SetContentRule = true
		if !req.ContentRule.Null {
			p.ContentRule = req.ContentRule.Value.toDomain()
		}
	}

	t, err := h.svc.Update(r.Context(), sc, id, p)
	if h.falhou(w, r, "atualizar alvo", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toTargetResponse(t))
}

func (h *TargetHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	if h.falhou(w, r, "apagar alvo", h.svc.Delete(r.Context(), sc, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Clone é POST /targets/{id}/clone. Como a rotação e o clone de heartbeat,
// ignora o corpo: nada que o cliente mande muda o que a cópia leva.
func (h *TargetHandlers) Clone(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	copia, err := h.svc.Clone(r.Context(), sc, id)
	if h.falhou(w, r, "duplicar alvo", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toTargetResponse(copia))
}

// janelasDaSerie são as janelas que GET /targets/{id}/checks aceita em
// ?window=: as do gráfico do painel, e só elas.
var janelasDaSerie = map[string]time.Duration{
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour,
}

// lerIntervalo lê a janela [from, to) de GET /targets/{id}/checks. Sem to, é
// agora; sem from nem window, são as 24 h antes do to. Devolve o nome do
// primeiro campo inválido, na ordem to, window, from, ou "" se a janela vale.
func lerIntervalo(q url.Values, agora time.Time) (from, to time.Time, invalido string) {
	to = agora
	if s := q.Get("to"); s != "" {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, time.Time{}, "to"
		}
		to = v
	}
	from = to.Add(-24 * time.Hour)
	// Com window, o servidor calcula o from, e o gráfico não
	// depende do relógio do navegador. window e from juntos seriam duas
	// respostas para a mesma pergunta.
	if q.Has("window") {
		janela, ok := janelasDaSerie[q.Get("window")]
		if !ok || q.Has("from") {
			return time.Time{}, time.Time{}, "window"
		}
		from = to.Add(-janela)
	}
	if s := q.Get("from"); s != "" {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, time.Time{}, "from"
		}
		from = v
	}
	return from, to, ""
}

func (h *TargetHandlers) Checks(w http.ResponseWriter, r *http.Request) {
	sc, id, ok := escopoEID(w, r)
	if !ok {
		return
	}
	from, to, invalido := lerIntervalo(r.URL.Query(), h.clk.Now())
	if invalido != "" {
		campoInvalido(w, r, invalido, targets.ReasonInvalid)
		return
	}

	serie, err := h.svc.Checks(r.Context(), sc, id, from, to)
	if h.falhou(w, r, "listar checks", err) {
		return
	}
	// resolution discrimina o formato dos itens: o cliente não adivinha pela
	// forma do JSON.
	if serie.Resolution == targets.Resolution1h {
		items := make([]rollupResponse, 0, len(serie.Rollups))
		for _, b := range serie.Rollups {
			items = append(items, rollupResponse{
				Bucket: b.Bucket, Total: b.Total, OK: b.OK, P50: b.P50, P95: b.P95, P99: b.P99, Max: b.Max,
			})
		}
		apierr.WriteJSON(w, http.StatusOK, map[string]any{"resolution": serie.Resolution, "items": items})
		return
	}
	items := make([]checkResponse, 0, len(serie.Checks))
	for _, c := range serie.Checks {
		items = append(items, checkResponse{
			CheckedAt: c.CheckedAt, Status: c.Status, LatencyMS: c.LatencyMS,
			StatusCode: c.StatusCode, ErrorKind: c.ErrorKind,
			DNSMS: c.DNSMS, TCPMS: c.TCPMS, TLSMS: c.TLSMS, TTFBMS: c.TTFBMS,
		})
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"resolution": serie.Resolution, "items": items})
}

// falhou traduz o erro do domínio para o envelope e devolve true se havia
// erro. O detalhe de um erro inesperado vai só para o log, correlacionado
// pelo trace_id (spec §9.1). Projeto sem pertença (o escopo pode ter mudado
// entre o middleware e a transação) é o mesmo 404 de alvo inexistente; papel
// sem a permissão é 403.
func (h *TargetHandlers) falhou(w http.ResponseWriter, r *http.Request, op string, err error) bool {
	if err == nil {
		return false
	}
	var verr *targets.ValidationError
	switch {
	case errors.Is(err, targets.ErrNotFound), errors.Is(err, tenancy.ErrProjectNotFound):
		apierr.WriteError(w, r, apierr.CodeNotFound)
	case errors.Is(err, tenancy.ErrForbidden):
		apierr.WriteError(w, r, apierr.CodeForbidden)
	case errors.Is(err, targets.ErrLimitReached):
		apierr.WriteError(w, r, apierr.CodeTargetLimit)
	case errors.Is(err, targets.ErrContentHostLimit):
		apierr.WriteError(w, r, apierr.CodeContentHostLimit)
	case errors.As(err, &verr):
		campos := make([]apierr.FieldError, 0, len(verr.Fields))
		for _, f := range verr.Fields {
			campos = append(campos, apierr.FieldError{Field: f.Field, Reason: f.Reason})
		}
		apierr.WriteValidation(w, r, campos)
	default:
		erroInterno(w, r, op, err)
	}
	return true
}

func usuario(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, ok := middleware.UserID(r.Context())
	if !ok {
		apierr.WriteError(w, r, apierr.CodeUnauthorized)
	}
	return id, ok
}

type sparkResponse struct {
	Bucket time.Time `json:"bucket"`
	Total  int32     `json:"total"`
	OK     int32     `json:"ok"`
	P50MS  *int32    `json:"p50_ms"`
}

// targetSummaryResponse é o item de GET /targets/summary, no shape do
// contrato. Campo a campo, como targetResponse: nada de URL
// nem de headers.
type targetSummaryResponse struct {
	ID             string          `json:"id"`
	Kind           string          `json:"kind"`
	Name           string          `json:"name"`
	Enabled        bool            `json:"enabled"`
	State          string          `json:"state"`
	LastCheckedAt  *time.Time      `json:"last_checked_at"`
	LastLatencyMS  *int32          `json:"last_latency_ms"`
	Uptime24h      *float64        `json:"uptime_24h"`
	OpenIncidentID *string         `json:"open_incident_id"`
	Tags           []string        `json:"tags"`
	Spark          []sparkResponse `json:"spark"`
}

var (
	parametrosDoResumo = []string{"tag", "state"}
	parametrosDaPagina = []string{"limit", "cursor"}
)

const campoDaConsulta = "query"

type projectSLASummaryResponse struct {
	TargetsTotal  int32    `json:"targets_total"`
	TargetsUp     int32    `json:"targets_up"`
	OpenIncidents int32    `json:"open_incidents"`
	Uptime24h     *float64 `json:"uptime_24h"`
	Uptime7d      *float64 `json:"uptime_7d"`
	Uptime30d     *float64 `json:"uptime_30d"`
	P50_24hMS     *int32   `json:"p50_24h_ms"`
	P95_24hMS     *int32   `json:"p95_24h_ms"`
}

func toProjectSLASummaryResponse(s targets.ProjectSLASummary) projectSLASummaryResponse {
	return projectSLASummaryResponse{
		TargetsTotal:  s.TargetsTotal,
		TargetsUp:     s.TargetsUp,
		OpenIncidents: s.OpenIncidents,
		Uptime24h:     s.Uptime24h,
		Uptime7d:      s.Uptime7d,
		Uptime30d:     s.Uptime30d,
		P50_24hMS:     s.P50_24hMS,
		P95_24hMS:     s.P95_24hMS,
	}
}

// SLASummary é GET /projects/{projectID}/sla-summary: indicadores agregados de
// SLA e latência dos alvos ativos do projeto.
func (h *TargetHandlers) SLASummary(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	resumo, err := h.svc.SLASummary(r.Context(), sc)
	if h.falhou(w, r, "resumir sla do projeto", err) {
		return
	}
	apierr.WriteJSON(w, http.StatusOK, toProjectSLASummaryResponse(resumo))
}

// Summary é GET /targets/summary: o dashboard numa chamada só (spec §11.3),
// sem paginação (o teto de alvos do titular é o limite). ?tag= e ?state=
// filtram (spec do painel denso).
func (h *TargetHandlers) Summary(w http.ResponseWriter, r *http.Request) {
	sc, ok := escopo(w, r)
	if !ok {
		return
	}
	q, ok := consultaPermitida(w, r, parametrosDoResumo)
	if !ok {
		return
	}
	filtro, verr := targets.ParseSummaryFilter(q["tag"], q["state"])
	if h.falhou(w, r, "filtrar resumo", validacaoOuNada(verr)) {
		return
	}
	resumo, err := h.svc.Summary(r.Context(), sc, filtro)
	if h.falhou(w, r, "resumir alvos", err) {
		return
	}
	itens := make([]targetSummaryResponse, 0, len(resumo))
	for _, s := range resumo {
		item := targetSummaryResponse{
			ID: s.ID.String(), Kind: string(s.Kind), Name: s.Name, Enabled: s.Enabled, State: string(s.State),
			LastCheckedAt: s.LastCheckedAt, LastLatencyMS: s.LastLatencyMS, Uptime24h: s.Uptime24h,
			Tags:  s.Tags,
			Spark: make([]sparkResponse, 0, len(s.Spark)),
		}
		if s.OpenIncidentID != nil {
			id := s.OpenIncidentID.String()
			item.OpenIncidentID = &id
		}
		for _, hr := range s.Spark {
			item.Spark = append(item.Spark, sparkResponse{Bucket: hr.Bucket, Total: hr.Total, OK: hr.OK, P50MS: hr.P50})
		}
		itens = append(itens, item)
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": itens})
}

// consultaPermitida lê a query com a allowlist da rota: um parâmetro
// desconhecido é 400, e nunca um filtro ignorado que devolveria a lista
// inteira como se tivesse filtrado. Pelo mesmo motivo ela passa por
// url.ParseQuery: r.URL.Query() descarta em silêncio o par que não sabe ler
// (?tag=%zz, ?tag=a;tag=b). Parâmetro repetido é aceito, e quem usa q.Get fica
// com o primeiro valor.
func consultaPermitida(w http.ResponseWriter, r *http.Request, permitidos []string) (url.Values, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		campoInvalido(w, r, campoDaConsulta, targets.ReasonInvalid)
		return nil, false
	}
	for chave := range q {
		if !slices.Contains(permitidos, chave) {
			// Nome fixo: a chave é de quem chama e não tem limite de tamanho.
			campoInvalido(w, r, campoDaConsulta, targets.ReasonInvalid)
			return nil, false
		}
	}
	return q, true
}

// validacaoOuNada evita o nil tipado: um *ValidationError nulo dentro de um
// error não é um error nulo.
func validacaoOuNada(verr *targets.ValidationError) error {
	if verr == nil {
		return nil
	}
	return verr
}

// pathID lê o {id} da rota. Malformado é 404: o recurso não existe de
// jeito nenhum, e um 400 ensinaria o formato do id a quem varre.
func pathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		apierr.WriteError(w, r, apierr.CodeNotFound)
		return uuid.Nil, false
	}
	return id, true
}

// escopoEID abre os handlers de alvo com {id}: o escopo de projeto que o
// middleware pôs no contexto e o {id} da rota. Sem escopo é defeito de
// montagem (500, ver escopo); só depois um id malformado vira 404.
func escopoEID(w http.ResponseWriter, r *http.Request) (tenancy.ProjectScope, uuid.UUID, bool) {
	sc, ok := escopo(w, r)
	if !ok {
		return tenancy.ProjectScope{}, uuid.Nil, false
	}
	id, ok := pathID(w, r)
	return sc, id, ok
}

func campoInvalido(w http.ResponseWriter, r *http.Request, campo, motivo string) {
	apierr.WriteValidation(w, r, []apierr.FieldError{{Field: campo, Reason: motivo}})
}
