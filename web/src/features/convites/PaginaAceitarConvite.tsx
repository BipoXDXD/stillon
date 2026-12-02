import { useQueryClient } from '@tanstack/react-query'
import { ClockAlert, TriangleAlert, UserX } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useApi, useSessao } from '@/app/contexto'
import { Titulo } from '@/components/Titulo'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { ErroDoFormulario } from '@/components/ui/campo'
import { chaves, useMe } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import type { ListaDeProjetos } from '@/lib/api/schemas'
import { cn } from '@/lib/utils'
import { ESTILO_DO_LINK, MolduraPublica, SeloDeFluxo, TextoDeApoio } from '@/features/conta/comum'
import { useEnvioUnico } from '@/features/configuracoes/useEnvioUnico'
import { conviteSoNaMemoria, esquecerConvite, lerConvite } from './CapturaDoConvite'

type Tela = 'pronto' | 'indisponivel' | 'outra-conta'

// /invite/accept: dentro da porta da sessão e fora do Layout, no cartão do
// login (D6-5 B). Sem prévia do projeto (D6-8 A): a tela diz só com que
// conta a pessoa vai aceitar. Nada vai ao servidor na carga; o aceite é o
// clique.
export function PaginaAceitarConvite() {
  const [token] = useState(lerConvite)
  const [semArmazenamento] = useState(conviteSoNaMemoria)
  const [tela, setTela] = useState<Tela>(token === null ? 'indisponivel' : 'pronto')
  const [erro, setErro] = useState<string | null>(null)
  const { enviando, enviar } = useEnvioUnico()
  const api = useApi()
  const qc = useQueryClient()
  const navegar = useNavigate()
  const avisar = useAvisar()
  const email = useMe().data?.email

  const aceitar = (t: string) =>
    enviar(async () => {
      setErro(null)
      let projeto
      try {
        projeto = await api.aceitarConvite(t)
      } catch (e) {
        if (e instanceof ApiError && e.code === 'token_invalid') {
          // O token morto não volta a mostrar "Aceitar convite" nesta aba.
          esquecerConvite()
          setTela('indisponivel')
        }
        else if (e instanceof ApiError && e.code === 'invitation_other_account') setTela('outra-conta')
        else setErro(mensagemDe(e))
        return
      }
      esquecerConvite()
      // O projeto entra na lista antes da navegação: a rota dele só monta com
      // ele na lista (ProvedorDoProjeto). A releitura traz a ordem do servidor.
      qc.setQueryData<ListaDeProjetos>(chaves.projetos, (lista) =>
        lista && !lista.items.some((p) => p.id === projeto.id) ? { items: [...lista.items, projeto] } : lista,
      )
      await qc.invalidateQueries({ queryKey: chaves.projetos })
      await navegar(`/projects/${encodeURIComponent(projeto.id)}/`, { replace: true })
      avisar(`Você entrou em ${projeto.name}.`)
    })

  if (tela === 'indisponivel' || token === null) {
    return (
      <MolduraPublica>
        <SeloDeFluxo icone={<ClockAlert className="size-6" />} tom="alerta" />
        <Titulo key="indisponivel" aba="Convite indisponível">
          Convite indisponível
        </Titulo>
        <p>Este convite venceu, já foi usado ou foi revogado.</p>
        <TextoDeApoio>Peça um convite novo a quem convidou você. Cada convite vale por 7 dias e funciona uma vez.</TextoDeApoio>
        <Botao asChild tipo="secundario" className="w-full">
          <Link to="/">Ir para o painel</Link>
        </Botao>
      </MolduraPublica>
    )
  }

  if (tela === 'outra-conta') {
    return (
      <MolduraPublica>
        <SeloDeFluxo icone={<UserX className="size-6" />} tom="alerta" />
        <Titulo key="outra-conta" aba="Convite de outro e-mail">
          Convite de outro e-mail
        </Titulo>
        <p className="rounded-padrao border border-borda bg-painel p-3 text-sm">
          Você entrou como <strong className="font-semibold break-all">{email}</strong>, mas o convite foi enviado para outro endereço.
        </p>
        <TextoDeApoio>Saia e entre com a conta do e-mail que recebeu o convite.</TextoDeApoio>
        <BotaoDeSair className="w-full">Sair e entrar com outra conta</BotaoDeSair>
        <p className="text-sm">
          <Link to="/" className={cn('alvo-de-toque', ESTILO_DO_LINK)}>
            Ir para o painel
          </Link>
        </p>
      </MolduraPublica>
    )
  }

  return (
    <MolduraPublica>
      <Titulo key="pronto" aba="Aceitar convite">
        Aceitar convite
      </Titulo>
      {email && (
        <p className="rounded-padrao border border-borda bg-painel p-3 text-sm">
          Você está entrando como <strong className="font-semibold break-all">{email}</strong>.
        </p>
      )}
      {semArmazenamento && (
        <div className="flex items-start gap-2 rounded-padrao border border-borda bg-degradado-100 p-3 text-sm text-degradado-700">
          <TriangleAlert aria-hidden="true" className="mt-1 size-4 shrink-0" />
          <p className="min-w-0 flex-1">Não recarregue esta página: o navegador não guardou o convite.</p>
        </div>
      )}
      <TextoDeApoio>Ao aceitar, o projeto aparece no seu painel com o papel definido por quem convidou.</TextoDeApoio>
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      <Botao className="w-full" aria-disabled={enviando || undefined} onClick={() => void aceitar(token)}>
        {enviando ? 'Aceitando…' : 'Aceitar convite'}
      </Botao>
      <p className="text-sm">
        Não é esta conta? <BotaoDeSair comoLink>Entrar com outra conta</BotaoDeSair>
      </p>
    </MolduraPublica>
  )
}

// Sair mantém o token guardado: a porta da sessão leva ao login com
// ?next=/invite/accept, e a conta certa volta ao aceite. Um clique por vez,
// como o Sair do cabeçalho.
function BotaoDeSair({
  children,
  className,
  comoLink = false,
}: {
  children: string
  className?: string
  comoLink?: boolean
}) {
  const { sessao } = useSessao()
  const avisar = useAvisar()
  const { enviando, enviar } = useEnvioUnico()
  const sair = () =>
    enviar(async () => {
      try {
        await sessao.sair()
      } catch (e) {
        avisar(`Não foi possível sair. ${mensagemDe(e)}`, 'erro')
      }
    })
  if (comoLink) {
    return (
      <button
        type="button"
        aria-disabled={enviando || undefined}
        className={cn('alvo-de-toque', ESTILO_DO_LINK)}
        onClick={() => void sair()}
      >
        {children}
      </button>
    )
  }
  return (
    <Botao className={className} aria-disabled={enviando || undefined} onClick={() => void sair()}>
      {children}
    </Botao>
  )
}
