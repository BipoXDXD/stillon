import { Ban, Bell, CircleCheck, CircleHelp, CircleX, Clock, type LucideIcon } from 'lucide-react'
import { useState } from 'react'
import { Selo, type TomDoSelo } from '@/components/SeloDeEstado'
import { Botao } from '@/components/ui/botao'
import { Campo, ErroDoFormulario, Selecao } from '@/components/ui/campo'
import { Dialogo } from '@/components/ui/dialogo'
import { Esqueleto } from '@/components/ui/esqueleto'
import { useEntregasDoCanal } from '@/lib/api/consultas'
import type { FiltroEntregasCanal } from '@/lib/api/cliente'
import { mensagemDe, textoDoErroDeCanal } from '@/lib/api/mensagens'
import type { Canal, EntregaDeCanal } from '@/lib/api/schemas'
import { dataHora, plural } from '@/lib/format'

const rotuloDoStatus: Record<EntregaDeCanal['status'], { texto: string; tom: TomDoSelo; Icone: LucideIcon }> = {
  sent: { texto: 'Enviada', tom: 'no-ar', Icone: CircleCheck },
  pending: { texto: 'Pendente', tom: 'degradado', Icone: Clock },
  failed: { texto: 'Falhou', tom: 'fora', Icone: CircleX },
  cancelled: { texto: 'Cancelada', tom: 'sem-dados', Icone: Ban },
  unknown: { texto: 'Outro status', tom: 'sem-dados', Icone: CircleHelp },
}

function rotuloDoEvento(ev: EntregaDeCanal['event']): string {
  switch (ev) {
    case 'opened':
      return 'Abertura'
    case 'resolved':
      return 'Resolução'
    case 'reminder':
      return 'Lembrete'
    case 'tls_expiring':
      return 'TLS vencendo'
    case 'unknown':
      return 'Outro evento'
  }
}

function ConteudoDeEntregas({ canal, aoFechar }: { canal: Canal; aoFechar: () => void }) {
  const [statusFiltro, setStatusFiltro] = useState<NonNullable<FiltroEntregasCanal['status']> | ''>('')
  const [eventoFiltro, setEventoFiltro] = useState<NonNullable<FiltroEntregasCanal['event']> | ''>('')

  const consulta = useEntregasDoCanal(
    canal.id,
    statusFiltro || undefined,
    eventoFiltro || undefined,
  )
  const itens = consulta.data?.pages.flatMap((p) => p.items) ?? []
  const temFiltro = statusFiltro !== '' || eventoFiltro !== ''

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2">
        <Campo rotulo="Status">
          {(a) => (
            <Selecao
              {...a}
              value={statusFiltro}
              onChange={(e) => setStatusFiltro(e.target.value as typeof statusFiltro)}
            >
              <option value="">Todos os status</option>
              <option value="sent">Enviada</option>
              <option value="pending">Pendente</option>
              <option value="failed">Falhou</option>
              <option value="cancelled">Cancelada</option>
            </Selecao>
          )}
        </Campo>
        <Campo rotulo="Evento">
          {(a) => (
            <Selecao
              {...a}
              value={eventoFiltro}
              onChange={(e) => setEventoFiltro(e.target.value as typeof eventoFiltro)}
            >
              <option value="">Todos os eventos</option>
              <option value="opened">Abertura</option>
              <option value="resolved">Resolução</option>
              <option value="reminder">Lembrete</option>
              <option value="tls_expiring">TLS vencendo</option>
            </Selecao>
          )}
        </Campo>
      </div>

      {consulta.isPending ? (
        <div className="space-y-2" aria-label="Carregando entregas">
          <span className="sr-only">Carregando entregas…</span>
          <Esqueleto className="h-16" />
          <Esqueleto className="h-16" />
        </div>
      ) : consulta.isError ? (
        <div className="space-y-3">
          <ErroDoFormulario>{mensagemDe(consulta.error)}</ErroDoFormulario>
          <Botao tipo="secundario" tamanho="pequeno" onClick={() => void consulta.refetch()}>
            Tentar novamente
          </Botao>
        </div>
      ) : itens.length === 0 ? (
        <div className="flex flex-col items-center gap-2 rounded-padrao bg-painel p-6 text-center">
          <Bell aria-hidden="true" className="size-6 text-suave" />
          <p className="font-semibold">Nenhuma entrega encontrada.</p>
          <p className="text-sm text-suave">
            {temFiltro
              ? 'Nenhuma entrega corresponde aos filtros selecionados.'
              : 'Quando este canal enviar alertas, o histórico aparecerá aqui.'}
          </p>
        </div>
      ) : (
        <ul className="max-h-80 space-y-2 overflow-y-auto">
          {itens.map((d) => {
            const st = rotuloDoStatus[d.status]
            return (
              <li key={d.id} className="space-y-1 rounded-padrao bg-painel p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="min-w-0 font-semibold break-words">{d.target_name || 'Monitor'}</span>
                  <Selo tom={st.tom} Icone={st.Icone}>{st.texto}</Selo>
                </div>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-suave tabular-nums">
                  <span>{rotuloDoEvento(d.event)}</span>
                  <span>{plural(d.attempts, 'tentativa', 'tentativas')}</span>
                  <span>{dataHora(d.sent_at ?? d.created_at)}</span>
                </div>
                {d.last_error && (
                  <p className="text-meta text-perigo">{textoDoErroDeCanal(d.last_error)}</p>
                )}
              </li>
            )
          })}
        </ul>
      )}

      {consulta.hasNextPage && (
        <Botao
          tipo="secundario"
          className="w-full"
          disabled={consulta.isFetchingNextPage}
          onClick={() => void consulta.fetchNextPage()}
        >
          {consulta.isFetchingNextPage ? 'Carregando…' : 'Carregar mais'}
        </Botao>
      )}

      <div className="flex justify-end">
        <Botao tipo="secundario" onClick={aoFechar}>
          Fechar
        </Botao>
      </div>
    </div>
  )
}

export function DialogoDeEntregas({
  canal,
  nome,
  aoFechar,
}: {
  canal: Canal | null
  nome: string
  aoFechar: () => void
}) {
  return (
    <Dialogo
      aberto={canal !== null}
      aoMudar={(v) => !v && aoFechar()}
      titulo="Histórico de entregas"
      descricao={canal ? `Entregas recentes do canal ${nome}.` : undefined}
    >
      {canal && <ConteudoDeEntregas key={canal.id} canal={canal} aoFechar={aoFechar} />}
    </Dialogo>
  )
}
