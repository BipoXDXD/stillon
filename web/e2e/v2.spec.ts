import AxeBuilder from '@axe-core/playwright'
import type { APIRequestContext, APIResponse, Page } from '@playwright/test'
import { atualizacaoDeStatus, canal, manutencao, pagina } from '../src/test/fixtures'
import { agora, imitarApi, NO_PROJETO as P } from './api-imitada'
import { cadenciarRecursos } from './cadencia'
import { controlePositivo, expect, test } from './fixtures'
import { ENVIOS_NO_LIMITE, enviarLogin, esperarORetryAfter } from './limite'
import { projetoPadrao } from './projeto-padrao'

// Jornadas críticas da v2 contra a pilha real (binário Go + Postgres em container)
// e auditoria A11y / CSP / mobile 360px nos dois temas para todas as seções v2.
// Segue o padrão de jornadas.spec.ts: recarga dos baldes, pilha desfazer em
// afterEach, cadência por segundo, helpers de rate-limit e zero test.skip.

test.use({ actionTimeout: 15_000 })

const MUTACAO = { 'X-Requested-With': 'stillon' }
const RECARGA_DOS_BALDES_MS = 21_000
const espera = (ms: number) => new Promise((ok) => setTimeout(ok, ms))

test.beforeAll(async () => {
  test.setTimeout(RECARGA_DOS_BALDES_MS + 10_000)
  await espera(RECARGA_DOS_BALDES_MS)
})

type Etapa = { nome: string; fazer: (api: APIRequestContext, cabecalhos: Record<string, string>) => Promise<APIResponse> }
let desfazer: Etapa[] = []

test.beforeEach(() => {
  desfazer = []
})

test.afterEach(async ({ playwright, baseURL, credenciais }) => {
  if (!desfazer.length) return
  const etapas = desfazer
  desfazer = []
  const api = await playwright.request.newContext({ baseURL })
  const falhas: string[] = []
  try {
    const cabecalhos = await entrarPelaApi(api, credenciais.email, credenciais.senha)
    for (const { nome, fazer } of etapas) {
      const r = await fazer(api, cabecalhos).catch((e: unknown) => String(e))
      if (typeof r === 'string') falhas.push(`${nome}: ${r}`)
      else if (!r.ok() && r.status() !== 404) falhas.push(`${nome}: HTTP ${r.status()}`)
    }
    await api.post('/api/v1/auth/logout', { headers: MUTACAO })
  } finally {
    await api.dispose()
  }
  expect(falhas, 'a limpeza').toEqual([])
})

async function entrarPelaApi(api: APIRequestContext, email: string, senha: string): Promise<Record<string, string>> {
  for (let envio = 1; ; envio++) {
    const r = await api.post('/api/v1/auth/login', { headers: MUTACAO, data: { email, password: senha } })
    if (r.status() !== 429 || envio === ENVIOS_NO_LIMITE) {
      expect(r.status(), 'login pela API').toBe(200)
      const { access_token: token } = (await r.json()) as { access_token: string }
      return { Authorization: `Bearer ${token}`, ...MUTACAO }
    }
    await esperarORetryAfter(r)
  }
}

async function entrarPeloPainel(page: Page, email: string, senha: string) {
  await page.goto('/login')
  await enviarLogin(page, email, senha, page.getByRole('heading', { name: 'Painel' }))
}

async function criarAlvo(api: APIRequestContext, cabecalhos: Record<string, string>, projeto: string, nome: string): Promise<string> {
  const r = await api.post(`/api/v1/projects/${projeto}/targets`, {
    headers: cabecalhos,
    data: { name: nome, url: 'https://stillon-e2e.invalid/', method: 'GET', interval_sec: 300, timeout_ms: 5000, expected_status: 200 },
  })
  expect(r.status(), 'criar o alvo').toBe(201)
  const { id } = (await r.json()) as { id: string }
  desfazer.unshift({ nome: `apagar o alvo ${nome}`, fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${id}`, { headers: c }) })
  return id
}

type Pagina = { id: string; slug: string; title: string; published: boolean; items: { target_id: string; display_name: string }[] }

function registrarRestauracaoDaPagina(projeto: string, original: Pagina | undefined) {
  desfazer.unshift({
    nome: 'restaurar a status page',
    fazer: async (a, c) => {
      const atual = ((await (await a.get(`/api/v1/projects/${projeto}/status-pages`, { headers: c })).json()) as { items: Pagina[] }).items[0]
      if (!atual) return a.get('/healthz')
      const corpo = original
        ? { title: original.title, slug: original.slug, published: original.published, items: original.items }
        : { published: false, items: [] }
      return a.patch(`/api/v1/projects/${projeto}/status-pages/${atual.id}`, { headers: c, data: corpo })
    },
  })
}

const aba = (page: Page, nome: string | RegExp) => page.getByRole('navigation', { name: 'Principal' }).getByRole('link', { name: nome })

test('v2 jornada 1: onboarding guiado em projeto vazio (3 passos + dispensar) e faixa SLA', async ({
  page,
  request,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const nomeProjeto = `E2E v2 guia ${marca}`
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const criado = await request.post('/api/v1/projects', { headers: cabecalhos, data: { name: nomeProjeto } })
    expect(criado.status(), 'criar projeto temporário vazio').toBe(201)
    const { id: projetoId } = (await criado.json()) as { id: string }
    desfazer.unshift({
      nome: `excluir projeto ${nomeProjeto}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projetoId}`, { headers: c, data: { name: nomeProjeto } }),
    })
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await page.goto(`/projects/${projetoId}/`)
    await expect(page.getByRole('heading', { level: 1, name: 'Painel' })).toBeVisible()

    const guia = page.getByRole('region', { name: 'Guia inicial do projeto' })
    await expect(guia).toBeVisible()
    await expect(guia.getByRole('heading', { name: 'Primeiros passos' })).toBeVisible()
    await expect(guia.getByText('Configure o básico do projeto (0 de 3 concluídos).')).toBeVisible()
    await expect(guia.getByText('Cadastrar primeiro alvo HTTP ou heartbeat')).toBeVisible()
    await expect(guia.getByRole('link', { name: 'Novo alvo HTTP' })).toHaveAttribute('href', `/projects/${projetoId}/targets/new`)
    await expect(guia.getByRole('link', { name: 'Novo heartbeat' })).toHaveAttribute('href', `/projects/${projetoId}/heartbeats/new`)
    await expect(guia.getByText(/^Configurar canal de aviso/)).toBeVisible()
    await expect(guia.getByRole('link', { name: 'Abrir canais' })).toHaveAttribute('href', `/projects/${projetoId}/channels`)
    await expect(guia.getByText('Publicar página de status')).toBeVisible()
    await expect(guia.getByRole('link', { name: 'Abrir página de status' })).toHaveAttribute('href', `/projects/${projetoId}/status-pages`)

    await guia.getByRole('button', { name: 'Dispensar guia' }).click()
    await expect(guia).toBeHidden()
    expect(await page.evaluate((id) => localStorage.getItem(`stillon.onboarding.dispensado.${id}`), projetoId)).toBe('1')
    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: 'Painel' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Guia inicial do projeto' })).toHaveCount(0)

    // Cadastra um alvo HTTP no projeto para validar o resumo de SLA (24h/7d/30d e P50/P95).
    await page.getByRole('link', { name: 'Cadastrar alvo' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Novo alvo' })).toBeVisible()
    await page.getByLabel('Nome', { exact: true }).fill(`Alvo SLA ${marca}`)
    await page.getByLabel('URL', { exact: true }).fill('https://stillon-e2e.invalid/')
    const criacaoAlvo = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projetoId}/targets`) && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Cadastrar' }).click()
    const respostaAlvo = await criacaoAlvo
    expect(respostaAlvo.status()).toBe(201)
    const { id: alvoId } = (await respostaAlvo.json()) as { id: string }
    desfazer.unshift({
      nome: `apagar alvo SLA ${marca}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projetoId}/targets/${alvoId}`, { headers: c }),
    })
    await expect(page).toHaveURL(new RegExp(`/projects/${projetoId}/targets/${alvoId}$`))

    const respostaSLA = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projetoId}/sla-summary`) && r.request().method() === 'GET')
    await aba(page, 'Painel').click()
    const sla = await respostaSLA
    expect(sla.status()).toBe(200)
    const dadosSla = (await sla.json()) as {
      targets_total: number
      uptime_24h: number | null
      uptime_7d: number | null
      uptime_30d: number | null
      p50_24h_ms: number | null
      p95_24h_ms: number | null
    }
    expect(dadosSla.targets_total).toBe(1)
    for (const campo of ['uptime_24h', 'uptime_7d', 'uptime_30d', 'p50_24h_ms', 'p95_24h_ms'] as const) {
      expect(dadosSla[campo] === null || typeof dadosSla[campo] === 'number', campo).toBe(true)
    }
    const faixaSLA = page.getByRole('region', { name: 'Resumo de SLA do projeto' })
    await expect(faixaSLA).toBeVisible()
    await expect(faixaSLA.getByText('Uptime 24 h')).toBeVisible()
    await expect(faixaSLA.getByText('7 dias')).toBeVisible()
    await expect(faixaSLA.getByText('30 dias')).toBeVisible()
    await expect(faixaSLA.getByText('P50 / P95 (24 h)')).toBeVisible()
    await controlePositivo(page, 'v2 jornada 1: onboarding e SLA')
  } finally {
    await encerrar()
  }
})

test('v2 jornada 2: manutenção programada + update manual + HTML zero-JS em /p/{slug} com CSP íntegra', async ({
  page,
  request,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const nomeAlvo = `E2E manut alvo ${marca}`
    const exibicao = `Serviço Manutenção ${marca}`
    const tituloPagina = `Status Manut ${marca}`
    const slug = `e2e-manut-${marca}`
    const tituloManut = `Janela E2E ${marca}`
    const msgManut = `Troca programada de rotina ${marca}.`
    const msgUpdate = `Executando etapa principal ${marca}.`

    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    await criarAlvo(request, cabecalhos, projeto, nomeAlvo)
    const lista = await request.get(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos })
    expect(lista.status()).toBe(200)
    const original = ((await lista.json()) as { items: Pagina[] }).items[0]
    registrarRestauracaoDaPagina(projeto, original)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await aba(page, 'Status').click()
    await expect(page.getByRole('heading', { level: 1, name: 'Status page' })).toBeVisible()

    await page.getByLabel('Título', { exact: true }).fill(tituloPagina)
    await page.getByLabel('Título', { exact: true }).blur()
    await page.getByLabel('Endereço (slug)').fill(slug)
    await page.getByLabel(/^Publicada/).check()
    if (original?.items.length) {
      for (let i = 0; i < original.items.length; i++) {
        const tirar = page.getByRole('button', { name: new RegExp(`^Tirar .* da página$`) }).first()
        if ((await tirar.count()) > 0) await tirar.click()
      }
    }
    await page.getByLabel('Acrescentar alvo').selectOption({ label: nomeAlvo })
    await page.getByRole('button', { name: 'Acrescentar', exact: true }).click()
    await page.getByLabel(`Nome de exibição de ${nomeAlvo}`).fill(exibicao)
    await page.getByRole('button', { name: /^(Salvar|Criar status page)$/ }).click()
    await expect(page.getByText(/^Status page salva\./)).toBeVisible()

    const [inicioLocal, fimLocal] = await page.evaluate(() => {
      const formatarLocal = (d: Date) => {
        const pad = (n: number) => String(n).padStart(2, '0')
        return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
      }
      const agoraMs = Date.now()
      return [formatarLocal(new Date(agoraMs + 15 * 60_000)), formatarLocal(new Date(agoraMs + 2 * 60 * 60_000))]
    })

    const secaoManut = page.getByRole('region', { name: 'Janelas de manutenção' })
    await secaoManut.getByLabel('Título da manutenção').fill(tituloManut)
    await secaoManut.getByLabel('Início').fill(inicioLocal)
    await secaoManut.getByLabel('Fim').fill(fimLocal)
    await secaoManut.getByLabel('Mensagem pública (opcional)').fill(msgManut)

    const criaManut = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/maintenances`) && r.request().method() === 'POST')
    await secaoManut.getByRole('button', { name: 'Agendar manutenção' }).click()
    const respManut = await criaManut
    expect(respManut.status()).toBe(201)
    const { id: manutId } = (await respManut.json()) as { id: string }
    desfazer.unshift({
      nome: `cancelar manutenção ${tituloManut}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/maintenances/${manutId}`, { headers: c }),
    })

    const itemManut = secaoManut.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 3, name: tituloManut }) })
    await expect(itemManut).toBeVisible()
    await expect(itemManut.getByText('Agendada', { exact: true })).toBeVisible()

    await itemManut.getByRole('button', { name: 'Publicar atualização' }).click()
    await itemManut.getByLabel('Situação').selectOption('in_progress')
    await itemManut.getByLabel('Mensagem da atualização').fill(msgUpdate)
    const criaUpdate = page.waitForResponse(
      (r) => r.url().endsWith(`/api/v1/projects/${projeto}/maintenances/${manutId}/updates`) && r.request().method() === 'POST',
    )
    await itemManut.getByRole('button', { name: 'Enviar atualização' }).click()
    expect((await criaUpdate).status()).toBe(201)
    await expect(itemManut.getByText(new RegExp(msgUpdate))).toBeVisible()

    await page.goto(`/p/${slug}`)
    expect(await page.locator('script').count(), 'HTML público zero-JS não pode conter <script>').toBe(0)
    await expect(page.getByRole('heading', { level: 1, name: tituloPagina })).toBeVisible()
    await expect(page.getByText(exibicao, { exact: true })).toBeVisible()
    await expect(page.getByRole('heading', { level: 2, name: 'Manutenções' })).toBeVisible()
    await expect(page.getByText(tituloManut, { exact: true })).toBeVisible()
    await expect(page.getByText(msgManut, { exact: true })).toBeVisible()
    await expect(page.getByText(new RegExp(`Em andamento.*${msgUpdate}`))).toBeVisible()
    await controlePositivo(page, 'v2 jornada 2: /p/{slug} zero-JS com manutenção e update')
  } finally {
    await encerrar()
  }
})

test('v2 jornada 3: webhook recusa URL privada/HTTP sem criar canal e tls_warn_days (7 -> 30) persiste após reload', async ({
  page,
  request,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    const contarCanais = async () => {
      const r = await request.get(`/api/v1/projects/${projeto}/channels`, { headers: cabecalhos })
      expect(r.status()).toBe(200)
      return ((await r.json()) as { items: unknown[] }).items.length
    }
    const canaisAntes = await contarCanais()
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await aba(page, 'Canais').click()
    await expect(page.getByRole('heading', { level: 1, name: 'Canais de notificação' })).toBeVisible()
    await page.getByRole('button', { name: 'Novo canal' }).click()
    const dialogo = page.getByRole('dialog', { name: 'Novo canal' })
    await dialogo.getByRole('radio', { name: 'Webhook (HMAC)' }).check()
    await dialogo.getByLabel('URL do webhook').fill('http://127.0.0.1/hook')
    await dialogo.getByRole('button', { name: 'Cadastrar canal' }).click()
    await expect(dialogo.getByText('Use uma URL https:// pública e válida (sem credenciais ou fragmento).')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(dialogo).toHaveCount(0)

    const atualizado = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const listaCanais = await request.get(`/api/v1/projects/${projeto}/channels`, { headers: atualizado })
    expect(listaCanais.status()).toBe(200)
    expect(((await listaCanais.json()) as { items: unknown[] }).items.length).toBe(canaisAntes)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await page.goto(`/projects/${projeto}/targets/new`)
    await expect(page.getByRole('heading', { level: 1, name: 'Novo alvo' })).toBeVisible()
    await page.getByLabel('Nome', { exact: true }).fill(`E2E TLS ${marca}`)
    await page.getByLabel('URL', { exact: true }).fill('https://stillon-e2e.invalid/')
    await page.locator('details summary').click()
    await page.getByLabel('Antecedência do aviso TLS').selectOption('7')

    const criacao = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/targets`) && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Cadastrar' }).click()
    const resposta = await criacao
    expect(resposta.status()).toBe(201)
    const { id: alvoId } = (await resposta.json()) as { id: string }
    desfazer.unshift({
      nome: `apagar alvo TLS ${marca}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${alvoId}`, { headers: c }),
    })

    await expect(page).toHaveURL(new RegExp(`/projects/${projeto}/targets/${alvoId}$`))
    await expect(page.getByText('Antecedência do aviso TLS: 7 dias.')).toBeVisible()

    await page.getByRole('link', { name: 'Editar' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Editar alvo' })).toBeVisible()
    await expect(page.getByLabel('Antecedência do aviso TLS')).toHaveValue('7')
    await page.getByLabel('Antecedência do aviso TLS').selectOption('30')
    await page.getByRole('button', { name: 'Salvar' }).click()

    await expect(page).toHaveURL(new RegExp(`/projects/${projeto}/targets/${alvoId}$`))
    await expect(page.getByText('Antecedência do aviso TLS: 30 dias.')).toBeVisible()
    await page.reload()
    await expect(page.getByText('Antecedência do aviso TLS: 30 dias.')).toBeVisible()
    await page.getByRole('link', { name: 'Editar' }).click()
    await expect(page.getByLabel('Antecedência do aviso TLS')).toHaveValue('30')
    await controlePositivo(page, 'v2 jornada 3: webhook recusado e tls_warn_days persistido')
  } finally {
    await encerrar()
  }
})

test('v2 jornada 4: API keys (read, 200 GET, 403 POST, revogar -> 401) e badge /badge/{slug}.svg', async ({
  page,
  request,
  playwright,
  baseURL,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const nomeChave = `E2E Leitura ${marca}`
    const nomeAlvo = `E2E badge alvo ${marca}`
    const slug = `e2e-badge-${marca}`
    const tituloPagina = `Status Badge ${marca}`

    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    const alvoId = await criarAlvo(request, cabecalhos, projeto, nomeAlvo)

    const listaPaginas = await request.get(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos })
    expect(listaPaginas.status()).toBe(200)
    const original = ((await listaPaginas.json()) as { items: Pagina[] }).items[0]
    registrarRestauracaoDaPagina(projeto, original)

    const corpoPagina = { title: tituloPagina, slug, published: true, items: [{ target_id: alvoId, display_name: 'API Badge' }] }
    const salva = original
      ? await request.patch(`/api/v1/projects/${projeto}/status-pages/${original.id}`, { headers: cabecalhos, data: corpoPagina })
      : await request.post(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos, data: corpoPagina })
    expect(salva.status()).toBe(original ? 200 : 201)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await page.goto(`/projects/${projeto}/members`)
    await expect(page.getByRole('heading', { level: 1, name: 'Equipe e projeto' })).toBeVisible()

    const secaoChaves = page.getByRole('region', { name: 'Chaves de API' })
    await secaoChaves.getByRole('button', { name: 'Nova chave' }).click()
    const dialogo = page.getByRole('dialog', { name: 'Nova chave de API' })
    await dialogo.getByLabel('Nome da chave').fill(nomeChave)
    await dialogo.getByRole('radio', { name: /Somente leitura \(read\)/ }).check()

    const criaChave = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/api-keys`) && r.request().method() === 'POST')
    await dialogo.getByRole('button', { name: 'Criar chave' }).click()
    const respChave = await criaChave
    expect(respChave.status()).toBe(201)
    const { id: chaveId } = (await respChave.json()) as { id: string }
    desfazer.unshift({
      nome: `revogar chave ${nomeChave}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/api-keys/${chaveId}`, { headers: c }),
    })

    const avisoToken = secaoChaves.getByRole('status')
    await expect(avisoToken).toBeVisible()
    const tokenCompleto = (await avisoToken.locator('code').innerText()).trim()
    expect(tokenCompleto).toMatch(/^stillon_pk_[A-Za-z0-9_-]+$/)

    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: 'Equipe e projeto' })).toBeVisible()
    await expect(page.getByText(tokenCompleto)).toHaveCount(0)
    await expect(secaoChaves.getByText(`${tokenCompleto.slice(0, 15)}…`)).toBeVisible()

    // Contexto HTTP isolado sem cookies de sessão para testar Bearer stillon_pk_...
    const apiChave = await playwright.request.newContext({ baseURL })
    try {
      const authChave = { Authorization: `Bearer ${tokenCompleto}` }
      const getTargets = await apiChave.get(`/api/v1/projects/${projeto}/targets`, { headers: authChave })
      expect(getTargets.status(), 'GET /targets com chave read').toBe(200)

      const postTarget = await apiChave.post(`/api/v1/projects/${projeto}/targets`, {
        headers: authChave,
        data: { name: 'Negado read', url: 'https://stillon-e2e.invalid/', method: 'GET', interval_sec: 300, timeout_ms: 5000, expected_status: 200 },
      })
      expect(postTarget.status(), 'POST /targets com chave read deve retornar 403').toBe(403)

      await secaoChaves.getByRole('button', { name: `Revogar ${nomeChave}` }).click()
      const confirmacao = page.getByRole('alertdialog', { name: `Revogar a chave "${nomeChave}"?` })
      const revogacao = page.waitForResponse(
        (r) => r.url().endsWith(`/api/v1/projects/${projeto}/api-keys/${chaveId}`) && r.request().method() === 'DELETE',
      )
      await confirmacao.getByRole('button', { name: 'Revogar chave' }).click()
      expect((await revogacao).status()).toBe(204)
      await expect(confirmacao).toBeHidden()
      await expect(secaoChaves.getByText(nomeChave)).toHaveCount(0)

      const aposRevogar = await apiChave.get(`/api/v1/projects/${projeto}/targets`, { headers: authChave })
      expect(aposRevogar.status(), 'GET /targets após revogar chave deve retornar 401').toBe(401)
    } finally {
      await apiChave.dispose()
    }

    await aba(page, 'Status').click()
    await expect(page.getByRole('heading', { level: 1, name: 'Status page' })).toBeVisible()
    await expect(page.getByText('Badge SVG para README')).toBeVisible()
    const imgBadge = page.locator(`img[src="/badge/${slug}.svg"]`)
    await expect(imgBadge).toBeVisible()
    await expect.poll(() => imgBadge.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true)

    const respBadge = await request.get(`/badge/${slug}.svg`)
    expect(respBadge.status()).toBe(200)
    expect(respBadge.headers()['content-type']).toMatch(/^image\/svg\+xml\b/)
    expect(respBadge.headers()['cross-origin-resource-policy']).toBe('cross-origin')
    const svgTexto = await respBadge.text()
    expect(svgTexto).toContain('<svg')
    expect(svgTexto).toContain('StillOn')

    const respOG = await request.get('/og-stillon.png')
    expect(respOG.status()).toBe(200)
    expect(respOG.headers()['cross-origin-resource-policy']).toBe('cross-origin')

    const respBadge404 = await request.get('/badge/inexistente.svg')
    expect(respBadge404.status()).toBe(404)
    expect(respBadge404.headers()['cross-origin-resource-policy']).toBe('same-origin')

    await controlePositivo(page, 'v2 jornada 4: api keys e badge svg')
  } finally {
    await encerrar()
  }
})

for (const tema of ['claro', 'escuro'] as const) {
  test(`v2 a11y, CSP e mobile 360px sem overflow nas novas seções, tema ${tema}`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ colorScheme: tema === 'escuro' ? 'dark' : 'light' })
    await imitarApi(page)

    await page.route('**/badge/*.svg', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'image/svg+xml; charset=utf-8',
        body: '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="20"><rect width="120" height="20" fill="#246348"/></svg>',
      }),
    )
    await page.route('**/api/v1/projects/proj-clientes/targets/summary*', (route) =>
      route.fulfill({ status: 200, json: { items: [] } }),
    )
    await page.route('**/api/v1/projects/proj-clientes/heartbeats*', (route) =>
      route.fulfill({ status: 200, json: { items: [] } }),
    )
    await page.route('**/api/v1/projects/proj-clientes/channels*', (route) =>
      route.fulfill({ status: 200, json: { items: [canal({ id: 'c-v', status: 'verified', created_at: agora })] } }),
    )
    await page.route('**/api/v1/projects/proj-clientes/status-pages*', (route) =>
      route.fulfill({ status: 200, json: { items: [pagina({ id: 'p-v', published: true, created_at: agora })] } }),
    )
    await page.route('**/api/v1/projects/proj-padrao/maintenances*', (route) =>
      route.fulfill({
        status: 200,
        json: {
          items: [
            manutencao({
              updates: [atualizacaoDeStatus({ maintenance_id: 'mw-1', incident_id: null, status: 'in_progress', body: 'Troca em curso.' })],
            }),
          ],
        },
      }),
    )
    await page.route('**/api/v1/projects/proj-padrao/api-keys*', (route) => {
      if (route.request().method() === 'POST') {
        return route.fulfill({
          status: 201,
          json: {
            id: 'key-nova',
            project_id: 'proj-padrao',
            name: 'Deploy CI',
            prefix: 'stillon_pk_abcd',
            scope: 'read',
            last_used_at: null,
            created_at: agora,
            token: 'stillon_pk_abcd1234567890token',
          },
        })
      }
      return route.fulfill({
        status: 200,
        json: {
          items: [
            {
              id: 'key-1',
              project_id: 'proj-padrao',
              name: 'Terraform',
              prefix: 'stillon_pk_1234',
              scope: 'write',
              last_used_at: agora,
              created_at: agora,
            },
          ],
        },
      })
    })

    const verificarTela = async (contexto: string) => {
      const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
      expect(
        axe.violations.map((v) => `${contexto}: ${v.id} (${v.nodes.map((n) => n.target.join(' ')).join(', ')})`),
      ).toEqual([])
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
        `${contexto}: overflow horizontal a 360px`,
      ).toBe(true)
      await controlePositivo(page, contexto)
    }

    // 1. Onboarding guiado em projeto vazio
    await page.goto('/projects/proj-clientes/')
    await expect(page.getByRole('region', { name: 'Guia inicial do projeto' })).toBeVisible()
    await verificarTela(`v2 onboarding (${tema})`)

    // 2. Faixa de SLA no painel com alvos
    await page.goto(`${P}/`)
    await expect(page.getByRole('region', { name: 'Resumo de SLA do projeto' })).toBeVisible()
    await verificarTela(`v2 faixa SLA (${tema})`)

    // 3. Status page: badge SVG + manutenções + compositor de update
    await page.goto(`${P}/status-pages`)
    await expect(page.getByText('Badge SVG para README')).toBeVisible()
    await expect(page.getByRole('heading', { level: 2, name: 'Janelas de manutenção' })).toBeVisible()
    await page.getByRole('button', { name: 'Publicar atualização' }).first().click()
    await expect(page.getByLabel('Mensagem da atualização')).toBeVisible()
    await verificarTela(`v2 status page + manutenções (${tema})`)

    // 4. Membros: seção Chaves de API + criação com exibição única + diálogo
    await page.goto(`${P}/members`)
    const secaoChaves = page.getByRole('region', { name: 'Chaves de API' })
    await expect(secaoChaves).toBeVisible()
    await secaoChaves.getByRole('button', { name: 'Nova chave' }).click()
    const dialogoChave = page.getByRole('dialog', { name: 'Nova chave de API' })
    await expect(dialogoChave).toBeVisible()
    await verificarTela(`v2 diálogo nova chave (${tema})`)
    await dialogoChave.getByLabel('Nome da chave').fill('Deploy CI')
    await dialogoChave.getByRole('button', { name: 'Criar chave' }).click()
    await expect(secaoChaves.getByRole('status')).toBeVisible()
    await verificarTela(`v2 token único exibido (${tema})`)

    // 5. Canais: opção Webhook (HMAC) + Formulário de alvo (Avançado / tls_warn_days)
    await page.goto(`${P}/channels`)
    await page.getByRole('button', { name: 'Novo canal' }).click()
    const dialogoCanal = page.getByRole('dialog', { name: 'Novo canal' })
    await dialogoCanal.getByRole('radio', { name: 'Webhook (HMAC)' }).check()
    await verificarTela(`v2 canal webhook (${tema})`)

    await page.goto(`${P}/targets/a1/edit`)
    const detalhes = page.locator('details')
    if (!(await detalhes.evaluate((d: HTMLDetailsElement) => d.open))) {
      await detalhes.locator('summary').click()
    }
    await expect(page.getByLabel('Antecedência do aviso TLS')).toBeVisible()
    await verificarTela(`v2 alvo tls_warn_days (${tema})`)
  })
}
