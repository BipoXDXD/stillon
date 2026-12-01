import { readFileSync } from 'node:fs'
import path from 'node:path'
import type { Page, Route } from '@playwright/test'
import type { z } from 'zod'
import type { ConfigDoCadastro, ConfirmacaoTotp, InicioDaTroca, Projeto, Serie } from '../src/lib/api/schemas'
import {
  alvo,
  canal,
  convite,
  discordStatus,
  eventoDeHeartbeat,
  heartbeat,
  incidente,
  incidenteDeHeartbeat,
  itemDoResumo,
  me,
  membro,
  pagina,
  previaDaExclusao,
  projeto,
  sessao,
  SITE_KEY_DO_TURNSTILE,
  TOKEN_DO_TURNSTILE,
} from '../src/test/fixtures'

// A versão dos termos que o painel envia no cadastro (a mesma do servidor,
// conferida pelo TestVersaoDosTermosIgualAoPainel).
export const VERSAO_DOS_TERMOS: string = JSON.parse(
  readFileSync(path.resolve(import.meta.dirname, '../src/features/legal/versao.json'), 'utf8'),
).versao

// A API do painel respondida pelo próprio teste (page.route): o a11y.spec.ts
// e o roteiro de captura (capturas.spec.ts) veem os mesmos dados. As
// respostas vêm das MESMAS fixtures tipadas dos testes de tela
// (src/test/fixtures.ts, z.input dos schemas): uma resposta fora do contrato
// não compila aqui também (spec do Plano 6 §7.4).
export const agora = new Date().toISOString()
// O projeto das telas: o painel mora em /projects/{id}/….
export const NO_PROJETO = '/projects/proj-padrao'
export const hora = new Date(Math.floor(Date.now() / 3_600_000) * 3_600_000 - 3_600_000).toISOString()
const spark = [{ bucket: hora, total: 60, ok: 60, p50_ms: 110 }]
export const item = (id: string, name: string, state: 'up' | 'degraded' | 'down' | 'unknown', enabled = true) =>
  itemDoResumo({
    id,
    name,
    enabled,
    state,
    last_checked_at: agora,
    last_latency_ms: state === 'down' ? null : 120,
    uptime_24h: 0.9993,
    open_incident_id: state === 'down' ? 'inc-1' : null,
    spark,
  })
const a1 = alvo({ id: 'a1', header_names: ['Authorization'], created_at: agora })
const bruta: z.input<typeof Serie> = {
  resolution: 'raw',
  items: [
    { checked_at: agora, status: 'up', latency_ms: 120, status_code: 200, error_kind: null },
    { checked_at: agora, status: 'down', latency_ms: 10000, status_code: null, error_kind: 'timeout' },
  ],
}
// A janela de 7 dias vem por hora (o corte de 48 h é do servidor): as barras
// de uptime da hora aparecem (spec do Plano 6 §4.4).
const horaria: z.input<typeof Serie> = {
  resolution: '1h',
  items: [
    { bucket: hora, total: 60, ok: 57, p50_ms: 110, p95_ms: 300, p99_ms: 400, max_ms: 500 },
    { bucket: agora, total: 30, ok: 30, p50_ms: 100, p95_ms: 200, p99_ms: 250, max_ms: 300 },
  ],
}
const heartbeats = [
  heartbeat({ id: 'h1', name: 'Backup noturno', state: 'late', open_incident_id: 'hi1', deadline_at: agora, last_ping_at: agora, last_success_at: agora, created_at: agora }),
  heartbeat({ id: 'h2', name: 'Relatório', last_ping_at: agora, last_success_at: agora, deadline_at: agora, created_at: agora }),
]
const respostas: Record<string, unknown> = {
  'POST /auth/refresh': { access_token: 'token-de-teste', expires_in: 900 },
  'GET /me': me({ created_at: agora }),
  'GET /me/deletion-preview': previaDaExclusao({ projects_to_delete: [{ id: 'proj-padrao', name: 'Projeto padrão' }, { id: 'proj-clientes', name: 'Clientes' }] }),
  'GET /me/discord': discordStatus(),
  'GET /targets/summary': {
    items: [
      { ...item('a1', 'API', 'up'), tags: ['prod', 'api'] }, { ...item('a2', 'Site', 'degraded'), tags: ['prod'] },
      { ...item('a3', 'Banco', 'down'), tags: ['prod', 'dados', 'backend', 'cliente-a'] },
      item('a4', 'Novo', 'unknown'), item('a5', 'Parado', 'unknown', false),
    ],
  },
  'GET /targets': { items: [a1] },
  'GET /targets/a1': a1,
  'GET /incidents': {
    items: [incidente({ id: 'inc-1', target_id: 'a3', target_name: 'Banco', started_at: agora, cause: 'conn_refused' })],
  },
  'GET /heartbeats': { items: heartbeats },
  'GET /heartbeats/cron-preview': { next_runs: [agora] },
  'GET /heartbeats/h1': heartbeats[0],
  'GET /heartbeats/h1/events': {
    items: [
      eventoDeHeartbeat({ id: 'e1', at: agora, kind: 'fail' }),
      eventoDeHeartbeat({ id: 'e2', at: agora, kind: 'success', runtime_ms: 183_000 }),
      eventoDeHeartbeat({ id: 'e3', at: agora, kind: 'start' }),
    ],
  },
  'GET /heartbeats/h1/incidents': {
    items: [
      incidenteDeHeartbeat({ id: 'hi1', heartbeat_id: 'h1', heartbeat_name: 'Backup noturno', started_at: agora }),
      incidenteDeHeartbeat({ id: 'hi2', heartbeat_id: 'h1', heartbeat_name: 'Backup noturno', started_at: agora, resolved_at: agora, cause: 'heartbeat_failed' }),
    ],
  },
  'GET /channels': {
    items: [
      canal({ id: 'c1', created_at: agora }),
      canal({ id: 'c2', hint: 'discord.com/…/zzzz', status: 'failing', created_at: agora, last_error: 'invalid_channel', last_failure_at: agora }),
      canal({ id: 'c3', kind: 'email', hint: 'd***@exemplo.com', status: 'pending', created_at: agora }),
      // Pausado (spec do Plano 9 §4.1): a linha "Pausado" e o "Retomar".
      canal({ id: 'c4', hint: 'discord.com/…/pppp', enabled: false, created_at: agora }),
    ],
  },
  'GET /status-pages': { items: [pagina({ id: 'p1', items: [{ target_id: 'a1', display_name: 'API' }], created_at: agora })] },
  'GET /sessions': { items: [sessao({ id: 'f1', created_at: agora, last_used_at: agora })] },
  // A equipe (o axe da tela de membros, PR 4): o titular, um viewer e um
  // convite pendente.
  'GET /members': {
    items: [
      membro({ user_id: 'u1', email: 'dono@exemplo.com', role: 'owner', is_titular: true, joined_at: agora }),
      membro({ user_id: 'u2', email: 'leitor@exemplo.com', role: 'viewer', joined_at: agora }),
    ],
  },
  'GET /invitations': {
    items: [convite({ id: 'i1', email: 'convidada@exemplo.com', role: 'member', created_at: agora, expires_at: agora })],
  },
}

// A troca de autenticador (spec do Plano 9 §4.2): as respostas do rotate e
// do rotate/confirm, no formato do enroll (mais o rotation, A7 do Plano 10)
// e do confirm.
export const SEGREDO_NOVO = 'KRSXG5CTMVRXEZLU'
const troca: z.input<typeof InicioDaTroca> = {
  otpauth_uri: `otpauth://totp/StillOn:dono%40exemplo.com?secret=${SEGREDO_NOVO}&issuer=StillOn`,
  rotation: '0123456789abcdef0123456789abcdef',
}
export const codigosNovos: z.input<typeof ConfirmacaoTotp> = {
  recovery_codes: Array.from({ length: 10 }, (_, i) => `NOVO${String(i).padStart(2, '0')}CODIGO000${i}`),
}
export const TOKEN_DE_PING = 't'.repeat(43)
respostas['POST /heartbeats'] = { ...heartbeats[0], id: 'h1', ping_url: `https://stillon.exemplo/ping/${TOKEN_DE_PING}` }
respostas['POST /auth/totp/rotate'] = troca
// O login (a jornada do convite entra pela tela): o mesmo token do refresh.
respostas['POST /auth/login'] = respostas['POST /auth/refresh']
// O convite enviado pelo diálogo da equipe.
respostas['POST /invitations'] = convite({ id: 'i2', email: 'convidada@exemplo.com', role: 'member', created_at: agora, expires_at: agora })
respostas['POST /auth/totp/rotate/confirm'] = codigosNovos

// O cadastro público (contrato HTTP do PR 3): ligado, e as mutações aceitas
// sem corpo, como o servidor.
const configDoCadastro: z.input<typeof ConfigDoCadastro> = {
  enabled: true,
  turnstile_site_key: SITE_KEY_DO_TURNSTILE,
  terms_version: VERSAO_DOS_TERMOS,
}
respostas['GET /auth/signup-config'] = configDoCadastro
const semCorpo: Record<string, number> = {
  'POST /auth/signup': 202,
  'POST /auth/email/confirm': 204,
  'POST /auth/email/resend': 202,
  'POST /auth/password/forgot': 202,
  'POST /auth/password/reset': 204,
}

// O api.js do Turnstile imitado: o widget "resolve" na hora com o token fixo
// das chaves de teste, sem rede nem iframe da Cloudflare. Chama o ?onload=
// quando o painel carrega o script com ele.
const TURNSTILE_IMITADO = `
window.turnstile = {
  render(el, o) {
    const alvo = typeof el === 'string' ? document.querySelector(el) : el
    if (alvo) alvo.setAttribute('data-turnstile-imitado', '')
    o?.callback?.(${JSON.stringify(TOKEN_DO_TURNSTILE)})
    return 'w1'
  },
  reset() {},
  remove() {},
}
const onload = document.currentScript && new URL(document.currentScript.src).searchParams.get('onload')
if (onload && typeof window[onload] === 'function') window[onload]()
`

// O aceite do convite (PR 4.4b): cada token do link é um caso do servidor. O
// válido põe o projeto Aurora na lista da página, como o InvitationHandlers.Accept.
export const TOKENS_DE_CONVITE = {
  valido: 'token-do-convite',
  invalido: 'token-vencido',
  outraConta: 'token-de-outra-conta',
  noLimite: 'token-no-limite',
} as const
export const PROJETO_DO_CONVITE = projeto({ id: 'proj-aurora', name: 'Aurora', is_default: false, role: 'member', created_at: agora })
const erroDaApi = (code: string) => ({ error: { code, message: '' }, trace_id: 't' })

function aceitarConvite(route: Route, projetos: z.input<typeof Projeto>[]) {
  const { token } = route.request().postDataJSON() as { token: string }
  if (token === TOKENS_DE_CONVITE.valido) {
    if (!projetos.some((p) => p.id === PROJETO_DO_CONVITE.id)) projetos.push(PROJETO_DO_CONVITE)
    return route.fulfill({ status: 200, json: PROJETO_DO_CONVITE })
  }
  if (token === TOKENS_DE_CONVITE.outraConta) return route.fulfill({ status: 403, json: erroDaApi('invitation_other_account') })
  if (token === TOKENS_DE_CONVITE.noLimite) {
    return route.fulfill({ status: 429, headers: { 'Retry-After': '120' }, json: erroDaApi('rate_limited') })
  }
  return route.fulfill({ status: 400, json: erroDaApi('token_invalid') })
}

// Os projetos da pessoa: o padrão, em que as telas abrem, e outro para a
// troca. Os recursos são os mesmos nos dois (a imitação não separa dados por
// projeto); um projeto fora da lista é 404, como no servidor.
const PROJETOS: z.input<typeof Projeto>[] = [
  projeto({ id: 'proj-padrao', name: 'Projeto padrão', created_at: agora }),
  projeto({ id: 'proj-clientes', name: 'Clientes', is_default: false, created_at: agora }),
]

function respostaDe(metodo: string, u: URL, projetos: readonly z.input<typeof Projeto>[]): unknown {
  const caminho = u.pathname.replace('/api/v1', '')
  const noProjeto = caminho.match(/^\/projects\/([^/]+)(\/.*)$/)
  if (noProjeto && !projetos.some((p) => p.id === noProjeto[1])) return undefined
  const chave = `${metodo} ${noProjeto ? noProjeto[2] : caminho}`
  // A janela vem pelo nome (?window=, B6 do Plano 10); acima de 48 h, o
  // servidor responde por hora.
  if (chave === 'GET /targets/a1/checks') {
    return ['7d', '30d', '90d'].includes(u.searchParams.get('window') ?? '') ? horaria : bruta
  }
  return respostas[chave]
}

// propostaEm: o id do projeto em que a titularidade foi proposta à pessoa
// (pending_titular), para a faixa da D6-6 aparecer.
export async function imitarApi(page: Page, o: { propostaEm?: string } = {}) {
  await page.route('https://challenges.cloudflare.com/turnstile/v0/api.js*', (route: Route) =>
    route.fulfill({ status: 200, contentType: 'text/javascript', body: TURNSTILE_IMITADO }),
  )
  // Por página: o projeto criado entra na lista dela, como no servidor.
  const projetos = [...PROJETOS]
  await page.route('**/api/v1/**', (route: Route) => {
    const u = new URL(route.request().url())
    const metodo = route.request().method()
    const status = semCorpo[`${metodo} ${u.pathname.replace('/api/v1', '')}`]
    if (status !== undefined) return route.fulfill({ status })
    if (u.pathname === '/api/v1/invitations/accept' && metodo === 'POST') return aceitarConvite(route, projetos)
    if (u.pathname === '/api/v1/projects') {
      if (metodo === 'GET') {
        const items = projetos.map((p) => (p.id === o.propostaEm ? { ...p, pending_titular: true } : p))
        return route.fulfill({ status: 200, json: { items } })
      }
      if (metodo === 'POST') {
        const { name } = route.request().postDataJSON() as { name: string }
        const novo = projeto({ id: `proj-${projetos.length + 1}`, name: name.trim(), is_default: false, created_at: agora })
        projetos.push(novo)
        return route.fulfill({ status: 201, json: novo })
      }
    }
    const exclusao = u.pathname.match(/^\/api\/v1\/projects\/([^/]+)$/)
    if (exclusao && metodo === 'DELETE') {
      const indice = projetos.findIndex((p) => p.id === exclusao[1])
      const atual = projetos[indice]
      if (!atual) return route.fulfill({ status: 404, json: erroDaApi('not_found') })
      if (atual.role !== 'owner') return route.fulfill({ status: 403, json: erroDaApi('forbidden') })
      if (atual.is_default) return route.fulfill({ status: 409, json: erroDaApi('default_project_protected') })
      const { name } = route.request().postDataJSON() as { name: string }
      if (name.trim() !== atual.name) return route.fulfill({ status: 400, json: {
        error: { code: 'validation_failed', message: '', fields: [{ field: 'name', reason: 'mismatch' }] }, trace_id: 't',
      } })
      projetos.splice(indice, 1)
      return route.fulfill({ status: 204 })
    }
    const corpo = respostaDe(metodo, u, projetos)
    return corpo === undefined
      ? route.fulfill({ status: 404, json: { error: { code: 'not_found', message: '' }, trace_id: 't' } })
      : route.fulfill({ status: 200, json: corpo })
  })
}

// Estado sintético para a jornada de telas da conta. A pilha real ainda não
// liga cadastro/Turnstile/entrega de e-mail; esta prova cobre as transições
// no navegador, e não comprova a liberação do e-mail no banco do servidor.
export async function imitarCicloDaConta(page: Page) {
  await imitarApi(page)
  await page.route('**/api/v1/projects/proj-cadastro-*/**', (route) =>
    route.fulfill({ status: 200, json: { items: [] } }),
  )
  let conta: { id: string; email: string; password: string } | null = null
  let autenticada = false
  const estado = { contasCriadas: [] as string[], contasExcluidas: [] as string[] }
  const token = { access_token: 'token-da-conta-sintetica', expires_in: 900 }
  const semSessao = (route: Route) => route.fulfill({ status: 401, json: erroDaApi('invalid_session') })
  const projetoAtual = () => projeto({ id: `proj-${conta!.id}`, name: 'Projeto padrão', created_at: agora })
  await page.route(/\/api\/v1\/(me(?:\/(deletion-preview|discord))?|projects|auth\/(signup|login|refresh|logout))$/, (route) => {
    const caminho = new URL(route.request().url()).pathname.replace('/api/v1', '')
    const metodo = route.request().method()
    if (caminho === '/auth/signup') {
      const entrada = route.request().postDataJSON() as { email: string; password: string }
      if (!conta) {
        const id = `cadastro-${estado.contasCriadas.length + 1}`
        conta = { id, email: entrada.email, password: entrada.password }
        estado.contasCriadas.push(id)
      }
      return route.fulfill({ status: 202 })
    }
    if (caminho === '/auth/login') {
      const entrada = route.request().postDataJSON() as { email: string; password: string }
      if (!conta || entrada.email !== conta.email || entrada.password !== conta.password) {
        return route.fulfill({ status: 401, json: erroDaApi('invalid_credentials') })
      }
      autenticada = true
      return route.fulfill({ status: 200, json: token })
    }
    if (caminho === '/auth/refresh') return autenticada && conta ? route.fulfill({ status: 200, json: token }) : semSessao(route)
    if (caminho === '/auth/logout') {
      autenticada = false
      return route.fulfill({ status: 204 })
    }
    if (!autenticada || !conta) return semSessao(route)
    if (caminho === '/projects') return route.fulfill({ status: 200, json: { items: [projetoAtual()] } })
    // Esta jornada não liga a integração. A leitura segue o DTO real do
    // serviço desabilitado, sob a mesma sessão da conta que será excluída.
    if (caminho === '/me/discord') return metodo === 'GET'
      ? route.fulfill({ status: 200, json: discordStatus({ enabled: false, state: 'unavailable', invite_url: '' }) })
      : route.fulfill({ status: 503, json: erroDaApi('unavailable') })
    if (caminho === '/me/deletion-preview') return route.fulfill({ status: 200, json: previaDaExclusao({ projects_to_delete: [{ id: projetoAtual().id, name: 'Projeto padrão' }] }) })
    if (caminho === '/me' && metodo === 'DELETE') {
      const entrada = route.request().postDataJSON() as { password: string }
      if (entrada.password !== conta.password) return route.fulfill({ status: 401, json: erroDaApi('invalid_credentials') })
      estado.contasExcluidas.push(conta.id)
      conta = null
      autenticada = false
      return route.fulfill({ status: 204 })
    }
    return route.fulfill({ status: 200, json: me({ id: conta.id, email: conta.email, created_at: agora, email_verified: false }) })
  })
  return estado
}
