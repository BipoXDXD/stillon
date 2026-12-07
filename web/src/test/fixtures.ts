import type { z } from 'zod'
import type {
  Alvo,
  AtualizacaoDeStatus,
  Canal,
  Convite,
  DiscordStatus,
  EntregaDeCanal,
  EventoDeHeartbeat,
  Heartbeat,
  Incidente,
  IncidenteDeHeartbeat,
  ItemDoResumo,
  Manutencao,
  Me,
  Membro,
  PaginaDeStatus,
  PreviaDaExclusao,
  Projeto,
  ResumoDeSLA,
  Sessao,
} from '@/lib/api/schemas'

// Fixtures no formato do contrato: z.input dos schemas das respostas. Uma
// fixture fora do contrato não compila. Os testes de tela (Vitest) e o
// projeto a11y do E2E (e2e/a11y.spec.ts) usam as mesmas: só tipos importados,
// para o Playwright carregar este arquivo sem o alias "@/" em tempo de execução.

export function alvo(p: Partial<z.input<typeof Alvo>> = {}): z.input<typeof Alvo> {
  return {
    id: 'alvo-1',
    kind: 'http',
    name: 'API',
    url: 'https://api.exemplo.com/health',
    method: 'GET',
    interval_sec: 60,
    timeout_ms: 10000,
    expected_status: 200,
    degraded_threshold_ms: 2000,
    enabled: true,
    header_names: [],
    tags: [],
    tls_warn: true,
    tls_warn_days: 14,
    tls: null,
    content_rule: null,
    dns_record_type: null,
    dns_expected: null,
    created_at: '2026-09-20T10:00:00Z',
    ...p,
  }
}

export function itemDoResumo(p: Partial<z.input<typeof ItemDoResumo>> = {}): z.input<typeof ItemDoResumo> {
  return {
    id: 'alvo-1',
    kind: 'http',
    name: 'API',
    enabled: true,
    state: 'up',
    last_checked_at: '2026-09-24T11:59:00Z',
    last_latency_ms: 123,
    uptime_24h: 0.99999,
    open_incident_id: null,
    tags: [],
    spark: [{ bucket: '2026-09-24T10:00:00Z', total: 60, ok: 60, p50_ms: 110 }],
    ...p,
  }
}

export function heartbeat(p: Partial<z.input<typeof Heartbeat>> = {}): z.input<typeof Heartbeat> {
  return {
    id: 'hb-1',
    name: 'Backup noturno',
    description: '',
    tags: [],
    enabled: true,
    schedule: { kind: 'period', period_sec: 86400 },
    grace_sec: 900,
    ping_resumes: false,
    state: 'up',
    deadline_at: '2026-09-25T03:15:00Z',
    last_ping_at: '2026-09-24T11:58:00Z',
    last_success_at: '2026-09-24T11:58:00Z',
    last_start_at: null,
    last_runtime_ms: null,
    open_incident_id: null,
    created_at: '2026-09-20T10:00:00Z',
    ...p,
  }
}

export function eventoDeHeartbeat(p: Partial<z.input<typeof EventoDeHeartbeat>> = {}): z.input<typeof EventoDeHeartbeat> {
  return { id: 'ev-1', at: '2026-09-24T11:58:00Z', kind: 'success', runtime_ms: null, exit_code: null, run_id: null, source: 'ping', ...p }
}

export function incidenteDeHeartbeat(p: Partial<z.input<typeof IncidenteDeHeartbeat>> = {}): z.input<typeof IncidenteDeHeartbeat> {
  return {
    id: 'hi-1',
    heartbeat_id: 'hb-1',
    heartbeat_name: 'Backup noturno',
    started_at: '2026-09-24T11:00:00Z',
    resolved_at: null,
    cause: 'heartbeat_late',
    acknowledged_at: null,
    ...p,
  }
}

export function incidente(p: Partial<z.input<typeof Incidente>> = {}): z.input<typeof Incidente> {
  return {
    id: 'inc-1',
    target_id: 'alvo-1',
    target_name: 'API',
    started_at: '2026-09-24T11:00:00Z',
    resolved_at: null,
    cause: 'timeout',
    acknowledged_at: null,
    ...p,
  }
}

export function canal(p: Partial<z.input<typeof Canal>> = {}): z.input<typeof Canal> {
  return {
    id: 'canal-1',
    kind: 'discord',
    hint: 'discord.com/…/abcd',
    status: 'verified',
    enabled: true,
    created_at: '2026-09-20T10:00:00Z',
    last_error: null,
    last_failure_at: null,
    routing: {
      scope: 'all',
      events: ['opened', 'resolved', 'tls_expiring'],
      tags: [],
      target_ids: [],
      heartbeat_ids: [],
    },
    ...p,
  }
}

export function entregaDeCanal(p: Partial<z.input<typeof EntregaDeCanal>> = {}): z.input<typeof EntregaDeCanal> {
  return {
    id: 'ent-1',
    incident_id: 'inc-1',
    target_name: 'API',
    event: 'opened',
    status: 'sent',
    attempts: 1,
    last_error: null,
    created_at: '2026-09-24T11:55:00Z',
    sent_at: '2026-09-24T11:55:02Z',
    ...p,
  }
}

export function sessao(p: Partial<z.input<typeof Sessao>> = {}): z.input<typeof Sessao> {
  return {
    id: 'fam-1',
    created_at: '2026-09-20T10:00:00Z',
    last_used_at: '2026-09-24T11:50:00Z',
    user_agent: 'Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0',
    current: true,
    ...p,
  }
}

// As chaves de teste públicas do Turnstile (docs da Cloudflare): a site key
// que sempre passa e o token fixo que o widget dela entrega.
export const SITE_KEY_DO_TURNSTILE = '1x00000000000000000000AA'
export const TOKEN_DO_TURNSTILE = 'XXXX.DUMMY.TOKEN.XXXX'

export function me(p: Partial<z.input<typeof Me>> = {}): z.input<typeof Me> {
  return {
    id: 'u1',
    email: 'dono@exemplo.com',
    totp_enabled: false,
    email_verified: true,
    created_at: '2026-09-01T10:00:00Z',
    ...p,
  }
}

export function pagina(p: Partial<z.input<typeof PaginaDeStatus>> = {}): z.input<typeof PaginaDeStatus> {
  return {
    id: 'pagina-1',
    slug: 'minha',
    title: 'Minha',
    published: true,
    allow_subscriptions: false,
    active_subscriber_count: 0,
    email_enabled: true,
    items: [{ target_id: 'alvo-1', display_name: 'API', group_name: '' }],
    public_url: 'http://localhost/p/minha',
    created_at: '2026-09-20T10:00:00Z',
    ...p,
  }
}

export function projeto(p: Partial<z.input<typeof Projeto>> = {}): z.input<typeof Projeto> {
  return {
    id: 'proj-padrao',
    name: 'Padrão',
    is_default: true,
    role: 'owner',
    created_at: '2026-09-01T10:00:00Z',
    pending_titular: false,
    ...p,
  }
}

export function membro(p: Partial<z.input<typeof Membro>> = {}): z.input<typeof Membro> {
  return {
    user_id: 'usr-1',
    email: 'pessoa@exemplo.com',
    role: 'viewer',
    is_titular: false,
    pending_titular: false,
    joined_at: '2026-09-10T10:00:00Z',
    ...p,
  }
}

export function convite(p: Partial<z.input<typeof Convite>> = {}): z.input<typeof Convite> {
  return {
    id: 'conv-1',
    email: 'convidada@exemplo.com',
    role: 'member',
    created_at: '2026-09-20T10:00:00Z',
    expires_at: '2026-09-27T10:00:00Z',
    ...p,
  }
}

export function previaDaExclusao(p: Partial<z.input<typeof PreviaDaExclusao>> = {}): z.input<typeof PreviaDaExclusao> {
  return { operator: false, blocking_projects: [], projects_to_delete: [], ...p }
}

export function discordStatus(p: Partial<z.input<typeof DiscordStatus>> = {}): z.input<typeof DiscordStatus> {
  return {
    enabled: true, state: 'unlinked', display_name: '', last_result: '',
    confirmed_at: null, retry_at: null, invite_url: 'https://discord.gg/stillon', ...p,
  }
}

export function resumoDeSLA(p: Partial<z.input<typeof ResumoDeSLA>> = {}): z.input<typeof ResumoDeSLA> {
  return {
    targets_total: 4,
    targets_up: 3,
    open_incidents: 1,
    uptime_24h: 0.9993,
    uptime_7d: 0.9995,
    uptime_30d: 0.9998,
    p50_24h_ms: 112,
    p95_24h_ms: 245,
    ...p,
  }
}

export function atualizacaoDeStatus(p: Partial<z.input<typeof AtualizacaoDeStatus>> = {}): z.input<typeof AtualizacaoDeStatus> {
  return {
    id: 'upd-1',
    incident_id: 'inc-1',
    maintenance_id: null,
    status: 'investigating',
    body: 'Analisando a instabilidade.',
    created_at: '2026-09-24T11:10:00Z',
    ...p,
  }
}

export function manutencao(p: Partial<z.input<typeof Manutencao>> = {}): z.input<typeof Manutencao> {
  return {
    id: 'mw-1',
    title: 'Atualização do banco',
    message: 'Breve indisponibilidade durante a janela.',
    starts_at: '2026-09-24T13:00:00Z',
    ends_at: '2026-09-24T14:00:00Z',
    scope: 'all',
    target_ids: [],
    updates: [],
    created_at: '2026-09-24T10:00:00Z',
    ...p,
  }
}
