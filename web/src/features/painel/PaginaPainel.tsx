import { Activity, Bell, Check, CircleAlert, CircleDashed, CircleHelp, Pause, Plus, Search, Triangle, WifiOff, X, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, type RefObject } from 'react'
import { Link, useSearchParams } from 'react-router'
import { usePrefixoDoProjeto, useRotaDoProjeto } from '@/app/projeto'
import { useAnunciar } from '@/components/Anunciador'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import { Titulo } from '@/components/Titulo'
import { Botao, BotaoQueSome, TITULO_DA_TELA } from '@/components/ui/botao'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { pedeAtencao } from '@/features/heartbeats/estado'
import { useCanais, useHeartbeats, useIncidentesAbertos, useResolvidosRecentes, useResumo, useResumoFiltrado, useSemRede } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import { estadoExibido } from '@/lib/estado'
import { usePode } from '@/lib/permissoes'
import type { ItemDoResumo } from '@/lib/api/schemas'
import { cn } from '@/lib/utils'
import { avisosDosCanais } from './avisos-dos-canais'
import { BarraDeFiltros } from './BarraDeFiltros'
import { EsqueletoDoPainel } from './EsqueletoDoPainel'
import {
  contarDoConjunto,
  descreverFiltros,
  escreverFiltros,
  lerFiltros,
  SEM_FILTROS,
  temFiltroDeApi,
  type Filtros,
} from './filtros'
import { separarEmZonas } from './grupos'
import { buscaDaLista, linhasDaLista } from './lista'
import type { LinhaDeMonitor } from './linhas'
import { detalheDaManchete, fraseDoUltimoResolvido, manchete, mancheteSemRede, metaDoPainel, textoDaManchete, type Manchete as DadosDaManchete, type Tarefas } from './manchete'
import { comOrdem, lerOrdem, type Ordem } from './ordem'
import { FaixaDeSLA } from './FaixaDeSLA'
import { OnboardingDoProjeto } from './OnboardingDoProjeto'
import { TabelaDeMonitores } from './TabelaDeMonitores'
import { anunciaveis, mapaDeEstados, transicoes } from './transicoes'

export function PaginaPainel() {
  const noProjeto = useRotaDoProjeto()
  const podeCadastrar = usePode('edit_monitors')
  const consulta = useResumo()
  const heartbeats = useHeartbeats()
  const semRede = useSemRede()
  const anunciar = useAnunciar()
  const anterior = useRef<ReturnType<typeof mapaDeEstados> | null>(null)
  const itens = consulta.data?.items
  const dasTarefas = heartbeats.data?.items

  useEffect(() => {
    if (!itens) return
    const atuais = anunciaveis(itens, dasTarefas ?? [])
    const frases = transicoes(anterior.current, atuais)
    if (frases.length) anunciar(frases.join('. '))
    anterior.current = mapaDeEstados(atuais)
  }, [itens, dasTarefas, anunciar])

  const tarefas: Tarefas = { itens: dasTarefas ?? [], confirmadas: !heartbeats.isError }

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-4">
        <Titulo aba="Painel">Painel</Titulo>
        {podeCadastrar && (
          <div className="flex flex-wrap gap-2">
            <Botao tipo="secundario" asChild>
              <Link to={noProjeto('/heartbeats/new')}>Cadastrar heartbeat</Link>
            </Botao>
            <Botao asChild>
              <Link to={noProjeto('/targets/new')}>
                <Plus aria-hidden="true" className="size-4" />
                Cadastrar alvo
              </Link>
            </Botao>
          </div>
        )}
      </div>
      <AvisoDeCanais />
      <EstadoDaConsulta consulta={consulta} esqueleto={<EsqueletoDoPainel />}>
        {(d) =>
          // Até a primeira resposta das tarefas, o esqueleto: a manchete não
          // fala do que ainda não sabe. Sem rede essa resposta não vem, e a
          // manchete já diz que não dá para conferir.
          heartbeats.isPending && !semRede ? (
            <EsqueletoDoPainel />
          ) : (
            <>
              {heartbeats.isError && (
                <AvisoDasTarefas erro={heartbeats.error} aoTentar={() => void heartbeats.refetch()} />
              )}
              <Monitores itens={d.items} tarefas={tarefas} atualizadoEm={new Date(consulta.dataUpdatedAt)} />
            </>
          )
        }
      </EstadoDaConsulta>
    </>
  )
}

// Sem a resposta das tarefas, o aviso fica à vista e o painel segue com o que
// sabe. Dados velhos continuam na tabela (spec da tela, A manchete).
function AvisoDasTarefas({ erro, aoTentar }: { erro: unknown; aoTentar: () => void }) {
  return (
    <output className="flex flex-wrap items-center gap-3 rounded-padrao border border-perigo bg-fora-100 p-3 text-sm text-fora-700">
      <CircleAlert aria-hidden="true" className="size-4 shrink-0 text-perigo" />
      <span>Não foi possível conferir as tarefas agora ({mensagemDe(erro)}).</span>
      <BotaoQueSome tipo="secundario" tamanho="pequeno" reserva={TITULO_DA_TELA} onClick={aoTentar}>
        Tentar de novo
      </BotaoQueSome>
    </output>
  )
}

type PropsDosMonitores = { itens: ItemDoResumo[]; tarefas: Tarefas; atualizadoEm: Date }

function Monitores({ itens, tarefas, atualizadoEm }: PropsDosMonitores) {
  const totalMonitores = itens.length + tarefas.itens.length
  return (
    <div className="space-y-6">
      {/* A manchete fala do conjunto inteiro: um filtro nunca esconde um incêndio. */}
      <Manchete itens={itens} tarefas={tarefas} atualizadoEm={atualizadoEm} />
      {itens.length > 0 && <FaixaDeSLA />}
      {totalMonitores === 0 && <OnboardingDoProjeto totalMonitores={totalMonitores} />}
      {totalMonitores > 0 && <MonitoresFiltrados itens={itens} tarefas={tarefas} atualizadoEm={atualizadoEm} />}
    </div>
  )
}

function MonitoresFiltrados({ itens, tarefas, atualizadoEm }: PropsDosMonitores) {
  const [parametros, setParametros] = useSearchParams()
  const busca = useRef<HTMLInputElement>(null)
  const filtros = lerFiltros(parametros)
  const ordem = lerOrdem(parametros)
  const filtraNaApi = temFiltroDeApi(filtros)
  const filtrada = useResumoFiltrado(filtros, filtraNaApi, { items: itens })
  // A ordem acompanha os dois: mudar um filtro, ou limpar todos, não a desfaz.
  const aoMudar = (f: Filtros) => setParametros(comOrdem(escreverFiltros(f), ordem), { replace: true })
  // flushSync: o seletor é controlado pela URL, e numa transição ele voltaria ao
  // valor antigo até ela terminar.
  const aoOrdenar = (o: Ordem) => setParametros(comOrdem(escreverFiltros(filtros), o), { replace: true, flushSync: true })

  // A mesma consulta do contador da navegação: nenhuma requisição a mais.
  const abertos = useIncidentesAbertos()
  const prefixo = usePrefixoDoProjeto()

  const esperando = filtraNaApi && filtrada.isPlaceholderData
  const base = filtraNaApi ? filtrada.data?.items : itens
  const total = itens.length + tarefas.itens.length
  // O relógio da tabela é o da resposta que ela mostra. Enquanto o placeholder
  // está na tela, ela ainda mostra a consulta completa.
  const agora = filtraNaApi && !esperando ? new Date(filtrada.dataUpdatedAt) : atualizadoEm
  const porId = new Map((abertos.data?.itens ?? []).map((i) => [i.id, i]))
  // A busca e os filtros dos heartbeats valem uma vez só, em linhasDaLista: a
  // contagem e a tabela leem as mesmas linhas.
  const linhas =
    base &&
    linhasDaLista({ itens: base, heartbeats: tarefas.itens }, filtros, ordem, agora, prefixo, (it) =>
      it.open_incident_id ? porId.get(it.open_incident_id) : undefined,
    )
  const resultado = (() => {
    if (esperando) return 'Filtrando…'
    return linhas ? `${linhas.length} de ${total} monitores` : null
  })()
  const tabela = (lista: LinhaDeMonitor[]) => (
    <ResultadoDosFiltros
      linhas={lista}
      filtros={filtros}
      ordem={ordem}
      atualizadoEm={agora}
      reserva={busca}
      aoMudar={aoMudar}
    />
  )
  return (
    <>
      <BarraDeFiltros
        itens={itens}
        heartbeats={tarefas.itens}
        contagem={contarDoConjunto(itens, tarefas.itens)}
        filtros={filtros}
        ordem={ordem}
        resultado={resultado}
        semResultado={!esperando && linhas?.length === 0}
        busca={busca}
        aoMudar={aoMudar}
        aoOrdenar={aoOrdenar}
      />
      <div aria-busy={esperando}>
        {filtraNaApi ? <EstadoDaConsulta consulta={filtrada}>{() => tabela(linhas ?? [])}</EstadoDaConsulta> : tabela(linhas ?? [])}
      </div>
    </>
  )
}

function ResultadoDosFiltros({
  linhas,
  filtros,
  ordem,
  atualizadoEm,
  reserva,
  aoMudar,
}: {
  linhas: LinhaDeMonitor[]
  filtros: Filtros
  ordem: Ordem
  atualizadoEm: Date
  reserva: RefObject<HTMLElement | null>
  aoMudar: (f: Filtros) => void
}) {
  if (linhas.length === 0) {
    return (
      <EstadoVazio
        icone={<Search className="size-6" />}
        titulo={<p className="font-semibold">Nenhum monitor com esses filtros.</p>}
        descricao={descreverFiltros(filtros)}
        acao={
          <BotaoQueSome tipo="terciario" tamanho="pequeno" reserva={reserva} onClick={() => aoMudar(SEM_FILTROS)}>
            Limpar filtros
          </BotaoQueSome>
        }
      />
    )
  }
  // As zonas só fazem sentido na ordem por gravidade; nas outras, um bloco só.
  return (
    <TabelaDeMonitores
      blocos={ordem === 'gravidade' ? separarEmZonas(linhas) : [{ zona: null, linhas }]}
      daLista={buscaDaLista(comOrdem(escreverFiltros(filtros), ordem))}
      agora={atualizadoEm}
    />
  )
}

function emblemaDaManchete(
  m: DadosDaManchete,
  itens: readonly ItemDoResumo[],
  tarefas: Tarefas,
): { classe: string; Icone: LucideIcon } {
  switch (m.tipo) {
    case 'tudo-no-ar':
      return { classe: 'bg-no-ar-100 text-no-ar', Icone: Check }
    case 'problemas': {
      const temFora = itens.some((it) => estadoExibido(it.state, it.enabled) === 'down') || tarefas.itens.some(pedeAtencao)
      return temFora ? { classe: 'bg-fora-100 text-fora', Icone: X } : { classe: 'bg-degradado-100 text-degradado', Icone: Triangle }
    }
    case 'todos-pausados':
      return { classe: 'bg-sem-dados-100 text-sem-dados', Icone: Pause }
    case 'tarefas-sem-confirmacao':
      return { classe: 'bg-sem-dados-100 text-sem-dados', Icone: CircleHelp }
    case 'sem-rede':
      return { classe: 'bg-sem-dados-100 text-sem-dados', Icone: WifiOff }
    case 'aguardando':
    case 'estado-desconhecido':
    case 'sem-alvos':
      return { classe: 'bg-sem-dados-100 text-sem-dados', Icone: CircleDashed }
  }
}

// A frase de estado no topo (spec do redesign, Telas > 1), em Fraunces.
function Manchete({ itens, tarefas, atualizadoEm }: PropsDosMonitores) {
  const noProjeto = useRotaDoProjeto()
  const podeCadastrar = usePode('edit_monitors')
  const conhecida = manchete(itens, tarefas)
  const m = useSemRede() ? mancheteSemRede(conhecida) : conhecida
  const resolvidos = useResolvidosRecentes(m.tipo === 'tudo-no-ar')
  if (m.tipo === 'sem-alvos') {
    return (
      <EstadoVazio
        icone={<Activity className="size-6" />}
        titulo={<h2 className="text-2xl sm:text-3xl">{textoDaManchete(m)}</h2>}
        descricao={
          podeCadastrar
            ? 'Cadastre um endereço para o StillOn vigiar.'
            : 'Alvos e tarefas do projeto aparecem aqui assim que forem cadastrados.'
        }
        acao={
          podeCadastrar ? (
            <Link to={noProjeto('/targets/new')} className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
              Cadastrar o primeiro alvo
            </Link>
          ) : undefined
        }
      />
    )
  }
  const detalhe =
    m.tipo === 'tudo-no-ar' ? fraseDoUltimoResolvido(resolvidos.data?.items, tarefas.itens.length > 0) : detalheDaManchete(itens, tarefas)
  const { classe, Icone } = emblemaDaManchete(m, itens, tarefas)
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-3">
        <span className={cn('inline-flex size-10 shrink-0 items-center justify-center rounded-full', classe)}>
          <Icone aria-hidden="true" className="size-6" strokeWidth={2.5} />
        </span>
        <h2 className="text-2xl sm:text-3xl">{textoDaManchete(m)}</h2>
      </div>
      {detalhe && m.tipo !== 'sem-rede' && <p className="text-suave">{detalhe}</p>}
      <p className="text-meta text-apagado">{metaDoPainel(itens, tarefas, atualizadoEm)}</p>
    </div>
  )
}

// A consulta de canais é independente: falhar nunca esconde os alvos nem
// transforma "não se sabe" em "nenhum canal" (avisos-dos-canais.ts).
function AvisoDeCanais() {
  const noProjeto = useRotaDoProjeto()
  const frases = avisosDosCanais(useCanais())
  if (!frases.length) return null
  return (
    <section aria-label="Avisos de notificação" className="flex items-start gap-3 rounded-padrao border border-borda bg-painel p-4 text-sm">
      <Bell aria-hidden="true" className="mt-1 size-4 shrink-0 text-suave" />
      <div className="min-w-0 flex-1 space-y-2">
        {frases.map((frase) => (
          <p key={frase}>{frase}</p>
        ))}
        <Link to={noProjeto('/channels')} className="alvo-de-toque inline-block font-semibold whitespace-nowrap text-primaria underline underline-offset-4">
          Configurar canais
        </Link>
      </div>
    </section>
  )
}
