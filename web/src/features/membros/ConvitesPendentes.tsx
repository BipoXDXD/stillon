import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao, TITULO_DA_TELA } from '@/components/ui/botao'
import { Confirmar } from '@/components/ui/dialogo'
import { useChavesDoProjeto } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import type { Convite } from '@/lib/api/schemas'
import { podeConvidarComo } from '@/lib/permissoes'
import { diaPorExtenso, rotuloDoPapel, vencimento } from './rotulos'

// Os convites pendentes, de Gestor e Administrador. Reenviar é o mesmo POST
// (o link anterior morre); revogar pede confirmação. Um convite de papel que
// quem vê não pode dar (o Gestor diante do convite de um Gestor) não tem
// botões: o servidor recusaria.
export function ConvitesPendentes({ convites, agora }: { convites: Convite[]; agora: Date }) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const { papel } = useProjeto()
  // O convite fica no estado enquanto o diálogo fecha: o e-mail continua no
  // título durante a animação.
  const [alvo, setAlvo] = useState<Convite | null>(null)
  const [confirmando, setConfirmando] = useState(false)
  const [ocupado, setOcupado] = useState(false)
  const [reenviando, setReenviando] = useState<string | null>(null)
  const emVoo = useRef(false)

  const reenviar = async (c: Convite) => {
    if (emVoo.current || c.role === 'desconhecido') return
    emVoo.current = true
    setReenviando(c.id)
    try {
      await api.convidar({ email: c.email, role: c.role })
      avisar(`Convite reenviado para ${c.email}. O link anterior deixou de funcionar.`)
    } catch (e) {
      avisar(mensagemDe(e), 'erro')
    } finally {
      emVoo.current = false
      setReenviando(null)
      void qc.invalidateQueries({ queryKey: chave.convites })
    }
  }

  const revogar = async () => {
    if (!alvo || emVoo.current) return
    emVoo.current = true
    setOcupado(true)
    try {
      await api.revogarConvite(alvo.id)
      await qc.invalidateQueries({ queryKey: chave.convites })
      setConfirmando(false)
      avisar('Convite revogado.')
    } catch (e) {
      setConfirmando(false)
      avisar(mensagemDe(e), 'erro')
    } finally {
      emVoo.current = false
      setOcupado(false)
    }
  }

  if (convites.length === 0) return null
  return (
    <div className="space-y-3 border-t border-borda pt-4">
      <h3 className="font-semibold">Convites pendentes</h3>
      <ul aria-label="Convites pendentes" className="divide-y divide-borda">
        {convites.map((c) => (
          <li key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-3 first:pt-0 last:pb-0">
            <span className="min-w-0 flex-1 break-all font-semibold">{c.email}</span>
            <span className="text-sm">{rotuloDoPapel(c.role)}</span>
            <span className="text-sm text-suave">
              enviado em {diaPorExtenso(c.created_at)} · {vencimento(c.expires_at, agora)}
            </span>
            {c.role !== 'desconhecido' && podeConvidarComo(papel, c.role) && (
              <span className="flex gap-1">
                <Botao tipo="terciario" tamanho="pequeno" aria-label={`Reenviar convite para ${c.email}`}
                  aria-disabled={reenviando === c.id || undefined}
                  onClick={() => void reenviar(c)}>
                  Reenviar
                </Botao>
                <Botao tipo="terciario" tamanho="pequeno" aria-label={`Revogar convite de ${c.email}`} onClick={() => {
                    setAlvo(c)
                    setConfirmando(true)
                  }}>
                  Revogar
                </Botao>
              </span>
            )}
          </li>
        ))}
      </ul>
      <Confirmar
        aberto={confirmando}
        aoMudar={setConfirmando}
        titulo={`Revogar o convite de ${alvo?.email ?? ''}?`}
        descricao="O link enviado deixa de funcionar e a vaga fica livre."
        acao="Revogar convite"
        aoConfirmar={() => void revogar()}
        ocupado={ocupado}
        reserva={TITULO_DA_TELA}
      />
    </div>
  )
}
