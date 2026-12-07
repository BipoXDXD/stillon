import { zodResolver } from '@hookform/resolvers/zod'
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useFieldArray, useForm, useWatch, type FieldPath } from 'react-hook-form'
import { ArrowDown, ArrowUp, Globe } from 'lucide-react'
import { Link } from 'react-router'
import { z } from 'zod'
import { useApiDoProjeto, useRotaDoProjeto } from '@/app/projeto'
import { AvisoDeSoLeitura } from '@/components/AvisoDeSoLeitura'
import { EstadoDaConsulta } from '@/components/EstadoDaConsulta'
import { Titulo } from '@/components/Titulo'
import { useAvisar } from '@/components/ui/avisos'
import { Botao, BotaoQueSome } from '@/components/ui/botao'
import { estiloDeCartao } from '@/components/ui/cartao'
import { useCopiar } from '@/components/ui/copiar'
import { CaixaDeMarcar, Campo, Entrada, ErroDoFormulario, Selecao } from '@/components/ui/campo'
import { EstadoVazio } from '@/components/ui/estado-vazio'
import { useAlvos, useChavesDoProjeto, usePaginas, useResumo } from '@/lib/api/consultas'
import { errosDosCampos, type ErroDoCampo } from '@/lib/api/erros-de-campo'
import { ApiError, type ErroDeCampo, naoEncontrado } from '@/lib/api/http'
import { mensagemDe, mensagemDoCampo } from '@/lib/api/mensagens'
import type { Alvo, PaginaDeStatus } from '@/lib/api/schemas'
import { MENSAGEM_INVISIVEL, temInvisivel } from '@/lib/rotulo'
import { usePode } from '@/lib/permissoes'
import { cn } from '@/lib/utils'
import { PreviaDaPagina } from './PreviaDaPagina'
import { SecaoManutencoes } from './SecaoManutencoes'

// O CHECK de status_pages.slug.
const SLUG = /^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/
const MAX_ITENS = 20

const esquema = z.object({
  title: z
    .string()
    .trim()
    .min(1, 'Obrigatório.')
    .refine((s) => [...s].length <= 100, 'Até 100 caracteres.')
    .refine((s) => !temInvisivel(s), MENSAGEM_INVISIVEL),
  slug: z.string().regex(SLUG, 'De 3 a 40 caracteres: letras minúsculas, números e hífens, sem hífen nas pontas.'),
  published: z.boolean(),
  allow_subscriptions: z.boolean(),
  items: z
    .array(
      z.object({
        target_id: z.string().min(1),
        display_name: z
          .string()
          .trim()
          .min(1, 'Obrigatório.')
          .refine((s) => [...s].length <= 100, 'Até 100 caracteres.')
          .refine((s) => !temInvisivel(s), MENSAGEM_INVISIVEL),
        group_name: z
          .string()
          .trim()
          .refine((s) => [...s].length <= 60, 'Até 60 caracteres.')
          .refine((s) => !temInvisivel(s), MENSAGEM_INVISIVEL),
      }),
    )
    .max(MAX_ITENS, `Até ${MAX_ITENS} alvos.`),
})
type Valores = z.infer<typeof esquema>

// O campo do 400 que a tela não tem vai para o erro do topo do formulário.
const NO_TOPO = 'topo'

// Onde cai um campo do 400: title, slug e allow_subscriptions, o nome de
// exibição ou grupo de cada item, o resto da lista em items.
function campoDoErro(fe: ErroDeCampo): ErroDoCampo<FieldPath<Valores> | typeof NO_TOPO> {
  const mensagem = mensagemDoCampo(fe.field, fe.reason)
  const itemNome = /^items\[(\d+)\]\.display_name$/.exec(fe.field)
  const itemGrupo = /^items\[(\d+)\]\.group_name$/.exec(fe.field)
  if (fe.field === 'title' || fe.field === 'slug' || fe.field === 'allow_subscriptions') {
    return { campo: fe.field, mensagem }
  }
  if (itemNome) return { campo: `items.${Number(itemNome[1])}.display_name`, mensagem }
  if (itemGrupo) return { campo: `items.${Number(itemGrupo[1])}.group_name`, mensagem }
  if (fe.field === 'items' || fe.field.startsWith('items[')) return { campo: 'items', mensagem }
  return { campo: NO_TOPO, mensagem }
}

export function sugerirSlug(titulo: string): string {
  return titulo
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
    .replace(/-+$/, '')
}

function Formulario({ pagina, alvos, emailEnabled }: { pagina: PaginaDeStatus | null; alvos: Alvo[]; emailEnabled: boolean }) {
  const noProjeto = useRotaDoProjeto()
  const api = useApiDoProjeto()
  const chave = useChavesDoProjeto()
  const qc = useQueryClient()
  const avisar = useAvisar()
  const resumo = useResumo()
  const podeEditar = usePode('manage_status_page')
  const [erro, setErro] = useState<string | null>(null)
  const [escolhido, setEscolhido] = useState('')
  const f = useForm<Valores>({
    resolver: zodResolver(esquema),
    defaultValues: pagina
      ? {
          title: pagina.title,
          slug: pagina.slug,
          published: pagina.published,
          allow_subscriptions: pagina.allow_subscriptions,
          items: pagina.items.map((it) => ({ ...it, group_name: it.group_name ?? '' })),
        }
      : { title: '', slug: '', published: false, allow_subscriptions: false, items: [] },
  })
  const itens = useFieldArray({ control: f.control, name: 'items' })
  const e = f.formState.errors
  const nomeDoAlvo = new Map(alvos.map((a) => [a.id, a.name]))
  const escolhidos = useWatch({ control: f.control, name: 'items' })
  const tituloAtual = useWatch({ control: f.control, name: 'title' })
  const usados = new Set(escolhidos.map((i) => i.target_id))
  const livres = alvos.filter((a) => !usados.has(a.id))
  const emailDesligado = !(pagina?.email_enabled ?? emailEnabled)
  // O "Tirar" some com a linha, e o foco iria ao <body>. Vai ao "Tirar"
  // que ocupou o lugar (o da linha de baixo), ou ao da última linha, ou ao
  // seletor de acrescentar, ou ao título da tela. Um efeito a cada render:
  // o que o pede é o render da remoção.
  const lista = useRef<HTMLFieldSetElement>(null)
  const seletorDeAlvo = useRef<HTMLSelectElement>(null)
  const focarDepoisDeTirar = useRef<number | null>(null)
  useEffect(() => {
    const i = focarDepoisDeTirar.current
    if (i === null) return
    focarDepoisDeTirar.current = null
    const tirar = [...(lista.current?.querySelectorAll<HTMLElement>('[data-tirar]') ?? [])]
    const destino =
      tirar[Math.min(i, tirar.length - 1)] ??
      lista.current?.querySelector<HTMLElement>('select') ??
      document.querySelector<HTMLElement>('main h1')
    destino?.focus()
  })

  async function enviar(v: Valores) {
    setErro(null)
    try {
      if (pagina) await api.alterarPagina(pagina.id, v)
      else await api.criarPagina(v)
      await qc.invalidateQueries({ queryKey: chave.paginas })
      avisar('Status page salva. A página pública muda em até 30 segundos.')
    } catch (err) {
      if (err instanceof ApiError && err.code === 'slug_taken') {
        f.setError('slug', { message: 'Este endereço já está em uso.' }, { shouldFocus: true })
      } else if (naoEncontrado(err)) {
        // A página sumiu entre carregar e salvar. Como no 409 abaixo, o
        // aviso vai pelo toast: a recarga remonta o formulário.
        avisar('A status page já tinha sido apagada, talvez em outra aba.')
        await qc.invalidateQueries({ queryKey: chave.paginas })
      } else if (err instanceof ApiError && err.code === 'status_page_exists') {
        // Corrida entre abas: a recarga troca a `key` do formulário e o
        // remonta, então o aviso sai pelo toast, que sobrevive à troca.
        avisar('Já existe uma status page; recarregamos a que está salva.')
        await qc.invalidateQueries({ queryKey: chave.paginas })
      } else if (err instanceof ApiError && err.fields.length) {
        // Esta tela não move o foco, ao contrário do alvo e do heartbeat.
        for (const { campo, mensagem } of errosDosCampos(err, campoDoErro)) {
          if (campo === NO_TOPO) setErro(mensagem)
          else f.setError(campo, { message: mensagem })
        }
      } else {
        setErro(mensagemDe(err))
      }
    }
  }

  return (
    <div className="grid gap-8 lg:grid-cols-2 lg:items-start">
      <form noValidate className={cn(estiloDeCartao, 'max-w-2xl space-y-6')} onSubmit={f.handleSubmit(enviar)}>
        <ErroDoFormulario>{erro}</ErroDoFormulario>
        {!podeEditar && <AvisoDeSoLeitura>Só Gestores e Administradores alteram a status page.</AvisoDeSoLeitura>}
        {/* Sem manage_status_page, os campos só leem e não há envio; a prévia
            fica. disabled no fieldset desabilita todos os controles de dentro. */}
        <fieldset disabled={!podeEditar} className="min-w-0 space-y-6">
          <Campo rotulo="Título" erro={e.title?.message}>
            {(a) => (
              <Entrada
                {...a}
                {...f.register('title', {
                  onBlur: (ev: { target: { value: string } }) => {
                    if (f.getValues('slug')) return
                    const sugestao = sugerirSlug(ev.target.value)
                    // Sugestão vazia ou curta demais não acusa erro antes de a pessoa mexer no campo.
                    if (sugestao) f.setValue('slug', sugestao, { shouldValidate: sugestao.length >= 3 })
                  },
                })}
              />
            )}
          </Campo>
          <Campo
            rotulo="Endereço (slug)"
            erro={e.slug?.message}
            ajuda="De 3 a 40 caracteres: letras minúsculas, números e hífens."
          >
            {(a) => <Entrada {...a} autoCapitalize="none" spellCheck={false} {...f.register('slug')} />}
          </Campo>
          <CaixaDeMarcar {...f.register('published')}>Publicada (visível para qualquer pessoa com o link)</CaixaDeMarcar>
          <div className="space-y-2">
            <CaixaDeMarcar {...f.register('allow_subscriptions')}>
              Permitir assinatura por e-mail
            </CaixaDeMarcar>
            {emailDesligado && (
              <p className="rounded-padrao border border-borda bg-painel p-3 text-sm text-suave">
                O envio de e-mail (Resend) está desligado neste servidor; novas assinaturas não funcionarão até configurar o Resend.
              </p>
            )}
          </div>

          <fieldset ref={lista} className="space-y-3">
            <legend className="text-sm font-semibold">
              Alvos na página{itens.fields.length > 0 && ` (${itens.fields.length} de ${MAX_ITENS})`}
            </legend>
            {alvos.length === 0 && itens.fields.length === 0 && (
              // Nova aba, porque salvar um alvo leva ao detalhe dele e não há volta
              // para cá: o que já foi digitado neste formulário fica como está.
              <div className="space-y-2">
                <p className="text-sm text-suave">Você ainda não tem alvos para mostrar nesta página.</p>
                {/* Na volta da nova aba, o alvo novo chega e o link some: o foco
                    vai ao seletor, que nasce no mesmo commit. O link não se
                    desabilita no fieldset: some com ele. */}
                {podeEditar && (
                  <BotaoQueSome tipo="secundario" tamanho="pequeno" asChild reserva={seletorDeAlvo}>
                    <Link to={noProjeto('/targets/new')} target="_blank" rel="noopener">
                      Cadastrar primeiro alvo (abre em nova aba)
                    </Link>
                  </BotaoQueSome>
                )}
              </div>
            )}
            {itens.fields.length > 0 && (
              <ul className="divide-y divide-borda">
                {itens.fields.map((it, i) => (
                  <li key={it.id} className="space-y-3 py-3 first:pt-0 last:pb-0">
                    <div className="grid grid-cols-1 items-end gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,12rem)_auto]">
                      <Campo
                        rotulo={`Nome de exibição de ${nomeDoAlvo.get(it.target_id) ?? 'alvo apagado'}`}
                        erro={e.items?.[i]?.display_name?.message}
                      >
                        {(a) => <Entrada {...a} {...f.register(`items.${i}.display_name`)} />}
                      </Campo>
                      <Campo
                        rotulo={`Grupo de ${nomeDoAlvo.get(it.target_id) ?? 'alvo apagado'} (opcional)`}
                        erro={e.items?.[i]?.group_name?.message}
                      >
                        {(a) => <Entrada {...a} placeholder="Ex.: Core" {...f.register(`items.${i}.group_name`)} />}
                      </Campo>
                      {/* Ordem por botões, não arrastar: teclado e leitor de tela.
                          Reordenar é secundário; Tirar, que remove, é terciário.
                          aria-disabled, e não disabled, nas pontas:
                          o botão que leva o item à ponta está com o foco, e
                          desabilitado o perderia para o <body> (como o Reconhecer).
                          A guarda fica no clique. */}
                      <div className="flex flex-wrap items-center gap-2">
                        <Botao
                          tipo="secundario"
                          tamanho="icone"
                          title="Subir"
                          aria-disabled={i === 0 || undefined}
                          onClick={() => {
                            if (i > 0) itens.move(i, i - 1)
                          }}
                          aria-label={`Subir ${nomeDoAlvo.get(it.target_id) ?? 'item'}`}
                        >
                          <ArrowUp aria-hidden="true" className="size-5" />
                        </Botao>
                        <Botao
                          tipo="secundario"
                          tamanho="icone"
                          title="Descer"
                          aria-disabled={i === itens.fields.length - 1 || undefined}
                          onClick={() => {
                            if (i < itens.fields.length - 1) itens.move(i, i + 1)
                          }}
                          aria-label={`Descer ${nomeDoAlvo.get(it.target_id) ?? 'item'}`}
                        >
                          <ArrowDown aria-hidden="true" className="size-5" />
                        </Botao>
                        <Botao
                          tipo="terciario"
                          tamanho="pequeno"
                          data-tirar=""
                          onClick={() => {
                            focarDepoisDeTirar.current = i
                            itens.remove(i)
                          }}
                          aria-label={`Tirar ${nomeDoAlvo.get(it.target_id) ?? 'item'} da página`}
                        >
                          Tirar
                        </Botao>
                      </div>
                    </div>
                  </li>
                ))}
              </ul>
            )}
            {(e.items?.message ?? e.items?.root?.message) && (
              <p className="text-sm text-perigo">{e.items?.message ?? e.items?.root?.message}</p>
            )}
            {livres.length > 0 && itens.fields.length < MAX_ITENS && (
              <div className="flex flex-wrap items-end gap-2">
                <Campo rotulo="Acrescentar alvo">
                  {(a) => (
                    <Selecao {...a} ref={seletorDeAlvo} value={escolhido} onChange={(ev) => setEscolhido(ev.target.value)}>
                      <option value="">Escolha…</option>
                      {livres.map((al) => (
                        <option key={al.id} value={al.id}>
                          {al.name}
                        </option>
                      ))}
                    </Selecao>
                  )}
                </Campo>
                <Botao
                  tipo="secundario"
                  disabled={!escolhido}
                  onClick={() => {
                    itens.append({ target_id: escolhido, display_name: nomeDoAlvo.get(escolhido) ?? '', group_name: '' })
                    setEscolhido('')
                  }}
                >
                  Acrescentar
                </Botao>
              </div>
            )}
          </fieldset>
        </fieldset>

        {podeEditar && (
          <Botao type="submit" disabled={f.formState.isSubmitting}>
            {pagina ? 'Salvar' : 'Criar status page'}
          </Botao>
        )}
      </form>

      {escolhidos.length > 0 ? (
        <PreviaDaPagina
          titulo={tituloAtual}
          resumo={resumo.data ? 'pronto' : resumo.isError ? 'erro' : 'carregando'}
          itens={escolhidos.map((it) => {
            const r = resumo.data?.items.find((x) => x.id === it.target_id)
            return {
              id: it.target_id,
              nome: it.display_name,
              grupo: it.group_name,
              estado: r?.state ?? null,
              ativo: r?.enabled ?? true,
            }
          })}
        />
      ) : (
        <EstadoVazio
          icone={<Globe className="size-6" />}
          titulo={<h2 className="text-xl">{pagina ? 'Nenhum serviço na página' : 'Nenhuma status page criada'}</h2>}
          descricao={
            pagina
              ? 'Adicione ao menos um alvo no formulário para ver a prévia aproximada da página pública.'
              : 'Preencha o título, o endereço e adicione alvos no formulário para criar e pré-visualizar sua página pública.'
          }
        />
      )}
    </div>
  )
}

function urlDoBadge(publicUrl: string, slug: string): string {
  const origem = new URL(publicUrl, window.location.origin).origin
  return `${origem}/badge/${slug}.svg`
}

export function PaginaStatusPage() {
  const paginas = usePaginas()
  const alvos = useAlvos()
  const { copiado, copiar } = useCopiar({
    ok: 'Link copiado.',
    falha: 'Não foi possível copiar. Selecione o link e copie à mão.',
  })
  const { copiado: badgeCopiado, copiar: copiarBadge } = useCopiar({
    ok: 'URL do badge copiada.',
    falha: 'Não foi possível copiar. Selecione a URL do badge e copie à mão.',
  })
  const { copiado: markdownCopiado, copiar: copiarMarkdown } = useCopiar({
    ok: 'Markdown do badge copiado.',
    falha: 'Não foi possível copiar. Selecione o trecho Markdown e copie à mão.',
  })
  const { copiado: atomCopiado, copiar: copiarAtom } = useCopiar({
    ok: 'URL do feed Atom copiada.',
    falha: 'Não foi possível copiar. Selecione a URL do feed Atom e copie à mão.',
  })
  const { copiado: jsonCopiado, copiar: copiarJson } = useCopiar({
    ok: 'URL do summary.json copiada.',
    falha: 'Não foi possível copiar. Selecione a URL do summary.json e copie à mão.',
  })
  return (
    <>
      <Titulo aba="Status page">Status page</Titulo>
      <EstadoDaConsulta consulta={paginas}>
        {(d) => {
          const pagina = d.items[0] ?? null
          const badgeUrl = pagina ? urlDoBadge(pagina.public_url, pagina.slug) : ''
          const atomUrl = pagina ? `${pagina.public_url}.atom` : ''
          const summaryJsonUrl = pagina ? `${pagina.public_url}/summary.json` : ''
          const tituloMd = pagina ? pagina.title.replaceAll('[', '\\[').replaceAll(']', '\\]') : ''
          const markdownBadge = pagina ? `[![Status ${tituloMd}](${badgeUrl})](${pagina.public_url})` : ''
          return (
            <>
              {pagina && (
                <div className={cn(estiloDeCartao, 'max-w-2xl space-y-2')}>
                  <p className="text-sm font-semibold">Link público</p>
                  <p className="break-all">{pagina.public_url}</p>
                  {(pagina.allow_subscriptions || pagina.active_subscriber_count > 0) && (
                    <p className="text-sm text-suave tabular-nums">
                      Assinantes ativos:{' '}
                      <strong className="font-semibold text-texto">{pagina.active_subscriber_count}</strong>
                    </p>
                  )}
                  {pagina.published ? (
                    <div className="flex flex-wrap gap-2">
                      <Botao
                        tipo="secundario"
                        tamanho="pequeno"
                        onClick={() => copiar(pagina.public_url)}
                      >
                        {copiado ? 'Copiado' : 'Copiar'}
                      </Botao>
                      <Botao tipo="secundario" tamanho="pequeno" asChild>
                        <a href={pagina.public_url} target="_blank" rel="noopener noreferrer">
                          Abrir
                        </a>
                      </Botao>
                    </div>
                  ) : (
                    <p className="text-sm text-suave">A página só fica acessível depois de publicada.</p>
                  )}
                  {pagina.published && (
                    <div className="mt-4 space-y-4 border-t border-borda pt-4">
                      <div className="space-y-2">
                        <p className="text-sm font-semibold">Feeds e integrações</p>
                        <div className="flex flex-wrap gap-2">
                          <Botao tipo="secundario" tamanho="pequeno" onClick={() => copiarAtom(atomUrl)}>
                            {atomCopiado ? 'URL Atom copiada' : 'Copiar URL .atom'}
                          </Botao>
                          <Botao tipo="secundario" tamanho="pequeno" onClick={() => copiarJson(summaryJsonUrl)}>
                            {jsonCopiado ? 'URL summary.json copiada' : 'Copiar URL summary.json'}
                          </Botao>
                        </div>
                      </div>
                      <div className="space-y-3 border-t border-borda pt-4">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <p className="text-sm font-semibold">Badge SVG para README</p>
                          <img src={`/badge/${pagina.slug}.svg`} alt={`Badge de status de ${pagina.title}`} className="h-5" />
                        </div>
                        <code className="block break-all rounded-padrao bg-painel p-2 font-mono text-meta">
                          {markdownBadge}
                        </code>
                        <div className="flex flex-wrap gap-2">
                          <Botao tipo="secundario" tamanho="pequeno" onClick={() => copiarBadge(badgeUrl)}>
                            {badgeCopiado ? 'URL do badge copiada' : 'Copiar URL do badge'}
                          </Botao>
                          <Botao tipo="secundario" tamanho="pequeno" onClick={() => copiarMarkdown(markdownBadge)}>
                            {markdownCopiado ? 'Markdown copiado' : 'Copiar Markdown'}
                          </Botao>
                        </div>
                      </div>
                    </div>
                  )}
                </div>
              )}
              <EstadoDaConsulta consulta={alvos}>
                {(a) => (
                  <>
                    <Formulario key={pagina?.id ?? 'nova'} pagina={pagina} alvos={a.items} emailEnabled={d.email_enabled} />
                    <SecaoManutencoes alvos={a.items} />
                  </>
                )}
              </EstadoDaConsulta>
            </>
          )
        }}
      </EstadoDaConsulta>
    </>
  )
}
