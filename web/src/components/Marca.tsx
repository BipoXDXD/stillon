import { Activity } from 'lucide-react'
import { cn } from '@/lib/utils'

// A marca do StillOn (Cohere Clean): emblema circular verde calmo com pulso e
// o nome em Fraunces. O emblema é decorativo; o nome é texto. Normal no
// cabeçalho (20 px), grande na entrada (28 px).
export function Marca({ tamanho = 'normal' }: { tamanho?: 'normal' | 'grande' }) {
  const grande = tamanho === 'grande'
  return (
    <span className="inline-flex items-center gap-2">
      <span
        aria-hidden="true"
        className={cn(
          'inline-flex shrink-0 items-center justify-center rounded-full bg-primaria text-primaria-texto',
          grande ? 'size-8' : 'size-6',
        )}
      >
        <Activity aria-hidden="true" strokeWidth={2.25} className={grande ? 'size-4' : 'size-3'} />
      </span>
      <span className={cn('font-display font-semibold text-texto', grande ? 'text-3xl' : 'text-xl')}>StillOn</span>
    </span>
  )
}
