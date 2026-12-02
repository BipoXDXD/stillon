import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { useApi, useSessao } from '@/app/contexto'
import { CHAVE_DO_ULTIMO_PROJETO, lerProjetoLembrado } from '@/app/escolher-projeto'
import { useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { Campo, Entrada } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Dialogo } from '@/components/ui/dialogo'
import { chaves } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import type { ListaDeProjetos } from '@/lib/api/schemas'
import { cn } from '@/lib/utils'
import { ErroNoDialogo, useEnvioUnico } from './comum'

// O papel limita a oferta da ação; a autorização e a confirmação do nome são
// conferidas de novo pela API. Inclusive o Projeto padrão pode ser excluído.
export function ExclusaoDeProjeto() {
  const { id, nome, papel } = useProjeto()
  const api = useApi()
  const { sessao } = useSessao()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const avisar = useAvisar()
  const envio = useEnvioUnico()
  const [aberto, setAberto] = useState(false)
  const [valor, setValor] = useState('')
  const [erroDoCampo, setErroDoCampo] = useState<string>()
  const [erro, setErro] = useState<string | null>(null)
  const [nomeDesatualizado, setNomeDesatualizado] = useState(false)
  const campo = useRef<HTMLInputElement>(null)
  const ajudaDaConfirmacao = useId()
  const ativo = useRef(false)
  const releitura = useRef<AbortController | null>(null)

  useEffect(() => {
    ativo.current = sessao.estado() === 'autenticado'
    // O encerramento invalida esta vida de forma permanente, mesmo que um
    // novo login aconteça antes de a resposta antiga chegar. Renovar o token
    // não notifica a sessão; um novo login/estado, sim.
    const invalidar = () => {
      ativo.current = false
      releitura.current?.abort(new DOMException('A sessão ou a tela mudou.', 'AbortError'))
    }
    const parar = sessao.assinar(invalidar)
    return () => { invalidar(); parar() }
  }, [sessao])

  if (papel !== 'owner') return null

  const mudar = (v: boolean) => {
    if (envio.enviando) return
    setAberto(v)
    if (v) {
      setValor('')
      setErroDoCampo(undefined)
      setErro(null)
    }
  }

  const relerNome = async () => {
    if (!ativo.current) return
    const vida = new AbortController()
    releitura.current = vida
    try {
      await qc.cancelQueries({ queryKey: chaves.projetos })
      if (!ativo.current || vida.signal.aborted) return
      // Só a resposta válida entra no cache: uma falha de GET não desmonta
      // o diálogo nem transforma o último nome conhecido em confirmação.
      const lista = await api.projetos(vida.signal)
      // O transporte pode entregar uma resposta já recebida apesar do
      // cancelamento. Nada desta vida pode escrever no cache da seguinte.
      if (!ativo.current || vida.signal.aborted) return
      if (!lista.items.some((p) => p.id === id)) {
        setErro('Este projeto não está mais disponível. Volte ao painel para escolher outro.')
        return
      }
      qc.setQueryData(chaves.projetos, lista)
      setNomeDesatualizado(false)
      campo.current?.focus()
    } catch {
      if (!ativo.current || vida.signal.aborted) return
      setErro('Não foi possível atualizar o nome do projeto. Tente atualizar o nome de novo.')
    } finally {
      if (releitura.current === vida) releitura.current = null
    }
  }

  const excluir = () => envio.enviar(async () => {
    if (nomeDesatualizado) return
    setErro(null)
    setErroDoCampo(undefined)
    const confirmado = valor.trim()
    // aria-disabled mantém o botão no teclado; esta guarda também protege
    // Enter no formulário e eventos enviados antes da próxima renderização.
    if (confirmado !== nome) {
      setErroDoCampo('Digite o nome exatamente como aparece, com as mesmas letras e acentos.')
      campo.current?.focus()
      return
    }
    try {
      await api.excluirProjeto(id, confirmado)
    } catch (e) {
      if (e instanceof ApiError && e.fields.some((f) => f.field === 'name')) {
        setErroDoCampo('O nome não corresponde ao nome atual do projeto. Confira o nome e tente de novo.')
        campo.current?.focus()
        if (e.status === 400 && e.fields.some((f) => f.field === 'name' && f.reason === 'mismatch')) {
          setNomeDesatualizado(true)
          await relerNome()
        }
      } else {
        setErro(e instanceof ApiError && e.status === 404
          ? 'Este projeto não está mais disponível. Volte ao painel para escolher outro.'
          : mensagemDe(e))
      }
      return
    }

    // Uma consulta antiga não pode recolocar o projeto apagado no seletor.
    // Só os recursos dele saem: dados dos outros projetos continuam válidos.
    await Promise.all([
      qc.cancelQueries({ queryKey: chaves.projetos }),
      qc.cancelQueries({ queryKey: chaves.doProjeto(id).todas }),
    ])
    qc.setQueryData<ListaDeProjetos>(chaves.projetos, (lista) =>
      lista ? { items: lista.items.filter((p) => p.id !== id) } : lista,
    )
    qc.removeQueries({ queryKey: chaves.doProjeto(id).todas })
    if (lerProjetoLembrado() === id) {
      try {
        localStorage.removeItem(CHAVE_DO_ULTIMO_PROJETO)
      } catch {
        // A escolha pela lista ainda funciona com armazenamento bloqueado.
      }
    }
    await navigate('/', { replace: true })
    void qc.invalidateQueries({ queryKey: chaves.projetos })
    avisar(`Projeto ${nome} excluído.`)
  })

  return (
    <section aria-labelledby="secao-excluir-projeto" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="secao-excluir-projeto" className="font-display text-xl font-semibold">Excluir projeto</h2>
      <p>Exclua {nome} e seus recursos de forma permanente. Todas as pessoas da equipe perdem o acesso.</p>
      <Botao tipo="terciario" onClick={() => mudar(true)}>Excluir projeto</Botao>
      <Dialogo
        aberto={aberto}
        aoMudar={mudar}
        travado={envio.enviando}
        titulo="Excluir projeto?"
        descricao="Esta ação apaga os alvos, heartbeats, canais, status pages, convites e acesso da equipe deste projeto. Não é possível desfazer."
      >
        <form noValidate className="space-y-4 break-words" onSubmit={(e) => {
          e.preventDefault()
          void excluir()
        }}>
          <ErroNoDialogo>{erro}</ErroNoDialogo>
          <Campo rotulo="Nome do projeto" ajuda={<span id={ajudaDaConfirmacao}>Para confirmar, digite {nome}. Espaços nas pontas são ignorados; letras e acentos precisam ser iguais.</span>} erro={erroDoCampo}>
            {(a) => <Entrada {...a} ref={campo} autoComplete="off" spellCheck={false} readOnly={envio.enviando} value={valor} onChange={(e) => {
              setValor(e.target.value)
              setErroDoCampo(undefined)
            }} />}
          </Campo>
          {nomeDesatualizado && (
            <Botao tipo="secundario" aria-disabled={envio.enviando || undefined} onClick={() => void envio.enviar(async () => {
              setErro(null)
              await relerNome()
            })}>Atualizar nome do projeto</Botao>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Botao tipo="secundario" aria-disabled={envio.enviando || undefined} onClick={() => mudar(false)}>Cancelar</Botao>
            <Botao tipo="perigo" type="submit" aria-describedby={ajudaDaConfirmacao} aria-disabled={envio.enviando || nomeDesatualizado || valor.trim() !== nome || undefined}>
              {envio.enviando ? 'Excluindo…' : 'Excluir projeto'}
            </Botao>
          </div>
        </form>
      </Dialogo>
    </section>
  )
}
