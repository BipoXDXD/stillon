import { z } from 'zod'
import type { AlteracaoAlvo, EntradaAlvo, EntradaRegra } from '@/lib/api/cliente'
import { CONTROLE_NA_REGRA, LIMITE_DA_REGRA } from '@/lib/api/mensagens'
import { RegraDeConteudo, type Alvo, type Projeto } from '@/lib/api/schemas'
import { MENSAGEM_INVISIVEL, temInvisivel } from '@/lib/rotulo'
import { erroNasTags, separarTags } from '@/lib/tags'

// O formulário de alvo espelha internal/targets/validate.go. O servidor é a
// fonte da verdade: o espelho só antecipa o erro, e o 400 com fields cai no
// campo certo do mesmo jeito (um nome que resolve para IP interno, por
// exemplo, só o servidor recusa — e só no momento da conexão).

const PROIBIDOS = new Set([
  'host',
  'content-length',
  'transfer-encoding',
  'connection',
  'keep-alive',
  'upgrade',
  'te',
  'trailer',
  'expect',
  'proxy-authorization',
  'proxy-connection',
])

const NOME_DE_HEADER = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/

const bytes = (s: string) => new TextEncoder().encode(s).length

const INTERNO = 'Endereços internos (localhost, redes privadas) não podem ser monitorados.'
const INTERNO_DNS =
  'Domínios internos (.local, .internal, .localhost, .home.arpa), rótulo único e IPs literais não podem ser monitorados em DNS.'

function erroDeIPOuHostInterno(host: string): string | null {
  if (host === 'localhost' || host.endsWith('.localhost')) return INTERNO
  // Nome sem ponto (db, intranet) é da rede interna; o servidor também o
  // recusa (safedial.IsSingleLabel).
  if (!host.startsWith('[') && !host.replace(/\.+$/, '').includes('.')) return INTERNO
  const v4 = host.match(/^(\d+)\.(\d+)\.(\d+)\.(\d+)$/)
  if (v4) {
    const [a, b] = [Number(v4[1]), Number(v4[2])]
    const interno =
      a === 0 ||
      a === 10 ||
      a === 127 ||
      a >= 224 ||
      (a === 169 && b === 254) ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      (a === 100 && b >= 64 && b <= 127)
    if (interno) return INTERNO
  }
  if (host.startsWith('[')) {
    const h = host.slice(1, -1)
    // Hextetos inteiros: fc00::/7 e fe80::/10. "fc::1" é 00fc::1, público
    // para o safedial, e não pode ser recusado aqui.
    if (h === '::1' || h === '::' || /^f[cd][0-9a-f]{2}:/.test(h) || /^fe[89ab][0-9a-f]:/.test(h)) {
      return INTERNO
    }
  }
  return null
}

// Um SUBCONJUNTO da lista do safedial, só para responder cedo aos casos
// óbvios. Nunca pode ser mais restritivo que o servidor: recusar aqui o que o
// servidor aceita seria um bug sem saída para o usuário.
function urlPermitida(raw: string): string | null {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return 'Use uma URL http:// ou https:// completa.'
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return 'Só http:// e https://.'
  const host = u.hostname.replace(/\.$/, '').toLowerCase()
  if (host === '') return 'Use uma URL http:// ou https:// completa.'
  return erroDeIPOuHostInterno(host)
}

function tcpUrlPermitida(raw: string): string | null {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return 'Use o formato tcp://host:porta (ex.: tcp://db.exemplo.com:5432).'
  }
  if (
    u.protocol !== 'tcp:' ||
    u.username !== '' ||
    u.password !== '' ||
    (u.pathname !== '' && u.pathname !== '/') ||
    u.search !== '' ||
    u.hash !== ''
  ) {
    return 'Use o formato tcp://host:porta (ex.: tcp://db.exemplo.com:5432).'
  }
  if (!/^\d+$/.test(u.port)) return 'Informe uma porta TCP entre 1 e 65535.'
  const porta = Number(u.port)
  if (porta < 1 || porta > 65535) return 'Informe uma porta TCP entre 1 e 65535.'
  const host = u.hostname.replace(/\.$/, '').toLowerCase()
  if (host === '') return 'Use o formato tcp://host:porta (ex.: tcp://db.exemplo.com:5432).'
  return erroDeIPOuHostInterno(host)
}

function dnsUrlPermitida(raw: string): string | null {
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return 'Use o formato dns://dominio (ex.: dns://exemplo.com).'
  }
  if (
    u.protocol !== 'dns:' ||
    u.username !== '' ||
    u.password !== '' ||
    u.port !== '' ||
    (u.pathname !== '' && u.pathname !== '/') ||
    u.search !== '' ||
    u.hash !== ''
  ) {
    return 'Use o formato dns://dominio (ex.: dns://exemplo.com).'
  }
  const host = u.hostname.replace(/\.+$/, '').toLowerCase()
  if (host === '') return 'Use o formato dns://dominio (ex.: dns://exemplo.com).'
  if (host.startsWith('[') || /^\d+(?:\.\d+){3}$/.test(host)) return INTERNO_DNS
  const ultimoRotulo = host.slice(host.lastIndexOf('.') + 1)
  if (/^(?:\d+|0x[0-9a-f]+)$/i.test(ultimoRotulo)) return INTERNO_DNS
  if (!host.includes('.')) return INTERNO_DNS
  if (
    host === 'localhost' ||
    host.endsWith('.localhost') ||
    host.endsWith('.local') ||
    host.endsWith('.internal') ||
    host === 'home.arpa' ||
    host.endsWith('.home.arpa')
  ) {
    return INTERNO_DNS
  }
  return null
}

// A regra de conteúdo espelha internal/targets/contentrule.go. O limite é em
// caracteres como o servidor os conta (runas, o char_length do banco): um
// emoji vale 1, e não os 2 do .length em UTF-16. Os casos que
// os dois lados julgam igual ficam em
// internal/targets/testdata/regra-de-conteudo.json (regra-contrato.test.ts).
// Os modos vêm do schema da resposta; "desligada" é só do formulário (a
// ausência de regra, que vai como null).
const modoDaRegra = z.enum(['desligada', ...RegraDeConteudo.shape.mode.options])
const MAX_DA_REGRA = 256
// unicode.IsControl do Go é a categoria Cc.
const CONTROLE = /\p{Cc}/u
// RFC 6901: depois de ~, só 0 ou 1.
const ESCAPE_INVALIDO = /~(?![01])/

export const REGRA_COM_HEAD = 'Com HEAD a resposta não tem corpo. Escolha GET ou POST para verificar o conteúdo.'
// Headers do dono que estragam o corpo conferido, com o texto que cada um
// mostra no seletor da regra. O nome fica em minúsculas, porque a comparação
// é com os nomes já baixados; o tipo recusa outra caixa.
const HEADERS_SEM_REGRA: readonly (readonly [Lowercase<string>, string])[] = [
  ['accept-encoding', 'Remova o header Accept-Encoding para verificar o conteúdo: a resposta viria comprimida.'],
  ['range', 'Remova o header Range para verificar o conteúdo: a resposta viria cortada.'],
]

function erroDoTextoDaRegra(s: string): string | null {
  if (s === '') return 'Obrigatório.'
  if ([...s].length > MAX_DA_REGRA) return LIMITE_DA_REGRA
  if (CONTROLE.test(s)) return CONTROLE_NA_REGRA
  return null
}

function erroDoPonteiro(p: string): string | null {
  const erro = erroDoTextoDaRegra(p)
  if (erro) return erro
  if (!p.startsWith('/')) return 'Comece com /, como /status.'
  if (ESCAPE_INVALIDO.test(p)) return 'No ponteiro, escreva ~1 para uma barra e ~0 para um til.'
  return null
}

// Na edição, a base é o alvo como veio do servidor: a URL que ele já guardou
// não passa de novo pelo espelho (um host não canônico que o servidor aceitou,
// como http://0x7f.1/, não pode travar a edição nem a pausa do alvo), e
// "Substituir todos" sem nenhuma linha não vira headers: {} (que apagaria
// todos em silêncio; para isso existe "Remover todos"). Os nomes dos headers
// guardados antecipam o Accept-Encoding ou o Range que "Manter como está" conservaria.
// O mínimo do intervalo é o do plano do titular (intervaloMinimoDo); o
// intervalo já guardado não passa de novo por ele, porque o servidor só o
// confere quando interval_sec vem no PATCH (um alvo legado de 60 s num
// projeto grátis continua editável sem mexer no intervalo).
export function esquemaDoAlvo(
  minIntervalo: number,
  base?: { kind?: Alvo['kind']; url: string; nomesDeHeaders?: readonly string[]; intervalSec?: number },
) {
  return z
    .object({
      kind: z.enum(['http', 'tcp', 'dns']),
      name: z
        .string()
        .trim()
        .min(1, 'Obrigatório.')
        .refine((s) => [...s].length <= 100, 'Até 100 caracteres.')
        .refine((s) => !temInvisivel(s), MENSAGEM_INVISIVEL),
      url: z
        .string()
        .trim()
        .min(1, 'Obrigatório.')
        .refine((s) => bytes(s) <= 2048, 'Até 2048 caracteres.'),
      method: z.enum(['GET', 'HEAD', 'POST']),
      // Um dos intervalos da lista ou "outro" (spec §4.3): com "outro", o
      // número vem do campo em segundos; a regra é a mesma, do mínimo do
      // plano a 86400.
      intervaloEscolhido: z.string(),
      interval_sec: z
        .number({ error: 'Informe um número.' })
        .int()
        .max(86400, 'Máximo de 1 dia.')
        .refine((s) => s >= minIntervalo || s === base?.intervalSec, `Mínimo de ${minIntervalo} s.`),
      timeout_ms: z
        .number({ error: 'Informe um número.' })
        .int()
        .min(1000, 'Mínimo de 1000 ms.')
        .max(30000, 'Máximo de 30000 ms.'),
      expected_status: z.number().or(z.nan()),
      lentidao: z.enum(['padrao', 'personalizado', 'desativado']),
      // Só vale com o limiar personalizado (conferido abaixo): escondido, um
      // valor inválido (ou o campo vazio, NaN) não pode travar o envio.
      degraded_threshold_ms: z.number().or(z.nan()),
      tls_warn_days: z.union([z.literal(7), z.literal(14), z.literal(30)]),
      enabled: z.boolean(),
      // manter: a edição não mexe nos headers (os valores nunca voltam do
      // servidor); substituir: a lista abaixo troca todos; remover: apaga.
      modoHeaders: z.enum(['manter', 'substituir', 'remover']),
      headers: z.array(z.object({ nome: z.string().trim(), valor: z.string() })),
      tagsTexto: z.string(),
      // O valor não perde espaços: o servidor compara os bytes como vieram.
      modoDaRegra,
      valorDaRegra: z.string(),
      ponteiroDaRegra: z.string(),
      dns_record_type: z.enum(['A', 'AAAA', 'CNAME', 'TXT', 'MX']),
      dns_expected: z.string(),
    })
    .superRefine((v, ctx) => {
      const mesmaBase = base && v.url === base.url.trim() && v.kind === (base.kind ?? 'http')
      if (!mesmaBase) {
        const msg =
          v.kind === 'tcp'
            ? tcpUrlPermitida(v.url)
            : v.kind === 'dns'
              ? dnsUrlPermitida(v.url)
              : urlPermitida(v.url)
        if (msg) ctx.addIssue({ code: 'custom', path: ['url'], message: msg })
      }
      if (v.kind === 'http') {
        if (Number.isNaN(v.expected_status)) {
          ctx.addIssue({ code: 'custom', path: ['expected_status'], message: 'Informe um número.' })
        } else if (!Number.isInteger(v.expected_status) || v.expected_status < 100 || v.expected_status > 599) {
          ctx.addIssue({ code: 'custom', path: ['expected_status'], message: 'Entre 100 e 599.' })
        }
        validarRegra(v, base?.nomesDeHeaders ?? [], ctx)
        if (v.modoHeaders === 'substituir') validarHeadersSubstituidos(v.headers, base !== undefined, ctx)
      }
      if (v.kind === 'dns') {
        const exp = v.dns_expected.trim()
        if ([...exp].length > 255) {
          ctx.addIssue({ code: 'custom', path: ['dns_expected'], message: 'Até 255 caracteres.' })
        } else if (CONTROLE.test(exp)) {
          ctx.addIssue({ code: 'custom', path: ['dns_expected'], message: 'Sem caracteres de controle.' })
        }
      }
      const erroDasTags = erroNasTags(v.tagsTexto)
      if (erroDasTags) ctx.addIssue({ code: 'custom', path: ['tagsTexto'], message: erroDasTags })
      validarTimeoutNoIntervalo(v, ctx)
      validarLimiarDaLentidao(v, ctx)
    })
}

// O jitter de −10% antecipa a próxima sonda para 90% do
// intervalo; um timeout maior deixaria duas sondas do alvo em voo.
// Como em validate.go, só com intervalo e timeout nas faixas: senão o
// erro é do próprio campo, não desta regra.
function validarTimeoutNoIntervalo(
  v: { interval_sec: number; timeout_ms: number },
  ctx: z.RefinementCtx,
) {
  const intervaloOK = v.interval_sec >= 30 && v.interval_sec <= 86400
  const timeoutOK = v.timeout_ms >= 1000 && v.timeout_ms <= 30000
  if (intervaloOK && timeoutOK && v.timeout_ms * 10 >= v.interval_sec * 9000) {
    ctx.addIssue({ code: 'custom', path: ['timeout_ms'], message: 'Tem de ser menor que 90% do intervalo.' })
  }
}

// O limiar só é conferido com a lentidão personalizada; nos outros modos o
// campo fica escondido e o valor dele não conta.
function validarLimiarDaLentidao(
  v: { lentidao: string; degraded_threshold_ms: number },
  ctx: z.RefinementCtx,
) {
  if (v.lentidao !== 'personalizado') return
  const n = v.degraded_threshold_ms
  if (Number.isNaN(n)) {
    ctx.addIssue({ code: 'custom', path: ['degraded_threshold_ms'], message: 'Informe um número.' })
  } else if (!Number.isInteger(n) || n < 1 || n > 60000) {
    ctx.addIssue({ code: 'custom', path: ['degraded_threshold_ms'], message: 'Entre 1 e 60000 ms.' })
  }
}

// A lista só é conferida ao substituir. Na edição, uma lista vazia seria um
// headers: {} que apaga tudo em silêncio.
function validarHeadersSubstituidos(
  headers: readonly { nome: string; valor: string }[],
  naEdicao: boolean,
  ctx: z.RefinementCtx,
) {
  if (naEdicao && headers.length === 0) {
    ctx.addIssue({
      code: 'custom',
      path: ['headers'],
      message: 'Adicione ao menos um header, ou escolha “Remover todos”.',
    })
  }
  const vistos = new Set<string>()
  let total = 0
  if (headers.length > 20) ctx.addIssue({ code: 'custom', path: ['headers'], message: 'Até 20 headers.' })
  headers.forEach((h, i) => {
    const erroDoNome = erroDoNomeDeHeader(h.nome, vistos)
    if (erroDoNome) ctx.addIssue({ code: 'custom', path: ['headers', i, 'nome'], message: erroDoNome })
    vistos.add(h.nome.toLowerCase())
    if (bytes(h.valor) > 1024) {
      ctx.addIssue({ code: 'custom', path: ['headers', i, 'valor'], message: 'Até 1 KiB.' })
    }
    total += bytes(h.nome) + bytes(h.valor)
  })
  if (total > 8192) ctx.addIssue({ code: 'custom', path: ['headers'], message: 'Os headers somam mais de 8 KiB.' })
}

function erroDoNomeDeHeader(nome: string, vistos: ReadonlySet<string>): string | null {
  if (!NOME_DE_HEADER.test(nome)) return 'Nome de header inválido.'
  const minusculo = nome.toLowerCase()
  if (PROIBIDOS.has(minusculo)) return 'Este header é controlado pelo monitor.'
  if (vistos.has(minusculo)) return 'Header repetido.'
  return null
}

type CamposDaRegra = {
  method: string
  modoHeaders: string
  headers: { nome: string }[]
  modoDaRegra: z.infer<typeof modoDaRegra>
  valorDaRegra: string
  ponteiroDaRegra: string
}

// Os headers com que a sonda vai sair: os da lista ao substituir, os
// guardados ao manter, nenhum ao remover.
function headersQueFicam(v: CamposDaRegra, guardados: readonly string[]): readonly string[] {
  if (v.modoHeaders === 'substituir') return v.headers.map((h) => h.nome)
  if (v.modoHeaders === 'manter') return guardados
  return []
}

// Desligada ou com HEAD, nada da regra é validado: com HEAD ela fica no
// estado, escondida, e não vai no envio.
function validarRegra(v: CamposDaRegra, guardados: readonly string[], ctx: z.RefinementCtx<CamposDaRegra>) {
  if (v.modoDaRegra === 'desligada' || v.method === 'HEAD') return
  const nomes = headersQueFicam(v, guardados).map((n) => n.toLowerCase())
  for (const [proibido, mensagem] of HEADERS_SEM_REGRA) {
    if (nomes.includes(proibido)) ctx.addIssue({ code: 'custom', path: ['modoDaRegra'], message: mensagem })
  }
  const erroDoValor = erroDoTextoDaRegra(v.valorDaRegra)
  if (erroDoValor) ctx.addIssue({ code: 'custom', path: ['valorDaRegra'], message: erroDoValor })
  if (v.modoDaRegra !== 'json_equals') return
  const erroDoPonteiroDaRegra = erroDoPonteiro(v.ponteiroDaRegra)
  if (erroDoPonteiroDaRegra) ctx.addIssue({ code: 'custom', path: ['ponteiroDaRegra'], message: erroDoPonteiroDaRegra })
}

// Sem limits (a API anterior, ainda no ar durante o release), o mínimo de
// hoje.
export const INTERVALO_MINIMO_SEM_LIMITES = 30

// O mínimo do intervalo no projeto: o do plano do TITULAR, nunca o de quem
// está logado.
export function intervaloMinimoDo(p: Projeto): number {
  return p.limits?.min_interval_sec ?? INTERVALO_MINIMO_SEM_LIMITES
}

export const esquemaAlvo = esquemaDoAlvo(INTERVALO_MINIMO_SEM_LIMITES)

export type ValoresDoAlvo = z.infer<typeof esquemaAlvo>

export const INTERVALOS = [
  [30, '30 segundos'],
  [60, '1 minuto'],
  [300, '5 minutos'],
  [900, '15 minutos'],
  [3600, '1 hora'],
] as const

export const OUTRO = 'outro'

// As opções do seletor: só as do mínimo para cima, mais a do intervalo já
// guardado (um alvo legado abaixo do mínimo abre com o valor dele, e salvar
// sem mexer não o troca).
export function intervalosPara(minIntervalo: number, atual?: number) {
  return INTERVALOS.filter(([s]) => s >= minIntervalo || s === atual)
}

// O que o seletor mostra para um intervalo: ele mesmo, se está na lista;
// senão, "outro" (o campo em segundos aparece com o valor).
export function escolhaDoIntervalo(s: number): string {
  return INTERVALOS.some(([v]) => v === s) ? String(s) : OUTRO
}

// O padrão de 60 s, ou o mínimo do plano se for maior: o padrão não pode
// ser recusado pela própria cota.
export function valoresPadraoPara(minIntervalo: number): ValoresDoAlvo {
  const intervalo = Math.max(60, minIntervalo)
  return { ...valoresPadrao, intervaloEscolhido: escolhaDoIntervalo(intervalo), interval_sec: intervalo }
}

export const valoresPadrao: ValoresDoAlvo = {
  kind: 'http',
  name: '',
  url: '',
  method: 'GET',
  intervaloEscolhido: '60',
  interval_sec: 60,
  timeout_ms: 10000,
  expected_status: 200,
  lentidao: 'padrao',
  degraded_threshold_ms: 2000,
  tls_warn_days: 14,
  enabled: true,
  modoHeaders: 'substituir',
  headers: [],
  tagsTexto: '',
  modoDaRegra: 'desligada',
  valorDaRegra: '',
  ponteiroDaRegra: '',
  dns_record_type: 'A',
  dns_expected: '',
}

export function valoresDe(a: Alvo): ValoresDoAlvo {
  return {
    kind: a.kind,
    name: a.name,
    url: a.url,
    method: a.method,
    intervaloEscolhido: escolhaDoIntervalo(a.interval_sec),
    interval_sec: a.interval_sec,
    timeout_ms: a.timeout_ms,
    expected_status: a.expected_status,
    lentidao:
      a.degraded_threshold_ms === null ? 'desativado' : a.degraded_threshold_ms === 2000 ? 'padrao' : 'personalizado',
    degraded_threshold_ms: a.degraded_threshold_ms ?? 2000,
    tls_warn_days: a.tls_warn_days === 7 || a.tls_warn_days === 30 ? a.tls_warn_days : 14,
    enabled: a.enabled,
    modoHeaders: 'manter',
    headers: [],
    tagsTexto: a.tags.join(', '),
    modoDaRegra: a.content_rule?.mode ?? 'desligada',
    valorDaRegra: a.content_rule?.value ?? '',
    ponteiroDaRegra: a.content_rule?.json_pointer ?? '',
    dns_record_type: a.dns_record_type ?? 'A',
    dns_expected: a.dns_expected ?? '',
  }
}

// Na edição, um "Avançado" fora do padrão (ou com headers guardados) começa
// aberto: recolhido, o valor raro do alvo passaria despercebido.
export function avancadoPersonalizado(v: ValoresDoAlvo, nomesDeHeaders: readonly string[]): boolean {
  if (v.kind !== 'http') {
    return v.timeout_ms !== valoresPadrao.timeout_ms || v.lentidao !== valoresPadrao.lentidao
  }
  return (
    v.method !== valoresPadrao.method ||
    v.timeout_ms !== valoresPadrao.timeout_ms ||
    v.expected_status !== valoresPadrao.expected_status ||
    v.lentidao !== valoresPadrao.lentidao ||
    v.tls_warn_days !== valoresPadrao.tls_warn_days ||
    nomesDeHeaders.length > 0
  )
}

function limiar(v: ValoresDoAlvo): number | null | undefined {
  if (v.lentidao === 'desativado') return null
  if (v.lentidao === 'personalizado') return v.degraded_threshold_ms
  return 2000
}

// Com HEAD não há corpo para conferir: a regra guardada no estado não vale.
function regraDe(v: ValoresDoAlvo): EntradaRegra | null {
  if (v.method === 'HEAD') return null
  switch (v.modoDaRegra) {
    case 'desligada':
      return null
    case 'json_equals':
      return { mode: v.modoDaRegra, value: v.valorDaRegra, json_pointer: v.ponteiroDaRegra }
    default:
      return { mode: v.modoDaRegra, value: v.valorDaRegra }
  }
}

const ponteiroDe = (r: EntradaRegra) => (r.mode === 'json_equals' ? r.json_pointer : null)

function mesmaRegra(a: EntradaRegra | null, b: EntradaRegra | null): boolean {
  if (a === null || b === null) return a === b
  return a.mode === b.mode && a.value === b.value && ponteiroDe(a) === ponteiroDe(b)
}

function mapaDeHeaders(v: ValoresDoAlvo): Record<string, string> {
  return Object.fromEntries(v.headers.map((h) => [h.nome, h.valor]))
}

// O corpo do POST. Os números vão sempre explícitos (evita o "0 vira padrão
// em POST e 400 em PATCH"); o limiar padrão vai
// ausente, que é o que o servidor lê como "use 2000 ms".
export function paraCriacao(v: ValoresDoAlvo): EntradaAlvo {
  const tags = separarTags(v.tagsTexto)
  if (v.kind === 'tcp') {
    const e: EntradaAlvo = {
      kind: 'tcp',
      name: v.name,
      url: v.url,
      interval_sec: v.interval_sec,
      timeout_ms: v.timeout_ms,
      enabled: v.enabled,
    }
    if (v.lentidao !== 'padrao') e.degraded_threshold_ms = limiar(v)
    if (tags.length) e.tags = tags
    return e
  }
  if (v.kind === 'dns') {
    const e: EntradaAlvo = {
      kind: 'dns',
      name: v.name,
      url: v.url,
      interval_sec: v.interval_sec,
      timeout_ms: v.timeout_ms,
      enabled: v.enabled,
      dns_record_type: v.dns_record_type,
    }
    const exp = v.dns_expected.trim()
    if (exp) e.dns_expected = exp
    if (v.lentidao !== 'padrao') e.degraded_threshold_ms = limiar(v)
    if (tags.length) e.tags = tags
    return e
  }
  const e: EntradaAlvo = {
    name: v.name,
    url: v.url,
    method: v.method,
    interval_sec: v.interval_sec,
    timeout_ms: v.timeout_ms,
    expected_status: v.expected_status,
    enabled: v.enabled,
    tls_warn_days: v.tls_warn_days,
  }
  if (v.lentidao !== 'padrao') e.degraded_threshold_ms = limiar(v)
  if (v.headers.length) e.headers = mapaDeHeaders(v)
  if (tags.length) e.tags = tags
  const regra = regraDe(v)
  if (regra) e.content_rule = regra
  return e
}

// O corpo do PATCH: só o que mudou. O servidor recusa campo desconhecido, e
// "headers" só vai com "substituir" ou "remover" — mandar {} apagaria os
// headers em silêncio.
export function paraAlteracao(original: ValoresDoAlvo, v: ValoresDoAlvo): AlteracaoAlvo {
  const a: AlteracaoAlvo = {}
  if (v.kind !== original.kind) a.kind = v.kind
  if (v.name !== original.name) a.name = v.name
  if (v.url !== original.url) a.url = v.url
  if (v.interval_sec !== original.interval_sec) a.interval_sec = v.interval_sec
  if (v.timeout_ms !== original.timeout_ms) a.timeout_ms = v.timeout_ms
  if (v.enabled !== original.enabled) a.enabled = v.enabled
  if (limiar(v) !== limiar(original)) a.degraded_threshold_ms = limiar(v)
  const tags = separarTags(v.tagsTexto)
  if (tags.join() !== separarTags(original.tagsTexto).join()) a.tags = tags
  if (v.kind === 'http') {
    if (v.method !== original.method) a.method = v.method
    if (v.expected_status !== original.expected_status) a.expected_status = v.expected_status
    if (v.tls_warn_days !== original.tls_warn_days) a.tls_warn_days = v.tls_warn_days
    if (v.modoHeaders === 'substituir') a.headers = mapaDeHeaders(v)
    if (v.modoHeaders === 'remover') a.headers = null
    // Desligar a regra (ou trocar para HEAD) é mandar null; ausente, o
    // servidor a mantém.
    const regra = regraDe(v)
    if (!mesmaRegra(regra, regraDe(original))) a.content_rule = regra
  } else if (v.kind === 'dns') {
    if (v.kind !== original.kind || v.dns_record_type !== original.dns_record_type) {
      a.dns_record_type = v.dns_record_type
    }
    const exp = v.dns_expected.trim()
    const expOrig = original.dns_expected.trim()
    if (exp !== expOrig || (v.kind !== original.kind && exp !== '')) {
      a.dns_expected = exp || null
    }
  }
  return a
}

function origemDe(url: string): string | null {
  try {
    return new URL(url.trim()).origin
  } catch {
    return null
  }
}

// Um PATCH que troca a origem da URL (esquema, host ou
// porta) sem mandar headers faz o servidor apagar os headers guardados, que
// podem ser segredos do destino antigo. Só o caminho mantém. A origem é a do
// new URL(x.trim()).origin, a regra do navegador que o servidor também usa
// (esquema e host sem maiúsculas, porta padrão como nenhuma); uma URL que
// não se lê conta como outra origem (avisar a mais é o lado seguro). "Sem
// headers no PATCH" é o modo "Manter como está".
export function apagaOsHeaders(nomesDeHeaders: string[], urlGuardada: string, a: AlteracaoAlvo): boolean {
  if (!nomesDeHeaders.length || a.url === undefined || a.headers !== undefined) return false
  const antes = origemDe(urlGuardada)
  return antes === null || antes !== origemDe(a.url)
}

// Onde cada campo do servidor aparece no formulário.
export const campoDoServidor: Record<string, keyof ValoresDoAlvo> = {
  kind: 'kind',
  name: 'name',
  url: 'url',
  method: 'method',
  interval_sec: 'interval_sec',
  timeout_ms: 'timeout_ms',
  expected_status: 'expected_status',
  degraded_threshold_ms: 'degraded_threshold_ms',
  tls_warn_days: 'tls_warn_days',
  headers: 'headers',
  tags: 'tagsTexto',
  content_rule: 'modoDaRegra',
  'content_rule.mode': 'modoDaRegra',
  'content_rule.value': 'valorDaRegra',
  'content_rule.json_pointer': 'ponteiroDaRegra',
  dns_record_type: 'dns_record_type',
  dns_expected: 'dns_expected',
}
