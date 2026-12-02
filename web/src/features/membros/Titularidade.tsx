import { useQueryClient } from '@tanstack/react-query'
import { ArrowRightLeft } from 'lucide-react'
import { useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao, BotaoQueSome, TITULO_DA_TELA } from '@/components/ui/botao'
import { Opcao } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Dialogo } from '@/components/ui/dialogo'
import { useChavesDoProjeto } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import type { Membro } from '@/lib/api/schemas'
import { cn } from '@/lib/utils'
import { ErroNoDialogo, useEnvioUnico, useMeuId } from './comum'
import { dataPorExtenso } from './rotulos'

// A seção Titularidade, dos Administradores (id="titularidade": o link da
// exclusão de conta). O titular propõe a outro Administrador e pode cancelar;
// o Administrador que não é titular só lê quem é. O pedido de quem recebe é a
// faixa (PedidoDeTransferencia), em toda tela do projeto.
export function Titularidade({ membros }: { membros: Membro[] }) {
  const meuId = useMeuId()
  const { padrao } = useProjeto()
  const titular = membros.find((m) => m.is_titular)
  const souTitular = titular !== undefined && titular.user_id === meuId
  const pendente = membros.find((m) => m.pending_titular)
  const destinos = membros.filter((m) => m.role === 'owner' && !m.is_titular)

  let corpo
  if (!souTitular) {
    corpo = titular && <p>{titular.email} é titular deste projeto: os monitores dele contam na cota dessa pessoa.</p>
  } else {
    corpo = (
      <>
        <p>
          Você é titular deste projeto: os monitores, heartbeats e canais dele contam na sua cota. Para sair do projeto ou
          excluir sua conta, transfira antes a titularidade a outro Administrador.
        </p>
        {padrao ? (
          <p className="text-suave">O Projeto padrão não pode ser transferido.</p>
        ) : pendente ? (
          <PropostaFeita pendente={pendente} />
        ) : destinos.length === 0 ? (
          <p className="text-suave">Para transferir, dê antes o papel de Administrador a alguém da equipe.</p>
        ) : (
          <Transferir destinos={destinos} />
        )}
      </>
    )
  }

  return (
    <section aria-labelledby="titularidade" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="titularidade" className="font-display text-xl font-semibold">
        Titularidade
      </h2>
      {corpo}
    </section>
  )
}

function PropostaFeita({ pendente }: { pendente: Membro }) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const envio = useEnvioUnico()
  const cancelar = () =>
    envio.enviar(async () => {
      try {
        await api.cancelarTransferencia()
      } catch (e) {
        avisar(mensagemDe(e), 'erro')
        return
      }
      await qc.invalidateQueries({ queryKey: chave.membros })
      avisar('Proposta cancelada.')
    })
  return (
    <div className="flex flex-wrap items-center gap-3">
      <p className="min-w-0 flex-1">
        Você propôs a titularidade a {pendente.email}. Até essa pessoa aceitar, você continua titular.
      </p>
      {/* Sem confirmação: dá para propor de novo. */}
      <BotaoQueSome tipo="terciario" reserva={TITULO_DA_TELA} aria-disabled={envio.enviando || undefined} onClick={() => void cancelar()}>
        Cancelar proposta
      </BotaoQueSome>
    </div>
  )
}

function Transferir({ destinos }: { destinos: Membro[] }) {
  const [aberto, setAberto] = useState(false)
  return (
    <>
      <Botao tipo="secundario" className="self-start" onClick={() => setAberto(true)}>
        <ArrowRightLeft aria-hidden="true" className="size-4" />
        Transferir titularidade
      </Botao>
      {aberto && <DialogoTransferir destinos={destinos} aoFechar={() => setAberto(false)} />}
    </>
  )
}

function DialogoTransferir({ destinos, aoFechar }: { destinos: Membro[]; aoFechar: () => void }) {
  const { nome } = useProjeto()
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const envio = useEnvioUnico()
  const [escolhido, setEscolhido] = useState<string | undefined>()
  const [erro, setErro] = useState<string | null>(null)

  const propor = () =>
    envio.enviar(async () => {
      const alvo = destinos.find((m) => m.user_id === escolhido)
      if (!alvo) {
        setErro('Escolha um Administrador do projeto.')
        return
      }
      setErro(null)
      try {
        await api.proporTransferencia(alvo.user_id)
      } catch (e) {
        setErro(mensagemDe(e))
        return
      }
      await qc.invalidateQueries({ queryKey: chave.membros })
      aoFechar()
      avisar(`Proposta enviada a ${alvo.email}.`)
    })

  return (
    <Dialogo
      aberto
      aoMudar={(v) => {
        if (!v) aoFechar()
      }}
      titulo="Transferir titularidade"
      descricao={`Quem aceitar passa a ser titular de ${nome}: os monitores, heartbeats e canais do projeto passam a contar na cota dessa pessoa. Você continua como Administrador.`}
      travado={envio.enviando}
      reserva={TITULO_DA_TELA}
    >
      <form
        noValidate
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void propor()
        }}
      >
        <fieldset className="space-y-1" aria-describedby="ajuda-transferir">
          <legend className="text-sm font-semibold">Para quem</legend>
          {destinos.map((m) => (
            <Opcao
              key={m.user_id}
              name="destino"
              value={m.user_id}
              checked={escolhido === m.user_id}
              onChange={() => setEscolhido(m.user_id)}
              className="items-start py-2"
            >
              <span>
                <span className="block break-all font-semibold">{m.email}</span>
                <span className="block text-suave">Administrador desde {dataPorExtenso(m.joined_at)}</span>
              </span>
            </Opcao>
          ))}
        </fieldset>
        <p id="ajuda-transferir" className="text-sm text-suave">
          Só Administradores podem receber. A transferência só vale depois que a pessoa aceitar.
        </p>
        <ErroNoDialogo>{erro}</ErroNoDialogo>
        <div className="flex justify-end gap-2">
          <Botao
            tipo="secundario"
            aria-disabled={envio.enviando || undefined}
            onClick={() => {
              if (!envio.enviando) aoFechar()
            }}
          >
            Cancelar
          </Botao>
          <Botao type="submit" aria-disabled={envio.enviando || undefined}>
            {envio.enviando ? 'Enviando…' : 'Propor transferência'}
          </Botao>
        </div>
      </form>
    </Dialogo>
  )
}
