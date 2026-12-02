import { zodResolver } from '@hookform/resolvers/zod'
import { Eye, EyeOff } from 'lucide-react'
import { useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { Navigate, useLocation, useNavigate, useSearchParams } from 'react-router'
import { z } from 'zod'
import { useSessao } from '@/app/contexto'
import { Titulo } from '@/components/Titulo'
import { Botao } from '@/components/ui/botao'
import { Campo, Entrada, ErroDoFormulario } from '@/components/ui/campo'
import { LinkTerciario, MolduraPublica } from '@/features/conta/comum'
import { useConfigDoCadastro } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import type { Motivo } from '@/lib/api/sessao'

// Só caminho do painel. "//evil.example" e "/\evil" são URLs de outro host
// para o navegador; sem esta regra, o ?next= seria um open redirect. Duas
// regras: caractere de controle ou "\" em qualquer lugar recusa (o parser de
// URL descarta tab e quebra de linha, e "/\t/evil" viraria "//evil"); e o
// destino, resolvido contra a origem do painel, tem de continuar nela.
export function destinoSeguro(next: string | null): string {
  // Casar caractere de controle é o propósito desta regex.
  // oxlint-disable-next-line no-control-regex
  if (!next || !next.startsWith('/') || /[\u0000-\u001f\u007f\\]/.test(next)) return '/'
  try {
    if (new URL(next, location.origin).origin !== location.origin) return '/'
  } catch {
    return '/'
  }
  return next
}

// senha-redefinida: a tela de redefinição (features/conta) traz para cá.
const avisosDeMotivo: Partial<Record<Motivo | 'senha-redefinida', string>> = {
  'conta-excluida': 'Sua conta foi excluída.',
  expirou: 'Sua sessão terminou. Entre de novo.',
  'outra-aba': 'Você saiu em outra aba.',
  'encerrada-aqui': 'Você encerrou esta sessão.',
  'senha-redefinida': 'Senha redefinida. Entre com a senha nova.',
}

// O location.state vem do history do navegador: entra como unknown. A busca
// é pelas chaves próprias do mapa ("toString" está no protótipo).
function textoDoMotivoEm(state: unknown): string | undefined {
  if (typeof state !== 'object' || state === null) return undefined
  const motivo: unknown = Reflect.get(state, 'motivo')
  return Object.entries(avisosDeMotivo).find(([chave]) => chave === motivo)?.[1]
}

const ID_MOTIVO = 'motivo-do-fim-da-sessao'

const esquemaSenha = z.object({
  // O cliente nunca é mais estrito que o servidor. O login do servidor só
  // apara os espaços (auth.NormalizeEmail), e o cadastro aceita o que o
  // mail.ParseAddress aceita: domínio internacional e parte local com
  // acento. Um z.email() recusava esses na tela, e a conta nunca entrava.
  // O "@" não recusa ninguém: todo e-mail cadastrado tem um.
  email: z.string().trim().min(1, 'Informe o e-mail.').includes('@', { message: 'Informe um e-mail válido.' }),
  // Sem a política de tamanho: ela vale só para senha nova, e o login aceita
  // a senha antiga mais curta.
  senha: z.string().min(1, 'Informe a senha.'),
})

const esquemaCodigo = z.object({ codigo: z.string().trim().min(6, 'Informe o código.') })

export function PaginaLogin() {
  const { sessao, estado } = useSessao()
  const [params] = useSearchParams()
  const local = useLocation()
  const navegar = useNavigate()
  const [desafio, setDesafio] = useState<string | null>(null)
  const [recuperacao, setRecuperacao] = useState(false)
  const [senhaVisivel, setSenhaVisivel] = useState(false)
  const [erro, setErro] = useState<string | null>(null)
  const idEmail = useId()
  const idSenha = useId()
  const idErroEmail = `${idEmail}-erro`
  const idErroSenha = `${idSenha}-erro`
  // Os links do cadastro só com a config dizendo enabled: é o único sinal
  // público de que o servidor manda e-mail. Desligado, carregando ou com a
  // config falhando, o login fica como era.
  const configDoCadastro = useConfigDoCadastro()
  const cadastroLigado = configDoCadastro.isSuccess && configDoCadastro.data.enabled
  const destino = destinoSeguro(params.get('next'))
  const textoDoMotivo = textoDoMotivoEm(local.state)

  const senha = useForm({ resolver: zodResolver(esquemaSenha), defaultValues: { email: '', senha: '' } })
  const codigo = useForm({ resolver: zodResolver(esquemaCodigo), defaultValues: { codigo: '' } })

  // Ao voltar do passo do código ao da senha (Voltar, ou o desafio vencido),
  // o botão que tinha o foco some com o formulário; sem isto o foco cairia no
  // <body>. O formulário da senha remonta (key), e o autoFocus do campo da
  // senha o leva para lá. Na carga da página, não: o primeiro Tab é o "Pular
  // para o conteúdo".
  const [voltou, setVoltou] = useState(false)

  // De volta ao passo da senha: o desafio fica para trás, e a senha é
  // digitada de novo.
  function voltarASenha(mensagem: string | null) {
    setDesafio(null)
    setRecuperacao(false)
    setErro(mensagem)
    senha.setValue('senha', '')
    codigo.setValue('codigo', '')
    setVoltou(true)
  }

  if (estado === 'autenticado') return <Navigate to={destino} replace />

  async function entrar(v: z.infer<typeof esquemaSenha>) {
    setErro(null)
    try {
      const r = await sessao.entrar(v.email, v.senha)
      if (r.tipo === 'totp') {
        setDesafio(r.desafio)
        return
      }
      navegar(destino, { replace: true })
    } catch (e) {
      // O mesmo texto para senha errada, e-mail inexistente e conta
      // bloqueada: o bloqueio não se anuncia.
      setErro(mensagemDe(e))
      senha.setValue('senha', '')
    }
  }

  async function verificar(v: z.infer<typeof esquemaCodigo>) {
    if (!desafio) return
    setErro(null)
    try {
      await sessao.verificarTotp(desafio, v.codigo.replace(/\s+/g, ''))
      navegar(destino, { replace: true })
    } catch (e) {
      if (e instanceof ApiError && e.code === 'unauthorized') {
        // O desafio vive 5 minutos (auth.ChallengeTTL).
        voltarASenha('O tempo para digitar o código acabou. Entre de novo.')
        return
      }
      // Se a senha mudou depois deste desafio, o verify
      // responde invalid_credentials como para um código errado — e um
      // código de recuperação pode já ter sido gasto nele.
      setErro(
        e instanceof ApiError && e.code === 'invalid_credentials'
          ? 'Código incorreto. Se a senha mudou há pouco, volte e entre de novo.'
          : mensagemDe(e),
      )
      codigo.setValue('codigo', '')
    }
  }

  const erroEmail = senha.formState.errors.email?.message
  const erroSenha = senha.formState.errors.senha?.message

  return (
    <MolduraPublica
      rodape={
        cadastroLigado ? (
          <>
            Ainda não tem conta? <LinkTerciario para="/signup">Criar conta</LinkTerciario>
          </>
        ) : undefined
      }
    >
      {/* O foco vai ao <h1> depois de a sessão acabar (é uma navegação), e
          o leitor de tela lê o motivo junto, pela descrição. */}
      <Titulo aba="Entrar" descritoPor={textoDoMotivo ? ID_MOTIVO : undefined}>
        Entrar no StillOn
      </Titulo>
      {textoDoMotivo && (
        <p id={ID_MOTIVO} className="rounded-padrao border border-borda bg-painel p-3 text-sm text-texto">
          {textoDoMotivo}
        </p>
      )}
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      {desafio === null ? (
        // key nos dois formulários: trocar de passo monta campos novos, em vez
        // de o React reaproveitar o <input> do e-mail para o código.
        <form key="senha" noValidate className="space-y-4" onSubmit={senha.handleSubmit(entrar)}>
          {/* type="text" com inputMode="email": o <input type="email"> do
              Chromium entrega o domínio internacional em punycode no value,
              e o texto que chegaria ao servidor não seria o cadastrado. */}
          <div className="space-y-2">
            <div className="grupo-de-campos">
              <div className="grupo-de-campos-item px-3 py-2">
                <label htmlFor={idEmail} className="block text-meta font-semibold text-suave">
                  E-mail
                </label>
                <input
                  id={idEmail}
                  type="text"
                  inputMode="email"
                  autoCapitalize="none"
                  spellCheck={false}
                  autoComplete="username"
                  placeholder="voce@empresa.com"
                  aria-describedby={erroEmail ? idErroEmail : undefined}
                  aria-invalid={erroEmail ? true : undefined}
                  className="block min-h-11 w-full min-w-0 bg-superficie text-base text-texto placeholder:text-apagado sm:text-sm"
                  {...senha.register('email')}
                />
              </div>
              <div className="grupo-de-campos-item px-3 py-2">
                <label htmlFor={idSenha} className="block text-meta font-semibold text-suave">
                  Senha
                </label>
                <div className="flex items-center gap-2">
                  <input
                    id={idSenha}
                    type={senhaVisivel ? 'text' : 'password'}
                    autoComplete="current-password"
                    autoFocus={voltou}
                    aria-describedby={erroSenha ? idErroSenha : undefined}
                    aria-invalid={erroSenha ? true : undefined}
                    className="block min-h-11 w-full min-w-0 flex-1 bg-superficie text-base text-texto placeholder:text-apagado sm:text-sm"
                    {...senha.register('senha')}
                  />
                  <Botao
                    tipo="terciario"
                    tamanho="icone"
                    className="shrink-0"
                    aria-label={senhaVisivel ? 'Ocultar caracteres' : 'Mostrar caracteres'}
                    aria-pressed={senhaVisivel}
                    onClick={() => setSenhaVisivel((v) => !v)}
                  >
                    {senhaVisivel ? <EyeOff aria-hidden="true" className="size-4" /> : <Eye aria-hidden="true" className="size-4" />}
                  </Botao>
                </div>
              </div>
            </div>
            {erroEmail && (
              <p id={idErroEmail} className="text-sm text-perigo">
                {erroEmail}
              </p>
            )}
            {erroSenha && (
              <p id={idErroSenha} className="text-sm text-perigo">
                {erroSenha}
              </p>
            )}
          </div>
          {cadastroLigado && (
            <p className="text-sm">
              <LinkTerciario para="/forgot-password">Esqueci a senha</LinkTerciario>
            </p>
          )}
          <Botao type="submit" className="w-full" disabled={senha.formState.isSubmitting}>
            Entrar
          </Botao>
        </form>
      ) : (
        <form key="codigo" noValidate className="space-y-4" onSubmit={codigo.handleSubmit(verificar)}>
          <Campo
            rotulo={recuperacao ? 'Código de recuperação' : 'Código do aplicativo autenticador'}
            ajuda={
              recuperacao ? '16 caracteres, cada código vale uma vez.' : 'Os 6 dígitos que o aplicativo mostra agora.'
            }
            erro={codigo.formState.errors.codigo?.message}
          >
            {(a) => (
              <Entrada
                {...a}
                autoFocus
                autoComplete="one-time-code"
                inputMode={recuperacao ? 'text' : 'numeric'}
                {...codigo.register('codigo')}
              />
            )}
          </Campo>
          <Botao type="submit" className="w-full" disabled={codigo.formState.isSubmitting}>
            Verificar
          </Botao>
          <Botao tipo="terciario" className="w-full" onClick={() => setRecuperacao((r) => !r)}>
            {recuperacao ? 'Usar o código do aplicativo' : 'Usar um código de recuperação'}
          </Botao>
          {/* A mensagem de invalid_credentials manda voltar; o Voltar do
              navegador sairia do /login, porque o passo é estado da tela. */}
          <Botao tipo="terciario" className="w-full" onClick={() => voltarASenha(null)}>
            Voltar
          </Botao>
        </form>
      )}
    </MolduraPublica>
  )
}
