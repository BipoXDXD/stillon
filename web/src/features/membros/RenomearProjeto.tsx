import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { Campo, Entrada, ErroDoFormulario } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { MAX_NOME, mensagemDoNome } from '@/features/projetos/esquema'
import { chaves } from '@/lib/api/consultas'
import { errosDosCampos } from '@/lib/api/erros-de-campo'
import { mensagemDe } from '@/lib/api/mensagens'
import type { ListaDeProjetos } from '@/lib/api/schemas'
import { pontosDeCodigo } from '@/lib/format'
import { usePode } from '@/lib/permissoes'
import { cn } from '@/lib/utils'
import { useEnvioUnico } from './comum'

const LONGO = `Use até ${MAX_NOME} caracteres.`

// O motivo do 400 no nome, com o texto desta tela para o too_long.
function mensagemDoMotivo(motivo: string): string {
  return motivo === 'too_long' ? LONGO : mensagemDoNome(motivo)
}

// A seção Projeto: o nome e, para o Administrador, o Renomear em linha. O
// nome novo entra na lista de projetos, e o seletor o mostra.
export function RenomearProjeto() {
  const { nome } = useProjeto()
  const podeRenomear = usePode('manage_project')
  const [editando, setEditando] = useState(false)
  const botao = useRef<HTMLButtonElement>(null)
  const voltarAoBotao = useRef(false)
  useEffect(() => {
    if (!editando && voltarAoBotao.current) {
      voltarAoBotao.current = false
      botao.current?.focus()
    }
  }, [editando])
  const sair = () => {
    voltarAoBotao.current = true
    setEditando(false)
  }

  return (
    <section aria-labelledby="secao-projeto" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="secao-projeto" className="font-display text-xl font-semibold">
        Projeto
      </h2>
      {editando ? (
        <Formulario aoSair={sair} />
      ) : (
        <div className="flex flex-wrap items-center gap-4">
          <div className="min-w-0 flex-1">
            <p className="text-meta text-apagado">Nome</p>
            <p className="break-words font-semibold">{nome}</p>
          </div>
          {podeRenomear && (
            <Botao ref={botao} tipo="secundario" onClick={() => setEditando(true)}>
              Renomear
            </Botao>
          )}
        </div>
      )}
    </section>
  )
}

function Formulario({ aoSair }: { aoSair: () => void }) {
  const { nome } = useProjeto()
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const avisar = useAvisar()
  const envio = useEnvioUnico()
  const [valor, setValor] = useState(nome)
  const [erroDoCampo, setErroDoCampo] = useState<string | undefined>()
  const [erro, setErro] = useState<string | null>(null)
  const campo = useRef<HTMLInputElement>(null)
  useEffect(() => campo.current?.focus(), [])

  const salvar = () =>
    envio.enviar(async () => {
      setErro(null)
      const limpo = valor.trim()
      const local = limpo === '' ? mensagemDoMotivo('required') : pontosDeCodigo(limpo) > MAX_NOME ? LONGO : undefined
      setErroDoCampo(local)
      if (local) return campo.current?.focus()
      let novo
      try {
        novo = await api.renomear(limpo)
      } catch (e) {
        const [doNome] = errosDosCampos(e, (fe) =>
          fe.field === 'name' ? { campo: 'name' as const, mensagem: mensagemDoMotivo(fe.reason) } : undefined,
        )
        if (doNome) {
          setErroDoCampo(doNome.mensagem)
          campo.current?.focus()
        } else setErro(mensagemDe(e))
        return
      }
      qc.setQueryData<ListaDeProjetos>(chaves.projetos, (lista) =>
        lista ? { items: lista.items.map((p) => (p.id === novo.id ? novo : p)) } : lista,
      )
      void qc.invalidateQueries({ queryKey: chaves.projetos })
      aoSair()
      avisar(`Projeto renomeado para ${novo.name}.`)
    })

  return (
    <form
      noValidate
      className="max-w-2xl space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        void salvar()
      }}
    >
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      <Campo rotulo="Nome do projeto" erro={erroDoCampo}>
        {(a) => <Entrada {...a} ref={campo} autoComplete="off" value={valor} onChange={(e) => setValor(e.target.value)} />}
      </Campo>
      <div className="flex gap-2">
        <Botao
          tipo="secundario"
          aria-disabled={envio.enviando || undefined}
          onClick={() => {
            if (!envio.enviando) aoSair()
          }}
        >
          Cancelar
        </Botao>
        <Botao type="submit" aria-disabled={envio.enviando || undefined}>
          {envio.enviando ? 'Salvando…' : 'Salvar nome'}
        </Botao>
      </div>
    </form>
  )
}
