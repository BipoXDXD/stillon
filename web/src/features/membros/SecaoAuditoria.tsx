import { History, KeyRound, Shield, User } from 'lucide-react'
import { useState } from 'react'
import { Esqueleto } from '@/components/EstadoDaConsulta'
import { Selo } from '@/components/SeloDeEstado'
import { Botao } from '@/components/ui/botao'
import { Campo, Selecao } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { useAuditoria, useSemRede } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import type { RegistroDeAuditoria } from '@/lib/api/schemas'
import { dataHora } from '@/lib/format'
import { cn } from '@/lib/utils'

const ROTULOS_DE_ENTIDADE: Record<string, string> = {
  target: 'Alvo',
  maintenance_window: 'Manutenção',
  status_update: 'Atualização de status',
  heartbeat: 'Heartbeat',
  incident: 'Incidente',
  notif_channel: 'Canal',
  status_page: 'Status page',
  api_key: 'Chave de API',
  member: 'Membro',
  invitation: 'Convite',
  project: 'Projeto',
}

const ROTULOS_DE_ACAO: Record<string, string> = {
  'target.created': 'Alvo criado',
  'target.updated': 'Alvo atualizado',
  'target.deleted': 'Alvo excluído',
  'maintenance.created': 'Manutenção criada',
  'maintenance.deleted': 'Manutenção excluída',
  'status_update.created': 'Atualização publicada',
  'heartbeat.created': 'Heartbeat criado',
  'heartbeat.updated': 'Heartbeat atualizado',
  'heartbeat.deleted': 'Heartbeat excluído',
  'heartbeat.cloned': 'Heartbeat duplicado',
  'heartbeat.events_cleared': 'Eventos de heartbeat limpos',
  'heartbeat.token_rotated': 'Token de heartbeat rotacionado',
  'heartbeat.incident_acknowledged': 'Incidente de heartbeat reconhecido',
  'incident.acknowledged': 'Incidente reconhecido',
  'channel.created': 'Canal criado',
  'channel.updated': 'Canal atualizado',
  'channel.routing.updated': 'Roteamento de canal atualizado',
  'channel.deleted': 'Canal excluído',
  'channel.verification_resent': 'Verificação de canal reenviada',
  'notification.failed': 'Falha na notificação',
  'status_page.created': 'Status page criada',
  'status_page.updated': 'Status page atualizada',
  'api_key.created': 'Chave de API criada',
  'api_key.revoked': 'Chave de API revogada',
  'member.role_changed': 'Papel de membro alterado',
  'member.removed': 'Membro removido',
  'invitation.created': 'Convite enviado',
  'invitation.revoked': 'Convite revogado',
  'project.renamed': 'Projeto renomeado',
  'project.transfer_proposed': 'Transferência de titularidade proposta',
  'project.transfer_cancelled': 'Transferência de titularidade cancelada',
  'project.transfer_accepted': 'Transferência de titularidade aceita',
}

const OPCOES_DE_ENTIDADE = Object.entries(ROTULOS_DE_ENTIDADE)
const OPCOES_DE_ACAO = Object.entries(ROTULOS_DE_ACAO)

const LIMITE_DA_PAGINA = 20

function SeloDeAtor({ item }: { item: RegistroDeAuditoria }) {
  if (item.actor_type === 'api_key') {
    return (
      <div className="space-y-1">
        <Selo tom="primaria" Icone={KeyRound}>
          API Key
        </Selo>
        <p className="text-meta text-suave">
          {item.api_key_name ?? 'Chave'}
          {item.api_key_prefix ? ` (${item.api_key_prefix}…)` : ''}
        </p>
      </div>
    )
  }
  if (item.actor_type === 'user') {
    return (
      <div className="space-y-1">
        <Selo tom="sem-dados" Icone={User}>
          Sessão
        </Selo>
        <p className="text-meta break-all text-suave">{item.actor_email ?? 'Usuário'}</p>
      </div>
    )
  }
  return (
    <Selo tom="sem-dados" Icone={Shield}>
      Sistema
    </Selo>
  )
}

function textoDaEntidade(entity: string | null): string {
  if (!entity) return '—'
  return ROTULOS_DE_ENTIDADE[entity] ?? entity
}

// Seção de trilha de auditoria do projeto (Frente 4), visível para
// Administrador (owner) e Gestor (manager). Nunca exibe ip_hash.
export function SecaoAuditoria() {
  const [entity, setEntity] = useState('')
  const [action, setAction] = useState('')
  const semRede = useSemRede()
  const auditoria = useAuditoria({
    entity: entity || undefined,
    action: action || undefined,
    limit: LIMITE_DA_PAGINA,
  })

  const itens = auditoria.data?.pages.flatMap((p) => p.items) ?? []
  const filtrado = entity !== '' || action !== ''

  return (
    <section
      aria-labelledby="secao-auditoria"
      aria-busy={auditoria.isPending || undefined}
      className={cn(estiloDeCartao, 'space-y-4')}
    >
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <h2 id="secao-auditoria" className="font-display text-xl font-semibold">
            Auditoria
          </h2>
          <p className="text-sm text-suave">
            Registro de alterações, acessos e automações executadas neste projeto.
          </p>
        </div>
        {filtrado && (
          <Botao
            tipo="secundario"
            tamanho="pequeno"
            onClick={() => {
              setEntity('')
              setAction('')
            }}
          >
            Limpar filtros
          </Botao>
        )}
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <Campo rotulo="Entidade">
          {(a11y) => (
            <Selecao value={entity} onChange={(e) => setEntity(e.target.value)} {...a11y}>
              <option value="">Todas as entidades</option>
              {OPCOES_DE_ENTIDADE.map(([valor, rotulo]) => (
                <option key={valor} value={valor}>
                  {rotulo}
                </option>
              ))}
            </Selecao>
          )}
        </Campo>
        <Campo rotulo="Ação">
          {(a11y) => (
            <Selecao value={action} onChange={(e) => setAction(e.target.value)} {...a11y}>
              <option value="">Todas as ações</option>
              {OPCOES_DE_ACAO.map(([valor, rotulo]) => (
                <option key={valor} value={valor}>
                  {rotulo}
                </option>
              ))}
            </Selecao>
          )}
        </Campo>
      </div>

      {auditoria.isPending ? (
        semRede ? (
          <p className="rounded-padrao bg-painel p-4 text-sm text-suave">
            A trilha de auditoria carrega quando a conexão voltar.
          </p>
        ) : (
          <Esqueleto linhas={3} />
        )
      ) : auditoria.isError && auditoria.data === undefined ? (
        <div role="alert" className="space-y-3 rounded-padrao border border-perigo bg-fora-100 p-4 text-sm text-fora-700">
          <p>
            {mensagemDe(auditoria.error) ||
              'Não foi possível carregar o histórico de auditoria. Confira a conexão e tente de novo.'}
          </p>
          <Botao tipo="secundario" tamanho="pequeno" onClick={() => void auditoria.refetch()}>
            Tentar de novo
          </Botao>
        </div>
      ) : itens.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-3 py-8 text-center">
          <div
            aria-hidden="true"
            className="inline-flex size-12 items-center justify-center rounded-full bg-primaria-100 text-primaria"
          >
            <History className="size-5" />
          </div>
          <div className="space-y-1">
            <p className="text-sm font-semibold">
              {filtrado ? 'Nenhum evento encontrado' : 'Nenhum evento registrado'}
            </p>
            <p className="text-sm text-suave">
              {filtrado
                ? 'Ajuste ou limpe os filtros para ver outros registros.'
                : 'Ações realizadas por membros ou chaves de API aparecerão aqui.'}
            </p>
          </div>
        </div>
      ) : (
        <div className="space-y-4">
          <table aria-label="Registros de auditoria do projeto" className="w-full table-fixed border-collapse text-left text-sm sm:table-auto">
            <thead>
              <tr className="border-b border-borda text-meta text-suave">
                <th scope="col" className="w-[24%] py-2 pr-2 font-semibold sm:w-auto sm:pr-4">
                  Quando
                </th>
                <th scope="col" className="w-[28%] py-2 pr-2 font-semibold sm:w-auto sm:pr-4">
                  Ação
                </th>
                <th scope="col" className="w-[20%] py-2 pr-2 font-semibold sm:w-auto sm:pr-4">
                  Entidade
                </th>
                <th scope="col" className="w-[28%] py-2 font-semibold sm:w-auto">
                  Ator
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-borda">
              {itens.map((item) => (
                <tr key={item.id} className="align-top">
                  <td className="py-3 pr-2 tabular-nums text-suave break-words sm:pr-4 sm:whitespace-nowrap">
                    {dataHora(item.at)}
                  </td>
                  <td className="py-3 pr-2 break-words sm:pr-4">
                    <p className="font-semibold">{ROTULOS_DE_ACAO[item.action] ?? item.action}</p>
                    <code className="block break-all font-mono text-meta text-suave">{item.action}</code>
                  </td>
                  <td className="py-3 pr-2 break-words sm:pr-4">
                    <p>{textoDaEntidade(item.entity)}</p>
                    {item.entity_id && (
                      <code className="block break-all font-mono text-meta text-suave">{item.entity_id.slice(0, 8)}</code>
                    )}
                  </td>
                  <td className="py-3 break-words">
                    <SeloDeAtor item={item} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>

          {auditoria.hasNextPage && (
            <div className="flex justify-center pt-2">
              <Botao
                tipo="secundario"
                tamanho="pequeno"
                aria-disabled={auditoria.isFetchingNextPage || undefined}
                onClick={() => {
                  if (!auditoria.isFetchingNextPage) void auditoria.fetchNextPage()
                }}
              >
                {auditoria.isFetchingNextPage ? 'Carregando…' : 'Carregar mais'}
              </Botao>
            </div>
          )}
        </div>
      )}
    </section>
  )
}
