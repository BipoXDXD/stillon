import { Esqueleto } from '@/components/ui/esqueleto'
import { useResumoDeSLA, useSemRede } from '@/lib/api/consultas'
import { milissegundos, porcento } from '@/lib/format'

function formatarUptime(valor: number | null): string {
  return valor === null ? '—' : porcento(valor)
}

function formatarLatencia(p50: number | null, p95: number | null): string {
  if (p50 === null && p95 === null) return '—'
  return `${milissegundos(p50)} / ${milissegundos(p95)}`
}

function Metrica({ rotulo, valor }: { rotulo: string; valor: string }) {
  return (
    <div className="flex flex-col gap-1 py-2 first:pt-0 last:pb-0 sm:px-4 sm:py-0 sm:first:pl-0 sm:last:pr-0">
      <dt className="text-meta text-apagado">{rotulo}</dt>
      <dd className="text-lg font-semibold tabular-nums text-texto">{valor}</dd>
    </div>
  )
}

// Faixa única de SLA e latência dos alvos HTTP ativos do projeto.
// Degrada em silêncio durante o carregamento inicial ou em caso de falha para
// nunca esconder a tabela de monitores.
export function FaixaDeSLA() {
  const consulta = useResumoDeSLA()
  const semRede = useSemRede()
  if (consulta.isPending && !semRede) {
    return (
      <div
        aria-hidden="true"
        className="rounded-padrao border border-borda bg-superficie p-4 sombra-nivel-1"
      >
        <Esqueleto className="h-12" />
      </div>
    )
  }
  const dados = consulta.data
  if (!dados) return null

  return (
    <section
      aria-label="Resumo de SLA do projeto"
      className="rounded-padrao border border-borda bg-superficie p-4 sombra-nivel-1"
    >
      <dl className="grid grid-cols-1 divide-y divide-borda sm:grid-cols-4 sm:divide-x sm:divide-y-0">
        <Metrica rotulo="Uptime 24 h" valor={formatarUptime(dados.uptime_24h)} />
        <Metrica rotulo="7 dias" valor={formatarUptime(dados.uptime_7d)} />
        <Metrica rotulo="30 dias" valor={formatarUptime(dados.uptime_30d)} />
        <Metrica rotulo="P50 / P95 (24 h)" valor={formatarLatencia(dados.p50_24h_ms, dados.p95_24h_ms)} />
      </dl>
    </section>
  )
}
