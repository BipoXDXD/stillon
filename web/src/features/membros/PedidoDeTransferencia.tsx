import { useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { BotaoQueSome, TITULO_DA_TELA } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { chaves, useChavesDoProjeto } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import { cn } from '@/lib/utils'
import { useEnvioUnico } from './comum'

// Os tetos no aceite, ditos a quem recebe: a cota que estoura é a dele. O
// texto global de cada código é o de quem cria (decisoes.md, seção da faixa).
const DO_RECEBEDOR: Record<string, string> = {
  project_limit_reached:
    'Você já está no limite de projetos da sua conta. Exclua ou transfira um dos seus projetos e tente de novo.',
  target_limit_reached:
    'Os alvos deste projeto passariam do limite da sua conta. Apague alvos dos seus projetos, ou peça ao titular que apague alguns deste, e tente de novo.',
  heartbeat_limit_reached:
    'Os heartbeats deste projeto passariam do limite da sua conta. Apague heartbeats dos seus projetos, ou peça ao titular que apague alguns deste, e tente de novo.',
  channel_limit_reached:
    'Os canais deste projeto passariam do limite da sua conta. Apague canais dos seus projetos, ou peça ao titular que apague alguns deste, e tente de novo.',
  content_rule_host_limit_reached:
    'As regras de conteúdo deste projeto passariam do limite por host da sua conta. Tire regras de conteúdo dos seus alvos, ou peça ao titular que tire algumas deste, e tente de novo.',
  member_limit_reached:
    'A equipe deste projeto passa do limite de membros da sua conta. Peça ao titular que remova alguém ou revogue convites, e tente de novo.',
}

const PROPOSTA_VENCIDA = 'Esta proposta não vale mais. O titular pode tê-la cancelado.'

function mensagemDoAceite(e: unknown): string {
  if (e instanceof ApiError) {
    const doRecebedor = DO_RECEBEDOR[e.code]
    if (doRecebedor) return doRecebedor
  }
  return mensagemDe(e)
}

// A faixa da D6-6: a titularidade foi proposta a quem vê. Fica no topo de
// toda tela do projeto, em superfície limpa com emblema circular da marca, e
// não rouba o foco ao aparecer.
export function PedidoDeTransferencia() {
  const { nome, transferenciaPendente } = useProjeto()
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const envio = useEnvioUnico()
  const [acao, setAcao] = useState<'aceitar' | 'recusar' | null>(null)
  const [erro, setErro] = useState<string | null>(null)

  if (!transferenciaPendente) return null

  const reler = async () => {
    await qc.invalidateQueries({ queryKey: chaves.projetos })
    void qc.invalidateQueries({ queryKey: chave.membros })
  }

  // A proposta que não vale mais (403/404) some ao reler os projetos, e a
  // faixa desmonta junto: o aviso vai para os avisos da tela, que ficam. Os
  // outros erros ficam na faixa, que continua.
  const falhou = async (e: unknown) => {
    if (e instanceof ApiError && (e.status === 403 || e.status === 404)) {
      avisar(PROPOSTA_VENCIDA, 'erro')
      await reler()
      return
    }
    setErro(mensagemDoAceite(e))
  }

  const aceitar = () =>
    envio.enviar(async () => {
      setAcao('aceitar')
      setErro(null)
      try {
        await api.aceitarTransferencia()
      } catch (e) {
        await falhou(e)
        return
      } finally {
        setAcao(null)
      }
      await reler()
      avisar(`Titularidade aceita. Agora você é titular de ${nome}.`)
    })

  const recusar = () =>
    envio.enviar(async () => {
      setAcao('recusar')
      setErro(null)
      try {
        await api.cancelarTransferencia()
      } catch (e) {
        await falhou(e)
        return
      } finally {
        setAcao(null)
      }
      await reler()
      avisar('Proposta recusada.')
    })

  return (
    <section
      aria-label="Proposta de titularidade"
      className={cn(estiloDeCartao, 'flex flex-col gap-4 sm:flex-row sm:items-start')}
    >
      <span
        aria-hidden="true"
        className="inline-flex size-10 shrink-0 items-center justify-center rounded-full bg-primaria-100 text-primaria"
      >
        <KeyRound className="size-5" />
      </span>
      <div className="min-w-0 flex-1 space-y-3">
        <p>
          <strong className="font-semibold">A titularidade de {nome} foi proposta a você.</strong> Ao aceitar, os monitores, heartbeats e canais deste
          projeto passam a contar na sua cota.
        </p>
        {erro && (
          <p role="alert" className="text-sm text-perigo">
            {erro}
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <BotaoQueSome tipo="secundario" reserva={TITULO_DA_TELA} aria-disabled={envio.enviando || undefined} onClick={() => void aceitar()}>
            {acao === 'aceitar' ? 'Aceitando…' : 'Aceitar titularidade'}
          </BotaoQueSome>
          <BotaoQueSome tipo="terciario" reserva={TITULO_DA_TELA} aria-disabled={envio.enviando || undefined} onClick={() => void recusar()}>
            Recusar
          </BotaoQueSome>
        </div>
      </div>
    </section>
  )
}
