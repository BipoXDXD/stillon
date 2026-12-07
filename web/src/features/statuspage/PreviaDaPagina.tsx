import { Circle, CircleDashed, Triangle, X, type LucideIcon } from 'lucide-react'
import { SeloDeEstado } from '@/components/SeloDeEstado'
import type { EstadoAlvo } from '@/lib/api/schemas'
import { estadoExibido } from '@/lib/estado'
import { cn } from '@/lib/utils'
import { faixaDaPagina } from './faixa'

// estado null: o alvo não está no resumo (apagado, ou o resumo ainda não chegou).
export type ItemDaPrevia = {
  readonly id: string
  readonly nome: string
  readonly grupo?: string
  readonly estado: EstadoAlvo | null
  readonly ativo: boolean
}

// Sem o resumo, a prévia não sabe o estado de nenhum alvo: carregando, a
// faixa não aparece; com erro, ela diz que o estado não carregou. Afirmar
// "sem dados recentes" nos dois casos seria falso.
export type EstadoDoResumo = 'carregando' | 'erro' | 'pronto'

// Alinhado a FaixaDeEstado.tsx: fundo 100, ícone em círculo superfície,
// título em texto e detalhe no tom 700 do mesmo matiz (tokens.test.ts).
const VISUAL_DA_FAIXA: Record<EstadoAlvo, { Icone: LucideIcon; fundo: string; cor: string; secundario: string }> = {
  up: { Icone: Circle, fundo: 'bg-no-ar-100', cor: 'text-no-ar', secundario: 'text-no-ar-700' },
  degraded: { Icone: Triangle, fundo: 'bg-degradado-100', cor: 'text-degradado', secundario: 'text-degradado-700' },
  down: { Icone: X, fundo: 'bg-fora-100', cor: 'text-fora', secundario: 'text-fora-700' },
  unknown: { Icone: CircleDashed, fundo: 'bg-sem-dados-100', cor: 'text-sem-dados', secundario: 'text-sem-dados-700' },
}

function agruparItens(itens: readonly ItemDaPrevia[]) {
  const ordem: { grupo: string; itens: ItemDaPrevia[] }[] = []
  const mapa = new Map<string, number>()
  for (const it of itens) {
    const chave = (it.grupo ?? '').trim()
    let pos = mapa.get(chave)
    if (pos === undefined) {
      pos = ordem.length
      mapa.set(chave, pos)
      ordem.push({ grupo: chave, itens: [] })
    }
    ordem[pos]!.itens.push(it)
  }
  const mostrarTitulos = ordem.length > 1 || (ordem.length === 1 && ordem[0]!.grupo !== '')
  return ordem.map((g) => ({
    titulo: mostrarTitulos ? g.grupo || 'Outros' : '',
    itens: g.itens,
  }))
}

// Prévia da página pública: o papel rebaixado (sem borda externa), o
// título em Fraunces, a mesma faixa de estado e um cartão por alvo. A página
// real é HTML do servidor, só acessível depois de publicada, e o painel não
// tem os 90 dias de cada alvo: a barra vira um contorno, e a nota diz o que
// falta.
export function PreviaDaPagina({
  titulo,
  itens,
  resumo,
}: {
  titulo: string
  itens: readonly ItemDaPrevia[]
  resumo: EstadoDoResumo
}) {
  // A página pública não sabe de pausa: alvo pausado ou fora do resumo sai
  // "sem dados" (targetstate.Current), e a faixa segue a mesma regra.
  const faixa = faixaDaPagina(
    itens.map((it) => ({ nome: it.nome || '—', estado: it.ativo && it.estado ? it.estado : 'unknown' })),
  )
  const { Icone, fundo, cor, secundario } = VISUAL_DA_FAIXA[faixa.estado]
  const grupos = agruparItens(itens)
  return (
    <section aria-labelledby="titulo-previa" className="space-y-4 rounded-padrao bg-painel p-4 sm:p-6">
      <h2 id="titulo-previa" className="rotulo-de-grupo font-sans text-apagado">
        Prévia aproximada
      </h2>
      <p className="font-display text-2xl font-semibold">{titulo.trim() || 'Título da página'}</p>
      {resumo === 'pronto' && (
        <div className={cn('flex items-start gap-3 rounded-padrao border border-borda p-4', fundo)}>
          <span className={cn('inline-flex size-8 shrink-0 items-center justify-center rounded-full bg-superficie', cor)}>
            <Icone aria-hidden="true" className="size-4" strokeWidth={2.5} />
          </span>
          <div className="min-w-0 flex-1 space-y-1">
            <p className="font-display text-xl font-semibold text-texto">{faixa.frase}</p>
            {faixa.detalhe && <p className={cn('text-sm', secundario)}>{faixa.detalhe}</p>}
          </div>
        </div>
      )}
      {resumo === 'erro' && (
        <div className="rounded-padrao bg-painel p-4">
          <p className="text-sm text-suave">Não foi possível carregar o estado dos alvos.</p>
        </div>
      )}
      {grupos.map((g, gi) => (
        <div key={g.titulo || gi} className="space-y-3">
          {g.titulo && <h3 className="font-display text-lg font-semibold">{g.titulo}</h3>}
          <ul className="space-y-3">
            {g.itens.map((it) => (
              <li key={it.id} className="space-y-3 rounded-padrao border border-borda bg-superficie p-4 sombra-nivel-1">
                <div className="flex items-start justify-between gap-4">
                  {/* <p>, e não <span>: o overflow-wrap do index.css quebra o
                      nome de 100 caracteres sem espaço (e2e/a11y.spec.ts). */}
                  <p className="min-w-0 font-semibold">{it.nome || '—'}</p>
                  {it.estado ? (
                    <SeloDeEstado estado={estadoExibido(it.estado, it.ativo)} />
                  ) : (
                    <span className="text-suave">—</span>
                  )}
                </div>
                <div aria-hidden="true" className="h-8 rounded-padrao border border-dashed border-borda-controle" />
              </li>
            ))}
          </ul>
        </div>
      ))}
      <p className="text-sm text-suave">As barras dos últimos 90 dias e o histórico de incidentes aparecem na página publicada.</p>
    </section>
  )
}
