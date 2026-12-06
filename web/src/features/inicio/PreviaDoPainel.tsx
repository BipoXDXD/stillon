import { Circle } from 'lucide-react'
import { useState } from 'react'
import { SeloDeEstado } from '@/components/SeloDeEstado'
import { ControleSegmentado, type OpcaoSegmentada } from '@/components/ui/controle-segmentado'
import type { EstadoExibido } from '@/lib/estado'
import { cn } from '@/lib/utils'

type AbaDaPrevia = 'http' | 'heartbeats' | 'status'
type DiaDeEstado = 'up' | 'degraded' | 'down'

const OPCOES: readonly OpcaoSegmentada<AbaDaPrevia>[] = [
  { valor: 'http', rotulo: 'Monitores' },
  { valor: 'heartbeats', rotulo: 'Heartbeats' },
  { valor: 'status', rotulo: 'Status' },
]

const COR_DA_BARRA: Record<DiaDeEstado, string> = {
  up: 'bg-no-ar',
  degraded: 'bg-degradado',
  down: 'bg-fora',
}

type MonitorIlustrativo = {
  readonly nome: string
  readonly url: string
  readonly estado: EstadoExibido
  readonly latencia: string
  readonly disponibilidade: string
  readonly tls: string
  readonly dias: readonly DiaDeEstado[]
}

const DIAS_ESTAVEIS: readonly DiaDeEstado[] = Array.from({ length: 20 }, () => 'up')
const DIAS_COM_OSCILACAO: readonly DiaDeEstado[] = Array.from({ length: 20 }, (_, i) =>
  i === 14 ? 'degraded' : i === 19 ? 'degraded' : 'up',
)
const DIAS_COM_BREVE_QUEDA: readonly DiaDeEstado[] = Array.from({ length: 20 }, (_, i) =>
  i === 8 ? 'down' : 'up',
)

const MONITORES_HTTP: readonly MonitorIlustrativo[] = [
  {
    nome: 'API de pagamentos',
    url: 'https://api.empresa.com/health',
    estado: 'up',
    latencia: '142 ms',
    disponibilidade: '99,98%',
    tls: 'TLS válido · 68 dias',
    dias: DIAS_ESTAVEIS,
  },
  {
    nome: 'Webhook Stripe',
    url: 'https://hooks.empresa.com/stripe',
    estado: 'degraded',
    latencia: '680 ms',
    disponibilidade: '99,40%',
    tls: 'TLS válido · 68 dias',
    dias: DIAS_COM_OSCILACAO,
  },
  {
    nome: 'Painel web',
    url: 'https://app.empresa.com/',
    estado: 'up',
    latencia: '94 ms',
    disponibilidade: '100,00%',
    tls: 'TLS válido · 41 dias',
    dias: DIAS_ESTAVEIS,
  },
  {
    nome: 'Worker de fila',
    url: 'https://fila.empresa.com/ready',
    estado: 'up',
    latencia: '58 ms',
    disponibilidade: '99,95%',
    tls: 'TLS válido · 41 dias',
    dias: DIAS_COM_BREVE_QUEDA,
  },
]

type HeartbeatIlustrativo = {
  readonly nome: string
  readonly periodo: string
  readonly ultimoSinal: string
  readonly estado: EstadoExibido
  readonly rotulo: 'Recebido' | 'Aguardando' | 'Atrasado'
}

const TAREFAS_HEARTBEAT: readonly HeartbeatIlustrativo[] = [
  {
    nome: 'Backup noturno do Postgres',
    periodo: 'A cada 24 h · tolerância 15 min',
    ultimoSinal: 'Último sinal há 3 h',
    estado: 'up',
    rotulo: 'Recebido',
  },
  {
    nome: 'Relatório diário 06:00',
    periodo: 'Todo dia às 06:00 · America/Sao_Paulo',
    ultimoSinal: 'Próximo sinal até 06:10',
    estado: 'unknown',
    rotulo: 'Aguardando',
  },
  {
    nome: 'Limpeza de sessões',
    periodo: 'A cada 1 h · tolerância 10 min',
    ultimoSinal: 'Sem sinal há 1 h 18 min',
    estado: 'down',
    rotulo: 'Atrasado',
  },
  {
    nome: 'Fechamento fiscal diário',
    periodo: 'A cada 24 h · tolerância 30 min',
    ultimoSinal: 'Último sinal há 6 h',
    estado: 'up',
    rotulo: 'Recebido',
  },
]

type ServicoPublico = {
  readonly nome: string
  readonly disponibilidade: string
  readonly dias: readonly DiaDeEstado[]
}

const NOVENTA_DIAS_OK: readonly DiaDeEstado[] = Array.from({ length: 24 }, () => 'up')
const NOVENTA_DIAS_OSCILACAO: readonly DiaDeEstado[] = Array.from({ length: 24 }, (_, i) =>
  i === 11 ? 'degraded' : 'up',
)

const SERVICOS_PUBLICOS: readonly ServicoPublico[] = [
  { nome: 'API pública', disponibilidade: '99,98% no ar', dias: NOVENTA_DIAS_OK },
  { nome: 'Painel web', disponibilidade: '100,00% no ar', dias: NOVENTA_DIAS_OK },
  { nome: 'Processamento assíncrono', disponibilidade: '99,92% no ar', dias: NOVENTA_DIAS_OSCILACAO },
]

function BarrasDiarias({ dias }: { dias: readonly DiaDeEstado[] }) {
  return (
    <div aria-hidden="true" className="flex h-6 items-stretch gap-1">
      {dias.map((dia, indice) => (
        <span key={indice} className={cn('flex-1', COR_DA_BARRA[dia])} />
      ))}
    </div>
  )
}

export function PreviaDoPainel() {
  const [aba, setAba] = useState<AbaDaPrevia>('http')

  return (
    <section
      aria-label="Prévia interativa do StillOn"
      className="space-y-4 rounded-padrao border border-borda bg-superficie-elevada p-4 sombra-nivel-2 sm:p-6"
    >
      <div className="flex flex-wrap items-center justify-between gap-4 border-b border-borda pb-4">
        <div className="min-w-0">
          <p className="font-display text-lg font-semibold text-texto">Projeto produção</p>
          <p className="text-meta text-suave">Visão consolidada de disponibilidade</p>
        </div>
        <ControleSegmentado
          rotulo="Visualização da prévia"
          opcoes={OPCOES}
          valor={aba}
          aoMudar={setAba}
          className="max-w-full"
        />
      </div>

      {aba === 'http' && (
        <ul className="divide-y divide-borda">
          {MONITORES_HTTP.map((m) => (
            <li key={m.nome} className="space-y-2 py-3 first:pt-0 last:pb-0">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <p className="font-semibold text-texto">{m.nome}</p>
                  <p className="truncate text-meta text-suave">{m.url}</p>
                </div>
                <SeloDeEstado estado={m.estado} />
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-meta text-suave">
                <span>
                  Latência: <strong className="font-semibold text-texto">{m.latencia}</strong>
                </span>
                <span>
                  24 h: <strong className="font-semibold text-texto">{m.disponibilidade}</strong>
                </span>
                <span>{m.tls}</span>
              </div>
              <BarrasDiarias dias={m.dias} />
            </li>
          ))}
        </ul>
      )}

      {aba === 'heartbeats' && (
        <ul className="divide-y divide-borda">
          {TAREFAS_HEARTBEAT.map((t) => (
            <li key={t.nome} className="flex flex-wrap items-start justify-between gap-3 py-3 first:pt-0 last:pb-0">
              <div className="min-w-0 flex-1 space-y-1">
                <p className="font-semibold text-texto">{t.nome}</p>
                <p className="text-meta text-suave">
                  {t.periodo} · {t.ultimoSinal}
                </p>
              </div>
              <SeloDeEstado estado={t.estado} texto={t.rotulo} />
            </li>
          ))}
        </ul>
      )}

      {aba === 'status' && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="font-display text-lg font-semibold text-texto">Status do projeto</p>
            <span className="text-meta text-suave">/p/seu-projeto</span>
          </div>
          <div className="flex items-center gap-2 rounded-padrao bg-no-ar-100 p-3 text-no-ar-700">
            <Circle aria-hidden="true" className="size-4 shrink-0" fill="currentColor" />
            <p className="text-sm font-semibold">Todos os sistemas no ar</p>
          </div>
          <ul className="divide-y divide-borda">
            {SERVICOS_PUBLICOS.map((s) => (
              <li key={s.nome} className="space-y-2 py-3 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="font-semibold text-texto">{s.nome}</p>
                  <SeloDeEstado estado="up" />
                </div>
                <BarrasDiarias dias={s.dias} />
                <p className="text-meta text-suave">Últimos 90 dias · {s.disponibilidade}</p>
              </li>
            ))}
          </ul>
          <p className="text-meta text-suave">
            Página pública em HTML puro (~2 KB), atualizada a cada 30 s sem depender de script no navegador.
          </p>
        </div>
      )}

      <p className="border-t border-borda pt-3 text-meta text-suave">
        Exemplo ilustrativo do painel · os dados do seu projeto aparecem em tempo real ao entrar.
      </p>
    </section>
  )
}
