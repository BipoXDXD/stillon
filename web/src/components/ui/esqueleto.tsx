import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

// Bloco de carregamento alinhado ao @shadcn/skeleton, respeitando
// prefers-reduced-motion e sem cores/raios fora do sistema.
export function Esqueleto({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="esqueleto"
      aria-hidden="true"
      className={cn('animate-pulse rounded-padrao bg-painel motion-reduce:animate-none', className)}
      {...props}
    />
  )
}
