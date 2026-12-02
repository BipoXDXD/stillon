import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

// Estado vazio alinhado ao @shadcn/empty: emblema circular sereno, título,
// descrição curta e ação principal sobre superfície limpa ou painel.
export function EstadoVazio({
  icone,
  titulo,
  descricao,
  acao,
  className,
}: {
  icone: ReactNode
  titulo: ReactNode
  descricao: ReactNode
  acao?: ReactNode
  className?: string
}) {
  return (
    <div
      data-slot="estado-vazio"
      className={cn(
        'flex flex-col items-center justify-center gap-4 rounded-padrao border border-borda bg-superficie px-6 py-12 text-center sombra-nivel-1',
        className,
      )}
    >
      <div
        aria-hidden="true"
        className="inline-flex size-12 items-center justify-center rounded-full bg-primaria-100 text-primaria"
      >
        {icone}
      </div>
      <div className="space-y-2">
        {titulo}
        <p className="mx-auto max-w-prose text-sm text-suave">{descricao}</p>
      </div>
      {acao && <div className="pt-2">{acao}</div>}
    </div>
  )
}
