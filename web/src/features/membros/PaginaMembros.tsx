import { useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { EstadoDaConsulta, Esqueleto } from '@/components/EstadoDaConsulta'
import { Titulo } from '@/components/Titulo'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Confirmar } from '@/components/ui/dialogo'
import { chaves, useConvites, useMembros } from '@/lib/api/consultas'
import { mensagemDe } from '@/lib/api/mensagens'
import type { ListaDeProjetos, Membro } from '@/lib/api/schemas'
import { pode, usePode } from '@/lib/permissoes'
import { cn } from '@/lib/utils'
import { useLimitesDoProjeto, useMeuId } from './comum'
import { ConvitesPendentes } from './ConvitesPendentes'
import { DialogoConvidar } from './DialogoConvidar'
import { ExclusaoDeProjeto } from './ExclusaoDeProjeto'
import { ListaDeMembros } from './ListaDeMembros'
import { RenomearProjeto } from './RenomearProjeto'
import { O_QUE_VOCE_PODE, PAPEIS } from './rotulos'
import { SecaoAuditoria } from './SecaoAuditoria'
import { SecaoChavesAPI } from './SecaoChavesAPI'
import { Titularidade } from './Titularidade'

// A página "Equipe e projeto" (D6-2): a equipe e os convites, o nome, a
// titularidade e sair. Cada seção aparece para quem pode usá-la; quem decide
// é o servidor.
export function PaginaMembros() {
  const { nome, papel } = useProjeto()
  const membros = useMembros()
  return (
    <div className="space-y-8">
      <header className="space-y-1">
        <Titulo aba="Equipe e projeto">Equipe e projeto</Titulo>
        <p className="text-suave">{nome}</p>
      </header>
      <section aria-labelledby="secao-equipe" aria-busy={membros.isPending || undefined} className={cn(estiloDeCartao, 'space-y-4')}>
        <h2 id="secao-equipe" className="font-display text-xl font-semibold">
          Equipe
        </h2>
        <EstadoDaConsulta
          consulta={membros}
          esqueleto={<Esqueleto linhas={3} />}
          mensagemDoErro="Não foi possível carregar a equipe. Confira a conexão e tente de novo."
        >
          {({ items }) => <Equipe membros={items} />}
        </EstadoDaConsulta>
      </section>
      <RenomearProjeto />
      {pode(papel, 'manage_members') && <SecaoChavesAPI />}
      {pode(papel, 'view_audit') && <SecaoAuditoria />}
      {pode(papel, 'manage_members') && membros.data && <Titularidade membros={membros.data.items} />}
      {membros.data && <SairDoProjeto membros={membros.data.items} />}
      <ExclusaoDeProjeto />
    </div>
  )
}

function Equipe({ membros }: { membros: Membro[] }) {
  const { papel } = useProjeto()
  const convida = usePode('invite_basic')
  const gerencia = usePode('manage_members')
  const convites = useConvites()
  const limites = useLimitesDoProjeto()
  const [convidando, setConvidando] = useState(false)
  const idDoTeto = useId()

  // As vagas (D6-7): membros além do titular mais convites pendentes. Só para
  // quem convida, e só com limits e a lista de convites na mão.
  const teto = limites?.members_per_project
  const pendentes = convites.data?.items
  const emUso = pendentes ? membros.filter((m) => !m.is_titular).length + pendentes.length : undefined
  const noTeto = teto !== undefined && emUso !== undefined && emUso >= teto

  return (
    <div className="space-y-4">
      {(papel === 'member' || papel === 'viewer') && (
        <p>
          Seu papel é {PAPEIS[papel].rotulo}: {O_QUE_VOCE_PODE[papel]}. Para mudar o papel, fale com um Administrador.
        </p>
      )}
      {convida && (
        <div className="flex flex-wrap items-center gap-4">
          {teto !== undefined && emUso !== undefined && <Vagas emUso={emUso} teto={teto} />}
          <div className="ml-auto">
            <Botao
              aria-disabled={noTeto || undefined}
              aria-describedby={noTeto ? idDoTeto : undefined}
              onClick={() => {
                if (!noTeto) setConvidando(true)
              }}
            >
              <Plus aria-hidden="true" className="size-4" />
              Convidar
            </Botao>
          </div>
          {noTeto && (
            <p id={idDoTeto} className="w-full text-sm text-suave">
              {gerencia
                ? 'Todas as vagas estão em uso. Revogue um convite ou remova alguém para convidar outra pessoa.'
                : 'Todas as vagas estão em uso. Um Administrador pode remover alguém, ou você pode revogar um convite.'}
            </p>
          )}
        </div>
      )}
      <ListaDeMembros membros={membros} />
      {convida && membros.length === 1 && (pendentes?.length ?? 0) === 0 && (
        <p className="text-suave">Só você por enquanto. Convide alguém para acompanhar os monitores com você.</p>
      )}
      {convida && (
        <EstadoDaConsulta consulta={convites} esqueleto={<Esqueleto linhas={1} />}>
          {({ items }) => <ConvitesPendentes convites={items} agora={new Date(convites.dataUpdatedAt)} />}
        </EstadoDaConsulta>
      )}
      {convida && <DialogoConvidar aberto={convidando} aoFechar={() => setConvidando(false)} />}
    </div>
  )
}

// "2 de 3 vagas em uso", com um ponto por vaga (desenho; o texto diz o
// número).
function Vagas({ emUso, teto }: { emUso: number; teto: number }) {
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <span aria-hidden="true" className="flex gap-1">
          {Array.from({ length: teto }, (_, i) => (
            <span key={i} className={cn('size-2.5 rounded-full border border-primaria', i < emUso && 'bg-primaria')} />
          ))}
        </span>
        <span className="text-sm font-semibold">{`${emUso} de ${teto} vagas em uso`}</span>
      </div>
      <p className="text-meta text-suave">Convites pendentes ocupam vaga. O titular não ocupa.</p>
    </div>
  )
}

// Sair do projeto: não aparece para o titular. Depois do DELETE do próprio
// id, o projeto sai da lista guardada antes de ir à raiz: com a lista velha,
// a raiz voltaria ao projeto lembrado, que já não é da pessoa.
function SairDoProjeto({ membros }: { membros: Membro[] }) {
  const { id, nome } = useProjeto()
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const avisar = useAvisar()
  const meuId = useMeuId()
  const [confirmando, setConfirmando] = useState(false)
  const [ocupado, setOcupado] = useState(false)
  const emVoo = useRef(false)
  const eu = membros.find((m) => m.user_id === meuId)
  if (!eu || eu.is_titular) return null

  const sair = async () => {
    if (emVoo.current) return
    emVoo.current = true
    setOcupado(true)
    try {
      await api.removerMembro(eu.user_id)
    } catch (e) {
      setConfirmando(false)
      avisar(mensagemDe(e), 'erro')
      return
    } finally {
      emVoo.current = false
      setOcupado(false)
    }
    qc.setQueryData<ListaDeProjetos>(chaves.projetos, (lista) =>
      lista ? { items: lista.items.filter((p) => p.id !== id) } : lista,
    )
    await navigate('/', { replace: true })
    void qc.invalidateQueries({ queryKey: chaves.projetos })
    avisar(`Você saiu de ${nome}.`)
  }

  return (
    <section aria-labelledby="secao-sair" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="secao-sair" className="font-display text-xl font-semibold">
        Sair do projeto
      </h2>
      <p>Você perde o acesso a {nome} na hora. Para voltar, alguém da equipe precisa convidar você de novo.</p>
      <Botao tipo="terciario" onClick={() => setConfirmando(true)}>
        Sair do projeto
      </Botao>
      <Confirmar
        aberto={confirmando}
        aoMudar={setConfirmando}
        titulo={`Sair de ${nome}?`}
        descricao="Você perde o acesso na hora. Para voltar, alguém da equipe precisa convidar você de novo."
        acao="Sair do projeto"
        aoConfirmar={() => void sair()}
        ocupado={ocupado}
      />
    </section>
  )
}
