import { useQueryClient } from '@tanstack/react-query'
import { Clock, Ellipsis, KeyRound } from 'lucide-react'
import { useRef, useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { Selo } from '@/components/SeloDeEstado'
import { useAvisar } from '@/components/ui/avisos'
import { Botao, TITULO_DA_TELA } from '@/components/ui/botao'
import { Opcao } from '@/components/ui/campo'
import { Confirmar, Dialogo } from '@/components/ui/dialogo'
import { ConteudoDoMenu, GatilhoDoMenu, ItemDoMenu, Menu } from '@/components/ui/menu'
import { chaves, useChavesDoProjeto } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import type { Membro } from '@/lib/api/schemas'
import { usePode, type PapelConhecido } from '@/lib/permissoes'
import { ErroNoDialogo, useEnvioUnico, useMeuId } from './comum'
import {
  NOME_DO_SELO_DO_TITULAR,
  ORDEM_DOS_PAPEIS,
  PAPEIS,
  SELO_DO_PENDENTE,
  SELO_DO_TITULAR,
  dataPorExtenso,
  rotuloDoPapel,
} from './rotulos'

// A equipe, o titular primeiro (ordem do servidor). O menu "⋯" (D6-4) é de
// quem gerencia a equipe, e a linha do titular não tem: ele não sai nem
// perde o papel. Na própria linha, só "Mudar papel…": sair é a seção
// "Sair do projeto".
export function ListaDeMembros({ membros }: { membros: Membro[] }) {
  const gerencia = usePode('manage_members')
  const meuId = useMeuId()
  const [mudando, setMudando] = useState<Membro | null>(null)
  // Quem sai fica no estado enquanto a confirmação fecha (o e-mail continua
  // no título durante a animação).
  const [removendo, setRemovendo] = useState<Membro | null>(null)
  const [confirmando, setConfirmando] = useState(false)
  return (
    <>
      <div aria-hidden="true" className="hidden grid-cols-[1fr_9rem_11rem_2.75rem] gap-4 px-3 text-meta text-apagado sm:grid">
        <span>Pessoa</span>
        <span>Papel</span>
        <span>Na equipe</span>
      </div>
      <ul aria-label="Pessoas da equipe" className="divide-y divide-borda rounded-padrao border border-borda">
        {membros.map((m) => {
          const eu = m.user_id === meuId
          return (
            <li key={m.user_id} className="grid gap-1 p-3 sm:grid-cols-[1fr_9rem_11rem_2.75rem] sm:items-center sm:gap-4">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="min-w-0 break-all font-semibold">{m.email}</span>
                {eu && <span className="text-sm text-suave">(você)</span>}
                {m.is_titular && (
                  <Selo tom="primaria" Icone={KeyRound}>
                    <span aria-hidden="true">{SELO_DO_TITULAR}</span>
                    <span className="sr-only">{NOME_DO_SELO_DO_TITULAR}</span>
                  </Selo>
                )}
                {m.pending_titular && (
                  <Selo tom="sem-dados" Icone={Clock}>
                    {SELO_DO_PENDENTE}
                  </Selo>
                )}
              </div>
              <span className="text-sm">{rotuloDoPapel(m.role)}</span>
              <span className="text-sm text-suave">desde {dataPorExtenso(m.joined_at)}</span>
              <div className="sm:justify-self-end">
                {gerencia && !m.is_titular && (
                  <Menu>
                    <GatilhoDoMenu asChild>
                      <Botao tipo="terciario" tamanho="icone" aria-label={`Ações para ${m.email}`}>
                        <Ellipsis aria-hidden="true" className="size-4" />
                      </Botao>
                    </GatilhoDoMenu>
                    <ConteudoDoMenu align="end">
                      <ItemDoMenu onSelect={() => setMudando(m)}>Mudar papel…</ItemDoMenu>
                      {!eu && (
                        <ItemDoMenu
                          onSelect={() => {
                            setRemovendo(m)
                            setConfirmando(true)
                          }}
                        >
                          Remover da equipe…
                        </ItemDoMenu>
                      )}
                    </ConteudoDoMenu>
                  </Menu>
                )}
              </div>
            </li>
          )
        })}
      </ul>
      {mudando && <DialogoMudarPapel membro={mudando} aoFechar={() => setMudando(null)} />}
      <ConfirmarRemocao membro={removendo} aberto={confirmando} aoMudar={setConfirmando} />
    </>
  )
}

function DialogoMudarPapel({ membro, aoFechar }: { membro: Membro; aoFechar: () => void }) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const meuId = useMeuId()
  const envio = useEnvioUnico()
  const atual = membro.role === 'desconhecido' ? undefined : membro.role
  const [papel, setPapel] = useState<PapelConhecido | undefined>(atual)
  const [erro, setErro] = useState<string | null>(null)

  const salvar = () =>
    envio.enviar(async () => {
      // "Salvar papel" só envia se mudou.
      if (!papel || papel === atual) return aoFechar()
      setErro(null)
      try {
        await api.mudarPapel(membro.user_id, papel)
      } catch (e) {
        setErro(mensagemDe(e))
        return
      }
      await qc.invalidateQueries({ queryKey: chave.membros })
      // Quem muda o próprio papel muda o que o painel mostra (e os convites
      // que ele assinou podem ter caído).
      if (membro.user_id === meuId) await qc.invalidateQueries({ queryKey: chaves.projetos })
      void qc.invalidateQueries({ queryKey: chave.convites })
      aoFechar()
      avisar(`Papel de ${membro.email} mudou para ${PAPEIS[papel].rotulo}.`)
    })

  return (
    <Dialogo
      aberto
      aoMudar={(v) => {
        if (!v) aoFechar()
      }}
      titulo={`Papel de ${membro.email}`}
      travado={envio.enviando}
      reserva={TITULO_DA_TELA}
    >
      <form
        noValidate
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void salvar()
        }}
      >
        <fieldset className="space-y-1">
          <legend className="sr-only">Papel</legend>
          {ORDEM_DOS_PAPEIS.map((p) => (
            <Opcao key={p} name="papel" value={p} checked={papel === p} onChange={() => setPapel(p)} className="items-start py-2">
              <span>
                <span className="block font-semibold">{PAPEIS[p].rotulo}</span>
                <span className="block text-suave">{PAPEIS[p].descricao}</span>
              </span>
            </Opcao>
          ))}
        </fieldset>
        {membro.pending_titular && papel !== 'owner' && (
          <p className="text-sm">Ao mudar o papel, a proposta de titularidade para esta pessoa é cancelada.</p>
        )}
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
            {envio.enviando ? 'Salvando…' : 'Salvar papel'}
          </Botao>
        </div>
      </form>
    </Dialogo>
  )
}

function ConfirmarRemocao({
  membro,
  aberto,
  aoMudar,
}: {
  membro: Membro | null
  aberto: boolean
  aoMudar: (v: boolean) => void
}) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const { nome } = useProjeto()
  const [ocupado, setOcupado] = useState(false)
  const emVoo = useRef(false)

  const remover = async () => {
    if (!membro || emVoo.current) return
    emVoo.current = true
    setOcupado(true)
    try {
      await api.removerMembro(membro.user_id)
      await qc.invalidateQueries({ queryKey: chave.membros })
      void qc.invalidateQueries({ queryKey: chave.convites })
      aoMudar(false)
      avisar(`${membro.email} saiu da equipe.`)
    } catch (e) {
      aoMudar(false)
      avisar(mensagemDe(e), 'erro')
    } finally {
      emVoo.current = false
      setOcupado(false)
    }
  }

  return (
    <Confirmar
      aberto={aberto}
      aoMudar={aoMudar}
      titulo={`Remover ${membro?.email ?? ''} da equipe?`}
      descricao={`A pessoa perde o acesso a ${nome} na hora. Os canais de e-mail que ela criou aqui são desligados; monitores e o resto continuam.`}
      acao="Remover"
      aoConfirmar={() => void remover()}
      ocupado={ocupado}
      reserva={TITULO_DA_TELA}
    />
  )
}
