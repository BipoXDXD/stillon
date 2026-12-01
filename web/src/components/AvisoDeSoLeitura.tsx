import { Lock } from 'lucide-react'
import type { ReactNode } from 'react'

// O modo leitura de uma tela (Canais, Status page) para quem o papel não
// deixa alterar: diz quem altera, com o cadeado como desenho.
export function AvisoDeSoLeitura({ children }: { children: ReactNode }) {
  return (
    <p className="flex items-start gap-2 text-sm text-suave">
      <Lock aria-hidden="true" className="mt-1 size-4 shrink-0" />
      <span>{children}</span>
    </p>
  )
}
