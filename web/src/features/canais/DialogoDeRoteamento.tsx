import { useState, type FormEvent } from 'react'
import { useApiDoProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { CaixaDeMarcar, Campo, Entrada, ErroDoFormulario, Opcao } from '@/components/ui/campo'
import { Dialogo } from '@/components/ui/dialogo'
import { useAlvos, useHeartbeats } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe, mensagemDoCampo } from '@/lib/api/mensagens'
import type { Canal, EventoDeRoteamento } from '@/lib/api/schemas'
import { MAX_CARACTERES_DA_TAG, ehTagValida, separarTags } from '@/lib/tags'

const MAX_TAGS_DE_ROTEAMENTO = 50

const EVENTOS: { valor: EventoDeRoteamento; rotulo: string }[] = [
  { valor: 'opened', rotulo: 'Abertura de incidente' },
  { valor: 'resolved', rotulo: 'Resolução de incidente' },
  { valor: 'tls_expiring', rotulo: 'Certificado TLS vencendo' },
]

function alternarItem<T>(conjunto: ReadonlySet<T>, item: T): Set<T> {
  const proximo = new Set(conjunto)
  if (proximo.has(item)) proximo.delete(item)
  else proximo.add(item)
  return proximo
}

function FormularioDeRoteamento({
  canal,
  nome,
  aoFechar,
  aoSalvar,
}: {
  canal: Canal
  nome: string
  aoFechar: () => void
  aoSalvar: () => void
}) {
  const api = useApiDoProjeto()
  const avisar = useAvisar()
  const alvos = useAlvos()
  const heartbeats = useHeartbeats()

  const [scope, setScope] = useState<'all' | 'filtered'>(canal.routing.scope)
  const [eventos, setEventos] = useState<Set<EventoDeRoteamento>>(() => new Set(canal.routing.events))
  const [tagsTexto, setTagsTexto] = useState(() => canal.routing.tags.join(', '))
  const [targetIDs, setTargetIDs] = useState<Set<string>>(() => new Set(canal.routing.target_ids))
  const [heartbeatIDs, setHeartbeatIDs] = useState<Set<string>>(() => new Set(canal.routing.heartbeat_ids))
  const [erro, setErro] = useState<string | null>(null)
  const [erroTags, setErroTags] = useState<string | undefined>(undefined)
  const [salvando, setSalvando] = useState(false)

  async function enviar(e: FormEvent) {
    e.preventDefault()
    setErro(null)
    setErroTags(undefined)

    const listaEventos = EVENTOS.map((ev) => ev.valor).filter((v) => eventos.has(v))
    if (listaEventos.length === 0) {
      setErro('Escolha ao menos um evento para este canal.')
      return
    }

    let tags: string[] = []
    if (scope === 'filtered') {
      tags = separarTags(tagsTexto)
      if (tags.some((t) => [...t].length > MAX_CARACTERES_DA_TAG)) {
        setErroTags(`Cada tag tem até ${MAX_CARACTERES_DA_TAG} caracteres.`)
        return
      }
      if (!tags.every(ehTagValida)) {
        setErroTags('Use letras, números, hífen e sublinhado, separados por vírgula.')
        return
      }
      if (tags.length > MAX_TAGS_DE_ROTEAMENTO) {
        setErroTags(mensagemDoCampo('routing_tags', 'out_of_range'))
        return
      }
    }

    setSalvando(true)
    try {
      await api.alterarRoteamentoDoCanal(canal.id, {
        scope,
        events: listaEventos,
        tags,
        target_ids: scope === 'filtered' ? [...targetIDs] : [],
        heartbeat_ids: scope === 'filtered' ? [...heartbeatIDs] : [],
      })
      aoSalvar()
      avisar(`Roteamento do canal ${nome} atualizado.`)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'validation_failed' && err.fields[0]) {
        const f = err.fields[0]
        if (f.field === 'tags') setErroTags(mensagemDoCampo('routing_tags', f.reason))
        else setErro(mensagemDoCampo(f.field, f.reason))
      } else {
        setErro(mensagemDe(err))
      }
    } finally {
      setSalvando(false)
    }
  }

  return (
    <form noValidate className="space-y-4" onSubmit={(e) => void enviar(e)}>
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      <fieldset className="space-y-1">
        <legend className="mb-1 text-sm font-semibold">Eventos</legend>
        {EVENTOS.map((ev) => (
          <CaixaDeMarcar
            key={ev.valor}
            checked={eventos.has(ev.valor)}
            onChange={() => {
              setErro(null)
              setEventos((atual) => alternarItem(atual, ev.valor))
            }}
          >
            {ev.rotulo}
          </CaixaDeMarcar>
        ))}
      </fieldset>
      <fieldset className="space-y-1">
        <legend className="mb-1 text-sm font-semibold">Monitores</legend>
        <div className="flex flex-wrap gap-x-6">
          <Opcao
            name="route_scope"
            value="all"
            checked={scope === 'all'}
            onChange={() => {
              setErro(null)
              setScope('all')
            }}
          >
            Todos os monitores
          </Opcao>
          <Opcao
            name="route_scope"
            value="filtered"
            checked={scope === 'filtered'}
            onChange={() => {
              setErro(null)
              setScope('filtered')
            }}
          >
            Filtrados
          </Opcao>
        </div>
      </fieldset>
      {scope === 'filtered' && (
        <div className="space-y-4 rounded-padrao bg-painel p-4">
          <p className="text-sm text-suave">
            O alerta sai quando o monitor casa com qualquer tag, alvo ou heartbeat marcado abaixo.
          </p>
          <Campo rotulo="Tags" erro={erroTags} ajuda="Separadas por vírgula. Ex.: prod, api.">
            {(a) => (
              <Entrada
                {...a}
                value={tagsTexto}
                onChange={(e) => {
                  setErroTags(undefined)
                  setTagsTexto(e.target.value)
                }}
              />
            )}
          </Campo>
          <fieldset className="space-y-1">
            <legend className="mb-1 text-sm font-semibold">Alvos</legend>
            {alvos.isPending ? (
              <p className="text-sm text-suave">Carregando alvos…</p>
            ) : alvos.isError ? (
              <div className="space-y-2">
                <p className="text-sm text-perigo">{mensagemDe(alvos.error)}</p>
                <Botao tipo="secundario" tamanho="pequeno" onClick={() => void alvos.refetch()}>
                  Tentar novamente
                </Botao>
              </div>
            ) : alvos.data.items.length === 0 ? (
              <p className="text-sm text-suave">Nenhum alvo cadastrado.</p>
            ) : (
              <div className="max-h-40 space-y-1 overflow-y-auto">
                {alvos.data.items.map((a) => (
                  <CaixaDeMarcar
                    key={a.id}
                    checked={targetIDs.has(a.id)}
                    onChange={() => setTargetIDs((atual) => alternarItem(atual, a.id))}
                  >
                    <span className="min-w-0 truncate">{a.name}</span>
                  </CaixaDeMarcar>
                ))}
              </div>
            )}
          </fieldset>
          <fieldset className="space-y-1">
            <legend className="mb-1 text-sm font-semibold">Heartbeats</legend>
            {heartbeats.isPending ? (
              <p className="text-sm text-suave">Carregando heartbeats…</p>
            ) : heartbeats.isError ? (
              <div className="space-y-2">
                <p className="text-sm text-perigo">{mensagemDe(heartbeats.error)}</p>
                <Botao tipo="secundario" tamanho="pequeno" onClick={() => void heartbeats.refetch()}>
                  Tentar novamente
                </Botao>
              </div>
            ) : heartbeats.data.items.length === 0 ? (
              <p className="text-sm text-suave">Nenhum heartbeat cadastrado.</p>
            ) : (
              <div className="max-h-40 space-y-1 overflow-y-auto">
                {heartbeats.data.items.map((h) => (
                  <CaixaDeMarcar
                    key={h.id}
                    checked={heartbeatIDs.has(h.id)}
                    onChange={() => setHeartbeatIDs((atual) => alternarItem(atual, h.id))}
                  >
                    <span className="min-w-0 truncate">{h.name}</span>
                  </CaixaDeMarcar>
                ))}
              </div>
            )}
          </fieldset>
        </div>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Botao tipo="secundario" disabled={salvando} onClick={aoFechar}>
          Cancelar
        </Botao>
        <Botao tipo="primario" type="submit" disabled={salvando}>
          {salvando ? 'Salvando…' : 'Salvar roteamento'}
        </Botao>
      </div>
    </form>
  )
}

export function DialogoDeRoteamento({
  canal,
  nome,
  aoFechar,
  aoSalvar,
}: {
  canal: Canal | null
  nome: string
  aoFechar: () => void
  aoSalvar: () => void
}) {
  return (
    <Dialogo
      aberto={canal !== null}
      aoMudar={(v) => !v && aoFechar()}
      titulo="Roteamento de alertas"
      descricao={canal ? `Escolha quais eventos e monitores disparam o canal ${nome}.` : undefined}
    >
      {canal && <FormularioDeRoteamento key={canal.id} canal={canal} nome={nome} aoFechar={aoFechar} aoSalvar={aoSalvar} />}
    </Dialogo>
  )
}
