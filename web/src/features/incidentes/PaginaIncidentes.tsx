import { CircleAlert, CircleCheck } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useApiDoProjeto, useRotaDoProjeto } from '@/app/projeto'
import { aoApontarPreCarregar, carregarDetalhe } from '@/app/rotas-sob-demanda'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import {
  periodoDoIncidente,
  SeloDoIncidente,
  situacaoDoIncidente,
} from '@/components/SeloDoIncidente'
import { SeloDeEstado } from '@/components/SeloDeEstado'
import { Titulo } from '@/components/Titulo'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { AreaDeTexto, Campo, ErroDoFormulario, Selecao } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { ControleSegmentado, type OpcaoSegmentada } from '@/components/ui/controle-segmentado'
import { Esqueleto } from '@/components/ui/esqueleto'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { estadoDoHeartbeat, textoDoHeartbeat } from '@/features/heartbeats/estado'
import { useTarefasQuePedemAtencao } from '@/features/heartbeats/tarefas-que-pedem-atencao'
import type { StatusAtualizacaoIncidente } from '@/lib/api/cliente'
import { useChavesDoProjeto, useHeartbeats, useIncidentes, useIncidentesAbertos } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe, mensagemDoCampo, textoDaAtualizacao, textoDaCausa } from '@/lib/api/mensagens'
import type { Heartbeat, Incidente } from '@/lib/api/schemas'
import { dataHora } from '@/lib/format'
import { usePode } from '@/lib/permissoes'
import { MENSAGEM_INVISIVEL, temInvisivel } from '@/lib/rotulo'
import { cn } from '@/lib/utils'
import { agruparIncidentes, destinoDepoisDeCarregar, resumoDosAbertos } from './agrupamento'
import { useReconhecer } from './reconhecer'

type Filtro = 'open' | 'resolved' | 'all'
const FILTROS: readonly OpcaoSegmentada<Filtro>[] = [
  { valor: 'open', rotulo: 'Abertos' },
  { valor: 'resolved', rotulo: 'Resolvidos' },
  { valor: 'all', rotulo: 'Todos' },
]

// O texto visível que descreve o botão Reconhecer (aria-describedby): o ack
// é idempotente no servidor e não resolve nada, só marca que você viu.
const ID_AJUDA_ACK = 'ajuda-reconhecer'

function CompositorDeAtualizacao({
  incidenteId,
  aoPublicar,
  aoFechar,
}: {
  incidenteId: string
  aoPublicar: () => Promise<void>
  aoFechar: () => void
}) {
  const api = useApiDoProjeto()
  const avisar = useAvisar()
  const [status, setStatus] = useState<StatusAtualizacaoIncidente>('investigating')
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
      await api.publicarAtualizacaoDoIncidente(incidenteId, { status, body: limpo })
      await aoPublicar()
      avisar('Atualização publicada.')
      aoFechar()
    } catch (err) {
      if (err instanceof ApiError && err.fields.length) {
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
    <form noValidate onSubmit={(e) => void enviar(e)} className="w-full space-y-3 border-t border-borda pt-3">
      <ErroDoFormulario>{erroTopo}</ErroDoFormulario>
      <div className="grid gap-3 sm:grid-cols-3">
        <Campo rotulo="Situação">
          {(a) => (
            <Selecao
              {...a}
              value={status}
              onChange={(ev) => setStatus(ev.target.value as StatusAtualizacaoIncidente)}
            >
              <option value="investigating">Investigando</option>
              <option value="identified">Identificado</option>
              <option value="monitoring">Monitorando</option>
              <option value="resolved">Resolvido</option>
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
                placeholder="Descreva o andamento para quem acompanha a status page."
              />
            )}
          </Campo>
        </div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Botao type="submit" tamanho="pequeno" disabled={enviando}>
          Publicar
        </Botao>
        <Botao tipo="terciario" tamanho="pequeno" onClick={aoFechar}>
          Cancelar
        </Botao>
      </div>
    </form>
  )
}

function Cartao({
  i,
  agora,
  reconhecendo,
  aoReconhecer,
  podeAtualizar,
  compositorAberto,
  aoAlternarCompositor,
  aoAtualizar,
}: {
  i: Incidente
  agora: Date
  reconhecendo: boolean
  // null: o papel não reconhece (edit_monitors), e o botão não aparece.
  aoReconhecer: ((id: string) => void) | null
  podeAtualizar: boolean
  compositorAberto: boolean
  aoAlternarCompositor: () => void
  aoAtualizar: () => Promise<void>
}) {
  const noProjeto = useRotaDoProjeto()
  const situacao = situacaoDoIncidente(i)
  const updates = i.updates ?? []
  return (
    // Cartão com borda uniforme de 1 px (Cohere Clean); a situação do incidente
    // fica exclusivamente no SeloDoIncidente e no estilo do título resolvido.
    // sm:flex-nowrap: na tela larga, o texto encolhe (min-w-0) e o Reconhecer
    // fica na linha do nome; no celular, o botão desce para baixo do texto.
    <li className={cn(estiloDeCartao, 'space-y-3')}>
      <div className="flex flex-wrap items-start justify-between gap-4 sm:flex-nowrap">
        <div className="min-w-0 space-y-2">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            {/* O nome é o título do cartão, como no painel: o leitor de tela
                navega pelos títulos (h1 da tela, h2 do grupo, h3 do cartão). */}
            <h3 className="min-w-0 text-lg">
              <Link
                // O foco vem para cá depois do "Carregar mais".
                id={`incidente-${i.id}`}
                to={noProjeto(`/targets/${i.target_id}`)}
                {...aoApontarPreCarregar(carregarDetalhe)}
                className={cn('alvo-de-toque underline-offset-4 hover:underline', situacao === 'resolvido' && 'text-apagado')}
              >
                {i.target_name}
              </Link>
            </h3>
            <SeloDoIncidente incidente={i} />
          </div>
          <p className="text-sm">
            {textoDaCausa(i.cause)} · {periodoDoIncidente(i, agora)}
          </p>
          {i.acknowledged_at && (
            // tabIndex -1: o foco vem para cá quando o Reconhecer some.
            <p id={`ack-${i.id}`} tabIndex={-1} className="text-sm text-suave outline-none">
              Reconhecido em {dataHora(i.acknowledged_at)}
              {situacao === 'reconhecido' && ' · lembretes parados'}
            </p>
          )}
        </div>
        {(aoReconhecer && situacao === 'em-andamento') || podeAtualizar ? (
          <div className="flex shrink-0 flex-wrap gap-2">
            {aoReconhecer && situacao === 'em-andamento' && (
              <Botao
                tipo="secundario"
                // aria-disabled, e não disabled: o botão desabilitado perderia o
                // foco para o <body> enquanto o POST voa.
                aria-disabled={reconhecendo || undefined}
                onClick={() => aoReconhecer(i.id)}
                aria-label={`Reconhecer o incidente de ${i.target_name}`}
                aria-describedby={ID_AJUDA_ACK}
              >
                Reconhecer
              </Botao>
            )}
            {podeAtualizar && (
              <Botao
                tipo="terciario"
                tamanho="pequeno"
                onClick={aoAlternarCompositor}
                aria-label={`Atualizar status do incidente de ${i.target_name}`}
              >
                Atualizar status
              </Botao>
            )}
          </div>
        ) : null}
      </div>
      {compositorAberto && (
        <CompositorDeAtualizacao incidenteId={i.id} aoPublicar={aoAtualizar} aoFechar={aoAlternarCompositor} />
      )}
      {updates.length > 0 && (
        <div className="space-y-2 border-t border-borda pt-3">
          {updates.map((u) => (
            <p key={u.id} className="text-sm text-suave">
              <strong className="text-texto">{textoDaAtualizacao(u.status)}</strong> · {dataHora(u.created_at)}:{' '}
              {u.body}
            </p>
          ))}
        </div>
      )}
    </li>
  )
}

function Grupo({ titulo, children }: { titulo: string; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="space-y-3">
      <h2 id={id} className="rotulo-de-grupo font-sans text-apagado">
        {titulo}
      </h2>
      {children}
    </section>
  )
}

// Estado vazio padronizado com emblema sereno e texto específico por filtro.
function Vazio({ filtro, soDosAlvos }: { filtro: Filtro; soDosAlvos: boolean }) {
  let titulo = 'Nenhum incidente aberto.'
  let descricao = 'Quando um alvo cair, o incidente aparece aqui.'
  if (filtro === 'resolved') {
    titulo = 'Nenhum incidente resolvido.'
    descricao = 'Os incidentes encerrados aparecem aqui.'
  } else if (soDosAlvos) {
    // Com tarefa fora, ou sem saber das tarefas, dizer "nenhum" mentiria.
    titulo = filtro === 'open' ? 'Nenhum alvo com incidente aberto.' : 'Nenhum alvo com incidente.'
    descricao = 'As tarefas que pedem atenção continuam listadas acima.'
  } else if (filtro === 'all') {
    titulo = 'Nenhum incidente.'
  }
  const icone =
    filtro !== 'resolved' && soDosAlvos ? <CircleAlert className="size-6" /> : <CircleCheck className="size-6" />
  return (
    <EstadoVazio
      icone={icone}
      titulo={<h2 className="font-display text-xl font-semibold">{titulo}</h2>}
      descricao={descricao}
    />
  )
}

function EsqueletoDeIncidentes() {
  return (
    <div aria-busy="true" className="space-y-3">
      <span className="sr-only">Carregando…</span>
      <Esqueleto className="h-16" />
      <Esqueleto className="h-16" />
      <Esqueleto className="h-16" />
    </div>
  )
}

// Os incidentes de heartbeat têm rotas próprias: a
// lista aponta as tarefas fora, em vez de fingir que não existem.
function TarefasQuePedemAtencao({ tarefas }: { tarefas: readonly Heartbeat[] }) {
  const noProjeto = useRotaDoProjeto()
  if (tarefas.length === 0) return null
  return (
    <Grupo titulo="Tarefas que pedem atenção">
      <ul className="space-y-3">
        {tarefas.map((hb) => (
          <li key={hb.id} className={cn(estiloDeCartao, 'flex flex-wrap items-center gap-x-3 gap-y-2')}>
            <Link to={noProjeto(`/heartbeats/${hb.id}`)} className="alvo-de-toque min-w-0 font-semibold underline-offset-4 hover:underline">
              {hb.name}
            </Link>
            <SeloDeEstado estado={estadoDoHeartbeat(hb.state)} texto={textoDoHeartbeat(hb.state)} />
          </li>
        ))}
      </ul>
    </Grupo>
  )
}

export function PaginaIncidentes() {
  const [params, setParams] = useSearchParams()
  const p = params.get('status')
  const filtro: Filtro = p === 'resolved' || p === 'all' ? p : 'open'
  const consulta = useIncidentes(filtro)
  // A mesma consulta do contador da navegação: a frase de resumo vale em
  // qualquer filtro, sem requisição a mais.
  const abertos = useIncidentesAbertos()
  const heartbeats = useHeartbeats()
  const tarefas = useTarefasQuePedemAtencao()
  const api = useApiDoProjeto()
  const chave = useChavesDoProjeto()
  const qc = useQueryClient()
  const avisar = useAvisar()
  const podeReconhecer = usePode('edit_monitors')
  const [erro, setErro] = useState<string | null>(null)
  const [compositorAberto, setCompositorAberto] = useState<string | null>(null)
  // O incidente cujo Reconhecer acabou de ser usado. Se o botão sumiu (o ack
  // valeu), o foco iria ao <body>: vai ao "Reconhecido em" da linha, ou ao
  // título da tela se a linha também saiu da lista.
  // Um ref, e um efeito a cada render: o render que o pede é o de tirar o
  // incidente de "reconhecendo", já com a lista relida.
  const focarDepois = useRef<string | null>(null)
  useEffect(() => {
    const id = focarDepois.current
    if (!id) return
    focarDepois.current = null
    if (document.activeElement && document.activeElement !== document.body) return
    const destino = document.getElementById(`ack-${id}`) ?? document.querySelector<HTMLElement>('main h1')
    destino?.focus()
  })

  const { reconhecendo, reconhecer } = useReconhecer({
    enviar: api.reconhecer,
    consulta: chave.todosOsIncidentes,
    aoNaoEncontrar: () => avisar('O incidente não existe mais: o alvo foi apagado, talvez em outra aba.'),
    aoErrar: setErro,
    aoTerminar: (id) => {
      focarDepois.current = id
    },
  })

  // O destino do foco depois do "Carregar mais". O efeito roda depois do
  // render que põe os itens novos na tela e não tira o foco de quem saiu do
  // botão enquanto a página chegava.
  const botaoCarregarMais = useRef<HTMLButtonElement>(null)
  const [focarNoIncidente, setFocarNoIncidente] = useState<string>()
  useEffect(() => {
    if (!focarNoIncidente) return
    const ativo = document.activeElement
    if (ativo && ativo !== document.body && ativo !== botaoCarregarMais.current) return
    document.getElementById(`incidente-${focarNoIncidente}`)?.focus()
  }, [focarNoIncidente])

  async function carregarMais(itens: readonly Incidente[]) {
    if (consulta.isFetchingNextPage) return
    const conhecidos = new Set(itens.map((i) => i.id))
    const r = await consulta.fetchNextPage()
    const todos = r.data?.pages.flatMap((pg) => pg.items) ?? []
    setFocarNoIncidente(destinoDepoisDeCarregar(todos, conhecidos, r.hasNextPage))
  }

  const frase = abertos.data ? resumoDosAbertos(abertos.data.itens, abertos.data.completa) : null
  const agora = new Date(consulta.dataUpdatedAt)
  const cartao = (i: Incidente) => (
    <Cartao
      key={i.id}
      i={i}
      agora={agora}
      reconhecendo={reconhecendo.has(i.id)}
      aoReconhecer={podeReconhecer ? (id) => void reconhecer(id) : null}
      podeAtualizar={podeReconhecer}
      compositorAberto={compositorAberto === i.id}
      aoAlternarCompositor={() => setCompositorAberto((atual) => (atual === i.id ? null : i.id))}
      aoAtualizar={() => qc.invalidateQueries({ queryKey: chave.todosOsIncidentes })}
    />
  )

  return (
    <div className="space-y-8">
      <div className="space-y-2">
        <Titulo aba="Incidentes">Incidentes</Titulo>
        {frase && <p className="text-lg text-suave">{frase}</p>}
      </div>
      <ControleSegmentado
        rotulo="Filtro de incidentes"
        opcoes={FILTROS}
        valor={filtro}
        aoMudar={(f) => {
          setErro(null)
          setParams({ status: f }, { replace: true })
        }}
      />
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      {filtro !== 'resolved' && <TarefasQuePedemAtencao tarefas={tarefas} />}
      {/* Um poll ou um "Carregar mais" que falha mantém a lista, com o
          aviso de dados velhos; só sem dados nenhuns o erro toma a tela. */}
      <EstadoDaConsulta consulta={consulta} esqueleto={<EsqueletoDeIncidentes />}>
        {(d) => {
          const itens = d.pages.flatMap((pg) => pg.items)
          if (itens.length === 0) return <Vazio filtro={filtro} soDosAlvos={tarefas.length > 0 || !heartbeats.isSuccess} />
          const grupos = agruparIncidentes(itens)
          return (
            <div className="space-y-8">
              {podeReconhecer && grupos.abertos.some((i) => i.acknowledged_at === null) && (
                <p id={ID_AJUDA_ACK} className="text-sm text-suave">
                  Reconhecer interrompe os lembretes; não resolve o incidente.
                </p>
              )}
              {grupos.abertos.length > 0 && (
                <Grupo titulo="Abertos">
                  <ul className="space-y-3">{grupos.abertos.map(cartao)}</ul>
                </Grupo>
              )}
              {grupos.resolvidos.length > 0 && (
                <Grupo titulo="Resolvidos recentes">
                  <ul className="space-y-3">{grupos.resolvidos.map(cartao)}</ul>
                </Grupo>
              )}
              {/* Botão, e não rolagem infinita: previsível no teclado e no leitor de tela. */}
              {consulta.hasNextPage && (
                <Botao
                  ref={botaoCarregarMais}
                  tipo="secundario"
                  // aria-disabled, e não disabled: o botão desabilitado perderia
                  // o foco para o <body> enquanto a página chega.
                  aria-disabled={consulta.isFetchingNextPage || undefined}
                  onClick={() => void carregarMais(itens)}
                >
                  Carregar mais
                </Botao>
              )}
            </div>
          )
        }}
      </EstadoDaConsulta>
    </div>
  )
}
