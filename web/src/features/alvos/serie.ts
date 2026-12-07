import { estadoDaHora } from '@/components/Minigrafico'
import type { Check, Hora, Serie } from '@/lib/api/schemas'

// A série do detalhe do alvo em forma de desenho e de texto. Funções puras:
// o Recharts não desenha no jsdom, então o que importa (o que é "fora", o
// resumo em texto) é testado aqui, e o desenho, no E2E.

// Os valores do ?window= do servidor, que calcula o from, na
// ordem em que o painel as mostra. A lista é a fonte do tipo: assim o
// `Record` abaixo é exaustivo e ninguém precisa de `Object.keys(...) as`.
export const ORDEM_DAS_JANELAS = ['1h', '6h', '24h', '7d', '30d', '90d'] as const

export type Janela = (typeof ORDEM_DAS_JANELAS)[number]

// A duração fica como documentação do nome.
export const JANELAS: Record<Janela, number> = {
  '1h': 3_600_000,
  '6h': 6 * 3_600_000,
  '24h': 24 * 3_600_000,
  '7d': 7 * 86_400_000,
  '30d': 30 * 86_400_000,
  '90d': 90 * 86_400_000,
}

export function ehJanela(v: string | null): v is Janela {
  // hasOwn, e não `in`: "toString" está no protótipo de todo objeto.
  return v !== null && Object.hasOwn(JANELAS, v)
}

export type PontoBruto = { t: number; latencia: number | null; fora: number | null }
export type PontoHorario = { t: number; p50: number | null; p95: number | null; faixa: [number, number] | null; uptime: number | null }

// A latência de um check "down" é o tempo até o timeout ou a recusa, não a
// do serviço: ela não entra na linha; o check vira uma
// marca na base do gráfico.
export function pontosBrutos(itens: Check[]): PontoBruto[] {
  return itens.map((c) => ({
    t: new Date(c.checked_at).getTime(),
    latencia: c.status === 'down' ? null : c.latency_ms,
    fora: c.status === 'down' ? 0 : null,
  }))
}

export function pontosHorarios(itens: Hora[]): PontoHorario[] {
  return itens.map((h) => ({
    t: new Date(h.bucket).getTime(),
    p50: h.p50_ms,
    p95: h.p95_ms,
    faixa: h.p50_ms !== null && h.p95_ms !== null ? [h.p50_ms, h.p95_ms] : null,
    uptime: h.total ? h.ok / h.total : null,
  }))
}

// Mais denso que 1 ponto a cada 6 px, o tracejado do p95 vira massa e pesa mais
// que a mediana.
const PX_POR_PONTO_DO_P95 = 6

// Quantas horas viram um ponto do traço. Sem medida, 1: nada a reduzir ainda.
export function pontosPorGrupoDoP95(pontos: number, larguraPx: number): number {
  if (larguraPx <= 0) return 1
  return Math.max(1, Math.ceil((pontos * PX_POR_PONTO_DO_P95) / larguraPx))
}

// p95DoTrecho: o valor do ponto, na chave do trecho do traço a que ele pertence.
export type PontoDoTraco = PontoHorario & { p95DoTrecho: Record<number, number> }

// Só o traço fica aproximado: a faixa, a mediana, o tooltip e a tabela seguem
// com o p95 exato de cada hora.
//
// O Recharts liga todos os nulos de uma série ou nenhum, e aqui eles são de
// dois tipos: as horas entre os pontos do traço, que têm de ser ligadas, e o
// grupo sem nenhum p95, a lacuna real. Cada lacuna abre um trecho novo, e cada
// trecho é uma Line que liga só os próprios pontos.
export function comP95Reduzido(pontos: readonly PontoHorario[], porGrupo: number): PontoDoTraco[] {
  let trecho = 0
  return pontos.map((p, i) => {
    const inicio = i - (i % porGrupo)
    const grupo = pontos.slice(inicio, inicio + porGrupo)
    if (i !== inicio + Math.floor(grupo.length / 2)) return { ...p, p95: null, p95DoTrecho: {} }
    const p95 = medianaDoP95(grupo)
    if (p95 === null) {
      trecho += 1
      return { ...p, p95, p95DoTrecho: {} }
    }
    return { ...p, p95, p95DoTrecho: { [trecho]: p95 } }
  })
}

export function trechosDoP95(pontos: readonly PontoDoTraco[]): number[] {
  return [...new Set(pontos.flatMap((p) => Object.keys(p.p95DoTrecho).map(Number)))]
}

function medianaDoP95(grupo: readonly PontoHorario[]): number | null {
  const valores = grupo.map((p) => p.p95).filter((v): v is number => v !== null).sort((a, b) => a - b)
  return percentil(valores, 0.5)
}

function percentil(ordenados: number[], p: number): number | null {
  if (!ordenados.length) return null
  const i = Math.max(0, Math.ceil(p * ordenados.length) - 1)
  return ordenados[i] ?? null
}

export type FaseDeLatencia = { rotulo: 'DNS' | 'TCP' | 'TLS' | 'TTFB'; ms: number }

// Extrai as fases medidas do check em ordem de execução, omitindo fases ausentes (null).
export function fasesDeLatencia(c: Check | undefined): FaseDeLatencia[] {
  if (!c) return []
  const fases: FaseDeLatencia[] = []
  if (c.dns_ms != null) fases.push({ rotulo: 'DNS', ms: c.dns_ms })
  if (c.tcp_ms != null) fases.push({ rotulo: 'TCP', ms: c.tcp_ms })
  if (c.tls_ms != null) fases.push({ rotulo: 'TLS', ms: c.tls_ms })
  if (c.ttfb_ms != null) fases.push({ rotulo: 'TTFB', ms: c.ttfb_ms })
  return fases
}

export type ResumoDaSerie = { mediana: number | null; p95: number | null; uptime: number | null; amostras: number }

export function resumir(s: Serie): ResumoDaSerie {
  if (s.resolution === 'raw') {
    const bons = s.items.filter((c) => c.status !== 'down').map((c) => c.latency_ms).sort((a, b) => a - b)
    return {
      mediana: percentil(bons, 0.5),
      p95: percentil(bons, 0.95),
      uptime: s.items.length ? bons.length / s.items.length : null,
      amostras: s.items.length,
    }
  }
  const medianas = s.items.map((h) => h.p50_ms).filter((v): v is number => v !== null).sort((a, b) => a - b)
  const p95s = s.items.map((h) => h.p95_ms).filter((v): v is number => v !== null)
  const total = s.items.reduce((n, h) => n + h.total, 0)
  const ok = s.items.reduce((n, h) => n + h.ok, 0)
  return {
    mediana: percentil(medianas, 0.5),
    p95: p95s.length ? Math.max(...p95s) : null,
    uptime: total ? ok / total : null,
    amostras: total,
  }
}

export type Intervalo = { de: number; ate: number }
export type PontoDeLatencia = { t: number; ms: number }

const HORA_MS = 3_600_000
// Sem dois checks para medir o passo, um check fora do ar vale um minuto.
const PASSO_PADRAO_MS = 60_000

// As faixas hachuradas do gráfico (spec do redesign, Telas > 2). Bruta: cada
// check fora do ar vale até o check seguinte (o último, até um passo
// depois). Horária: a hora inteira abaixo de 99% no ar, o "fora" da barra
// de 24 h do painel. Faixas vizinhas se fundem.
export function faixasForaDoAr(s: Serie): Intervalo[] {
  return fundir(s.resolution === 'raw' ? faixasBrutas(s.items) : faixasHorarias(s.items))
}

function faixasBrutas(itens: Check[]): Intervalo[] {
  const marcas = itens.map((c) => ({ t: Date.parse(c.checked_at), fora: c.status === 'down' }))
  const passo = menorPasso(marcas.map((m) => m.t)) ?? PASSO_PADRAO_MS
  return marcas.flatMap((m, i) => (m.fora ? [{ de: m.t, ate: marcas[i + 1]?.t ?? m.t + passo }] : []))
}

function faixasHorarias(itens: Hora[]): Intervalo[] {
  return itens
    .filter((h) => h.total > 0 && estadoDaHora(h) === 'fora')
    .map((h) => {
      const de = Date.parse(h.bucket)
      return { de, ate: de + HORA_MS }
    })
}

function fundir(faixas: Intervalo[]): Intervalo[] {
  const fundidas: Intervalo[] = []
  for (const f of faixas) {
    const ultima = fundidas.at(-1)
    if (ultima !== undefined && ultima.ate >= f.de) ultima.ate = Math.max(ultima.ate, f.ate)
    else fundidas.push({ ...f })
  }
  return fundidas
}

function menorPasso(tempos: readonly number[]): number | null {
  const passos = tempos.slice(1).map((t, i) => t - (tempos[i] ?? t)).filter((d) => d > 0)
  return passos.length ? Math.min(...passos) : null
}

// Os pontos que a escala Y precisa cobrir: a latência dos checks que não
// caíram (bruta) ou o topo da faixa p50–p95 de cada hora (horária).
export function latenciasDaSerie(s: Serie): PontoDeLatencia[] {
  if (s.resolution === 'raw') {
    return s.items.filter((c) => c.status !== 'down').map((c) => ({ t: Date.parse(c.checked_at), ms: c.latency_ms }))
  }
  return s.items.flatMap((h) => {
    const ms = h.p95_ms ?? h.p50_ms
    return ms === null ? [] : [{ t: Date.parse(h.bucket), ms }]
  })
}
