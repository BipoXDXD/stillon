import { zodResolver } from '@hookform/resolvers/zod'
import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { Bell, CircleCheck, CircleX, Clock, Pause, TimerOff, type LucideIcon } from 'lucide-react'
import { z } from 'zod'
import { useApiDoProjeto } from '@/app/projeto'
import { AvisoDeSoLeitura } from '@/components/AvisoDeSoLeitura'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import { Selo, type TomDoSelo } from '@/components/SeloDeEstado'
import { Titulo } from '@/components/Titulo'
import { useAvisar } from '@/components/ui/avisos'
import { Botao, BotaoQueSome, TITULO_DA_TELA } from '@/components/ui/botao'
import { Campo, Entrada, ErroDoFormulario, Opcao } from '@/components/ui/campo'
import { estiloDeCartao } from '@/components/ui/cartao'
import { useCopiar } from '@/components/ui/copiar'
import { Confirmar, Dialogo } from '@/components/ui/dialogo'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { useCanais, useChavesDoProjeto } from '@/lib/api/consultas'
import { ApiError } from '@/lib/api/http'
import { mensagemDe, mensagemDoCampo, textoDoErroDeCanal } from '@/lib/api/mensagens'
import type { Canal, CanalCriado, EventoDeRoteamento } from '@/lib/api/schemas'
import { dataHora, plural } from '@/lib/format'
import { usePode } from '@/lib/permissoes'
import { assertUnreachable, cn } from '@/lib/utils'
import { DialogoDeEntregas } from './DialogoDeEntregas'
import { DialogoDeRoteamento } from './DialogoDeRoteamento'

// 'desconhecido' é um tipo que uma versão posterior do servidor criou: a linha
// aparece, sem as ações que só fazem sentido para um tipo conhecido.
function rotuloDoTipo(kind: Canal['kind']): string {
  switch (kind) {
    case 'discord':
      return 'Discord'
    case 'slack':
      return 'Slack'
    case 'email':
      return 'E-mail'
    case 'webhook':
      return 'Webhook'
    case 'desconhecido':
      return 'Outro tipo'
    default:
      return assertUnreachable(kind)
  }
}

// O nome do canal nas linhas, nos botões, no diálogo e nos avisos. Sem hint (o
// servidor não sabe ler o destino de um tipo que não conhece, ou o destino
// ficou ilegível), a data de criação distingue as linhas: com dois canais
// assim, o dono precisa saber qual está apagando.
function nomeDoCanal(c: Canal): string {
  return c.hint.trim() === '' ? `criado em ${dataHora(c.created_at)}` : c.hint
}

const rotuloEventoCurto: Record<EventoDeRoteamento, string> = {
  opened: 'Abertura',
  resolved: 'Resolução',
  tls_expiring: 'TLS',
}

function resumoDoRoteamento(r: Canal['routing']): string {
  const partes: string[] = []
  if (r.scope === 'all') {
    partes.push('Todos os monitores')
  } else {
    const filtros: string[] = []
    if (r.tags.length > 0) filtros.push(plural(r.tags.length, 'tag', 'tags'))
    if (r.target_ids.length > 0) filtros.push(plural(r.target_ids.length, 'alvo', 'alvos'))
    if (r.heartbeat_ids.length > 0) filtros.push(plural(r.heartbeat_ids.length, 'heartbeat', 'heartbeats'))
    partes.push(filtros.length > 0 ? `Filtrado (${filtros.join(', ')})` : 'Filtrado (nenhum monitor)')
  }
  const eventos = r.events.map((ev) => rotuloEventoCurto[ev]).join(', ')
  return `${partes[0]} · ${eventos}`
}

// Estado da verificação com forma, cor e texto.
const estados: Record<Canal['status'], { texto: string; Icone: LucideIcon; tom: TomDoSelo }> = {
  verified: { texto: 'Verificado', Icone: CircleCheck, tom: 'no-ar' },
  pending: { texto: 'Aguardando verificação', Icone: Clock, tom: 'degradado' },
  expired: { texto: 'Verificação expirada', Icone: TimerOff, tom: 'sem-dados' },
  failing: { texto: 'Falhando', Icone: CircleX, tom: 'fora' },
}

// Canal pausado: o que importa é que os avisos são
// descartados, então "Pausado" é o selo, em âmbar (o alvo pausado do painel
// é cinza: pausar um alvo não perde nada). A verificação continua, rebaixada
// a texto apagado.
function EstadoDoCanal({ canal }: { canal: Canal }) {
  const { texto, Icone, tom } = estados[canal.status]
  if (canal.enabled) {
    return (
      <Selo tom={tom} Icone={Icone}>
        {texto}
      </Selo>
    )
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Selo tom="degradado" Icone={Pause}>
        Pausado
      </Selo>
      <span className="text-sm">Os avisos são descartados.</span>
      <span className="inline-flex items-center gap-1 text-meta text-suave">
        <Icone aria-hidden="true" className="size-3.5 shrink-0" />
        {texto}
      </span>
    </div>
  )
}

const esquema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('discord'), url: z.string().trim().pipe(z.url('Cole a URL do webhook.')) }),
  z.object({ kind: z.literal('slack'), url: z.string().trim().pipe(z.url('Cole a URL do webhook do Slack.')) }),
  z.object({ kind: z.literal('webhook'), url: z.string().trim().pipe(z.url('Informe a URL do webhook.')) }),
  // Só o mínimo: quem decide se o e-mail vale é o servidor (net/mail com um
  // ponto no domínio), que aceita o que z.email() recusa: acentos, IDN,
  // "a!b@…". Um 400 email/invalid volta como texto.
  z.object({
    kind: z.literal('email'),
    email: z.string().trim().min(1, 'Informe o e-mail.').refine((s) => s.includes('@'), 'Informe um e-mail válido.'),
  }),
])
type Valores = z.input<typeof esquema>

// Os erros de criar e de reenviar vêm do mesmo balde do servidor (1 envio a
// cada 6 minutos) e do mesmo vocabulário; muda o que falhou ao entregar.
function textoDoErro(e: unknown, acao: 'criar' | 'reenviar', kind?: Valores['kind']): string {
  if (e instanceof ApiError && e.code === 'validation_failed' && e.fields[0]) {
    const { field, reason } = e.fields[0]
    // Aqui a URL é a de um webhook, não a de um alvo.
    if (field === 'url' && reason === 'invalid') {
      if (kind === 'webhook') {
        return 'Use uma URL https:// pública e válida (sem credenciais ou fragmento).'
      }
      if (kind === 'slack') {
        return 'Use a URL do webhook do Slack (https://hooks.slack.com/services/…).'
      }
      return 'Use a URL do webhook do Discord (https://discord.com/api/webhooks/…).'
    }
    return mensagemDoCampo(field, reason)
  }
  if (e instanceof ApiError && e.code === 'rate_limited') {
    return 'Limite de envios atingido (1 a cada 6 minutos): tente de novo em alguns minutos.'
  }
  if (e instanceof ApiError && e.code === 'delivery_failed' && acao === 'reenviar') {
    return 'Não conseguimos entregar o e-mail de verificação. Tente de novo mais tarde.'
  }
  return mensagemDe(e)
}

function NovoCanal({ aoCriar }: { aoCriar: (c: CanalCriado) => void }) {
  const api = useApiDoProjeto()
  const f = useForm<Valores>({
    resolver: zodResolver(esquema),
    defaultValues: { kind: 'discord', url: '' },
  })
  const [erro, setErro] = useState<string | null>(null)
  const tipo = useWatch({ control: f.control, name: 'kind' })
  const registroTipo = f.register('kind', { onChange: () => setErro(null) })
  // getFieldState, e não formState.errors: o tipo do erro de uma união não tem
  // `url` nem `email` em comum, e a leitura por nome já vem tipada.
  const erroDe = (campo: 'url' | 'email') => f.getFieldState(campo, f.formState).error?.message

  async function enviar(v: Valores) {
    setErro(null)
    try {
      const c = await api.criarCanal(
        v.kind === 'discord'
          ? { kind: 'discord', url: v.url }
          : v.kind === 'slack'
            ? { kind: 'slack', url: v.url }
            : v.kind === 'webhook'
              ? { kind: 'webhook', url: v.url }
              : { kind: 'email', email: v.email },
      )
      aoCriar(c)
    } catch (e) {
      setErro(textoDoErro(e, 'criar', v.kind))
    }
  }

  return (
    <form noValidate className="space-y-4" onSubmit={f.handleSubmit(enviar)}>
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Tipo</legend>
        <div className="flex flex-wrap gap-x-6">
          <Opcao value="discord" {...registroTipo}>
            Discord
          </Opcao>
          <Opcao value="slack" {...registroTipo}>
            Slack
          </Opcao>
          <Opcao value="webhook" {...registroTipo}>
            Webhook (HMAC)
          </Opcao>
          <Opcao value="email" {...registroTipo}>
            E-mail
          </Opcao>
        </div>
      </fieldset>
      {/* key: sem ela, o React reaproveita o mesmo <input> ao trocar o tipo,
          e o texto digitado fica registrado no campo anterior. */}
      {tipo === 'discord' ? (
        <Campo
          key="discord"
          rotulo="URL do webhook"
          erro={erroDe('url')}
          ajuda="Mandamos uma mensagem de teste agora. Webhook de canal de fórum não é aceito."
        >
          {(a) => <Entrada {...a} type="url" {...f.register('url')} />}
        </Campo>
      ) : tipo === 'slack' ? (
        <Campo
          key="slack"
          rotulo="URL do webhook"
          erro={erroDe('url')}
          ajuda="Mandamos uma mensagem de teste agora (hooks.slack.com/services/…)."
        >
          {(a) => (
            <Entrada
              {...a}
              type="url"
              placeholder="https://hooks.slack.com/services/T.../B.../..."
              {...f.register('url')}
            />
          )}
        </Campo>
      ) : tipo === 'webhook' ? (
        <Campo
          key="webhook"
          rotulo="URL do webhook"
          erro={erroDe('url')}
          ajuda="Use uma URL https:// pública. Enviamos um ping webhook.test agora; os envios levam os headers X-StillOn-Timestamp e X-StillOn-Signature (HMAC-SHA256)."
        >
          {(a) => <Entrada {...a} type="url" placeholder="https://api.exemplo.com/webhooks/stillon" {...f.register('url')} />}
        </Campo>
      ) : (
        <Campo key="email" rotulo="E-mail" erro={erroDe('email')} ajuda="O link de verificação vale por 24 horas.">
          {(a) => <Entrada {...a} type="email" {...f.register('email')} />}
        </Campo>
      )}
      <Botao type="submit" disabled={f.formState.isSubmitting}>
        Cadastrar canal
      </Botao>
    </form>
  )
}

export function PaginaCanais() {
  const consulta = useCanais()
  const api = useApiDoProjeto()
  const chave = useChavesDoProjeto()
  // Sem manage_channels, a lista fica, sem as ações.
  const podeGerir = usePode('manage_channels')
  const qc = useQueryClient()
  const avisar = useAvisar()
  const [criando, setCriando] = useState(false)
  const [segredoCriado, setSegredoCriado] = useState<string | null>(null)
  const [apagar, setApagar] = useState<Canal | null>(null)
  const [roteamentoDe, setRoteamentoDe] = useState<Canal | null>(null)
  const [entregasDe, setEntregasDe] = useState<Canal | null>(null)
  const [erro, setErro] = useState<string | null>(null)
  const { copiado, copiar } = useCopiar({
    ok: 'Segredo copiado.',
    falha: 'Não foi possível copiar: selecione o texto e copie manualmente.',
  })
  // Um POST de reenvio por canal de cada vez:
  // a ref segura a reentrada no mesmo tique, e o estado desabilita o botão,
  // como no pausar. Um DELETE por vez: sem DELETE em dobro.
  const reenvioEmVoo = useRef(new Set<string>())
  const [reenviando, setReenviando] = useState<ReadonlySet<string>>(new Set())
  const exclusaoEmVoo = useRef(false)
  const [apagando, setApagando] = useState(false)
  // Pausar pede confirmação: os avisos da pausa são
  // descartados. Um PATCH por canal de cada vez: o de um
  // canal não segura o de outro. A ref segura a reentrada no mesmo tique; o
  // estado alimenta o aria-disabled e o ocupado do Confirmar.
  const [pausar, setPausar] = useState<Canal | null>(null)
  const emVoo = useRef(new Set<string>())
  const [alternando, setAlternando] = useState<ReadonlySet<string>>(new Set())

  const recarregar = () => qc.invalidateQueries({ queryKey: chave.canais })

  // O canal mudou em outra aba: a lista na tela está velha.
  async function listaVelha(e: unknown): Promise<boolean> {
    if (!(e instanceof ApiError)) return false
    if (e.code === 'channel_not_pending') {
      await recarregar()
      avisar('O canal não está mais aguardando verificação.')
      return true
    }
    if (e.status === 404) {
      await recarregar()
      avisar('O canal já tinha sido apagado, talvez em outra aba.')
      return true
    }
    return false
  }

  async function reenviar(c: Canal) {
    if (reenvioEmVoo.current.has(c.id)) return
    reenvioEmVoo.current.add(c.id)
    setReenviando(new Set(reenvioEmVoo.current))
    setErro(null)
    try {
      await api.reenviarVerificacao(c.id)
      avisar('Pedido de reenvio recebido. Confira sua caixa de entrada.')
    } catch (e) {
      if (!(await listaVelha(e))) setErro(textoDoErro(e, 'reenviar'))
    } finally {
      reenvioEmVoo.current.delete(c.id)
      setReenviando(new Set(reenvioEmVoo.current))
    }
  }

  // Pausa (enabled false) ou retoma (true). O despacho cancela os avisos de
  // canal pausado na hora do envio (semEnvio): retomar não reenvia
  // o que passou.
  async function alternar(c: Canal) {
    if (emVoo.current.has(c.id)) return
    emVoo.current.add(c.id)
    setAlternando(new Set(emVoo.current))
    const enabled = !c.enabled
    setErro(null)
    try {
      await api.pausarCanal(c.id, enabled)
      await recarregar()
      // Com dois canais mudando juntos, o aviso diz qual.
      avisar(`Canal ${nomeDoCanal(c)} ${enabled ? 'retomado' : 'pausado'}.`)
    } catch (e) {
      if (!(await listaVelha(e))) {
        setErro(`Não foi possível ${enabled ? 'retomar' : 'pausar'} o canal ${nomeDoCanal(c)}. ${mensagemDe(e)}`)
      }
    } finally {
      emVoo.current.delete(c.id)
      setAlternando(new Set(emVoo.current))
      // Só o Confirmar DESTE canal fecha: com um Retomar em voo, o Pausar de
      // outro canal pode ter sido aberto no meio.
      setPausar((p) => (p?.id === c.id ? null : p))
    }
  }

  async function confirmarApagar() {
    if (!apagar || exclusaoEmVoo.current) return
    exclusaoEmVoo.current = true
    setErro(null)
    setApagando(true)
    try {
      await api.apagarCanal(apagar.id)
      await recarregar()
      avisar('Canal apagado.')
    } catch (e) {
      if (!(await listaVelha(e))) setErro(mensagemDe(e))
    } finally {
      exclusaoEmVoo.current = false
      setApagando(false)
      setApagar(null)
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <Titulo aba="Canais">Canais de notificação</Titulo>
        {/* Vazio é o que o servidor respondeu: carregando ou com erro, o botão
            fica. Com a lista vazia, a ação primária é a do bloco. */}
        {podeGerir && consulta.data?.items.length !== 0 && (
          <BotaoQueSome reserva={TITULO_DA_TELA} onClick={() => setCriando(true)}>
            Novo canal
          </BotaoQueSome>
        )}
      </div>
      {!podeGerir && <AvisoDeSoLeitura>Só Gestores e Administradores alteram os canais deste projeto.</AvisoDeSoLeitura>}
      <ErroDoFormulario>{erro}</ErroDoFormulario>
      <EstadoDaConsulta consulta={consulta}>
        {(d) =>
          d.items.length === 0 ? (
            <EstadoVazio
              icone={<Bell className="size-6" />}
              titulo={<h2 className="font-display text-xl font-semibold">Nenhum canal.</h2>}
              descricao="Sem canal verificado, os incidentes não notificam ninguém."
              acao={
                podeGerir ? (
                  <BotaoQueSome reserva={TITULO_DA_TELA} onClick={() => setCriando(true)}>
                    Novo canal
                  </BotaoQueSome>
                ) : undefined
              }
            />
          ) : (
            <ul className="space-y-3">
              {d.items.map((c) => (
                <li key={c.id} className={cn(estiloDeCartao, 'flex flex-wrap items-center justify-between gap-4')}>
                  <div className="min-w-0 space-y-2 break-words">
                    <p className="font-semibold">
                      {rotuloDoTipo(c.kind)} <span className="font-normal text-suave">{nomeDoCanal(c)}</span>
                    </p>
                    <EstadoDoCanal canal={c} />
                    <p className="text-sm text-suave">{resumoDoRoteamento(c.routing)}</p>
                    {c.last_error && c.last_failure_at && (
                      <p className="text-sm text-suave">
                        {c.status === 'failing' ? 'Falha' : 'Última falha'}: {textoDoErroDeCanal(c.last_error)}, em{' '}
                        {dataHora(c.last_failure_at)}
                      </p>
                    )}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Botao
                      tipo="secundario"
                      tamanho="pequeno"
                      onClick={() => setEntregasDe(c)}
                      aria-label={`Ver histórico de entregas do canal ${nomeDoCanal(c)}`}
                    >
                      Entregas
                    </Botao>
                    {podeGerir && (
                      <>
                        {c.kind !== 'desconhecido' && (
                          <Botao
                            tipo="secundario"
                            tamanho="pequeno"
                            onClick={() => setRoteamentoDe(c)}
                            aria-label={`Configurar roteamento do canal ${nomeDoCanal(c)}`}
                          >
                            Roteamento
                          </Botao>
                        )}
                        {c.kind !== 'desconhecido' && (c.status === 'pending' || c.status === 'expired') && (
                          <Botao
                            tipo="secundario"
                            tamanho="pequeno"
                            disabled={reenviando.has(c.id)}
                            onClick={() => void reenviar(c)}
                            aria-label={`Reenviar verificação do canal ${nomeDoCanal(c)}`}
                          >
                            Reenviar verificação
                          </Botao>
                        )}
                        {/* Um botão só, que muda de texto: o foco devolvido pelo
                            Confirmar ("Pausar") cai no mesmo elemento, agora "Retomar". */}
                        <Botao
                          tipo="secundario"
                          tamanho="pequeno"
                          // aria-disabled, e não disabled: o Retomar não abre
                          // diálogo, e o botão desabilitado perderia o foco para o
                          // <body>. A guarda contra o clique duplo é a de alternar().
                          aria-disabled={alternando.has(c.id) || undefined}
                          onClick={() => {
                            if (emVoo.current.has(c.id)) return
                            if (c.enabled) setPausar(c)
                            else void alternar(c)
                          }}
                          aria-label={`${c.enabled ? 'Pausar' : 'Retomar'} o canal ${nomeDoCanal(c)}`}
                        >
                          {c.enabled ? 'Pausar' : 'Retomar'}
                        </Botao>
                        <Botao
                          tipo="terciario"
                          tamanho="pequeno"
                          onClick={() => setApagar(c)}
                          aria-label={`Apagar o canal ${nomeDoCanal(c)}`}
                        >
                          Apagar
                        </Botao>
                      </>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          )
        }
      </EstadoDaConsulta>
      <Dialogo aberto={criando} aoMudar={setCriando} titulo="Novo canal">
        <NovoCanal
          aoCriar={(c) => {
            setCriando(false)
            void recarregar()
            if (c.kind === 'webhook' && c.signing_secret) {
              setSegredoCriado(c.signing_secret)
              avisar('Webhook verificado. Guarde o segredo de assinatura agora.')
              return
            }
            avisar(c.kind === 'email'
              ? 'Canal cadastrado. Se receber o e-mail, abra o link para verificar.'
              : 'Canal verificado com a mensagem de teste.')
          }}
        />
      </Dialogo>
      <Dialogo
        aberto={segredoCriado !== null}
        aoMudar={(v) => {
          if (!v) setSegredoCriado(null)
        }}
        travado
        titulo="Segredo de assinatura do webhook"
        descricao="Este segredo aparece uma única vez. Use-o para validar o header X-StillOn-Signature nas entregas."
      >
        {segredoCriado !== null && (
          <div className="space-y-4">
            <div className="space-y-1">
              <p className="text-meta text-suave">Segredo HMAC-SHA256</p>
              <code className="block min-w-0 rounded-padrao bg-painel p-2 text-meta break-all select-all">
                {segredoCriado}
              </code>
            </div>
            <p className="text-sm text-suave">
              Calcule o HMAC-SHA256 sobre <code>&lt;X-StillOn-Timestamp&gt;.&lt;corpo&gt;</code> e compare com{' '}
              <code>X-StillOn-Signature</code> (formato <code>sha256=&lt;hex&gt;</code>).
            </p>
            <div className="flex flex-wrap justify-end gap-2">
              <Botao tipo="secundario" onClick={() => setSegredoCriado(null)}>
                Já guardei
              </Botao>
              <Botao
                tipo="primario"
                aria-label="Copiar segredo do webhook"
                onClick={() => copiar(segredoCriado)}
              >
                {copiado ? 'Copiado' : 'Copiar'}
              </Botao>
            </div>
          </div>
        )}
      </Dialogo>
      <Confirmar
        aberto={pausar !== null}
        aoMudar={(v) => !v && setPausar(null)}
        titulo="Pausar o canal?"
        descricao="Enquanto pausado, os avisos de incidentes deste canal são descartados, e não são reenviados ao retomar."
        acao="Pausar canal"
        ocupado={pausar !== null && alternando.has(pausar.id)}
        aoConfirmar={() => pausar && void alternar(pausar)}
      />
      <Confirmar
        aberto={apagar !== null}
        aoMudar={(v) => !v && setApagar(null)}
        titulo="Apagar o canal?"
        descricao={apagar ? `O canal ${nomeDoCanal(apagar)} deixa de receber os alertas.` : ''}
        acao="Apagar canal"
        ocupado={apagando}
        aoConfirmar={() => void confirmarApagar()}
      />
      <DialogoDeRoteamento
        canal={roteamentoDe}
        nome={roteamentoDe ? nomeDoCanal(roteamentoDe) : ''}
        aoFechar={() => setRoteamentoDe(null)}
        aoSalvar={() => {
          setRoteamentoDe(null)
          void recarregar()
        }}
      />
      <DialogoDeEntregas
        canal={entregasDe}
        nome={entregasDe ? nomeDoCanal(entregasDe) : ''}
        aoFechar={() => setEntregasDe(null)}
      />
    </div>
  )
}
