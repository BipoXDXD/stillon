import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useApi, useSessao } from '@/app/contexto'
import { Esqueleto } from '@/components/EstadoDaConsulta'
import { Botao } from '@/components/ui/botao'
import { Campo, Entrada, ErroDoFormulario } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Dialogo } from '@/components/ui/dialogo'
import { chaves, usePreviaDaExclusao, useSemRede } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe } from '@/lib/api/mensagens'
import { cn } from '@/lib/utils'
import { BotaoExportarDados } from './SeusDados'

function ConfirmacaoDaExclusao({ fechar }: { fechar: () => void }) {
  const api = useApi()
  const { sessao } = useSessao()
  const qc = useQueryClient()
  const navegar = useNavigate()
  const previa = usePreviaDaExclusao(true)
  // O /me de Configurações pode estar antigo se outra aba ativou o 2FA.
  const eu = useQuery({ queryKey: chaves.me, queryFn: ({ signal }) => api.me(signal), staleTime: 0, refetchOnMount: 'always', refetchOnWindowFocus: false, retry: false })
  const semRede = useSemRede()
  const [senha, setSenha] = useState('')
  const [codigo, setCodigo] = useState('')
  const [pedeCodigo, setPedeCodigo] = useState(false)
  const [erro, setErro] = useState<string | null>(null)
  const [bloqueado, setBloqueado] = useState(false)
  const [ocupado, setOcupado] = useState(false)
  const emVoo = useRef(false)
  const ativo = useRef(true)
  const cancelar = useRef<HTMLButtonElement>(null)
  const alerta = useRef<HTMLParagraphElement>(null)
  const formId = useId()
  useEffect(() => { if (erro) alerta.current?.focus() }, [erro])
  useEffect(() => {
    ativo.current = true
    return () => { ativo.current = false }
  }, [])
  const comTotp = pedeCodigo || eu.data?.totp_enabled === true
  const exclusao = useMutation({
    // As provas não vão para variables nem para o cache de mutações.
    mutationFn: () => api.excluirConta({ password: senha, ...(comTotp ? { totp_code: codigo.replace(/\s+/g, '') } : {}) }),
    gcTime: 0,
  })

  async function excluir() {
    if (emVoo.current || !senha || (comTotp && codigo.trim().length < 6) || bloqueado || previa.isFetching || !previa.data || previa.error || eu.error || semRede) return
    if (previa.data.operator || previa.data.blocking_projects.length) return
    emVoo.current = true
    setOcupado(true)
    setErro(null)
    try {
      // Revalida o 2FA antes de gastar uma prova. Mudanças posteriores ainda
      // são conferidas pelo servidor no DELETE.
      const atual = await api.me()
      if (!ativo.current) return
      if (atual.totp_enabled && !comTotp) {
        setPedeCodigo(true)
        setErro('A verificação em duas etapas foi ativada. Informe o código e a senha de novo.')
        return
      }
      await exclusao.mutateAsync()
      if (!ativo.current) return
      sessao.encerrar('conta-excluida')
      qc.clear()
      navegar('/login', { replace: true, state: { motivo: 'conta-excluida' } })
    } catch (err) {
      if (!ativo.current || sessao.estado() !== 'autenticado') return
      if (err instanceof ApiError && err.code === 'invalid_credentials') {
        setErro(comTotp ? 'Senha ou código incorretos.' : 'Senha incorreta.')
      } else {
        setErro(mensagemDe(err))
      }
      if (err instanceof ApiError && ['account_deletion_blocked', 'operator_account', 'discord_link_active'].includes(err.code)) {
        setBloqueado(true)
        if (err.code === 'account_deletion_blocked') void previa.refetch()
      }
    } finally {
      emVoo.current = false
      if (ativo.current) {
        setSenha('')
        setCodigo('')
        setOcupado(false)
        exclusao.reset()
      }
    }
  }

  const carregando = previa.isPending || previa.isFetching || eu.isFetching
  const falha = previa.error ?? eu.error
  const permitida = !carregando && !falha && previa.data && !previa.data.operator && previa.data.blocking_projects.length === 0 && !bloqueado && !semRede
  return (
    <Dialogo aberto aoMudar={(v) => { if (!v && !emVoo.current) fechar() }} titulo="Excluir sua conta?" descricao="Esta ação é permanente. Confira os projetos afetados antes de confirmar." travado={ocupado} focoInicial={cancelar}>
      <BotaoExportarDados />
      {carregando ? <Esqueleto linhas={2} /> : falha ? (
        <div className="space-y-3">
          <ErroDoFormulario>{mensagemDe(falha)}</ErroDoFormulario>
          <Botao tipo="secundario" onClick={() => { void previa.refetch(); void eu.refetch() }}>Tentar de novo</Botao>
        </div>
      ) : previa.data && (
        <div className="space-y-3 text-sm">
          {previa.data.operator && <p>A conta do operador não pode ser excluída por aqui.</p>}
          {previa.data.projects_to_delete.length > 0 && (
            <div>
              <p className="font-semibold">Projetos que serão excluídos com a conta:</p>
              <ul className="list-disc space-y-1 pl-4">{previa.data.projects_to_delete.map((p) => <li key={p.id} className="break-words">{p.name}</li>)}</ul>
            </div>
          )}
          {previa.data.blocking_projects.length > 0 && (
            <div className="space-y-2">
              <p>Transfira a titularidade ou remova os outros membros destes projetos antes de excluir sua conta.</p>
              <ul className="space-y-3">{previa.data.blocking_projects.map((p) => (
                <li key={p.id} className="break-words">
                  <p className="font-semibold">{p.name}</p>
                  {p.is_default ? <p>O Projeto padrão não pode ser transferido. Remova os outros membros.</p> : p.transfer_pending ? <p>Aguarde o aceite ou cancele a transferência pendente.</p> : <p>Transfira a titularidade para outro Administrador.</p>}
                  <Link className="inline-block min-h-11 max-w-full break-words py-3 text-primaria underline underline-offset-4" to={`/projects/${encodeURIComponent(p.id)}/members${p.is_default ? '' : '#titularidade'}`}>
                    {p.is_default ? `Gerenciar membros de ${p.name}` : p.transfer_pending ? `Acompanhar transferência de ${p.name}` : `Transferir titularidade de ${p.name}`}
                  </Link>
                </li>
              ))}</ul>
            </div>
          )}
        </div>
      )}
      {semRede && <output className="block text-sm">Conecte-se à internet para conferir a prévia e excluir sua conta.</output>}
      {erro && <p ref={alerta} tabIndex={-1} role="alert" className="rounded-padrao border border-perigo bg-fora-100 p-3 text-sm text-perigo outline-none">{erro}</p>}
      {permitida && (
        <form id={formId} className="space-y-4" noValidate onSubmit={(e) => { e.preventDefault(); void excluir() }}>
          <p className="text-sm text-suave">Sua conta e os projetos listados serão excluídos. Você sairá dos demais projetos, que continuarão existindo.</p>
          <Campo rotulo="Senha da conta">{(a11y) => <Entrada {...a11y} name="password" type="password" autoComplete="current-password" value={senha} disabled={ocupado} onChange={(e) => setSenha(e.target.value)} />}</Campo>
          {comTotp && <Campo rotulo="Código do autenticador" ajuda="Use o código do aplicativo ou um código de recuperação.">{(a11y) => <Entrada {...a11y} name="totp_code" autoComplete="one-time-code" value={codigo} disabled={ocupado} onChange={(e) => setCodigo(e.target.value)} />}</Campo>}
        </form>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Botao ref={cancelar} tipo="secundario" aria-disabled={ocupado || undefined} onClick={() => { if (!emVoo.current) fechar() }}>Cancelar</Botao>
        {permitida && (
          <Botao form={formId} tipo="perigo" type="submit" aria-disabled={ocupado || !senha || (comTotp && codigo.trim().length < 6) || undefined}>{ocupado ? 'Excluindo conta…' : 'Excluir minha conta'}</Botao>
        )}
      </div>
    </Dialogo>
  )
}

export function ExclusaoDeConta() {
  const [aberto, setAberto] = useState(false)
  return (
    <section aria-labelledby="t-excluir-conta" className={cn(estiloDeCartao, 'max-w-2xl space-y-4')}>
      <h2 id="t-excluir-conta" className="text-xl">Excluir conta</h2>
      <p className="text-sm text-suave">A exclusão é permanente. Antes de confirmar, você verá os projetos afetados e poderá exportar seus dados.</p>
      <Botao tipo="terciario" onClick={() => setAberto(true)}>Excluir conta</Botao>
      {aberto && <ConfirmacaoDaExclusao fechar={() => setAberto(false)} />}
    </section>
  )
}
