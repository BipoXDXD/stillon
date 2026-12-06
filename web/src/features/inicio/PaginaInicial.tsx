import { Link } from 'react-router'
import { BotaoDeTema } from '@/app/BotaoDeTema'
import { AvisoDeContexto } from '@/components/AvisoDeContexto'
import { Marca } from '@/components/Marca'
import { Titulo } from '@/components/Titulo'
import { Botao } from '@/components/ui/botao'
import { useConfigDoCadastro } from '@/lib/api/consultas'
import { PreviaDoPainel } from './PreviaDoPainel'

const RECURSOS = [
  {
    titulo: 'Sondas HTTP, conteúdo e certificado TLS',
    descricao:
      'Verifica GET, HEAD ou POST a partir de 5 minutos, valida texto ou ponteiro JSON no corpo e avisa antes do vencimento do TLS.',
  },
  {
    titulo: 'Heartbeats para cron jobs e workers',
    descricao:
      'Gera uma URL única de ping para tarefas agendadas e dispara incidente se o sinal atrasar ou falhar.',
  },
  {
    titulo: 'Alertas sem ruído no Discord e por e-mail',
    descricao:
      'Incidentes só abrem e fecham após confirmações seguidas, com fila de entrega confiável e histórico por serviço.',
  },
  {
    titulo: 'Página de status leve e conta protegida',
    descricao:
      'Publique /p/seu-projeto em HTML puro (~2 KB, sem JavaScript), com 2FA por aplicativo, papéis por projeto e exportação completa dos dados.',
  },
] as const

const COTAS_GRATUITAS = [
  { item: 'Alvos HTTP', limite: '20 alvos somando os projetos da conta' },
  { item: 'Heartbeats', limite: '20 tarefas agendadas somando os projetos da conta' },
  { item: 'Intervalo entre sondas', limite: 'Mínimo de 5 minutos' },
  { item: 'Projetos', limite: 'Até 3 projetos por conta' },
  { item: 'Membros por projeto', limite: 'Até 3 membros extras além do titular' },
  { item: 'Canais de aviso', limite: 'Até 5 canais por projeto (Discord e e-mail)' },
] as const

export function PaginaInicial() {
  const configDoCadastro = useConfigDoCadastro()
  const cadastroLigado = configDoCadastro.isSuccess && configDoCadastro.data.enabled

  return (
    <div className="flex min-h-dvh flex-col bg-fundo text-texto">
      <a
        href="#conteudo-principal"
        className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:rounded-padrao focus:bg-superficie focus:p-2"
      >
        Pular para o conteúdo
      </a>
      <AvisoDeContexto />

      <header className="border-b border-borda bg-superficie">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-4 px-4 py-3 sm:px-6">
          <Marca />
          <nav aria-label="Seções da página" className="hidden items-center gap-6 md:flex">
            <a href="#recursos" className="alvo-de-toque text-sm text-suave transition-colors duration-150 hover:text-texto">
              Recursos
            </a>
            <a href="#plano-gratuito" className="alvo-de-toque text-sm text-suave transition-colors duration-150 hover:text-texto">
              Plano gratuito
            </a>
          </nav>
          <div className="flex flex-wrap items-center gap-2">
            <BotaoDeTema />
            <Botao asChild tipo="secundario">
              <Link to="/login">Entrar</Link>
            </Botao>
            {cadastroLigado && (
              <Botao asChild tipo="primario">
                <Link to="/signup">Criar conta</Link>
              </Botao>
            )}
          </div>
        </div>
      </header>

      <main id="conteudo-principal" tabIndex={-1} className="flex-1 outline-none">
        <section className="mx-auto grid max-w-6xl items-center gap-8 px-4 py-12 sm:px-6 lg:grid-cols-12 lg:gap-12 lg:py-16">
          <div className="min-w-0 space-y-6 lg:col-span-5">
            <Titulo aba="Monitoramento de disponibilidade" semProjeto>
              Saiba antes quando um serviço sair do ar.
            </Titulo>
            <p className="max-w-xl text-lg text-suave">
              Sondas HTTP, heartbeats de tarefas agendadas, alertas no Discord e por e-mail sem ruído e uma página de
              status em HTML puro, sem JavaScript.
            </p>
            <div className="flex flex-wrap items-center gap-3">
              {cadastroLigado ? (
                <>
                  <Botao asChild tipo="primario">
                    <Link to="/signup">Criar conta gratuita</Link>
                  </Botao>
                  <Botao asChild tipo="secundario">
                    <Link to="/login">Entrar no painel</Link>
                  </Botao>
                </>
              ) : (
                <Botao asChild tipo="primario">
                  <Link to="/login">Entrar no painel</Link>
                </Botao>
              )}
            </div>
            <p className="text-sm text-suave">
              Gratuito, sem cartão de crédito · até 20 alvos HTTP e 20 heartbeats na conta.
            </p>
          </div>
          <div className="min-w-0 lg:col-span-7">
            <PreviaDoPainel />
          </div>
        </section>

        <section id="recursos" className="border-t border-borda py-12 lg:py-16">
          <div className="mx-auto max-w-6xl space-y-8 px-4 sm:px-6">
            <h2 className="font-display text-2xl font-semibold sm:text-3xl">
              Monitoramento direto, sem ruído nem excesso
            </h2>
            <div className="grid gap-8 md:grid-cols-2">
              {RECURSOS.map((r) => (
                <div key={r.titulo} className="space-y-2 border-t border-borda pt-6">
                  <h3 className="font-display text-xl font-semibold text-texto">{r.titulo}</h3>
                  <p className="text-suave">{r.descricao}</p>
                </div>
              ))}
            </div>
          </div>
        </section>

        <section id="plano-gratuito" className="border-t border-borda py-12 lg:py-16">
          <div className="mx-auto max-w-6xl px-4 sm:px-6">
            <div className="grid gap-8 rounded-padrao bg-painel p-6 sm:p-8 lg:grid-cols-12 lg:items-start">
              <div className="min-w-0 space-y-4 lg:col-span-5">
                <h2 className="font-display text-2xl font-semibold sm:text-3xl">Plano gratuito sem pegadinha</h2>
                <p className="text-suave">
                  Todos os recursos liberados para projetos pessoais, APIs e serviços em produção, com cotas claras
                  desde o primeiro dia.
                </p>
                <div className="pt-2">
                  {cadastroLigado ? (
                    <Botao asChild tipo="primario">
                      <Link to="/signup">Criar conta gratuita</Link>
                    </Botao>
                  ) : (
                    <Botao asChild tipo="primario">
                      <Link to="/login">Entrar</Link>
                    </Botao>
                  )}
                </div>
              </div>
              <dl className="divide-y divide-borda lg:col-span-7">
                {COTAS_GRATUITAS.map((c) => (
                  <div key={c.item} className="flex flex-wrap items-baseline justify-between gap-2 py-3 first:pt-0 last:pb-0">
                    <dt className="font-semibold text-texto">{c.item}</dt>
                    <dd className="text-sm text-suave">{c.limite}</dd>
                  </div>
                ))}
              </dl>
            </div>
          </div>
        </section>
      </main>

      <footer className="border-t border-borda bg-superficie py-8">
        <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 text-sm text-suave sm:flex-row sm:items-center sm:justify-between sm:px-6">
          <div className="space-y-1">
            <p className="font-semibold text-texto">Return to Monkey Corporation</p>
            <p>
              <a
                href="mailto:contact@stillon.tech"
                className="alvo-de-toque font-semibold text-primaria underline underline-offset-4"
              >
                contact@stillon.tech
              </a>
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-6">
            <Link to="/login" className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
              Entrar
            </Link>
            {cadastroLigado && (
              <>
                <Link to="/signup" className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
                  Criar conta
                </Link>
                <Link to="/termos" className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
                  Termos de Uso
                </Link>
                <Link to="/privacidade" className="alvo-de-toque font-semibold text-primaria underline underline-offset-4">
                  Política de Privacidade
                </Link>
              </>
            )}
          </div>
        </div>
      </footer>
    </div>
  )
}
