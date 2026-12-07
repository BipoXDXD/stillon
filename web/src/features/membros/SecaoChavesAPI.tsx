import { useQueryClient } from '@tanstack/react-query'
import { Copy, ExternalLink, Eye, KeyRound, Plus, ShieldCheck } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useApiDoProjeto, useProjeto } from '@/app/projeto'
import { EstadoDaConsulta, Esqueleto } from '@/components/EstadoDaConsulta'
import { Selo } from '@/components/SeloDeEstado'
import { useAvisar } from '@/components/ui/avisos'
import { Botao } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { Campo, Entrada, Opcao } from '@/components/ui/campo'
import { useCopiar } from '@/components/ui/copiar'
import { Confirmar, Dialogo } from '@/components/ui/dialogo'
import { useChavesAPI, useChavesDoProjeto } from '@/lib/api/consultas'
import { naoEncontrado } from '@/lib/api/http'
import { errosDosCampos } from '@/lib/api/erros-de-campo'
import { mensagemDe } from '@/lib/api/mensagens'
import type { ChaveAPI, ChaveAPICriada, EscopoChaveAPI } from '@/lib/api/schemas'
import { cn } from '@/lib/utils'
import { ErroNoDialogo, useEnvioUnico } from './comum'
import { dataPorExtenso } from './rotulos'

const NOME_OBRIGATORIO = 'Digite um nome para identificar esta chave.'
const NOME_LONGO = 'Use no máximo 100 caracteres.'

// Seção de chaves de API por projeto (Frente 3), visível só para Administrador
// (owner). Permite copiar o ID do projeto, criar chave (read/write), copiar o
// token completo exibido uma única vez e revogar chaves ativas.
export function SecaoChavesAPI() {
  const { id: projectId } = useProjeto()
  const chavesAPI = useChavesAPI()
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()

  const [criando, setCriando] = useState(false)
  const [recemCriada, setRecemCriada] = useState<ChaveAPICriada | null>(null)
  const [revogando, setRevogando] = useState<ChaveAPI | null>(null)
  const [confirmandoRevogacao, setConfirmandoRevogacao] = useState(false)
  const [ocupadoRevogar, setOcupadoRevogar] = useState(false)
  const botaoNovaChaveRef = useRef<HTMLButtonElement>(null)

  const { copiado: idCopiado, copiar: copiarId } = useCopiar({
    ok: 'ID do projeto copiado.',
    falha: 'Não foi possível copiar. Selecione o ID do projeto e copie à mão.',
  })
  const { copiado: tokenCopiado, copiar: copiarToken } = useCopiar({
    ok: 'Token copiado.',
    falha: 'Não foi possível copiar. Selecione o token e copie à mão.',
  })

  async function confirmarRevogar() {
    if (!revogando || ocupadoRevogar) return
    setOcupadoRevogar(true)
    try {
      await api.revogarChaveAPI(revogando.id)
      if (recemCriada?.id === revogando.id) setRecemCriada(null)
      setConfirmandoRevogacao(false)
      await qc.invalidateQueries({ queryKey: chave.chavesAPI })
      avisar(`Chave "${revogando.name}" revogada.`)
    } catch (e) {
      setConfirmandoRevogacao(false)
      if (naoEncontrado(e)) {
        await qc.invalidateQueries({ queryKey: chave.chavesAPI })
        avisar('Esta chave já havia sido revogada.')
      } else {
        avisar(mensagemDe(e), 'erro')
      }
    } finally {
      setOcupadoRevogar(false)
    }
  }

  return (
    <section
      aria-labelledby="secao-chaves-api"
      aria-busy={chavesAPI.isPending || undefined}
      className={cn(estiloDeCartao, 'space-y-4')}
    >
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <h2 id="secao-chaves-api" className="font-display text-xl font-semibold">
            Chaves de API
          </h2>
          <p className="text-sm text-suave">
            Use um Bearer token para consultar ou gerenciar recursos deste projeto via API, CLI ou Terraform.{' '}
            <a
              href="/api/docs"
              target="_blank"
              rel="noreferrer"
              className="alvo-de-toque inline-flex items-center gap-1 font-semibold text-primaria underline underline-offset-4"
            >
              Documentação OpenAPI
              <ExternalLink aria-hidden="true" className="size-3.5" />
            </a>
          </p>
        </div>
        <Botao ref={botaoNovaChaveRef} tipo="primario" onClick={() => setCriando(true)}>
          <Plus aria-hidden="true" className="size-4" />
          Nova chave
        </Botao>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3 rounded-padrao bg-painel p-3">
        <div className="min-w-0 space-y-1">
          <p className="text-meta font-semibold text-suave">ID do projeto</p>
          <code className="block break-all font-mono text-sm">{projectId}</code>
        </div>
        <Botao tipo="secundario" tamanho="pequeno" onClick={() => copiarId(projectId)}>
          <Copy aria-hidden="true" className="size-4" />
          {idCopiado ? 'ID copiado' : 'Copiar ID'}
        </Botao>
      </div>

      {recemCriada && (
        <output
          aria-live="polite"
          className="block space-y-3 rounded-padrao border border-primaria bg-primaria-100 p-4"
        >
          <div className="space-y-1">
            <p className="text-sm font-semibold">
              Chave &ldquo;{recemCriada.name}&rdquo; criada — copie o token agora
            </p>
            <p className="text-sm text-suave">
              Por segurança, este token completo não será exibido novamente depois que você fechar este aviso.
            </p>
          </div>
          <code className="block break-all rounded-padrao bg-superficie p-3 font-mono text-sm">
            {recemCriada.token}
          </code>
          <div className="flex flex-wrap gap-2">
            <Botao tipo="primario" tamanho="pequeno" onClick={() => copiarToken(recemCriada.token)}>
              <Copy aria-hidden="true" className="size-4" />
              {tokenCopiado ? 'Token copiado' : 'Copiar token'}
            </Botao>
            <Botao tipo="secundario" tamanho="pequeno" onClick={() => setRecemCriada(null)}>
              Ocultar token
            </Botao>
          </div>
        </output>
      )}

      <EstadoDaConsulta
        consulta={chavesAPI}
        esqueleto={<Esqueleto linhas={2} />}
        mensagemDoErro="Não foi possível carregar as chaves de API. Confira a conexão e tente de novo."
      >
        {({ items }) =>
          items.length === 0 ? (
            <p className="text-sm text-suave">Nenhuma chave de API ativa neste projeto.</p>
          ) : (
            <ul aria-label="Chaves de API do projeto" className="divide-y divide-borda">
              {items.map((k) => (
                <li key={k.id} className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold break-all">{k.name}</span>
                      {k.scope === 'write' ? (
                        <Selo tom="primaria" Icone={ShieldCheck}>
                          Leitura e escrita
                        </Selo>
                      ) : (
                        <Selo tom="sem-dados" Icone={Eye}>
                          Somente leitura
                        </Selo>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-meta text-suave">
                      <code className="rounded-padrao bg-painel px-2 py-1 font-mono">
                        {k.prefix}…
                      </code>
                      <span>Criada em {dataPorExtenso(k.created_at)}</span>
                      <span>·</span>
                      <span>{k.last_used_at ? `Último uso em ${dataPorExtenso(k.last_used_at)}` : 'Nunca usada'}</span>
                    </div>
                  </div>
                  <Botao
                    tipo="secundario"
                    tamanho="pequeno"
                    aria-label={`Revogar ${k.name}`}
                    onClick={() => {
                      setRevogando(k)
                      setConfirmandoRevogacao(true)
                    }}
                  >
                    Revogar
                  </Botao>
                </li>
              ))}
            </ul>
          )
        }
      </EstadoDaConsulta>

      <DialogoNovaChave
        aberto={criando}
        aoFechar={() => setCriando(false)}
        aoCriar={(nova) => {
          setRecemCriada(nova)
          setCriando(false)
        }}
      />

      <Confirmar
        aberto={confirmandoRevogacao}
        aoMudar={setConfirmandoRevogacao}
        titulo={revogando ? `Revogar a chave "${revogando.name}"?` : 'Revogar chave de API?'}
        descricao="Qualquer script ou integração usando este token perderá acesso imediatamente. Essa ação não pode ser desfeita."
        acao="Revogar chave"
        ocupado={ocupadoRevogar}
        reserva={botaoNovaChaveRef}
        aoConfirmar={confirmarRevogar}
      />
    </section>
  )
}

function DialogoNovaChave({
  aberto,
  aoFechar,
  aoCriar,
}: {
  aberto: boolean
  aoFechar: () => void
  aoCriar: (criada: ChaveAPICriada) => void
}) {
  const envio = useEnvioUnico()
  return (
    <Dialogo
      aberto={aberto}
      aoMudar={(v) => {
        if (!v) aoFechar()
      }}
      titulo="Nova chave de API"
      descricao="Escolha um nome descritivo e o menor escopo necessário para a integração."
      travado={envio.enviando}
    >
      <FormularioNovaChave envio={envio} aoFechar={aoFechar} aoCriar={aoCriar} />
    </Dialogo>
  )
}

function FormularioNovaChave({
  envio,
  aoFechar,
  aoCriar,
}: {
  envio: ReturnType<typeof useEnvioUnico>
  aoFechar: () => void
  aoCriar: (criada: ChaveAPICriada) => void
}) {
  const api = useApiDoProjeto()
  const qc = useQueryClient()
  const chave = useChavesDoProjeto()
  const avisar = useAvisar()
  const legendaEscopo = useId()

  const [name, setName] = useState('')
  const [scope, setScope] = useState<EscopoChaveAPI>('read')
  const [erroNome, setErroNome] = useState<string | undefined>()
  const [erro, setErro] = useState<string | null>(null)

  const enviar = () =>
    envio.enviar(async () => {
      const limpo = name.trim()
      setErro(null)
      if (!limpo) {
        setErroNome(NOME_OBRIGATORIO)
        return
      }
      if ([...limpo].length > 100) {
        setErroNome(NOME_LONGO)
        return
      }
      setErroNome(undefined)
      try {
        const criada = await api.criarChaveAPI({ name: limpo, scope })
        await qc.invalidateQueries({ queryKey: chave.chavesAPI })
        aoCriar(criada)
        avisar(`Chave "${criada.name}" criada.`)
      } catch (e) {
        const [doNome] = errosDosCampos(e, (fe) =>
          fe.field === 'name'
            ? { campo: 'name' as const, mensagem: fe.reason === 'too_long' ? NOME_LONGO : NOME_OBRIGATORIO }
            : undefined,
        )
        if (doNome) setErroNome(doNome.mensagem)
        else setErro(mensagemDe(e))
      }
    })

  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        void enviar()
      }}
    >
      <ErroNoDialogo>{erro}</ErroNoDialogo>
      <Campo rotulo="Nome da chave" erro={erroNome} ajuda="Ex.: GitHub Actions, Terraform ou Painel interno.">
        {(p) => (
          <Entrada
            {...p}
            value={name}
            onChange={(e) => {
              setName(e.target.value)
              if (erroNome) setErroNome(undefined)
            }}
            placeholder="Deploy CI"
            maxLength={100}
            autoComplete="off"
          />
        )}
      </Campo>
      <fieldset aria-labelledby={legendaEscopo} className="space-y-1">
        <legend id={legendaEscopo} className="text-sm font-semibold">
          Escopo
        </legend>
        <Opcao name="scope" value="read" checked={scope === 'read'} onChange={() => setScope('read')}>
          <span>
            <span className="font-semibold">Somente leitura (read)</span> — lê alvos, SLA, manutenções, heartbeats, incidentes, canais e status page.
          </span>
        </Opcao>
        <Opcao name="scope" value="write" checked={scope === 'write'} onChange={() => setScope('write')}>
          <span>
            <span className="font-semibold">Leitura e escrita (write)</span> — lê tudo e gerencia alvos, manutenções, heartbeats, incidentes e atualizações.
          </span>
        </Opcao>
      </fieldset>
      <div className="flex justify-end gap-2">
        <Botao tipo="secundario" type="button" onClick={aoFechar} disabled={envio.enviando}>
          Cancelar
        </Botao>
        <Botao tipo="primario" type="submit" disabled={envio.enviando}>
          <KeyRound aria-hidden="true" className="size-4" />
          {envio.enviando ? 'Criando…' : 'Criar chave'}
        </Botao>
      </div>
    </form>
  )
}
