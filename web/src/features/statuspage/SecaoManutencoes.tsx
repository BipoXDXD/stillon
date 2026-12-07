import { useQueryClient } from '@tanstack/react-query'
import { useId, useRef, useState, type FormEvent } from 'react'
import { useApiDoProjeto } from '@/app/projeto'
import { AvisoDeSoLeitura } from '@/components/AvisoDeSoLeitura'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { AreaDeTexto, CaixaDeMarcar, Campo, Entrada, ErroDoFormulario, Opcao, Selecao } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Confirmar } from '@/components/ui/dialogo'
import type { StatusAtualizacaoManutencao } from '@/lib/api/cliente'
import { useChavesDoProjeto, useManutencoes } from '@/lib/api/consultas'
import { ApiError, naoEncontrado } from '@/lib/api/http'
import { mensagemDe, mensagemDoCampo, textoDaAtualizacao } from '@/lib/api/mensagens'
import type { Alvo, Manutencao } from '@/lib/api/schemas'
import { dataHora } from '@/lib/format'
import { usePode } from '@/lib/permissoes'
import { MENSAGEM_INVISIVEL, temInvisivel } from '@/lib/rotulo'
import { cn } from '@/lib/utils'

function situacaoDaManutencao(m: Manutencao, agora: Date): { texto: string; classe: string } {
  const inicio = new Date(m.starts_at).getTime()
  const fim = new Date(m.ends_at).getTime()
  const t = agora.getTime()
  if (t >= inicio && t < fim) {
    return { texto: 'Em andamento', classe: 'bg-degradado-100 text-degradado-700' }
  }
  if (t < inicio) {
    return { texto: 'Agendada', classe: 'bg-primaria-100 text-primaria' }
  }
  return { texto: 'Encerrada', classe: 'bg-sem-dados-100 text-sem-dados-700' }
}

function CompositorDeUpdate({
  manutencaoId,
  aoConcluir,
  aoFechar,
}: {
  manutencaoId: string
  aoConcluir: () => Promise<void>
  aoFechar: () => void
}) {
  const api = useApiDoProjeto()
  const avisar = useAvisar()
  const [status, setStatus] = useState<StatusAtualizacaoManutencao>('in_progress')
  const [body, setBody] = useState('')
  const [erroBody, setErroBody] = useState<string>()
  const [erroTopo, setErroTopo] = useState<string | null>(null)
  const [enviando, setEnviando] = useState(false)

  async function enviar(e: FormEvent) {
    e.preventDefault()
    setErroTopo(null)
    setErroBody(undefined)
    const limpo = body.trim()
    if (!limpo) {
      setErroBody('Obrigatório.')
      return
    }
    if ([...limpo].length > 2000) {
      setErroBody('Até 2000 caracteres.')
      return
    }
    if (temInvisivel(limpo)) {
      setErroBody(MENSAGEM_INVISIVEL)
      return
    }
    setEnviando(true)
    try {
      await api.publicarAtualizacaoDaManutencao(manutencaoId, { status, body: limpo })
      await aoConcluir()
      avisar('Atualização publicada.')
      aoFechar()
    } catch (err) {
      if (naoEncontrado(err)) {
        avisar('Esta manutenção já foi cancelada.')
        await aoConcluir()
        aoFechar()
      } else if (err instanceof ApiError && err.fields.length) {
        for (const fe of err.fields) {
          if (fe.field === 'body') setErroBody(mensagemDoCampo(fe.field, fe.reason))
          else setErroTopo(mensagemDoCampo(fe.field, fe.reason))
        }
      } else {
        setErroTopo(mensagemDe(err))
      }
    } finally {
      setEnviando(false)
    }
  }

  return (
    <form noValidate onSubmit={(e) => void enviar(e)} className="space-y-3 border-t border-borda pt-4">
      <ErroDoFormulario>{erroTopo}</ErroDoFormulario>
      <div className="grid gap-3 sm:grid-cols-3">
        <Campo rotulo="Situação">
          {(a) => (
            <Selecao
              {...a}
              value={status}
              onChange={(ev) => setStatus(ev.target.value as StatusAtualizacaoManutencao)}
            >
              <option value="scheduled">Agendada</option>
              <option value="in_progress">Em andamento</option>
              <option value="completed">Concluída</option>
            </Selecao>
          )}
        </Campo>
        <div className="sm:col-span-2">
          <Campo rotulo="Mensagem da atualização" erro={erroBody}>
            {(a) => (
              <AreaDeTexto
                {...a}
                rows={2}
                value={body}
                onChange={(ev) => setBody(ev.target.value)}
                placeholder="Informe o andamento da manutenção."
              />
            )}
          </Campo>
        </div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Botao type="submit" tamanho="pequeno" disabled={enviando}>
          Enviar atualização
        </Botao>
        <Botao tipo="terciario" tamanho="pequeno" onClick={aoFechar}>
          Fechar
        </Botao>
      </div>
    </form>
  )
}

export function SecaoManutencoes({ alvos }: { alvos: readonly Alvo[] }) {
  const tituloId = useId()
  const api = useApiDoProjeto()
  const chave = useChavesDoProjeto()
  const qc = useQueryClient()
  const avisar = useAvisar()
  const podeEditar = usePode('edit_monitors')
  const manutencoes = useManutencoes()

  const [title, setTitle] = useState('')
  const [message, setMessage] = useState('')
  const [startsAt, setStartsAt] = useState('')
  const [endsAt, setEndsAt] = useState('')
  const [scope, setScope] = useState<'all' | 'targets'>('all')
  const [targetIds, setTargetIds] = useState<string[]>([])
  const [erros, setErros] = useState<Record<string, string>>({})
  const [erroTopo, setErroTopo] = useState<string | null>(null)
  const [enviando, setEnviando] = useState(false)

  const [compositorAberto, setCompositorAberto] = useState<string | null>(null)
  const [cancelando, setCancelando] = useState<Manutencao | null>(null)
  const [apagando, setApagando] = useState(false)
  const tituloRef = useRef<HTMLHeadingElement>(null)
  const campoTituloRef = useRef<HTMLInputElement>(null)
  const campoInicioRef = useRef<HTMLInputElement>(null)
  const campoFimRef = useRef<HTMLInputElement>(null)
  const campoMensagemRef = useRef<HTMLTextAreaElement>(null)

  const nomeDoAlvo = new Map(alvos.map((a) => [a.id, a.name]))

  function alternarAlvo(id: string) {
    setTargetIds((atual) => (atual.includes(id) ? atual.filter((x) => x !== id) : [...atual, id]))
    limparErro('target_ids')
  }

  function limparErro(campo: string) {
    setErros((atual) => {
      if (!atual[campo]) return atual
      const proximo = { ...atual }
      delete proximo[campo]
      return proximo
    })
  }

  async function agendar(e: FormEvent) {
    e.preventDefault()
    setErroTopo(null)
    const novosErros: Record<string, string> = {}
    const tituloLimpo = title.trim()
    const msgLimpa = message.trim()

    if (!tituloLimpo) novosErros.title = 'Obrigatório.'
    else if ([...tituloLimpo].length > 200) novosErros.title = 'Até 200 caracteres.'
    else if (temInvisivel(tituloLimpo)) novosErros.title = MENSAGEM_INVISIVEL

    if ([...msgLimpa].length > 2000) novosErros.message = 'Até 2000 caracteres.'
    else if (temInvisivel(msgLimpa)) novosErros.message = MENSAGEM_INVISIVEL

    if (!startsAt) novosErros.starts_at = 'Informe o início da manutenção.'
    if (!endsAt) novosErros.ends_at = 'Informe o fim da manutenção.'
    if (startsAt && endsAt && new Date(endsAt).getTime() <= new Date(startsAt).getTime()) {
      novosErros.ends_at = 'O fim precisa ser depois do início.'
    }
    if (scope === 'targets' && targetIds.length === 0) {
      novosErros.target_ids = 'Escolha ao menos um alvo.'
    }

    if (Object.keys(novosErros).length > 0) {
      setErros(novosErros)
      if (novosErros.title) campoTituloRef.current?.focus()
      else if (novosErros.starts_at) campoInicioRef.current?.focus()
      else if (novosErros.ends_at) campoFimRef.current?.focus()
      else if (novosErros.message) campoMensagemRef.current?.focus()
      return
    }

    setErros({})
    setEnviando(true)
    try {
      await api.criarManutencao({
        title: tituloLimpo,
        message: msgLimpa,
        starts_at: new Date(startsAt).toISOString(),
        ends_at: new Date(endsAt).toISOString(),
        scope,
        target_ids: scope === 'targets' ? targetIds : [],
      })
      setTitle('')
      setMessage('')
      setStartsAt('')
      setEndsAt('')
      setScope('all')
      setTargetIds([])
      await qc.invalidateQueries({ queryKey: chave.manutencoes })
      avisar('Manutenção agendada.')
    } catch (err) {
      if (err instanceof ApiError && err.fields.length) {
        const doServidor: Record<string, string> = {}
        for (const fe of err.fields) {
          if (['title', 'message', 'starts_at', 'ends_at', 'target_ids', 'scope'].includes(fe.field)) {
            doServidor[fe.field] = mensagemDoCampo(fe.field, fe.reason)
          } else {
            setErroTopo(mensagemDoCampo(fe.field, fe.reason))
          }
        }
        setErros(doServidor)
      } else {
        setErroTopo(mensagemDe(err))
      }
    } finally {
      setEnviando(false)
    }
  }

  async function confirmarCancelamento() {
    if (!cancelando) return
    setApagando(true)
    try {
      await api.apagarManutencao(cancelando.id)
      await qc.invalidateQueries({ queryKey: chave.manutencoes })
      avisar('Manutenção cancelada.')
      setCancelando(null)
    } catch (err) {
      setCancelando(null)
      if (naoEncontrado(err)) {
        await qc.invalidateQueries({ queryKey: chave.manutencoes })
        avisar('Esta manutenção já havia sido cancelada.')
      } else {
        avisar(mensagemDe(err), 'erro')
      }
    } finally {
      setApagando(false)
    }
  }

  const agora = new Date(manutencoes.dataUpdatedAt)

  return (
    <section aria-labelledby={tituloId} className="space-y-6 pt-4">
      <div className="space-y-1">
        <h2 id={tituloId} ref={tituloRef} tabIndex={-1} className="text-xl outline-none">
          Janelas de manutenção
        </h2>
        <p className="text-sm text-suave">
          Durante uma janela ativa, falhas continuam registradas nos checks, sem abrir incidentes nem enviar alertas.
        </p>
      </div>

      {podeEditar ? (
        <form noValidate onSubmit={(e) => void agendar(e)} className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
          <ErroDoFormulario>{erroTopo}</ErroDoFormulario>
          <Campo rotulo="Título da manutenção" erro={erros.title}>
            {(a) => (
              <Entrada
                {...a}
                ref={campoTituloRef}
                value={title}
                onChange={(ev) => {
                  setTitle(ev.target.value)
                  limparErro('title')
                }}
                placeholder="Ex.: Atualização do banco de dados"
              />
            )}
          </Campo>
          <div className="grid gap-4 sm:grid-cols-2">
            <Campo rotulo="Início" erro={erros.starts_at}>
              {(a) => (
                <Entrada
                  {...a}
                  ref={campoInicioRef}
                  type="datetime-local"
                  value={startsAt}
                  onChange={(ev) => {
                    setStartsAt(ev.target.value)
                    limparErro('starts_at')
                  }}
                />
              )}
            </Campo>
            <Campo rotulo="Fim" erro={erros.ends_at}>
              {(a) => (
                <Entrada
                  {...a}
                  ref={campoFimRef}
                  type="datetime-local"
                  value={endsAt}
                  onChange={(ev) => {
                    setEndsAt(ev.target.value)
                    limparErro('ends_at')
                  }}
                />
              )}
            </Campo>
          </div>
          <Campo rotulo="Mensagem pública (opcional)" erro={erros.message}>
            {(a) => (
              <AreaDeTexto
                {...a}
                ref={campoMensagemRef}
                rows={2}
                value={message}
                onChange={(ev) => {
                  setMessage(ev.target.value)
                  limparErro('message')
                }}
                placeholder="Detalhes visíveis na status page durante a janela."
              />
            )}
          </Campo>
          <fieldset className="space-y-2">
            <legend className="text-sm font-semibold">Escopo</legend>
            <div className="flex flex-wrap gap-6">
              <Opcao
                name="escopo-manutencao"
                value="all"
                checked={scope === 'all'}
                onChange={() => setScope('all')}
              >
                Todos os alvos
              </Opcao>
              <Opcao
                name="escopo-manutencao"
                value="targets"
                checked={scope === 'targets'}
                onChange={() => setScope('targets')}
              >
                Alvos específicos
              </Opcao>
            </div>
          </fieldset>
          {scope === 'targets' && (
            <fieldset className="space-y-2">
              <legend className="text-sm font-semibold">Alvos afetados</legend>
              {alvos.length === 0 ? (
                <p className="text-sm text-suave">Nenhum alvo cadastrado neste projeto.</p>
              ) : (
                <div className="grid gap-2 sm:grid-cols-2">
                  {alvos.map((al) => (
                    <CaixaDeMarcar
                      key={al.id}
                      checked={targetIds.includes(al.id)}
                      onChange={() => alternarAlvo(al.id)}
                    >
                      {al.name}
                    </CaixaDeMarcar>
                  ))}
                </div>
              )}
              {erros.target_ids && <p className="text-sm text-perigo">{erros.target_ids}</p>}
            </fieldset>
          )}
          <Botao type="submit" disabled={enviando}>
            Agendar manutenção
          </Botao>
        </form>
      ) : (
        <AvisoDeSoLeitura>Só Membros, Gestores e Administradores agendam ou atualizam manutenções.</AvisoDeSoLeitura>
      )}

      <EstadoDaConsulta consulta={manutencoes}>
        {(d) =>
          d.items.length === 0 ? (
            <p className="text-sm text-suave">Nenhuma manutenção agendada.</p>
          ) : (
            <ul className="max-w-2xl space-y-3">
              {d.items.map((m) => {
                const situacao = situacaoDaManutencao(m, agora)
                const nomes = m.target_ids.map((id) => nomeDoAlvo.get(id) ?? 'Alvo removido').join(', ')
                const tituloItemId = `manutencao-${m.id}`
                return (
                  <li key={m.id} className={cn(estiloDeCartao, 'space-y-3')}>
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 id={tituloItemId} className="text-base">{m.title}</h3>
                          <span className={cn('rounded-full px-2 py-1 text-xs font-semibold', situacao.classe)}>
                            {situacao.texto}
                          </span>
                        </div>
                        <p className="text-sm text-suave">
                          {dataHora(m.starts_at)} a {dataHora(m.ends_at)} ·{' '}
                          {m.scope === 'all' ? 'Todos os alvos' : m.target_ids.length > 0 ? `Alvos: ${nomes}` : 'Alvos específicos'}
                        </p>
                      </div>
                      {podeEditar && (
                        <div className="flex flex-wrap gap-2">
                          <Botao
                            tipo="secundario"
                            tamanho="pequeno"
                            aria-describedby={tituloItemId}
                            onClick={() => setCompositorAberto((atual) => (atual === m.id ? null : m.id))}
                          >
                            Publicar atualização
                          </Botao>
                          <Botao
                            tipo="terciario"
                            tamanho="pequeno"
                            aria-describedby={tituloItemId}
                            onClick={() => setCancelando(m)}
                          >
                            Cancelar manutenção
                          </Botao>
                        </div>
                      )}
                    </div>
                    {m.message && <p className="whitespace-pre-line text-sm">{m.message}</p>}
                    {compositorAberto === m.id && (
                      <CompositorDeUpdate
                        manutencaoId={m.id}
                        aoConcluir={() => qc.invalidateQueries({ queryKey: chave.manutencoes })}
                        aoFechar={() => setCompositorAberto(null)}
                      />
                    )}
                    {m.updates.length > 0 && (
                      <div className="space-y-2 border-t border-borda pt-3">
                        {m.updates.map((u) => (
                          <p key={u.id} className="text-sm text-suave">
                            <strong className="text-texto">{textoDaAtualizacao(u.status)}</strong> ·{' '}
                            {dataHora(u.created_at)}: {u.body}
                          </p>
                        ))}
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          )
        }
      </EstadoDaConsulta>

      <Confirmar
        aberto={cancelando !== null}
        aoMudar={(v) => {
          if (!v) setCancelando(null)
        }}
        titulo="Cancelar manutenção?"
        descricao={
          cancelando
            ? `A janela "${cancelando.title}" será removida da agenda e da status page.`
            : ''
        }
        acao="Cancelar manutenção"
        ocupado={apagando}
        reserva={tituloRef}
        aoConfirmar={() => void confirmarCancelamento()}
      />
    </section>
  )
}
