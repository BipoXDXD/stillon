import { useRef } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router'
import { AvisoDeContexto } from '@/components/AvisoDeContexto'
import { Marca } from '@/components/Marca'
import { BotaoQueSome, TITULO_DA_TELA, useReservaDeFoco } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Esqueleto } from '@/components/ui/esqueleto'
import { PaginaInicial } from '@/features/inicio/PaginaInicial'
import { cn } from '@/lib/utils'
import { useSessao } from './contexto'

// O splash da verificação do boot e do chunk de uma rota sob demanda. É o
// <main> da vez (tabIndex -1): o "Tentar de novo" da porta, que some no
// clique, deixa o foco aqui, e daqui ele segue para a tela que vier depois
// (o painel, o login ou a própria porta, se a rede falhar de novo).
export function SplashDoPainel() {
  const eu = useRef<HTMLElement>(null)
  useReservaDeFoco(eu, TITULO_DA_TELA)
  return (
    <>
      <AvisoDeContexto />
      {/* Sem aria-busy no <main>: ele recebe o foco, e o leitor de tela
          calaria o que está nele. O texto é um status (<output>). */}
      <main ref={eu} tabIndex={-1} className="grid min-h-screen place-items-center px-4 outline-none">
        <div className="flex w-full max-w-xs flex-col items-center gap-4 text-center">
          <Marca tamanho="grande" />
          <div className="w-full space-y-2">
            <Esqueleto className="h-3 w-full" />
            <Esqueleto className="mx-auto h-3 w-2/3" />
          </div>
          <output className="text-sm text-suave">Carregando o StillOn…</output>
        </div>
      </main>
    </>
  )
}

// A porta das rotas autenticadas. Enquanto o boot verifica o cookie, um
// splash — nunca o /login, que piscaria a cada F5 (spec §11.2, item 1).
export function ExigirSessao() {
  const { sessao, estado, motivo } = useSessao()
  const local = useLocation()

  if (estado === 'verificando') return <SplashDoPainel />
  if (estado === 'offline') {
    return (
      <>
        <AvisoDeContexto />
        <main className="mx-auto mt-16 max-w-[27rem] px-4">
          <div className={cn(estiloDeCartao, 'space-y-4 text-center')}>
            <div className="flex justify-center">
              <Marca />
            </div>
            {/* tabIndex -1: a reserva do foco quando o splash da nova tentativa some
                e a rede falhou de novo. */}
            <h1 tabIndex={-1} className="text-xl font-semibold outline-none">
              Não foi possível falar com o servidor
            </h1>
            {/* O alerta é só a mensagem: envolvendo o <h1> focado, o título
                seria lido duas vezes. */}
            <p role="alert" className="text-sm text-suave">
              Sua sessão pode estar ativa; tente de novo em instantes.
            </p>
            <BotaoQueSome reserva={TITULO_DA_TELA} onClick={() => void sessao.tentarDeNovo()}>
              Tentar de novo
            </BotaoQueSome>
          </div>
        </main>
      </>
    )
  }
  if (estado === 'anonimo') {
    if (local.pathname === '/' && !motivo) return <PaginaInicial />
    const next = local.pathname + local.search
    const q = next === '/' ? '' : `?next=${encodeURIComponent(next)}`
    return <Navigate to={`/login${q}`} replace state={{ motivo }} />
  }
  return <Outlet />
}
