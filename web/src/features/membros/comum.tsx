import { useEffect, useRef } from 'react'
import { useProjeto } from '@/app/projeto'
import { useMe, useProjetos } from '@/lib/api/consultas'
import type { LimitesDoProjeto } from '@/lib/api/schemas'
import { useEnvioUnico } from '@/features/configuracoes/useEnvioUnico'

export { useEnvioUnico }

// O id de quem vê, para achar a própria linha na equipe.
export function useMeuId(): string | undefined {
  return useMe().data?.id
}

// As cotas do titular do projeto atual (limits do item da lista de
// projetos); a API anterior não as manda.
export function useLimitesDoProjeto(): LimitesDoProjeto | undefined {
  const { id } = useProjeto()
  return useProjetos().data?.items.find((p) => p.id === id)?.limits
}

// O erro do servidor dentro de um diálogo, que continua aberto: o foco vai a
// ele (notas da T12), e o role="alert" o anuncia.
export function ErroNoDialogo({ children }: { children: string | null }) {
  const ref = useRef<HTMLParagraphElement>(null)
  useEffect(() => {
    if (children) ref.current?.focus()
  }, [children])
  if (!children) return null
  return (
    <p
      ref={ref}
      role="alert"
      tabIndex={-1}
      className="rounded-padrao border border-perigo bg-fora-100 p-3 text-sm text-perigo outline-none"
    >
      {children}
    </p>
  )
}
