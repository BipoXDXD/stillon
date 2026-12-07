import { delay, http, HttpResponse, type HttpHandler } from 'msw'
import type { z } from 'zod'
import type {
  Alvo,
  AtualizacaoDeStatus,
  Canal,
  ChaveAPI,
  Check,
  Convite,
  EntregaDeCanal,
  EventoDeHeartbeat,
  Heartbeat,
  Hora,
  Incidente,
  IncidenteDeHeartbeat,
  ItemDoResumo,
  Manutencao,
  Membro,
  PaginaDeStatus,
  Projeto,
  RegistroDeAuditoria,
  ResumoDeSLA,
  Sessao,
} from '@/lib/api/schemas'
import { Agendamento, Papel } from '@/lib/api/schemas'
import { pode, podeConvidarComo, type PapelConhecido, type Permissao } from '@/lib/permissoes'
import versaoDosTermos from '@/features/legal/versao.json'
import { discordStatus, SITE_KEY_DO_TURNSTILE, TOKEN_DO_TURNSTILE } from './fixtures'

// Uma API falsa, com estado, para o MSW. Ela imita as GUARDAS do servidor, e
// não só as respostas felizes; sem isso, os testes de cliente passariam
// vacuamente (lições de teste do projeto):
// - mutação sem X-Requested-With → 403 forbidden (RequireCustomHeader);
// - rota protegida sem Bearer válido → 401 unauthorized (Authn);
// - /auth/refresh rotaciona o cookie e detecta reúso: um cookie já consumido
//   revoga a família inteira (auth.Manager.Rotate).
//
// O "cookie" é o pote do navegador: um só por teste, como abas do mesmo
// navegador. O refresh lê o pote no INÍCIO da requisição e grava o cookie
// novo no FIM, depois do atraso — é o que deixa duas renovações se
// sobreporem como no navegador de verdade (spike do Plano 6, §8.2).

type Json = Record<string, unknown>

type Entrada<T extends z.ZodType> = z.input<T>

type Contexto = { request: Request; params: Record<string, string>; corpo: Json; corpoInvalido: boolean }
type Tratador = (a: Contexto) => Response | Promise<Response>

export const EMAIL = 'dono@exemplo.com'
// O id do usuário logado na falsa (o user_id dele nas listas de membros):
// uuid, como no servidor.
export const USUARIO = '00000000-0000-4000-8000-00000000d0e0'
export const SENHA = 'uma senha bem comprida'
export const TOTP_OK = '123456'
export const RECUPERACAO_OK = 'ABCDEFGHIJKLMNOP'
// O código do app NOVO na troca de autenticador (spec do Plano 9 §3.2).
export const TOTP_NOVO = '654321'
export const SEGREDO_NOVO = 'KRSXG5CTMVRXEZLU'
// Os 10 códigos de recuperação que a confirmação da troca entrega.
export const CODIGOS_NOVOS = Array.from({ length: 10 }, (_, i) => `NOVO${String(i).padStart(2, '0')}CODIGO000${i}`)
// O rotation do n-ésimo rotate (A7 do Plano 10): 32 dígitos hex, como o
// servidor (16 bytes derivados do segredo pendente).
export const PING_URL = 'https://stillon.exemplo/ping/CANARIO-do-token-de-ping'
export const rotacao = (n: number) => n.toString(16).padStart(32, '0')
export { SITE_KEY_DO_TURNSTILE, TOKEN_DO_TURNSTILE }

const agora = () => new Date('2026-09-24T12:00:00Z')

// auth.FamilyProofLimit (= LockThreshold): a 5ª prova errada na mesma família
// de sessão a derruba (A3 do Plano 10).
export const LIMITE_DE_PROVAS = 5

const UMA_HORA_S = 3600

// A errorTable de internal/apierr/errors.go: código e status andam juntos, e o
// teste de contrato a compara com o Go.
export const ERROS_DO_SERVIDOR = {
  invalid_credentials: 401,
  invalid_session: 401,
  unauthorized: 401,
  not_found: 404,
  validation_failed: 400,
  rate_limited: 429,
  payload_too_large: 413,
  forbidden: 403,
  internal_error: 500,
  unavailable: 503,
  channel_limit_reached: 409,
  maintenance_limit_reached: 409,
  channel_not_pending: 409,
  delivery_failed: 502,
  status_page_exists: 409,
  slug_taken: 409,
  target_limit_reached: 409,
  content_rule_host_limit_reached: 409,
  heartbeat_limit_reached: 409,
  method_not_allowed: 405,
  schedule_unsupported: 409,
  project_limit_reached: 409,
  // Os códigos do cadastro público (PR 3).
  email_not_verified: 403,
  turnstile_failed: 400,
  token_invalid: 400,
  titular_protected: 409,
  // Os códigos dos convites (PR 4.2).
  member_limit_reached: 409,
  already_member: 409,
  invitation_other_account: 403,
  // O código da transferência de titularidade (PR 4.3).
  titular_transfer_target: 409,
  // Os códigos da exclusão de conta (PR 6.3).
  account_deletion_blocked: 409,
  operator_account: 409,
  // Os códigos da vinculação com o Discord.
  discord_already_linked: 409,
  discord_link_active: 409,
  api_key_limit_reached: 409,
} as const

type ErrosDoServidor = typeof ERROS_DO_SERVIDOR
type CampoComErro = { field: string; reason: string }
export type ErroForcado = {
  [C in keyof ErrosDoServidor]: { status: ErrosDoServidor[C]; code: C; fields?: CampoComErro[] }
}[keyof ErrosDoServidor]

// rotulo.MaxTags, maxTagRunes e a allowlist de ParseTag; estadosDoFiltro de
// internal/targets/tags.go.
const MAX_TAGS = 8
const MAX_LETRAS_DA_TAG = 24
const TAG_VALIDA = /^[\p{L}\p{Nd}_-]+$/u
const ESTADOS_DO_FILTRO = ['up', 'degraded', 'down', 'unknown', 'paused']
const MAX_NOME_DO_HEARTBEAT = 100
// tenancy.MaxProjectNameRunes e o que rotulo.TemInvisivel recusa (controle e
// formato).
const MAX_NOME_DO_PROJETO = 100
const INVISIVEL = /[\p{Cc}\p{Cf}]/u
const SUFIXO_DA_COPIA = ' (cópia)'

// Os DTOs de entrada do servidor (decodeJSON recusa o que não estiver aqui).
// Criar e editar aceitam os mesmos nomes em cada recurso.
const CAMPOS_DO_ALVO = [
  'kind',
  'name',
  'url',
  'method',
  'interval_sec',
  'timeout_ms',
  'expected_status',
  'degraded_threshold_ms',
  'enabled',
  'headers',
  'tags',
  'tls_warn',
  'tls_warn_days',
  'content_rule',
  'dns_record_type',
  'dns_expected',
]
const CAMPOS_DA_REGRA = { content_rule: ['mode', 'value', 'json_pointer'] }
const CAMPOS_DO_HEARTBEAT = ['name', 'description', 'tags', 'schedule', 'grace_sec', 'enabled', 'ping_resumes']
const CAMPOS_DO_AGENDAMENTO = ['kind', 'period_sec', 'expr', 'timezone']
const CAMPOS_DA_PAGINA = ['slug', 'title', 'published', 'allow_subscriptions', 'items']
const CAMPOS_DO_ITEM_DA_PAGINA = ['target_id', 'display_name', 'group_name']
const CAMPOS_DA_MANUTENCAO = ['title', 'message', 'starts_at', 'ends_at', 'scope', 'target_ids']
const CAMPOS_DO_UPDATE = ['status', 'body']
const STATUS_DO_INCIDENTE = ['investigating', 'identified', 'monitoring', 'resolved']
const STATUS_DA_MANUTENCAO = ['scheduled', 'in_progress', 'completed']
// Os campos do PATCH em que null é 400, na ordem de recusouNulo no servidor. Nos
// outros (tags, description, headers, degraded_threshold_ms), null limpa.
const OBRIGATORIOS_DO_ALVO = ['kind', 'name', 'url', 'method', 'interval_sec', 'timeout_ms', 'expected_status', 'enabled', 'tls_warn', 'tls_warn_days']
const OBRIGATORIOS_DO_HEARTBEAT = ['name', 'schedule', 'grace_sec', 'enabled', 'ping_resumes']
const OBRIGATORIOS_DA_PAGINA = ['slug', 'title', 'published', 'allow_subscriptions', 'items']
const PROVAS_DO_2FA = ['password', 'code', 'recovery_code']
// auth.MinPasswordLen e MaxPasswordLen: em code points.
const MIN_SENHA = 15
const MAX_SENHA = 128
const EMAIL_VALIDO = /^[^@\s]+@[^@\s]+$/
type TipoDeToken = 'confirm_email' | 'reset_password'

export type ApiFalsa = ReturnType<typeof criarApiFalsa>

// toContentRuleResponse do servidor: sem regra é null, e json_pointer sai
// sempre, null fora de json_equals.
function regraDaResposta(corpo: unknown) {
  if (typeof corpo !== 'object' || corpo === null) return null
  const r = corpo as { mode: 'contains' | 'not_contains' | 'json_equals'; value: string; json_pointer?: string }
  return { mode: r.mode, value: r.value, json_pointer: r.json_pointer || null }
}

// Fora de um objeto (ausente, null) não há nome a recusar; o servidor trata o
// tipo errado à parte.
function temCampoAlheio(valor: unknown, permitidos: string[]) {
  const objetos: unknown[] = Array.isArray(valor) ? valor : [valor]
  return objetos.some(
    (o) => typeof o === 'object' && o !== null && Object.keys(o).some((nome) => !permitidos.includes(nome)),
  )
}

// O estado dos recursos de um projeto (alvos, incidentes, heartbeats, canais
// e páginas).
function novosRecursos() {
  return {
    alvos: [] as Entrada<typeof Alvo>[],
    resumo: [] as Entrada<typeof ItemDoResumo>[],
    sla: null as Entrada<typeof ResumoDeSLA> | null,
    // A query de cada GET /targets/summary: prova que o filtro foi à API, e
    // que a busca não vai.
    consultasDoResumo: [] as string[],
    serie: { resolution: 'raw', items: [] } as { resolution: 'raw'; items: Entrada<typeof Check>[] } | {
      resolution: '1h'
      items: Entrada<typeof Hora>[]
    },
    incidentes: [] as Entrada<typeof Incidente>[],
    heartbeats: [] as Entrada<typeof Heartbeat>[],
    // O last_signal do servidor, por heartbeat: ele não sai na resposta, e por
    // isso fica fora do item. Sem entrada, a tarefa nunca mandou sinal.
    ultimosSinais: new Map<string, 'start' | 'success' | 'fail'>(),
    // null responde 400 no campo expr.
    previaDoCron: ['2026-09-25T06:00:00Z', '2026-09-26T06:00:00Z'] as string[] | null,
    previasPedidas: [] as string[],
    eventos: [] as Entrada<typeof EventoDeHeartbeat>[],
    incidentesDeHeartbeat: [] as Entrada<typeof IncidenteDeHeartbeat>[],
    canais: [] as Entrada<typeof Canal>[],
    entregasPorCanal: new Map<string, Entrada<typeof EntregaDeCanal>[]>(),
    paginas: [] as Entrada<typeof PaginaDeStatus>[],
    manutencoes: [] as Entrada<typeof Manutencao>[],
    chavesAPI: [] as Entrada<typeof ChaveAPI>[],
    auditoria: [] as Entrada<typeof RegistroDeAuditoria>[],
    // Quanto as respostas das rotas deste projeto demoram: a resposta de um
    // projeto que chega depois da troca para outro.
    atrasoMs: 0,
  }
}

export type RecursosFalsos = ReturnType<typeof novosRecursos>
// A equipe de cada projeto: os membros (o usuário logado entre eles, com o
// papel do projeto), os convites pendentes e o id a quem a titularidade foi
// proposta. O token de cada convite fica em tokensDeConvite, fora da resposta.
// O convite da falsa só nasce com um dos quatro papéis.
type ConviteFalso = Entrada<typeof Convite> & { role: PapelConhecido }

// pending_titular não fica guardado: as respostas o tiram de `pendente`.
type ProjetoGuardado = Omit<Entrada<typeof Projeto>, 'pending_titular'>
type MembroGuardado = Omit<Entrada<typeof Membro>, 'pending_titular'>

export type ProjetoFalso = {
  projeto: ProjetoGuardado
  recursos: RecursosFalsos
  membros: MembroGuardado[]
  convites: ConviteFalso[]
  pendente: string | null
}

// Os DTOs de entrada das rotas da equipe.
const CAMPOS_DO_PAPEL = ['role']
const CAMPOS_DO_CONVITE = ['email', 'role']
const CAMPOS_DA_CHAVE_API = ['name', 'scope']
const CAMPOS_DA_TRANSFERENCIA = ['user_id']
const LIMITE_DE_CHAVES_API = 5
let proxChaveAPI = 0
const PAPEIS_CONHECIDOS: readonly unknown[] = ['owner', 'manager', 'member', 'viewer']
const ehPapelConhecido = (x: unknown): x is PapelConhecido => PAPEIS_CONHECIDOS.includes(x)
// tenancy.LimitesDe(false).MembrosPorProjeto: o teto quando o projeto não traz
// limits.
const LIMITE_DE_MEMBROS = 3
// O titular que a falsa põe no projeto quando o usuário deixa de sê-lo.
const TITULAR_ALHEIO = '00000000-0000-4000-8000-0000000071a1'
// O que uuid.Parse aceita na forma canônica: o id de usuário no corpo e no
// caminho.
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

// Um projeto da falsa com a equipe inicial: só o usuário logado, titular.
function novoProjetoFalso(projeto: ProjetoGuardado, recursos: RecursosFalsos): ProjetoFalso {
  return {
    projeto,
    recursos,
    membros: [
      { user_id: USUARIO, email: EMAIL, role: projeto.role, is_titular: true, joined_at: projeto.created_at },
    ],
    convites: [],
    pendente: null,
  }
}

// O id do projeto padrão do usuário da falsa.
export const PROJETO_PADRAO = 'proj-padrao'

export function criarApiFalsa() {
  const st = {
    pote: null as string | null,
    consumidos: new Set<string>(),
    familiaRevogada: false,
    // A família de sessão do login atual; cada access token sabe a dele
    // (a claim sid do servidor).
    familia: 'f-atual',
    seq: 0,
    acessos: new Map<string, string>(),
    atrasoRefresh: 0,
    discord: discordStatus(),
    discordAuthorizationURL: 'https://discord.com/oauth2/authorize?client_id=teste&state=teste',
    esperaDiscordStart: null as Promise<void> | null,
    totpLigado: false,
    operador: false,
    vinculoDiscordAtivo: false,
    totpPendente: false,
    // Troca de autenticador em andamento: o segredo pendente do rotate
    // (spec do Plano 9 §3.2), com o rotation que o identifica (A7 do Plano
    // 10). Só o confirm, o disable e outro rotate o mexem.
    troca: null as { rotation: string; familia?: string } | null,
    rotacoes: 0,
    // Códigos de recuperação já gastos. Com trocaFalhaDepoisDoCodigo, a
    // troca de senha gasta o código e DEPOIS falha com 401 unauthorized, como
    // o servidor quando a família morre no meio da troca (pendência do
    // Plano 6: o código é consumido antes da transação).
    recuperacaoGasta: new Set<string>(),
    trocaFalhaDepoisDoCodigo: false,
    // Provas erradas por família de sessão (auth.FamilyProofs, A3 do Plano
    // 10): a troca de senha e as cinco rotas do 2FA dividem o contador. A 5ª
    // derruba a família (401 unauthorized); a prova certa zera.
    provasErradas: new Map<string, number>(),
    // O bloqueio da CONTA (users.locked_until): só o login e o /totp/verify o
    // olham. As rotas autenticadas deixaram de consultá-lo (A3 do Plano 10);
    // o rotate, o rotate/confirm e a troca de senha bem-sucedidos o zeram (A6;
    // SwapUserHash).
    contaBloqueada: false,
    // O desafio de 2FA do login ainda vale (a senha não mudou desde ele).
    desafioValido: false,
    chamadas: new Map<string, number>(),
    corpos: new Map<string, Json[]>(),
    // Os recursos do projeto padrão: as rotas de /projects/{padrão} leem e
    // gravam aqui.
    ...novosRecursos(),
    sessoes: [] as Entrada<typeof Sessao>[],
    // O e-mail da conta logada (o email_verified do /me); o confirm o marca.
    emailConfirmado: true,
    emailHabilitado: true,
    // O cadastro público. Habilitado, ao contrário do padrão do servidor:
    // as telas do cadastro são o caso comum dos testes. contas são os e-mails
    // com conta; tokens, os de uso único que os e-mails levariam. O confirm
    // exige a senha da conta do token: a escolhida no signup desta falsa, ou
    // SENHA para os tokens postos à mão e os do resend.
    cadastro: {
      habilitado: true,
      contas: new Set<string>([EMAIL]),
      tokens: new Map<string, TipoDeToken>(),
      senhasDosTokens: new Map<string, string>(),
    },
    // Respostas forçadas por rota ("POST /targets" → 409 etc.).
    forcar: new Map<string, ErroForcado>(),
    // Os projetos de que o usuário é membro, cada um com os recursos dele.
    // Os do padrão são o próprio st. O GET ordena como o servidor.
    projetos: [] as ProjetoFalso[],
    // Projetos de que o usuário ainda não é membro: o destino dos convites
    // que ele aceita.
    projetosAlheios: [] as ProjetoFalso[],
    // O token de cada convite pendente: o projeto e o id do convite. Revogar
    // ou reconvidar tira o convite, e o token morre junto.
    tokensDeConvite: new Map<string, { projeto: ProjetoFalso; id: string }>(),
    // Quem mandou cada convite (invited_by), pelo id do convite: rebaixar quem
    // convidou apaga o que o papel novo não poderia mandar.
    autoresDeConvite: new Map<string, string>(),
    // tenancy.LimitesDe(false).Projetos: quantos projetos o usuário pode ter como
    // titular (owner).
    limiteDeProjetos: 3,
  }
  st.projetos.push(
    novoProjetoFalso(
      { id: PROJETO_PADRAO, name: 'Padrão', is_default: true, role: 'owner', created_at: '2026-09-01T10:00:00Z' },
      st,
    ),
  )

  function contar(chave: string, corpo?: Json) {
    st.chamadas.set(chave, (st.chamadas.get(chave) ?? 0) + 1)
    if (corpo) st.corpos.set(chave, [...(st.corpos.get(chave) ?? []), corpo])
  }

  function responderErro({ status, code, fields }: { status: number; code: string; fields?: CampoComErro[] }) {
    return HttpResponse.json(
      { error: { code, message: 'mensagem do servidor', ...(fields ? { fields } : {}) }, trace_id: 'trace-falso' },
      { status },
    )
  }

  // O tipo só deixa escrever o par que o servidor emite.
  function erro<C extends keyof ErrosDoServidor>(status: ErrosDoServidor[C], code: C, fields?: CampoComErro[]) {
    return responderErro({ status, code, fields })
  }

  // Como as rotas de lista do servidor: next_cursor quando a página vem cheia.
  function paginar<T extends { id: string }>(itens: T[], request: Request) {
    const q = new URL(request.url).searchParams
    const limite = Number(q.get('limit') ?? 50)
    const inicio = q.get('cursor') ? itens.findIndex((i) => i.id === q.get('cursor')) + 1 : 0
    const pagina = itens.slice(inicio, inicio + limite)
    const cheia = pagina.length === limite
    return HttpResponse.json({ items: pagina, ...(cheia ? { next_cursor: pagina[pagina.length - 1]!.id } : {}) })
  }

  function novoAcesso() {
    st.seq++
    const t = `acesso-${st.seq}`
    st.acessos.set(t, st.familia)
    return t
  }

  function novoCookie() {
    st.seq++
    return `refresh-${st.seq}`
  }

  // Um login completo abre uma família nova (o refresh continua a dela).
  function abrirSessao() {
    st.pote = novoCookie()
    st.familia = `f-${++st.seq}`
    st.familiaRevogada = false
    return HttpResponse.json({ access_token: novoAcesso(), expires_in: 900 })
  }

  // A posse do fator (TOTP.Verify): o código do app, ou um código de
  // recuperação ainda não gasto, que fica gasto (E8 do Plano 10: a falsa
  // antiga aceitava o mesmo código de recuperação para sempre no disable e
  // no verify).
  function provaDoFator(codigo: string): boolean {
    if (codigo === TOTP_OK) return true
    if (codigo !== RECUPERACAO_OK || st.recuperacaoGasta.has(codigo)) return false
    st.recuperacaoGasta.add(codigo)
    return true
  }

  // decodeJSON: campo desconhecido, também em objeto aninhado, é 400 sem fields.
  // Sem isto, um cliente que mandasse um nome errado passaria nos testes de tela.
  function estrita<A extends Contexto>(
    permitidos: string[],
    fn: (a: A) => Response | Promise<Response>,
    aninhados: Record<string, string[]> = {},
  ): (a: A) => Response | Promise<Response> {
    return (a) => {
      const recusado =
        a.corpoInvalido ||
        temCampoAlheio(a.corpo, permitidos) ||
        Object.entries(aninhados).some(([campo, nomes]) => temCampoAlheio(a.corpo[campo], nomes))
      return recusado ? erro(400, 'validation_failed') : fn(a)
    }
  }

  function exigeEmailConfirmado<A extends Contexto>(fn: (a: A) => Response | Promise<Response>) {
    return (a: A) => (st.emailConfirmado ? fn(a) : erro(403, 'email_not_verified'))
  }

  function comCadastroHabilitado(fn: Tratador): Tratador {
    return (a) => (st.cadastro.habilitado ? fn(a) : erro(404, 'not_found'))
  }

  // ValidateNewPassword do servidor: o motivo da recusa, ou null.
  function motivoDaSenha(senha: unknown) {
    const n = [...String(senha ?? '')].length
    if (n < MIN_SENHA) return 'too_short'
    return n > MAX_SENHA ? 'too_long' : null
  }

  // A ordem do servidor no signup e no forgot: o formato (sem consulta, sem
  // gastar o token do Turnstile), depois o Turnstile, e só então o banco.
  // No signup, o aceite dos termos entra junto: ausente ou vazio é required;
  // outra versão que não a atual é outdated.
  function recusaDoFormulario(corpo: Json, campoDaSenha?: string, exigeAceite = false) {
    const fields: CampoComErro[] = []
    if (!EMAIL_VALIDO.test(String(corpo.email ?? ''))) fields.push({ field: 'email', reason: 'invalid' })
    const motivo = campoDaSenha ? motivoDaSenha(corpo[campoDaSenha]) : null
    if (campoDaSenha && motivo) fields.push({ field: campoDaSenha, reason: motivo })
    const aceite = corpo.accepted_terms_version
    if (exigeAceite && (aceite === undefined || aceite === null || aceite === '')) {
      fields.push({ field: 'accepted_terms_version', reason: 'required' })
    } else if (exigeAceite && aceite !== versaoDosTermos.versao) {
      fields.push({ field: 'accepted_terms_version', reason: 'outdated' })
    }
    if (fields.length > 0) return erro(400, 'validation_failed', fields)
    if (corpo.turnstile_token !== TOKEN_DO_TURNSTILE) return erro(400, 'turnstile_failed')
    return null
  }

  function novoTokenDeConta(tipo: TipoDeToken) {
    const token = `token-de-conta-${++st.seq}`
    st.cadastro.tokens.set(token, tipo)
    return token
  }

  // Uso único: o token sai na primeira leitura que confere o tipo.
  function consumirToken(token: unknown, tipo: TipoDeToken) {
    const t = String(token ?? '')
    if (st.cadastro.tokens.get(t) !== tipo) return false
    st.cadastro.tokens.delete(t)
    return true
  }

  // 202 sem corpo: a mesma resposta com e sem conta (enumeração).
  const aceito = () => new HttpResponse(null, { status: 202 })

  // ParseTag do servidor: a tag canônica, ou o motivo da recusa.
  function lerTag(crua: string) {
    const tag = crua.trim().toLowerCase()
    if ([...tag].length > MAX_LETRAS_DA_TAG) return { motivo: 'too_long' }
    return TAG_VALIDA.test(tag) ? { tag } : { motivo: 'invalid' }
  }

  // ParseSummaryFilter do servidor, mais a recusa de parâmetro desconhecido
  // do handler. Devolve os campos recusados e as tags canônicas.
  function lerFiltroDoResumo(q: URLSearchParams) {
    if ([...q.keys()].some((nome) => nome !== 'tag' && nome !== 'state')) {
      return { recusados: [{ field: 'query', reason: 'invalid' }], tags: [] }
    }
    const recusados: CampoComErro[] = []
    const lidas = q.getAll('tag').map(lerTag)
    const estados = q.getAll('state')
    const motivoDaTag = lidas.find((l) => l.motivo)?.motivo
    if (lidas.length > MAX_TAGS) recusados.push({ field: 'tag', reason: 'out_of_range' })
    else if (motivoDaTag) recusados.push({ field: 'tag', reason: motivoDaTag })
    if (estados.length > ESTADOS_DO_FILTRO.length) recusados.push({ field: 'state', reason: 'out_of_range' })
    else if (estados.some((e) => !ESTADOS_DO_FILTRO.includes(e))) recusados.push({ field: 'state', reason: 'invalid' })
    return { recusados, tags: lidas.flatMap((l) => l.tag ?? []) }
  }

  // recusouNulo: o 400 vem antes de procurar o recurso e lista todos os null.
  function recusaDeNulos(corpo: Json, obrigatorios: string[]) {
    const fields = obrigatorios.filter((c) => corpo[c] === null).map((field) => ({ field, reason: 'required' }))
    return fields.length > 0 ? erro(400, 'validation_failed', fields) : null
  }

  // A família do access token da requisição.
  const familiaDe = (request: Request) =>
    st.acessos.get(request.headers.get('Authorization')?.replace(/^Bearer /, '') ?? '')

  // provasDaFamilia.errou: até a 4ª, a resposta de sempre da rota; a 5ª
  // derruba a família (RevokeFamilyForWrongProofs) e responde 401
  // unauthorized. O cookie fica no navegador, mas a renovação falha.
  function provaErrada(request: Request, status: number, code: string) {
    const f = familiaDe(request) ?? ''
    const n = (st.provasErradas.get(f) ?? 0) + 1
    st.provasErradas.set(f, n)
    if (n < LIMITE_DE_PROVAS) return responderErro({ status, code })
    if (f === st.familia) st.familiaRevogada = true
    return erro(401, 'unauthorized')
  }

  // ProofReservation.Succeed: as provas pedidas conferiram, a família zera.
  const provaCerta = (request: Request) => st.provasErradas.delete(familiaDe(request) ?? '')

  // finishedARun do servidor: um início sozinho não prova uma execução.
  function terminouAlgumaExecucao(r: RecursosFalsos, h: Entrada<typeof Heartbeat>) {
    const sinal = r.ultimosSinais.get(h.id)
    return h.last_success_at !== null || (sinal !== undefined && sinal !== 'start')
  }

  // statusOf do servidor. A falsa não tem failing_since: quem está em 'failing'
  // segue falhando. A retomada não precisa zerar nada, porque parte de 'paused'.
  function statusDe(r: RecursosFalsos, h: Entrada<typeof Heartbeat>): Entrada<typeof Heartbeat>['state'] {
    if (!h.enabled) return 'paused'
    if (h.state === 'failing') return 'failing'
    if (h.open_incident_id !== null || new Date(h.deadline_at) <= agora()) return 'late'
    return terminouAlgumaExecucao(r, h) ? 'up' : 'waiting'
  }

  // A prévia usa a titularidade efetiva, não a quantidade de owners.
  function previaDaConta() {
    const proprios = st.projetos.filter((p) => titularDe(p) === USUARIO)
    return {
      operator: st.operador,
      blocking_projects: proprios.filter((p) => p.membros.some((m) => m.user_id !== USUARIO)).map((p) => ({
        id: p.projeto.id, name: p.projeto.name, is_default: p.projeto.is_default, transfer_pending: p.pendente !== null,
      })),
      projects_to_delete: proprios.filter((p) => p.membros.every((m) => m.user_id === USUARIO)).map((p) => ({
        id: p.projeto.id, name: p.projeto.name,
      })),
    }
  }

  // FirstDeadline do servidor, com um período fixo: sempre no futuro.
  const primeiroPrazo = (graceSec: number) => new Date(agora().getTime() + (graceSec + UMA_HORA_S) * 1000).toISOString()

  // Schedule.Equal do servidor: campo a campo, para a ordem das chaves do corpo
  // não contar como mudança.
  function mesmoAgendamento(a: Json, b: Json) {
    return a.kind === b.kind && a.period_sec === b.period_sec && a.expr === b.expr && a.timezone === b.timezone
  }

  // updateParams do servidor: o prazo só recomeça se o agendamento ou a
  // tolerância mudarem de verdade.
  function mudouOPrazo(h: Entrada<typeof Heartbeat>, corpo: Json) {
    // A entrada do Agendamento é unknown (o preprocess do kind de versão
    // posterior); o parse devolve a forma que o servidor compararia.
    const atual: Json = { ...Agendamento.parse(h.schedule) }
    const outroAgendamento = corpo.schedule !== undefined && !mesmoAgendamento(corpo.schedule as Json, atual)
    return outroAgendamento || (corpo.grace_sec !== undefined && corpo.grace_sec !== h.grace_sec)
  }

  // Envolve um handler com as guardas do servidor. Num GET, o "corpo"
  // guardado é a query string (os testes da série leem o window).
  function rota(
    metodo: 'get' | 'post' | 'patch' | 'delete',
    caminho: string,
    fn: Tratador,
    protegida = true,
  ): HttpHandler {
    return http[metodo](`*/api/v1${caminho}`, async ({ request, params }) => {
      const chave = `${metodo.toUpperCase()} ${caminho}`
      // Guardas como a do cadastro respondem antes de validar o JSON.
      const corpo = request.headers.get('Content-Type')?.includes('json')
        ? ((await request.json().catch(() => undefined)) as Json | undefined)
        : {}
      const consulta = Object.fromEntries(new URL(request.url).searchParams)
      contar(chave, metodo === 'get' ? (Object.keys(consulta).length ? consulta : undefined) : corpo)
      if (metodo !== 'get' && request.headers.get('X-Requested-With') !== 'stillon') return erro(403, 'forbidden')
      if (protegida) {
        const t = request.headers.get('Authorization')?.replace(/^Bearer /, '')
        if (!t || !st.acessos.has(t)) return erro(401, 'unauthorized')
        // Toda rota protegida, inclusive /me e recursos, consulta a
        // família: assinatura e prazo do access token não bastam.
        if (st.familiaRevogada) return erro(401, 'unauthorized')
      }
      const f = st.forcar.get(chave)
      if (f) return responderErro(f)
      return fn({ request, params: params as Record<string, string>, corpo: corpo ?? {}, corpoInvalido: corpo === undefined })
    })
  }

  // Rotas legadas e de projeto. O escopo vem depois da sessão e um projeto
  // ausente da lista de membros dá 404 antes da trava de e-mail. Depois da
  // trava, o papel, como o Require(...) dos serviços: ler é de todos; escrever
  // em canais pede manage_channels; na status page, manage_status_page; no
  // resto (alvos, heartbeats, incidentes), edit_monitors. A falsa confere o
  // papel antes do corpo: um 400 de validação de quem não pode vira 403.
  function rotasDosRecursos(
    prefixo: string,
    projetoDe: (params: Record<string, string>) => ProjetoFalso | undefined,
  ): HttpHandler[] {
    type TratadorDeRecurso = (a: Contexto & { r: RecursosFalsos }) => Response | Promise<Response>
    const permissaoDe = (metodo: string, caminho: string): Permissao => {
      if (metodo === 'get') return 'read'
      if (caminho.startsWith('/channels')) return 'manage_channels'
      if (caminho.startsWith('/status-pages')) return 'manage_status_page'
      return 'edit_monitors'
    }
    const rotaR = (
      metodo: 'get' | 'post' | 'patch' | 'delete',
      caminho: string,
      fn: TratadorDeRecurso,
      criacao = false,
    ) =>
      rota(metodo, prefixo + caminho, async (a) => {
        const pf = projetoDe(a.params)
        if (!pf) return erro(404, 'not_found')
        const r = pf.recursos
        if (r.atrasoMs > 0) await delay(r.atrasoMs)
        const comPapel = (b: Contexto) =>
          pode(papelDe(pf), permissaoDe(metodo, caminho)) ? fn({ ...b, r }) : erro(403, 'forbidden')
        return criacao ? exigeEmailConfirmado(comPapel)(a) : comPapel(a)
      })
    const criarRecurso = (caminho: string, fn: TratadorDeRecurso) => rotaR('post', caminho, fn, true)

    return [
      // O filtro do servidor (targets.SummaryFilter): tags em E, estados em OU.
      rotaR('get', '/targets/summary', ({ r, request }) => {
        const q = new URL(request.url).searchParams
        r.consultasDoResumo.push(q.toString())
        const forcado = st.forcar.get(`GET ${prefixo}/targets/summary?${q.toString()}`)
        if (forcado) return responderErro(forcado)
        const { recusados, tags } = lerFiltroDoResumo(q)
        if (recusados.length > 0) return erro(400, 'validation_failed', recusados)
        const estados = q.getAll('state')
        const items = r.resumo.filter(
          (it) =>
            tags.every((t) => it.tags.includes(t)) &&
            (estados.length === 0 || estados.includes(it.enabled ? it.state : 'paused')),
        )
        return HttpResponse.json({ items })
      }),
      rotaR('get', '/sla-summary', ({ r }) => {
        if (r.sla) return HttpResponse.json(r.sla)
        const ativos = r.resumo.filter((it) => it.enabled)
        const comUptime = ativos.map((it) => it.uptime_24h).filter((u): u is number => u !== null)
        const uptime24h = comUptime.length ? comUptime.reduce((a, b) => a + b, 0) / comUptime.length : null
        const latencias = ativos
          .filter((it) => it.state !== 'down' && it.last_latency_ms !== null)
          .map((it) => it.last_latency_ms as number)
          .sort((a, b) => a - b)
        const percentil = (p: number) =>
          latencias.length ? (latencias[Math.min(latencias.length - 1, Math.floor((latencias.length - 1) * p))] ?? null) : null
        return HttpResponse.json({
          targets_total: ativos.length,
          targets_up: ativos.filter((it) => it.state === 'up').length,
          open_incidents: r.incidentes.filter((i) => i.resolved_at === null).length,
          uptime_24h: uptime24h,
          uptime_7d: uptime24h,
          uptime_30d: uptime24h,
          p50_24h_ms: percentil(0.5),
          p95_24h_ms: percentil(0.95),
        })
      }),
      rotaR('get', '/targets', ({ r, request }) => paginar(r.alvos, request)),
      criarRecurso('/targets', estrita(CAMPOS_DO_ALVO, ({ r, corpo }) => {
        if (corpo.tls_warn_days !== undefined && ![7, 14, 30].includes(corpo.tls_warn_days as number)) {
          return erro(400, 'validation_failed', [{ field: 'tls_warn_days', reason: 'invalid' }])
        }
        const kind = (corpo.kind as 'http' | 'tcp' | 'dns' | undefined) ?? 'http'
        const alvo = {
          id: `alvo-${r.alvos.length + 1}`,
          kind,
          name: String(corpo.name),
          url: String(corpo.url),
          method: (corpo.method as 'GET' | 'HEAD' | 'POST' | undefined) ?? 'GET',
          interval_sec: Number(corpo.interval_sec),
          timeout_ms: Number(corpo.timeout_ms),
          expected_status: Number(corpo.expected_status ?? 200),
          degraded_threshold_ms: corpo.degraded_threshold_ms === undefined ? 2000 : (corpo.degraded_threshold_ms as number | null),
          enabled: corpo.enabled !== false,
          header_names: Object.keys((corpo.headers as Json | undefined) ?? {}).sort(),
          tags: (corpo.tags as string[] | undefined) ?? [],
          // Como o servidor: o aviso de certificado nasce ligado em HTTP, e a
          // leitura só existe depois da primeira sonda.
          tls_warn: typeof corpo.tls_warn === 'boolean' ? corpo.tls_warn : kind === 'http',
          tls_warn_days: typeof corpo.tls_warn_days === 'number' ? corpo.tls_warn_days : 14,
          tls: null,
          content_rule: regraDaResposta(corpo.content_rule),
          dns_record_type: kind === 'dns' ? ((corpo.dns_record_type as 'A' | 'AAAA' | 'CNAME' | 'TXT' | 'MX') ?? 'A') : null,
          dns_expected: kind === 'dns' && typeof corpo.dns_expected === 'string' && corpo.dns_expected.trim() ? corpo.dns_expected.trim() : null,
          created_at: agora().toISOString(),
        }
        r.alvos.push(alvo)
        return HttpResponse.json(alvo, { status: 201 })
      }, CAMPOS_DA_REGRA)),
      rotaR('get', '/targets/:id', ({ r, params }) => {
        const a = r.alvos.find((x) => x.id === params.id)
        return a ? HttpResponse.json(a) : erro(404, 'not_found')
      }),
      rotaR('patch', '/targets/:id', estrita(CAMPOS_DO_ALVO, ({ r, params, corpo }) => {
        const recusa = recusaDeNulos(corpo, OBRIGATORIOS_DO_ALVO)
        if (recusa) return recusa
        if ('tls_warn_days' in corpo && ![7, 14, 30].includes(corpo.tls_warn_days as number)) {
          return erro(400, 'validation_failed', [{ field: 'tls_warn_days', reason: 'invalid' }])
        }
        const a = r.alvos.find((x) => x.id === params.id)
        if (!a) return erro(404, 'not_found')
        const { headers, content_rule, ...resto } = corpo
        // B1 do Plano 10: trocar a origem da URL (esquema, host ou porta) sem
        // mandar headers apaga os headers; só o caminho, não.
        const outraOrigem =
          typeof resto.url === 'string' &&
          (() => {
            try {
              return new URL(resto.url.trim()).origin !== new URL(a.url.trim()).origin
            } catch {
              return true
            }
          })()
        Object.assign(a, resto)
        if (a.kind !== 'http') {
          a.header_names = []
          a.content_rule = null
          a.tls = null
        } else {
          if (headers !== undefined) a.header_names = Object.keys((headers as Json | null) ?? {}).sort()
          else if (outraOrigem) a.header_names = []
          if (outraOrigem) a.tls = null
          if (content_rule !== undefined) a.content_rule = regraDaResposta(content_rule)
        }
        if (a.kind !== 'dns') {
          a.dns_record_type = null
          a.dns_expected = null
        }
        return HttpResponse.json(a)
      }, CAMPOS_DA_REGRA)),
      rotaR('delete', '/targets/:id', ({ r, params }) => {
        // Como o servidor (TargetHandlers.Delete): alvo que não existe é 404.
        if (!r.alvos.some((x) => x.id === params.id)) return erro(404, 'not_found')
        r.alvos = r.alvos.filter((x) => x.id !== params.id)
        r.resumo = r.resumo.filter((x) => x.id !== params.id)
        return new HttpResponse(null, { status: 204 })
      }),
      criarRecurso('/targets/:id/clone', ({ r, params }) => {
        const a = r.alvos.find((x) => x.id === params.id)
        if (!a) return erro(404, 'not_found')
        const copia = {
          ...a,
          id: `alvo-${r.alvos.length + 1}`,
          name: `${Array.from(a.name).slice(0, MAX_NOME_DO_HEARTBEAT - SUFIXO_DA_COPIA.length).join('')}${SUFIXO_DA_COPIA}`,
          tls: null,
          created_at: agora().toISOString(),
        }
        r.alvos.push(copia)
        return HttpResponse.json(copia, { status: 201 })
      }),
      // B6 do Plano 10: a janela vai por nome (?window=), e o servidor calcula
      // o from com o relógio dele. window fora da lista, vazio, ou junto com
      // from é 400 (field window, reason invalid).
      rotaR('get', '/targets/:id/checks', ({ r, request }) => {
        const q = new URL(request.url).searchParams
        const janela = q.get('window')
        if (janela !== null && (!['1h', '6h', '24h', '7d', '30d', '90d'].includes(janela) || q.has('from'))) {
          return erro(400, 'validation_failed', [{ field: 'window', reason: 'invalid' }])
        }
        return HttpResponse.json(r.serie)
      }),

      rotaR('get', '/incidents', ({ r, request }) => {
        const q = new URL(request.url).searchParams
        let itens = r.incidentes
        if (q.get('status') === 'open') itens = itens.filter((i) => i.resolved_at === null)
        if (q.get('status') === 'resolved') itens = itens.filter((i) => i.resolved_at !== null)
        if (q.get('target_id')) itens = itens.filter((i) => i.target_id === q.get('target_id'))
        return paginar(itens, request)
      }),
      rotaR('post', '/incidents/:id/ack', ({ r, params }) => {
        const i = r.incidentes.find((x) => x.id === params.id)
        if (!i) return erro(404, 'not_found')
        i.acknowledged_at ??= agora().toISOString()
        return HttpResponse.json(i)
      }),
      criarRecurso('/incidents/:id/updates', estrita(CAMPOS_DO_UPDATE, ({ r, params, corpo }) => {
        const status = String(corpo.status ?? '')
        const body = typeof corpo.body === 'string' ? corpo.body.trim() : ''
        if (!STATUS_DO_INCIDENTE.includes(status)) {
          return erro(400, 'validation_failed', [{ field: 'status', reason: status ? 'invalid' : 'required' }])
        }
        if (!body) return erro(400, 'validation_failed', [{ field: 'body', reason: 'required' }])
        const inc = r.incidentes.find((x) => x.id === params.id)
        if (!inc) return erro(404, 'not_found')
        const u: Entrada<typeof AtualizacaoDeStatus> = {
          id: `upd-${++st.seq}`,
          incident_id: inc.id,
          maintenance_id: null,
          status: status as Entrada<typeof AtualizacaoDeStatus>['status'],
          body,
          created_at: agora().toISOString(),
        }
        inc.updates = [u, ...(inc.updates ?? [])]
        return HttpResponse.json(u, { status: 201 })
      })),

      rotaR('get', '/maintenances', ({ r }) => HttpResponse.json({ items: r.manutencoes })),
      criarRecurso('/maintenances', estrita(CAMPOS_DA_MANUTENCAO, ({ r, corpo }) => {
        const title = typeof corpo.title === 'string' ? corpo.title.trim() : ''
        const message = typeof corpo.message === 'string' ? corpo.message.trim() : ''
        const startsAt = typeof corpo.starts_at === 'string' ? corpo.starts_at : ''
        const endsAt = typeof corpo.ends_at === 'string' ? corpo.ends_at : ''
        const scope = corpo.scope === 'all' || corpo.scope === 'targets' ? corpo.scope : ''
        const targetIDs = Array.isArray(corpo.target_ids) ? (corpo.target_ids as string[]) : []
        if (!title) return erro(400, 'validation_failed', [{ field: 'title', reason: 'required' }])
        if (!startsAt) return erro(400, 'validation_failed', [{ field: 'starts_at', reason: 'required' }])
        if (!endsAt) return erro(400, 'validation_failed', [{ field: 'ends_at', reason: 'required' }])
        if (new Date(endsAt).getTime() <= new Date(startsAt).getTime()) {
          return erro(400, 'validation_failed', [{ field: 'ends_at', reason: 'out_of_range' }])
        }
        if (!scope) return erro(400, 'validation_failed', [{ field: 'scope', reason: 'invalid' }])
        if (scope === 'targets' && targetIDs.length === 0) {
          return erro(400, 'validation_failed', [{ field: 'target_ids', reason: 'required' }])
        }
        const ativas = r.manutencoes.filter((m) => new Date(m.ends_at).getTime() > agora().getTime()).length
        if (ativas >= 10) return erro(409, 'maintenance_limit_reached')
        const m: Entrada<typeof Manutencao> = {
          id: `mw-${++st.seq}`,
          title,
          message,
          starts_at: startsAt,
          ends_at: endsAt,
          scope,
          target_ids: scope === 'targets' ? targetIDs : [],
          updates: [],
          created_at: agora().toISOString(),
        }
        r.manutencoes.unshift(m)
        return HttpResponse.json(m, { status: 201 })
      })),
      rotaR('delete', '/maintenances/:id', ({ r, params }) => {
        if (!r.manutencoes.some((m) => m.id === params.id)) return erro(404, 'not_found')
        r.manutencoes = r.manutencoes.filter((m) => m.id !== params.id)
        return new HttpResponse(null, { status: 204 })
      }),
      criarRecurso('/maintenances/:id/updates', estrita(CAMPOS_DO_UPDATE, ({ r, params, corpo }) => {
        const status = String(corpo.status ?? '')
        const body = typeof corpo.body === 'string' ? corpo.body.trim() : ''
        if (!STATUS_DA_MANUTENCAO.includes(status)) {
          return erro(400, 'validation_failed', [{ field: 'status', reason: status ? 'invalid' : 'required' }])
        }
        if (!body) return erro(400, 'validation_failed', [{ field: 'body', reason: 'required' }])
        const mw = r.manutencoes.find((x) => x.id === params.id)
        if (!mw) return erro(404, 'not_found')
        const u: Entrada<typeof AtualizacaoDeStatus> = {
          id: `upd-${++st.seq}`,
          incident_id: null,
          maintenance_id: mw.id,
          status: status as Entrada<typeof AtualizacaoDeStatus>['status'],
          body,
          created_at: agora().toISOString(),
        }
        mw.updates = [u, ...mw.updates]
        return HttpResponse.json(u, { status: 201 })
      })),

      rotaR('get', '/heartbeats', ({ r, request }) => paginar(r.heartbeats, request)),
      criarRecurso('/heartbeats', estrita(CAMPOS_DO_HEARTBEAT, ({ r, corpo }) => {
        const h = {
          id: `hb-${r.heartbeats.length + 1}`,
          name: String(corpo.name),
          description: (corpo.description as string | undefined) ?? '',
          tags: (corpo.tags as string[] | undefined) ?? [],
          enabled: true,
          schedule: corpo.schedule as Entrada<typeof Heartbeat>['schedule'],
          grace_sec: corpo.grace_sec === undefined ? 300 : Number(corpo.grace_sec),
          ping_resumes: corpo.ping_resumes === true,
          state: 'waiting' as const,
          deadline_at: primeiroPrazo(corpo.grace_sec === undefined ? 300 : Number(corpo.grace_sec)),
          last_ping_at: null,
          last_success_at: null,
          last_start_at: null,
          last_runtime_ms: null,
          open_incident_id: null,
          created_at: agora().toISOString(),
        }
        r.heartbeats.push(h)
        return HttpResponse.json({ ...h, ping_url: PING_URL }, { status: 201 })
      }, { schedule: CAMPOS_DO_AGENDAMENTO })),
      rotaR('get', '/heartbeats/cron-preview', ({ r, request }) => {
        r.previasPedidas.push(new URL(request.url).search)
        return r.previaDoCron === null
          ? erro(400, 'validation_failed', [{ field: 'expr', reason: 'invalid' }])
          : HttpResponse.json({ next_runs: r.previaDoCron })
      }),
      rotaR('get', '/heartbeats/:id', ({ r, params }) => {
        const h = r.heartbeats.find((x) => x.id === params.id)
        return h ? HttpResponse.json(h) : erro(404, 'not_found')
      }),
      rotaR('patch', '/heartbeats/:id', estrita(CAMPOS_DO_HEARTBEAT, ({ r, params, corpo }) => {
        const recusa = recusaDeNulos(corpo, OBRIGATORIOS_DO_HEARTBEAT)
        if (recusa) return recusa
        const h = r.heartbeats.find((x) => x.id === params.id)
        if (!h) return erro(404, 'not_found')
        const retomou = corpo.enabled === true && !h.enabled
        const recomecaOPrazo = retomou || mudouOPrazo(h, corpo)
        Object.assign(h, corpo)
        if (retomou) h.last_start_at = null
        if (recomecaOPrazo) h.deadline_at = primeiroPrazo(h.grace_sec)
        h.state = statusDe(r, h)
        return HttpResponse.json(h)
      }, { schedule: CAMPOS_DO_AGENDAMENTO })),
      rotaR('delete', '/heartbeats/:id', ({ r, params }) => {
        if (!r.heartbeats.some((x) => x.id === params.id)) return erro(404, 'not_found')
        r.heartbeats = r.heartbeats.filter((x) => x.id !== params.id)
        return new HttpResponse(null, { status: 204 })
      }),
      rotaR('get', '/heartbeats/:id/events', ({ r, request, params }) => {
        if (!r.heartbeats.some((x) => x.id === params.id)) return erro(404, 'not_found')
        return paginar(r.eventos, request)
      }),
      rotaR('get', '/heartbeats/:id/incidents', ({ r, request, params }) => {
        if (!r.heartbeats.some((x) => x.id === params.id)) return erro(404, 'not_found')
        return paginar(r.incidentesDeHeartbeat.filter((i) => i.heartbeat_id === params.id), request)
      }),
      // O ack é idempotente, como o do alvo: reconhecer de novo não muda a data.
      rotaR('post', '/heartbeats/:id/incidents/:incident/ack', ({ r, params }) => {
        const i = r.incidentesDeHeartbeat.find((x) => x.id === params.incident && x.heartbeat_id === params.id)
        if (!i) return erro(404, 'not_found')
        i.acknowledged_at ??= agora().toISOString()
        return HttpResponse.json(i)
      }),
      // O clone do servidor: sem token, eventos, last_* nem incidentes; o nome
      // cortado para o sufixo caber em 100 caracteres (Rulings do PR 2 da SP1).
      criarRecurso('/heartbeats/:id/clone', ({ r, params }) => {
        const h = r.heartbeats.find((x) => x.id === params.id)
        if (!h) return erro(404, 'not_found')
        if (Agendamento.parse(h.schedule).kind === 'unknown') return erro(409, 'schedule_unsupported')
        const copia = {
          ...h,
          id: `hb-${r.heartbeats.length + 1}`,
          name: `${Array.from(h.name).slice(0, MAX_NOME_DO_HEARTBEAT - SUFIXO_DA_COPIA.length).join('')}${SUFIXO_DA_COPIA}`,
          state: h.enabled ? ('waiting' as const) : ('paused' as const),
          deadline_at: primeiroPrazo(h.grace_sec),
          last_ping_at: null,
          last_success_at: null,
          last_start_at: null,
          last_runtime_ms: null,
          open_incident_id: null,
          created_at: agora().toISOString(),
        }
        r.heartbeats.push(copia)
        return HttpResponse.json({ ...copia, ping_url: `${PING_URL}-copia` }, { status: 201 })
      }),
      // Limpar o que já está vazio também é 204.
      rotaR('post', '/heartbeats/:id/events/clear', ({ r, params }) => {
        if (!r.heartbeats.some((x) => x.id === params.id)) return erro(404, 'not_found')
        r.eventos = []
        return new HttpResponse(null, { status: 204 })
      }),
      // PingNow do servidor: um sucesso com source 'panel'. O log ganha a linha,
      // o prazo recomeça e o sucesso tira o failing. O incidente aberto fica
      // (registrarSinal não mexe nele), e com ele o statusDe segue em late.
      rotaR('post', '/heartbeats/:id/ping-now', ({ r, params }) => {
        const h = r.heartbeats.find((x) => x.id === params.id)
        if (!h) return erro(404, 'not_found')
        const quando = agora().toISOString()
        r.eventos = [
          { id: `ev-painel-${r.eventos.length + 1}`, at: quando, kind: 'success', runtime_ms: null, exit_code: null, run_id: null, source: 'panel' },
          ...r.eventos,
        ]
        r.ultimosSinais.set(h.id, 'success')
        Object.assign(h, {
          last_ping_at: quando,
          last_success_at: quando,
          last_start_at: null,
          deadline_at: primeiroPrazo(h.grace_sec),
          state: 'up',
        })
        h.state = statusDe(r, h)
        return HttpResponse.json(h)
      }),
      rotaR('post', '/heartbeats/:id/token/rotate', ({ r, params }) => {
        const h = r.heartbeats.find((x) => x.id === params.id)
        if (!h) return erro(404, 'not_found')
        return HttpResponse.json({ ...h, ping_url: `${PING_URL}-novo` })
      }),

      rotaR('get', '/channels', ({ r }) => HttpResponse.json({ items: r.canais })),
      criarRecurso('/channels', estrita(['kind', 'url', 'email'], ({ r, corpo }) => {
        const email = corpo.kind === 'email'
        const webhook = corpo.kind === 'webhook'
        const slack = corpo.kind === 'slack'
        let hint = email ? 'd***@exemplo.com' : 'discord.com/…/abcd'
        if (slack) {
          const partes = String(corpo.url ?? '').replace(/\/+$/, '').split('/')
          const id = partes.length >= 5 ? (partes[partes.length - 2] ?? '') : ''
          hint = id && !id.includes('.') ? `slack …${id.slice(-4)}` : 'webhook Slack'
        } else if (webhook) {
          try {
            const u = new URL(String(corpo.url))
            const host = u.host.toLowerCase()
            hint = u.search !== '' || (u.pathname !== '' && u.pathname !== '/') ? `${host}/…` : host
          } catch {
            hint = 'webhook'
          }
        }
        const c = {
          id: `canal-${r.canais.length + 1}`,
          kind: email ? ('email' as const) : webhook ? ('webhook' as const) : slack ? ('slack' as const) : ('discord' as const),
          hint,
          status: email ? ('pending' as const) : ('verified' as const),
          enabled: true,
          created_at: agora().toISOString(),
          last_error: null,
          last_failure_at: null,
          routing: {
            scope: 'all' as const,
            events: ['opened' as const, 'resolved' as const, 'tls_expiring' as const],
            tags: [] as string[],
            target_ids: [] as string[],
            heartbeat_ids: [] as string[],
          },
        }
        r.canais.push(c)
        return HttpResponse.json(webhook ? { ...c, signing_secret: `whsec_${'a'.repeat(24)}` } : c, { status: 201 })
      })),
      // ChannelHandlers.Delete e Resend: canal que não existe é 404.
      rotaR('delete', '/channels/:id', ({ r, params }) => {
        if (!r.canais.some((c) => c.id === params.id)) return erro(404, 'not_found')
        r.canais = r.canais.filter((c) => c.id !== params.id)
        return new HttpResponse(null, { status: 204 })
      }),
      rotaR('post', '/channels/:id/verify/resend', ({ r, params }) => {
        const c = r.canais.find((x) => x.id === params.id)
        if (!c) return erro(404, 'not_found')
        // ResendVerification: só e-mail ainda não verificado. O expired é um deles:
        // o token venceu, e reenviar é o conserto. O failing já foi verificado.
        if (c.kind !== 'email' || c.status === 'verified' || c.status === 'failing') return erro(409, 'channel_not_pending')
        return new HttpResponse(null, { status: 204 })
      }),
      // ChannelHandlers.SetEnabled (spec do Plano 9 §3.3): o corpo é lido
      // ANTES de procurar o canal. Campo desconhecido é 400 sem fields
      // (decodeJSONStrict: o nome vem do cliente e não ecoa); sem enabled é
      // required; enabled que não é booleano é invalid. Depois, canal que não
      // existe (ou de outro usuário) é 404. Mudar para o valor que já está é
      // 200 sem efeito.
      rotaR('patch', '/channels/:id', ({ r, params, corpo, corpoInvalido }) => {
        const chaves = Object.keys(corpo)
        if (corpoInvalido || chaves.some((k) => k !== 'enabled')) return erro(400, 'validation_failed')
        if (typeof corpo.enabled !== 'boolean') {
          return erro(400, 'validation_failed', [{ field: 'enabled', reason: chaves.includes('enabled') ? 'invalid' : 'required' }])
        }
        const c = r.canais.find((x) => x.id === params.id)
        if (!c) return erro(404, 'not_found')
        c.enabled = corpo.enabled
        return HttpResponse.json(c)
      }),
      rotaR('patch', '/channels/:id/routing', estrita(['scope', 'events', 'tags', 'target_ids', 'heartbeat_ids'], ({ r, params, corpo }) => {
        const scope = corpo.scope
        if (scope !== 'all' && scope !== 'filtered') {
          return erro(400, 'validation_failed', [{ field: 'scope', reason: scope ? 'invalid' : 'required' }])
        }
        const events = Array.isArray(corpo.events) ? corpo.events.filter((e): e is 'opened' | 'resolved' | 'tls_expiring' =>
          e === 'opened' || e === 'resolved' || e === 'tls_expiring') : []
        if (events.length === 0) {
          return erro(400, 'validation_failed', [{ field: 'events', reason: Array.isArray(corpo.events) && corpo.events.length > 0 ? 'invalid' : 'required' }])
        }
        const c = r.canais.find((x) => x.id === params.id)
        if (!c) return erro(404, 'not_found')
        const tags = scope === 'filtered' && Array.isArray(corpo.tags)
          ? [...new Set(corpo.tags.map((t) => String(t).trim().toLowerCase()).filter(Boolean))].sort()
          : []
        const targetIds = scope === 'filtered' && Array.isArray(corpo.target_ids)
          ? [...new Set(corpo.target_ids.map(String))]
          : []
        const heartbeatIds = scope === 'filtered' && Array.isArray(corpo.heartbeat_ids)
          ? [...new Set(corpo.heartbeat_ids.map(String))]
          : []
        if (targetIds.some((id) => !r.alvos.some((a) => a.id === id))) {
          return erro(400, 'validation_failed', [{ field: 'target_ids', reason: 'invalid' }])
        }
        if (heartbeatIds.some((id) => !r.heartbeats.some((h) => h.id === id))) {
          return erro(400, 'validation_failed', [{ field: 'heartbeat_ids', reason: 'invalid' }])
        }
        c.routing = { scope, events, tags, target_ids: targetIds, heartbeat_ids: heartbeatIds }
        return HttpResponse.json(c)
      })),
      rotaR('get', '/channels/:id/deliveries', ({ r, params, request }) => {
        const c = r.canais.find((x) => x.id === params.id)
        if (!c) return erro(404, 'not_found')
        const q = new URL(request.url).searchParams
        const status = q.get('status') ?? ''
        const event = q.get('event') ?? ''
        const todas = (r.entregasPorCanal.get(c.id) ?? []).filter((e) => {
          if (status !== '' && e.status !== status) return false
          if (event !== '' && e.event !== event) return false
          return true
        })
        return paginar(todas, request)
      }),

      rotaR('get', '/status-pages', ({ r }) => HttpResponse.json({ items: r.paginas, email_enabled: st.emailHabilitado })),
      criarRecurso('/status-pages', estrita(CAMPOS_DA_PAGINA, ({ r, corpo }) => {
        if (r.paginas.length > 0) return erro(409, 'status_page_exists')
        const itens = ((corpo.items as { target_id: string; display_name: string; group_name?: string }[]) ?? []).map((it) => ({
          target_id: it.target_id,
          display_name: it.display_name,
          group_name: it.group_name ?? '',
        }))
        const p = {
          id: 'pagina-1',
          slug: String(corpo.slug),
          title: String(corpo.title),
          published: Boolean(corpo.published),
          allow_subscriptions: Boolean(corpo.allow_subscriptions),
          active_subscriber_count: 0,
          email_enabled: st.emailHabilitado,
          items: itens,
          public_url: `http://localhost:5173/p/${String(corpo.slug)}`,
          created_at: agora().toISOString(),
        }
        r.paginas = [p]
        return HttpResponse.json(p, { status: 201 })
      }, { items: CAMPOS_DO_ITEM_DA_PAGINA })),
      rotaR('patch', '/status-pages/:id', estrita(CAMPOS_DA_PAGINA, ({ r, params, corpo }) => {
        const recusa = recusaDeNulos(corpo, OBRIGATORIOS_DA_PAGINA)
        if (recusa) return recusa
        const p = r.paginas.find((x) => x.id === params.id)
        if (!p) return erro(404, 'not_found')
        if (Array.isArray(corpo.items)) {
          corpo = {
            ...corpo,
            items: (corpo.items as { target_id: string; display_name: string; group_name?: string }[]).map((it) => ({
              target_id: it.target_id,
              display_name: it.display_name,
              group_name: it.group_name ?? '',
            })),
          }
        }
        Object.assign(p, corpo)
        p.public_url = `http://localhost:5173/p/${p.slug}`
        return HttpResponse.json(p)
      }, { items: CAMPOS_DO_ITEM_DA_PAGINA })),
    ]
  }

  function criarProjeto(nome: string): ProjetoFalso {
    const novo = novoProjetoFalso(
      { id: `proj-${st.projetos.length + 1}`, name: nome, is_default: false, role: 'owner', created_at: agora().toISOString() },
      novosRecursos(),
    )
    st.projetos.push(novo)
    return novo
  }

  // ProjectHandlers.Create e Rename: o nome como tenancy.ParseProjectName (o
  // invisível aqui é só controle e formato, sem a exceção do ZWJ entre
  // visíveis de rotulo.TemInvisivel).
  function motivoDoNome(cru: unknown) {
    const nome = typeof cru === 'string' ? cru.trim() : ''
    const motivo =
      nome === '' ? 'required' : [...nome].length > MAX_NOME_DO_PROJETO ? 'too_long' : INVISIVEL.test(nome) ? 'invalid' : null
    return { nome, motivo }
  }

  const papelDe = (pf: ProjetoFalso) => Papel.parse(pf.projeto.role)
  const titularDe = (pf: ProjetoFalso) => pf.membros.find((m) => m.is_titular)?.user_id
  // A resposta de projeto: pending_titular é de quem pede (o usuário logado).
  const respostaDoProjeto = (pf: ProjetoFalso) => ({ ...pf.projeto, pending_titular: pf.pendente === USUARIO })
  const respostaDoMembro = (pf: ProjetoFalso, m: MembroGuardado) => ({
    ...m,
    pending_titular: m.user_id === pf.pendente,
  })
  const tetoDeMembros = (pf: ProjetoFalso) => pf.projeto.limits?.members_per_project ?? LIMITE_DE_MEMBROS

  // Um convite novo no projeto, mandado por autor; reconvidar o mesmo e-mail
  // troca o anterior (o link antigo morre) e ocupa a mesma vaga. Devolve o
  // convite e o token.
  function gravarConvite(pf: ProjetoFalso, email: string, role: PapelConhecido, autor = USUARIO) {
    pf.convites = pf.convites.filter((c) => c.email !== email)
    st.seq++
    const convite = {
      id: `conv-${st.seq}`,
      email,
      role,
      created_at: agora().toISOString(),
      expires_at: new Date(agora().getTime() + 7 * 24 * UMA_HORA_S * 1000).toISOString(),
    }
    const token = `token-de-convite-${st.seq}`
    pf.convites.push(convite)
    st.tokensDeConvite.set(token, { projeto: pf, id: convite.id })
    st.autoresDeConvite.set(convite.id, autor)
    return { convite, token }
  }

  // As rotas da equipe de um projeto (PR 4). O projeto fora da lista do
  // usuário é 404, como noProjeto; depois, o papel dele decide, como
  // tenancy.Role.Can.
  function rotasDaEquipe(): HttpHandler[] {
    type TratadorDaEquipe = (a: Contexto & { pf: ProjetoFalso; papel: Papel }) => Response | Promise<Response>
    const rotaP = (metodo: 'get' | 'post' | 'patch' | 'delete', caminho: string, fn: TratadorDaEquipe) =>
      rota(metodo, `/projects/:projectId${caminho}`, (a) => {
        const pf = st.projetos.find((p) => p.projeto.id === a.params.projectId)
        if (!pf) return erro(404, 'not_found')
        return fn({ ...a, pf, papel: papelDe(pf) })
      })
    const exige = (p: Permissao, fn: TratadorDaEquipe): TratadorDaEquipe => (a) =>
      pode(a.papel, p) ? fn(a) : erro(403, 'forbidden')

    return [
      // MemberHandlers.List: o titular primeiro, depois por data de entrada.
      rotaP('get', '/members', estrita([], ({ pf }) =>
        HttpResponse.json({
          items: pf.membros
            .toSorted((a, b) => Number(b.is_titular) - Number(a.is_titular) || a.joined_at.localeCompare(b.joined_at))
            .map((m) => respostaDoMembro(pf, m)),
        }),
      )),
      // ChangeRole: papel fora dos quatro é 400 antes de tudo; alvo que não é
      // membro, 404; quem não é owner, 403; o titular não deixa de ser owner.
      // Rebaixar o pendente apaga a proposta (ClearTitularTransferTo).
      rotaP('patch', '/members/:userId', estrita(CAMPOS_DO_PAPEL, ({ pf, papel, params, corpo }) => {
        if (!UUID.test(params.userId ?? '')) return erro(404, 'not_found')
        if (!ehPapelConhecido(corpo.role)) {
          return erro(400, 'validation_failed', [{ field: 'role', reason: 'invalid' }])
        }
        const alvo = pf.membros.find((m) => m.user_id === params.userId)
        if (!alvo) return erro(404, 'not_found')
        if (!pode(papel, 'manage_members')) return erro(403, 'forbidden')
        if (alvo.is_titular && corpo.role !== 'owner') return erro(409, 'titular_protected')
        alvo.role = corpo.role
        // apagarConvitesQueNaoPoderiaMandar: o link de um papel que quem
        // convidou já não pode dar não fica vivo.
        const novo = corpo.role
        pf.convites = pf.convites.filter(
          (c) => st.autoresDeConvite.get(c.id) !== alvo.user_id || podeConvidarComo(novo, c.role),
        )
        if (alvo.user_id === USUARIO) pf.projeto.role = corpo.role
        if (corpo.role !== 'owner' && pf.pendente === alvo.user_id) pf.pendente = null
        return HttpResponse.json(respostaDoMembro(pf, alvo))
      })),
      // RemoveMember: sair (o próprio id) vale para todo papel; remover outro
      // é de owner; o titular não sai nem é removido. Remover o pendente apaga
      // a proposta; quem sai perde o projeto da lista.
      rotaP('delete', '/members/:userId', estrita([], ({ pf, papel, params }) => {
        if (!UUID.test(params.userId ?? '')) return erro(404, 'not_found')
        const alvo = pf.membros.find((m) => m.user_id === params.userId)
        if (!alvo) return erro(404, 'not_found')
        if (alvo.user_id !== USUARIO && !pode(papel, 'manage_members')) return erro(403, 'forbidden')
        if (alvo.is_titular) return erro(409, 'titular_protected')
        pf.membros = pf.membros.filter((m) => m !== alvo)
        // DeletePendingInvitationsBy: o link não sobrevive a quem o assinou.
        pf.convites = pf.convites.filter((c) => st.autoresDeConvite.get(c.id) !== alvo.user_id)
        if (pf.pendente === alvo.user_id) pf.pendente = null
        if (alvo.user_id === USUARIO) st.projetos = st.projetos.filter((p) => p !== pf)
        return new HttpResponse(null, { status: 204 })
      })),
      // ProjectHandlers.Rename: o nome é validado antes do papel (400 antes
      // de 403); de owner; a resposta é o item de GET /projects.
      rotaP('patch', '', estrita(['name'], ({ pf, papel, corpo }) => {
        const { nome, motivo } = motivoDoNome(corpo.name)
        if (motivo) return erro(400, 'validation_failed', [{ field: 'name', reason: motivo }])
        if (!pode(papel, 'manage_project')) return erro(403, 'forbidden')
        pf.projeto.name = nome
        return HttpResponse.json(respostaDoProjeto(pf))
      })),
      rotaP('delete', '', estrita(['name'], ({ pf, papel, corpo }) => {
        if (papel !== 'owner') return erro(403, 'forbidden')
        if (typeof corpo.name !== 'string' || corpo.name.trim() !== pf.projeto.name) {
          return erro(400, 'validation_failed', [{ field: 'name', reason: 'mismatch' }])
        }
        st.projetos = st.projetos.filter((p) => p !== pf)
        for (const [token, convite] of st.tokensDeConvite) {
          if (convite.projeto === pf) st.tokensDeConvite.delete(token)
        }
        return new HttpResponse(null, { status: 204 })
      })),

      // ListPending: de manager para cima.
      rotaP('get', '/invitations', estrita([], exige('invite_basic', ({ pf }) => HttpResponse.json({ items: pf.convites })))),
      // InvitationHandlers.Create, atrás de criacao: e-mail, papel, a
      // autorização pelo papel do convite, já membro e, por último, o teto
      // (membros além do titular mais convites pendentes, sem o do mesmo
      // e-mail, que é trocado).
      rotaP('post', '/invitations', exigeEmailConfirmado(estrita(CAMPOS_DO_CONVITE, ({ pf, papel, corpo }) => {
        const email = typeof corpo.email === 'string' ? corpo.email.trim().toLowerCase() : ''
        if (!EMAIL_VALIDO.test(email)) return erro(400, 'validation_failed', [{ field: 'email', reason: 'invalid' }])
        if (!ehPapelConhecido(corpo.role)) {
          return erro(400, 'validation_failed', [{ field: 'role', reason: 'invalid' }])
        }
        const role = corpo.role
        if (!podeConvidarComo(papel, role)) return erro(403, 'forbidden')
        if (pf.membros.some((m) => m.email === email)) return erro(409, 'already_member')
        const outrosConvites = pf.convites.filter((c) => c.email !== email).length
        if (pf.membros.length - 1 + outrosConvites >= tetoDeMembros(pf)) return erro(409, 'member_limit_reached')
        return HttpResponse.json(gravarConvite(pf, email, role).convite, { status: 201 })
      }))),
      // Revoke: quem não convida nada recebe 403 antes de saber se o convite
      // existe; o papel do convite passa pela mesma regra de convidar.
      rotaP('delete', '/invitations/:invitationId', estrita([], exige('invite_basic', ({ pf, papel, params }) => {
        const c = pf.convites.find((x) => x.id === params.invitationId)
        if (!c) return erro(404, 'not_found')
        if (!podeConvidarComo(papel, c.role)) return erro(403, 'forbidden')
        pf.convites = pf.convites.filter((x) => x !== c)
        return new HttpResponse(null, { status: 204 })
      }))),

      // ProposeTransfer: user_id que não é uuid é 400; só o titular propõe
      // (403); o alvo tem de ser outro owner, e o padrão não se transfere
      // (409). 202 sem corpo.
      rotaP('post', '/titular-transfer', estrita(CAMPOS_DA_TRANSFERENCIA, ({ pf, corpo }) => {
        if (typeof corpo.user_id !== 'string' || !UUID.test(corpo.user_id)) {
          return erro(400, 'validation_failed', [{ field: 'user_id', reason: 'invalid' }])
        }
        if (titularDe(pf) !== USUARIO) return erro(403, 'forbidden')
        const alvo = pf.membros.find((m) => m.user_id === corpo.user_id)
        if (pf.projeto.is_default || !alvo || alvo.is_titular || alvo.role !== 'owner') {
          return erro(409, 'titular_transfer_target')
        }
        pf.pendente = alvo.user_id
        return new HttpResponse(null, { status: 202 })
      })),
      // AcceptTransfer, atrás de criacao: só o pendente, ainda owner. Quem
      // recebe ganha o projeto na própria cota.
      rotaP('post', '/titular-transfer/accept', exigeEmailConfirmado(estrita([], ({ pf, papel }) => {
        if (pf.pendente !== USUARIO || !pode(papel, 'manage_members')) return erro(403, 'forbidden')
        const titularidades = st.projetos.filter((p) => titularDe(p) === USUARIO).length
        if (titularidades >= st.limiteDeProjetos) return erro(409, 'project_limit_reached')
        for (const m of pf.membros) m.is_titular = m.user_id === USUARIO
        pf.pendente = null
        return HttpResponse.json(respostaDoProjeto(pf))
      }))),
      // CancelTransfer: o titular cancela (sem proposta, passa) e o pendente
      // recusa; outro membro recebe 403.
      rotaP('delete', '/titular-transfer', estrita([], ({ pf }) => {
        if (titularDe(pf) !== USUARIO && pf.pendente !== USUARIO) return erro(403, 'forbidden')
        pf.pendente = null
        return new HttpResponse(null, { status: 204 })
      })),

      rotaP('get', '/api-keys', estrita([], exige('manage_members', ({ pf }) =>
        HttpResponse.json({ items: pf.recursos.chavesAPI }),
      ))),
      rotaP('post', '/api-keys', exigeEmailConfirmado(estrita(CAMPOS_DA_CHAVE_API, exige('manage_members', ({ pf, corpo }) => {
        const nome = typeof corpo.name === 'string' ? corpo.name.trim() : ''
        if (!nome) return erro(400, 'validation_failed', [{ field: 'name', reason: 'required' }])
        if (nome.length > 100) return erro(400, 'validation_failed', [{ field: 'name', reason: 'too_long' }])
        if (corpo.scope !== 'read' && corpo.scope !== 'write') {
          return erro(400, 'validation_failed', [{ field: 'scope', reason: 'invalid' }])
        }
        if (pf.recursos.chavesAPI.length >= LIMITE_DE_CHAVES_API) return erro(409, 'api_key_limit_reached')
        const id = `key-${++proxChaveAPI}`
        const sufixo = id.replace(/[^a-zA-Z0-9_-]/g, '').padEnd(4, '0').slice(0, 4)
        const token = `stillon_pk_${sufixo}_${'A'.repeat(38)}`
        const criada: Entrada<typeof ChaveAPI> = {
          id,
          project_id: pf.projeto.id,
          name: nome,
          prefix: token.slice(0, 15),
          scope: corpo.scope,
          last_used_at: null,
          created_at: agora().toISOString(),
        }
        pf.recursos.chavesAPI.push(criada)
        return HttpResponse.json({ ...criada, token }, { status: 201 })
      })))),
      rotaP('delete', '/api-keys/:id', estrita([], exige('manage_members', ({ pf, params }) => {
        const idx = pf.recursos.chavesAPI.findIndex((k) => k.id === params.id)
        if (idx === -1) return erro(404, 'not_found')
        pf.recursos.chavesAPI.splice(idx, 1)
        return new HttpResponse(null, { status: 204 })
      }))),
      rotaP('get', '/audit-logs', estrita([], exige('view_audit', ({ pf, request }) => {
        const q = new URL(request.url).searchParams
        const action = q.get('action')?.trim() ?? ''
        const entity = q.get('entity')?.trim() ?? ''
        const filtrados = pf.recursos.auditoria.filter((it) => {
          if (action && it.action !== action) return false
          if (entity && it.entity !== entity) return false
          return true
        })
        return paginar(filtrados, request)
      }))),
    ]
  }

  function projetoDaLista(projetoId: string) {
    const p = st.projetos.find((x) => x.projeto.id === projetoId)
    if (!p) throw new Error(`projeto ${projetoId} não existe na falsa`)
    return p
  }

  const handlers: HttpHandler[] = [
    rota(
      'post',
      '/auth/login',
      estrita(['email', 'password'], ({ corpo }) => {
        // Conta bloqueada: o mesmo 401 genérico, sem olhar a senha (o cookie
        // de dispositivo, que a dispensaria, não está nesta falsa).
        if (st.contaBloqueada) return erro(401, 'invalid_credentials')
        if (corpo.email !== EMAIL || corpo.password !== SENHA) return erro(401, 'invalid_credentials')
        if (st.totpLigado) {
          st.desafioValido = true
          return HttpResponse.json({ totp_required: true, challenge: 'desafio-1' })
        }
        return abrirSessao()
      }),
      false,
    ),
    rota(
      'post',
      '/auth/totp/verify',
      estrita(['challenge', 'code'], ({ corpo }) => {
        if (corpo.challenge !== 'desafio-1') return erro(401, 'unauthorized')
        // Task 11 do Plano 5: a senha mudou depois do desafio → a senha
        // verificada é velha, e o verify responde invalid_credentials.
        if (!st.desafioValido) return erro(401, 'invalid_credentials')
        if (st.contaBloqueada) return erro(401, 'invalid_credentials')
        if (!provaDoFator(String(corpo.code ?? ''))) return erro(401, 'invalid_credentials')
        return abrirSessao()
      }),
      false,
    ),
    rota(
      'post',
      '/auth/refresh',
      async () => {
        const apresentado = st.pote
        await delay(st.atrasoRefresh)
        if (!apresentado || st.familiaRevogada) return erro(401, 'invalid_session')
        if (st.consumidos.has(apresentado)) {
          st.familiaRevogada = true
          st.pote = null
          return erro(401, 'invalid_session')
        }
        st.consumidos.add(apresentado)
        st.pote = novoCookie()
        return HttpResponse.json({ access_token: novoAcesso(), expires_in: 900 })
      },
      false,
    ),
    rota(
      'post',
      '/auth/logout',
      () => {
        st.familiaRevogada = true
        st.pote = null
        return new HttpResponse(null, { status: 204 })
      },
      false,
    ),
    rota('get', '/me/discord', () => HttpResponse.json(st.discord)),
    rota('post', '/me/discord/authorize', async () => {
      if (!st.emailConfirmado) return erro(403, 'email_not_verified')
      if (st.discord.state !== 'unlinked') return erro(409, 'discord_already_linked')
      await st.esperaDiscordStart
      return HttpResponse.json({ authorization_url: st.discordAuthorizationURL, expires_at: '2026-11-28T13:00:00Z' })
    }),
    rota('post', '/me/discord/check', () => {
      st.discord = { ...st.discord, state: 'role_pending' }
      return HttpResponse.json(st.discord, { status: 202 })
    }),
    rota('delete', '/me/discord', () => {
      st.discord = { ...st.discord, state: 'removal_pending' }
      return HttpResponse.json(st.discord, { status: 202 })
    }),
    rota('get', '/me', () =>
      HttpResponse.json({
        id: USUARIO,
        email: EMAIL,
        totp_enabled: st.totpLigado,
        email_verified: st.emailConfirmado,
        created_at: '2026-09-01T10:00:00Z',
      }),
    ),
    rota('get', '/me/deletion-preview', () => HttpResponse.json(previaDaConta())),
    rota('get', '/me/export', () => new HttpResponse(JSON.stringify({ format_version: 1, account: { email: EMAIL } }), {
      headers: { 'Content-Type': 'application/json', 'Content-Disposition': 'attachment; filename="stillon-export-2026-09-24.json"' },
    })),
    rota('delete', '/me', estrita(['password', 'totp_code'], ({ request, corpo }) => {
      // HasLink lê a existência do vínculo em qualquer estado. Quando a
      // função está desligada, o status público não revela a linha oculta.
      const temVinculoDiscord = st.vinculoDiscordAtivo || !['unlinked', 'unavailable'].includes(st.discord.state)
      if (temVinculoDiscord) return erro(409, 'discord_link_active')
      if (st.operador) return erro(409, 'operator_account')
      if (previaDaConta().blocking_projects.length) return erro(409, 'account_deletion_blocked')
      if (corpo.password !== SENHA || (st.totpLigado && !provaDoFator(String(corpo.totp_code ?? '')))) {
        return provaErrada(request, 401, 'invalid_credentials')
      }
      st.cadastro.contas.delete(EMAIL)
      st.projetos = []
      st.acessos.clear()
      st.pote = null
      st.familiaRevogada = true
      return new HttpResponse(null, { status: 204 })
    })),

    // O cadastro público (contrato HTTP do PR 3). Desligado, signup e forgot
    // são 404; a config diz isso ao painel com a site key vazia.
    rota(
      'get',
      '/auth/signup-config',
      () =>
        HttpResponse.json({
          enabled: st.cadastro.habilitado,
          turnstile_site_key: st.cadastro.habilitado ? SITE_KEY_DO_TURNSTILE : '',
          terms_version: versaoDosTermos.versao,
        }),
      false,
    ),
    // E-mail com conta recebe o "você já tem conta" (fora desta falsa); sem
    // conta, a conta nasce não confirmada e ganha o token de confirmação.
    rota(
      'post',
      '/auth/signup',
      comCadastroHabilitado(estrita(['email', 'password', 'turnstile_token', 'accepted_terms_version'], ({ corpo }) => {
        const recusa = recusaDoFormulario(corpo, 'password', true)
        if (recusa) return recusa
        const email = String(corpo.email)
        if (!st.cadastro.contas.has(email)) {
          st.cadastro.contas.add(email)
          st.cadastro.senhasDosTokens.set(novoTokenDeConta('confirm_email'), String(corpo.password))
        }
        return aceito()
      })),
      false,
    ),
    rota(
      'post',
      '/auth/email/confirm',
      // O token primeiro (400); a senha errada (401) não gasta o token.
      estrita(['token', 'password'], ({ corpo }) => {
        const token = String(corpo.token ?? '')
        if (st.cadastro.tokens.get(token) !== 'confirm_email') return erro(400, 'token_invalid')
        if (corpo.password !== (st.cadastro.senhasDosTokens.get(token) ?? SENHA)) {
          return erro(401, 'invalid_credentials')
        }
        consumirToken(token, 'confirm_email')
        st.cadastro.senhasDosTokens.delete(token)
        st.emailConfirmado = true
        return new HttpResponse(null, { status: 204 })
      }),
      false,
    ),
    // Com sessão: reenvia a confirmação ao e-mail da conta logada.
    rota('post', '/auth/email/resend', () => {
      if (!st.emailConfirmado) novoTokenDeConta('confirm_email')
      return aceito()
    }),
    // Sem conta: 202 e nenhum token.
    rota(
      'post',
      '/auth/password/forgot',
      comCadastroHabilitado(estrita(['email', 'turnstile_token'], ({ corpo }) => {
        const recusa = recusaDoFormulario(corpo)
        if (recusa) return recusa
        if (st.cadastro.contas.has(String(corpo.email))) novoTokenDeConta('reset_password')
        return aceito()
      })),
      false,
    ),
    // A política da senha antes do token, como o servidor. O reset também
    // confirma o e-mail (quem lê a caixa é o dono).
    rota(
      'post',
      '/auth/password/reset',
      estrita(['token', 'new_password'], ({ corpo }) => {
        const motivo = motivoDaSenha(corpo.new_password)
        if (motivo) return erro(400, 'validation_failed', [{ field: 'new_password', reason: motivo }])
        if (!consumirToken(corpo.token, 'reset_password')) return erro(400, 'token_invalid')
        st.emailConfirmado = true
        return new HttpResponse(null, { status: 204 })
      }),
      false,
    ),

    ...rotasDaEquipe(),
    ...rotasDosRecursos('', () => st.projetos.find((p) => p.projeto.id === PROJETO_PADRAO)),
    ...rotasDosRecursos('/projects/:projectId', (params) => st.projetos.find((p) => p.projeto.id === params.projectId)),

    // tenancy.Service.List: o padrão primeiro, depois por id.
    rota('get', '/projects', () =>
      HttpResponse.json({
        items: st.projetos
          .map(respostaDoProjeto)
          .toSorted((a, b) => Number(b.is_default) - Number(a.is_default) || a.id.localeCompare(b.id)),
      }),
    ),
    // ProjectHandlers.Create: o nome como tenancy.ParseProjectName (o
    // invisível aqui é só controle e formato, sem a exceção do ZWJ entre
    // visíveis de rotulo.TemInvisivel) e o teto contado pelo titular.
    rota('post', '/projects', exigeEmailConfirmado(estrita(['name'], ({ corpo }) => {
      const { nome, motivo } = motivoDoNome(corpo.name)
      if (motivo) return erro(400, 'validation_failed', [{ field: 'name', reason: motivo }])
      if (st.projetos.filter((p) => titularDe(p) === USUARIO).length >= st.limiteDeProjetos) {
        return erro(409, 'project_limit_reached')
      }
      return HttpResponse.json(respostaDoProjeto(criarProjeto(nome)), { status: 201 })
    }))),
    // InvitationHandlers.Accept: da conta, sem a trava de e-mail. Token que
    // não existe (ou revogado, trocado, já aceito) é 400; o link de outro
    // e-mail, 403. Quem aceita entra com o papel do convite; quem já é
    // membro recebe 200 e fica como estava.
    rota('post', '/invitations/accept', estrita(['token'], ({ corpo }) => {
      const achado = st.tokensDeConvite.get(String(corpo.token ?? ''))
      const pf = achado?.projeto
      const c = pf?.convites.find((x) => x.id === achado?.id)
      if (!pf || !c) return erro(400, 'token_invalid')
      if (c.email !== EMAIL) return erro(403, 'invitation_other_account')
      st.tokensDeConvite.delete(String(corpo.token))
      pf.convites = pf.convites.filter((x) => x !== c)
      // ON CONFLICT DO NOTHING: quem já é membro gasta o convite e fica
      // com o papel que tinha.
      if (pf.membros.some((m) => m.user_id === USUARIO)) return HttpResponse.json(respostaDoProjeto(pf))
      pf.membros.push({ user_id: USUARIO, email: EMAIL, role: c.role, is_titular: false, joined_at: agora().toISOString() })
      pf.projeto.role = c.role
      st.projetosAlheios = st.projetosAlheios.filter((p) => p !== pf)
      st.projetos.push(pf)
      return HttpResponse.json(respostaDoProjeto(pf))
    })),

    rota('get', '/sessions', () => HttpResponse.json({ items: st.sessoes })),
    rota('delete', '/sessions/:id', ({ params }) => {
      const s = st.sessoes.find((x) => x.id === params.id)
      if (!s) return erro(404, 'not_found')
      st.sessoes = st.sessoes.filter((x) => x.id !== params.id)
      // A própria família: o 204 já apaga o cookie (D15 do Plano 5).
      if (s.current) {
        st.familiaRevogada = true
        st.pote = null
      }
      return new HttpResponse(null, { status: 204 })
    }),
    // account.ChangePassword: a política da senha nova vem ANTES da senha
    // atual (e do código, que então não é gasto).
    // A prova errada conta na família (a política não: a reserva volta).
    rota('post', '/auth/password', estrita(['current_password', 'new_password', 'totp_code'], ({ request, corpo }) => {
      const n = [...String(corpo.new_password)].length
      if (n < 15) return erro(400, 'validation_failed', [{ field: 'new_password', reason: 'too_short' }])
      if (corpo.current_password !== SENHA) return provaErrada(request, 401, 'invalid_credentials')
      if (st.totpLigado) {
        const codigo = String(corpo.totp_code ?? '')
        if (!provaDoFator(codigo)) return provaErrada(request, 401, 'invalid_credentials')
        if (codigo === RECUPERACAO_OK && st.trocaFalhaDepoisDoCodigo) return erro(401, 'unauthorized')
      }
      provaCerta(request)
      st.contaBloqueada = false
      st.sessoes = st.sessoes.filter((s) => s.current)
      // Task 11 do Plano 5: trocar a senha apaga o cadastro de 2FA pendente
      // e invalida os desafios de login em aberto; D6 do Plano 9, a troca de
      // autenticador pendente também (SwapUserHash).
      st.totpPendente = false
      st.troca = null
      st.desafioValido = false
      return new HttpResponse(null, { status: 204 })
    })),
    rota('post', '/auth/totp/enroll', exigeEmailConfirmado(estrita(['password'], ({ request, corpo }) => {
      if (corpo.password !== SENHA) return provaErrada(request, 401, 'invalid_credentials')
      // Com o 2FA ligado, a senha certa NÃO zera a família (C1 da revisão do
      // Plano 10): 403, e a reserva volta. Só o cadastro feito zera.
      if (st.totpLigado) return erro(403, 'forbidden')
      provaCerta(request)
      st.totpPendente = true
      return HttpResponse.json({ otpauth_uri: 'otpauth://totp/StillOn:dono%40exemplo.com?secret=JBSWY3DPEHPK3PXP&issuer=StillOn' })
    }))),
    // TOTP.Confirm com o 2FA já ligado é 403 forbidden ANTES de olhar o
    // código (C1 da revisão do Plano 10): o mesmo 403 para o certo e o
    // errado, sem contar nem zerar a família. Com o cadastro pendente, o
    // código errado é prova errada, 400 validation_failed, e conta (A3 do
    // Plano 10, que fechou o S5). Sem cadastro não há código a errar: 400
    // sem contar.
    rota('post', '/auth/totp/confirm', estrita(['code'], ({ request, corpo }) => {
      if (st.totpLigado) return erro(403, 'forbidden')
      if (!st.totpPendente) return erro(400, 'validation_failed')
      if (corpo.code !== TOTP_OK) return provaErrada(request, 400, 'validation_failed')
      provaCerta(request)
      st.totpLigado = true
      st.totpPendente = false
      // Ligar o 2FA encerra as outras sessões, como no servidor.
      st.sessoes = st.sessoes.filter((s) => s.current)
      return HttpResponse.json({ recovery_codes: ['AAAABBBBCCCCDDDD', 'EEEEFFFFGGGGHHHH'] })
    })),
    rota('post', '/auth/totp/disable', estrita(PROVAS_DO_2FA, ({ request, corpo }) => {
      // D24 do Plano 5: senha ou código errado é invalid_credentials;
      // unauthorized fica só para o token recusado (e para a 5ª prova errada
      // da família). Com o 2FA desligado, o Disable devolve
      // ErrTOTPNotEnrolled, que é o mesmo 401 e também conta.
      if (corpo.password !== SENHA || !st.totpLigado) return provaErrada(request, 401, 'invalid_credentials')
      if (!provaDoFator(String(corpo.code || corpo.recovery_code || ''))) {
        return provaErrada(request, 401, 'invalid_credentials')
      }
      provaCerta(request)
      st.totpLigado = false
      // O disable apaga a troca pendente (spec do Plano 9 §3.2).
      st.troca = null
      return new HttpResponse(null, { status: 204 })
    })),
    // Spec do Plano 9 §3.2: as provas do disable (senha e código do app ou
    // de recuperação). 2FA desligado é 403; prova errada é
    // invalid_credentials (D24 do Plano 5). O código de recuperação fica
    // gasto mesmo que a troca não seja confirmada.
    // TOTPRotate: a senha (senhaConfere) antes de tudo; depois, 2FA
    // desligado é 403, e só então a prova do fator.
    rota('post', '/auth/totp/rotate', estrita(PROVAS_DO_2FA, ({ request, corpo }) => {
      if (corpo.password !== SENHA) return provaErrada(request, 401, 'invalid_credentials')
      // 403 sem contar e sem zerar: a reserva volta (Release).
      if (!st.totpLigado) return erro(403, 'forbidden')
      if (!provaDoFator(String(corpo.code || corpo.recovery_code || ''))) {
        return provaErrada(request, 401, 'invalid_credentials')
      }
      provaCerta(request)
      st.contaBloqueada = false
      // Outro rotate substitui o pendente, e o rotation muda com ele. O
      // pendente é da família do token (totp_pending_family_id).
      st.troca = { rotation: rotacao(++st.rotacoes), familia: familiaDe(request) }
      return HttpResponse.json({
        otpauth_uri: `otpauth://totp/StillOn:dono%40exemplo.com?secret=${SEGREDO_NOVO}&issuer=StillOn`,
        rotation: st.troca.rotation,
      })
    })),
    // Sem troca pendente, ou com o rotation de um pendente que outro rotate
    // já substituiu (A7 do Plano 10), é 403, sem contar falha; código errado
    // é 401 e o pendente fica. O sucesso encerra as OUTRAS sessões e entrega
    // 10 códigos novos.
    rota('post', '/auth/totp/rotate/confirm', estrita(['code', 'rotation'], ({ request, corpo }) => {
      // O pendente de outra família é, para esta, "nenhuma troca". Um
      // pendente posto à mão pelo teste (sem família) vale para qualquer uma.
      const deOutra = st.troca?.familia !== undefined && st.troca.familia !== familiaDe(request)
      if (!st.troca || deOutra || corpo.rotation !== st.troca.rotation) return erro(403, 'forbidden')
      if (corpo.code !== TOTP_NOVO) return provaErrada(request, 401, 'invalid_credentials')
      provaCerta(request)
      st.contaBloqueada = false
      st.troca = null
      st.sessoes = st.sessoes.filter((s) => s.current)
      return HttpResponse.json({ recovery_codes: CODIGOS_NOVOS })
    })),
  ]

  return {
    handlers,
    estado: st,
    // Um projeto novo, vazio, de que o usuário é dono.
    criarProjeto,
    chamadas: (rotaChave: string) => st.chamadas.get(rotaChave) ?? 0,
    // O papel do usuário num projeto da lista (projectResponse.role), que as
    // rotas da equipe e as de recurso conferem. Quem deixa de ser owner deixa
    // de ser titular: a falsa põe outro no lugar.
    definirPapel(projetoId: string, papel: PapelConhecido) {
      const p = projetoDaLista(projetoId)
      p.projeto.role = papel
      const eu = p.membros.find((m) => m.user_id === USUARIO)!
      eu.role = papel
      if (papel !== 'owner' && eu.is_titular) {
        eu.is_titular = false
        p.membros.unshift({
          user_id: TITULAR_ALHEIO,
          email: 'titular@exemplo.com',
          role: 'owner',
          is_titular: true,
          joined_at: p.projeto.created_at,
        })
      }
    },
    // Um projeto de outro titular, de que o usuário ainda não é membro: o
    // destino de um convite que ele aceita.
    criarProjetoAlheio(nome: string): ProjetoFalso {
      const novo = novoProjetoFalso(
        { id: `alheio-${st.projetosAlheios.length + 1}`, name: nome, is_default: false, role: 'owner', created_at: agora().toISOString() },
        novosRecursos(),
      )
      novo.membros = [
        { user_id: TITULAR_ALHEIO, email: 'titular@exemplo.com', role: 'owner', is_titular: true, joined_at: novo.projeto.created_at },
      ]
      st.projetosAlheios.push(novo)
      return novo
    },
    // Um membro a mais no projeto (sem passar por convite).
    adicionarMembro(projetoId: string, m: { user_id: string; email: string; role: PapelConhecido }) {
      const p = projetoDaLista(projetoId)
      p.membros.push({ ...m, is_titular: false, joined_at: agora().toISOString() })
    },
    // Um convite pendente, mandado por `por` (o usuário logado, se ausente);
    // devolve o token que o e-mail levaria. Serve também aos projetos alheios.
    adicionarConvite(projetoId: string, c: { email: string; role: PapelConhecido; por?: string }): string {
      const p = [...st.projetos, ...st.projetosAlheios].find((x) => x.projeto.id === projetoId)
      if (!p) throw new Error(`projeto ${projetoId} não existe na falsa`)
      return gravarConvite(p, c.email, c.role, c.por).token
    },
    // A titularidade proposta a userId, como o POST do titular.
    proporTransferenciaA(projetoId: string, userId: string) {
      projetoDaLista(projetoId).pendente = userId
    },
    corpos: (rotaChave: string) => st.corpos.get(rotaChave) ?? [],
    // O navegador tem um refresh válido no pote: o boot entra sozinho.
    logado() {
      st.pote = novoCookie()
      st.familiaRevogada = false
    },
    // Os access tokens venceram (15 min); o refresh continua valendo.
    expirarAcessos() {
      st.acessos.clear()
    },
  }
}
