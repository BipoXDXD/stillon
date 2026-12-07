import { Check } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router'
import { useProjeto, useRotaDoProjeto } from '@/app/projeto'
import { BotaoQueSome, TITULO_DA_TELA } from '@/components/ui/botao'
import { useCanais, usePaginas } from '@/lib/api/consultas'
import { usePode } from '@/lib/permissoes'

const PREFIXO_CHAVE = 'stillon.onboarding.dispensado.'

function chaveDeDispensa(projetoId: string): string {
  return `${PREFIXO_CHAVE}${projetoId}`
}

function lerDispensado(projetoId: string): boolean {
  try {
    return localStorage.getItem(chaveDeDispensa(projetoId)) === '1'
  } catch {
    return false
  }
}

function gravarDispensado(projetoId: string): void {
  try {
    localStorage.setItem(chaveDeDispensa(projetoId), '1')
  } catch {
    // Aba privada ou cookies bloqueados não devem impedir dispensar na sessão.
  }
}

export function OnboardingDoProjeto({ totalMonitores }: { totalMonitores: number }) {
  const projeto = useProjeto()
  const podeCadastrar = usePode('edit_monitors')
  if (!podeCadastrar) return null
  return <OnboardingDoProjetoInterno key={projeto.id} projetoId={projeto.id} totalMonitores={totalMonitores} />
}

function OnboardingDoProjetoInterno({
  projetoId,
  totalMonitores,
}: {
  projetoId: string
  totalMonitores: number
}) {
  const [dispensado, setDispensado] = useState(() => lerDispensado(projetoId))
  const noProjeto = useRotaDoProjeto()
  const canais = useCanais()
  const paginas = usePaginas()

  if (dispensado || canais.isPending || paginas.isPending) return null

  const passo1 = totalMonitores > 0
  const itensCanais = canais.data?.items ?? []
  const passo2 = itensCanais.some((c) => c.status === 'verified')
  const passo3 = paginas.data?.items.some((p) => p.published) ?? false
  const concluidos = [passo1, passo2, passo3].filter(Boolean).length
  const comFalhaNaConsulta = canais.isError || paginas.isError

  const dispensar = () => {
    gravarDispensado(projetoId)
    setDispensado(true)
  }

  return (
    <section
      aria-label="Guia inicial do projeto"
      className="rounded-padrao border border-borda bg-superficie p-6 sombra-nivel-1"
    >
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <h2 className="text-lg font-semibold text-texto">Primeiros passos</h2>
          <p className="text-sm text-suave">
            {comFalhaNaConsulta
              ? 'Configure o básico do projeto.'
              : `Configure o básico do projeto (${concluidos} de 3 concluídos).`}
          </p>
        </div>
        <BotaoQueSome tipo="terciario" tamanho="pequeno" reserva={TITULO_DA_TELA} onClick={dispensar}>
          Dispensar guia
        </BotaoQueSome>
      </div>

      <ol className="mt-4 divide-y divide-borda">
        <Passo
          numero={1}
          titulo="Cadastrar primeiro alvo HTTP ou heartbeat"
          concluido={passo1}
          acoes={
            <>
              <Link
                to={noProjeto('/targets/new')}
                className="inline-flex min-h-11 items-center rounded-padrao px-2 text-sm font-semibold text-primaria underline underline-offset-4 hover:bg-primaria-100"
              >
                Novo alvo HTTP
              </Link>
              <Link
                to={noProjeto('/heartbeats/new')}
                className="inline-flex min-h-11 items-center rounded-padrao px-2 text-sm font-semibold text-primaria underline underline-offset-4 hover:bg-primaria-100"
              >
                Novo heartbeat
              </Link>
            </>
          }
        />
        <Passo
          numero={2}
          titulo="Configurar canal de aviso (Discord, webhook ou e-mail)"
          concluido={passo2}
          acoes={
            <Link
              to={noProjeto('/channels')}
              className="inline-flex min-h-11 items-center rounded-padrao px-2 text-sm font-semibold text-primaria underline underline-offset-4 hover:bg-primaria-100"
            >
              Abrir canais
            </Link>
          }
        />
        <Passo
          numero={3}
          titulo="Publicar página de status"
          concluido={passo3}
          acoes={
            <Link
              to={noProjeto('/status-pages')}
              className="inline-flex min-h-11 items-center rounded-padrao px-2 text-sm font-semibold text-primaria underline underline-offset-4 hover:bg-primaria-100"
            >
              Abrir página de status
            </Link>
          }
        />
      </ol>
    </section>
  )
}

function Passo({
  numero,
  titulo,
  concluido,
  acoes,
}: {
  numero: number
  titulo: string
  concluido: boolean
  acoes: React.ReactNode
}) {
  return (
    <li className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
      <div className="flex min-w-0 items-center gap-3">
        {concluido ? (
          <span
            aria-hidden="true"
            className="inline-flex size-6 shrink-0 items-center justify-center rounded-full bg-no-ar-100 text-no-ar"
          >
            <Check className="size-4" />
          </span>
        ) : (
          <span
            aria-hidden="true"
            className="inline-flex size-6 shrink-0 items-center justify-center rounded-full bg-painel text-meta font-semibold text-suave"
          >
            {numero}
          </span>
        )}
        <span className={concluido ? 'text-sm text-suave' : 'text-sm font-semibold text-texto'}>
          {titulo}
        </span>
        {concluido && (
          <span className="rounded-full bg-no-ar-100 px-2 py-1 text-meta font-semibold text-no-ar">
            Concluído
          </span>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">{acoes}</div>
    </li>
  )
}
