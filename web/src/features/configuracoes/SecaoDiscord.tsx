import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { Link } from 'react-router'
import { useApi } from '@/app/contexto'
import { useProjetoDaMoldura } from '@/app/projeto'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import { Botao, BotaoQueSome } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Confirmar } from '@/components/ui/dialogo'
import { chaves, useDiscordAccount } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import type { DiscordStatus } from '@/lib/api/schemas'
import { dataHora } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useEnvioUnico } from './useEnvioUnico'

// Ponto de navegação do navegador: o contrato DiscordStart já validou a URL.
export const navegacaoDiscord = { ir: (url: string) => window.location.assign(url) }

const textos: Record<DiscordStatus['state'], string> = {
  unavailable: 'Integração indisponível.',
  unlinked: 'Nenhuma conta Discord vinculada.',
  awaiting_member: 'Entre no servidor para receber o cargo.',
  awaiting_screening: 'Conclua a triagem no Discord.',
  role_pending: 'Aguardando a confirmação do cargo.',
  confirmed: 'Cargo confirmado',
  removal_pending: 'Remoção do cargo pendente.',
  paused: 'Ação temporariamente indisponível.',
}
const resultados: Partial<Record<DiscordStatus['last_result'], string>> = {
  cancelled: 'A autorização foi cancelada. Vincule novamente quando quiser.',
  expired: 'A autorização expirou. Inicie a vinculação novamente.',
  failed: 'Não foi possível autorizar a conta. Inicie a vinculação novamente.',
}

function mensagemDiscord(erro: unknown) {
  if (erro instanceof ApiError) {
    if (erro.code === 'discord_already_linked') return 'Conclua a remoção do vínculo atual antes de vincular novamente.'
    if (erro.code === 'email_not_verified') return 'Confirme seu e-mail antes de vincular o Discord.'
  }
  return mensagemDe(erro)
}

export function SecaoDiscord() {
  const consulta = useDiscordAccount()
  const projeto = useProjetoDaMoldura()
  const api = useApi()
  const qc = useQueryClient()
  const titulo = useRef<HTMLHeadingElement>(null)
  const [erro, setErro] = useState('')
  const [confirmando, setConfirmando] = useState(false)
  const { enviando, enviar } = useEnvioUnico()

  const executar = (acao: () => Promise<void>) => void enviar(async () => {
    setErro('')
    try {
      await acao()
    } catch (e) {
      setConfirmando(false)
      setErro(mensagemDiscord(e))
    }
  })
  const consultaDaConta = () => qc.getQueryCache().find({ queryKey: chaves.discord, exact: true })
  const atualizar = async (pedido: () => Promise<DiscordStatus>) => {
    const origem = consultaDaConta()
    const resposta = await pedido()
    if (!origem || consultaDaConta() !== origem) return
    // Um GET iniciado antes da mutação não pode sobrescrever o 202 recebido.
    await qc.cancelQueries({ queryKey: chaves.discord, exact: true })
    // clear() no logout destrói esta consulta. Uma resposta da conta antiga
    // não pode recriá-la, nem sobrescrever a consulta de uma sessão nova.
    if (origem && consultaDaConta() === origem) qc.setQueryData(chaves.discord, resposta)
  }

  return (
    <section aria-labelledby="t-discord" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 ref={titulo} id="t-discord" tabIndex={-1} className="text-xl">Discord</h2>
      <p className="text-sm text-suave">Vincule sua conta para receber o cargo Verificado no servidor.</p>
      <EstadoDaConsulta consulta={consulta}>
        {(d) => {
          const vinculado = d.state !== 'unlinked' && d.state !== 'unavailable'
          const podeAgir = d.enabled && vinculado && d.state !== 'removal_pending'
          const pendente = d.state === 'role_pending' || d.state === 'removal_pending' || d.state === 'paused'
          const mostrarConvite = d.state === 'awaiting_member' || d.state === 'awaiting_screening'
          return (
            <>
              <output aria-live="polite" aria-atomic="true" className="block space-y-1 text-sm">
                {vinculado && d.display_name && <span className="block break-all font-semibold">{d.display_name}</span>}
                <span className="block font-semibold">{textos[d.state]}</span>
                {d.state === 'unlinked' && resultados[d.last_result] && <span className="block">{resultados[d.last_result]}</span>}
                {d.state === 'confirmed' && d.confirmed_at && <span className="block text-suave">Última confirmação: {dataHora(d.confirmed_at)}.</span>}
                {pendente && d.retry_at && <span className="block text-suave">Nova tentativa: {dataHora(d.retry_at)}.</span>}
                {d.state === 'removal_pending' && <span className="block">Aguarde a remoção terminar antes de vincular outra conta.</span>}
                {d.state === 'paused' && <span className="block">Tente novamente para retomar a verificação ou conclua a remoção do vínculo.</span>}
              </output>
              <div className="flex flex-wrap items-center gap-2">
                {d.enabled && d.state === 'unlinked' && (
                  <BotaoQueSome reserva={titulo} aria-disabled={enviando || undefined} onClick={() => executar(async () => {
                    const origem = consultaDaConta()
                    const inicio = await api.iniciarDiscord()
                    if (origem && consultaDaConta() === origem) navegacaoDiscord.ir(inicio.authorization_url)
                  })}>Vincular Discord</BotaoQueSome>
                )}
                {d.enabled && mostrarConvite && d.invite_url && (
                  <Botao asChild><a href={d.invite_url} target="_blank" rel="noreferrer">{d.state === 'awaiting_member' ? 'Entrar no servidor' : 'Abrir o servidor'}</a></Botao>
                )}
                {podeAgir && (
                  <>
                    <BotaoQueSome reserva={titulo} tipo="secundario" aria-disabled={enviando || undefined}
                      onClick={() => executar(() => atualizar(() => api.verificarDiscord()))}>
                      {d.state === 'paused' ? 'Tentar novamente' : 'Verificar participação'}
                    </BotaoQueSome>
                    <BotaoQueSome reserva={titulo} tipo="terciario" aria-disabled={enviando || undefined}
                      onClick={() => { if (!enviando) setConfirmando(true) }}>Desvincular Discord</BotaoQueSome>
                  </>
                )}
              </div>
            </>
          )
        }}
      </EstadoDaConsulta>
      {erro && <p role="alert" className="text-sm text-perigo">{erro}</p>}
      <div className="space-y-2 border-t border-borda pt-4 text-sm text-suave">
        <p>Os avisos de incidentes são configurados separadamente.</p>
        <p>
          {projeto ? (
            <Link to={`/projects/${encodeURIComponent(projeto.id)}/channels`} className="alvo-de-toque inline-block text-primaria underline underline-offset-4">Configurar alertas em Canais</Link>
          ) : (
            <Link to="/" className="alvo-de-toque inline-block text-primaria underline underline-offset-4">Escolher ou criar projeto</Link>
          )}
        </p>
      </div>
      <Confirmar aberto={confirmando} aoMudar={setConfirmando} titulo="Desvincular Discord?"
        descricao="O cargo será removido do servidor. Aguarde a remoção terminar antes de vincular novamente, mesmo que seja a mesma conta."
        acao="Desvincular" ocupado={enviando} reserva={titulo}
        aoConfirmar={() => executar(async () => {
          await atualizar(() => api.desvincularDiscord())
          setConfirmando(false)
        })} />
    </section>
  )
}
