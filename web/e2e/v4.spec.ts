import AxeBuilder from '@axe-core/playwright'
import type { APIRequestContext, APIResponse, Page } from '@playwright/test'
import { alvo, canal } from '../src/test/fixtures'
import { agora, imitarApi, NO_PROJETO as P } from './api-imitada'
import { cadenciarRecursos } from './cadencia'
import { controlePositivo, expect, test } from './fixtures'
import { ENVIOS_NO_LIMITE, enviarLogin, esperarORetryAfter } from './limite'
import { projetoPadrao } from './projeto-padrao'

// Jornadas críticas da v4 contra a pilha real (binário Go + Postgres em container)
// e auditoria A11y / CSP / mobile 360px e 390x844 nos dois temas (claro e escuro).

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

const aba = (page: Page, nome: string | RegExp) => page.getByRole('navigation', { name: 'Principal' }).getByRole('link', { name: nome })

test('v4 jornada 1 (F2): canal Slack recusa URL interna ou de host inválido em role="alert" sem criar canal', async ({
  page,
  request,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    const contarCanais = async (hdrs: Record<string, string>) => {
      const r = await request.get(`/api/v1/projects/${projeto}/channels`, { headers: hdrs })
      expect(r.status()).toBe(200)
      return ((await r.json()) as { items: unknown[] }).items.length
    }
    const canaisAntes = await contarCanais(cabecalhos)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await aba(page, 'Canais').click()
    await expect(page.getByRole('heading', { level: 1, name: 'Canais de notificação' })).toBeVisible({ timeout: 20_000 })

    await page.getByRole('button', { name: 'Novo canal' }).click()
    const dialogo = page.getByRole('dialog', { name: 'Novo canal' })
    await dialogo.getByRole('radio', { name: 'Slack' }).check()

    const campoUrl = dialogo.getByLabel('URL do webhook')
    await expect(campoUrl).toBeVisible()

    for (const urlInvalida of [
      'http://127.0.0.1/services/T1/B1/abcdefghijklmnop',
      'https://evil.test/services/T1/B1/abcdefghijklmnop',
    ]) {
      await campoUrl.fill(urlInvalida)
      await dialogo.getByRole('button', { name: 'Cadastrar canal' }).click()
      const alerta = dialogo.getByRole('alert')
      await expect(alerta, `esperava alerta para ${urlInvalida}`).toBeVisible()
      await expect(alerta).toContainText(/Slack|hooks\.slack\.com|URL/i)
    }

    await page.keyboard.press('Escape')
    await expect(dialogo).toHaveCount(0)

    const atualizado = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    expect(await contarCanais(atualizado)).toBe(canaisAntes)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await controlePositivo(page, 'v4 jornada 1: slack recusa urls inválidas sem criar canal')
  } finally {
    await encerrar()
  }
})

test('v4 jornada 2 (F3): duplicar alvo preserva tags e persiste após reload + API Key read (403) vs write (201)', async ({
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
    const nomeOriginal = `E2E V4 Alvo ${marca}`
    const nomeCopia = `${nomeOriginal} (cópia)`
    const tags = ['v4-clone', 'producao']

    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)

    const rAlvo = await request.post(`/api/v1/projects/${projeto}/targets`, {
      headers: cabecalhos,
      data: {
        name: nomeOriginal,
        url: 'https://stillon-e2e.invalid/',
        method: 'GET',
        interval_sec: 300,
        timeout_ms: 5000,
        expected_status: 200,
        tags,
      },
    })
    expect(rAlvo.status(), 'criar alvo original').toBe(201)
    const { id: alvoId } = (await rAlvo.json()) as { id: string }
    desfazer.unshift({
      nome: `apagar alvo original ${nomeOriginal}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${alvoId}`, { headers: c }),
    })

    const criarChave = async (scope: 'read' | 'write') => {
      const rKey = await request.post(`/api/v1/projects/${projeto}/api-keys`, {
        headers: cabecalhos,
        data: { name: `E2E V4 ${scope} ${marca}`, scope },
      })
      expect(rKey.status(), `criar api key ${scope}`).toBe(201)
      const body = (await rKey.json()) as { id: string; token: string }
      desfazer.unshift({
        nome: `revogar api key ${scope} ${marca}`,
        fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/api-keys/${body.id}`, { headers: c }),
      })
      return body.token
    }

    const tokenRead = await criarChave('read')
    const tokenWrite = await criarChave('write')
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await page.goto(`/projects/${projeto}/targets/${alvoId}`)
    await expect(page.getByRole('heading', { level: 1, name: nomeOriginal })).toBeVisible({ timeout: 20_000 })

    const botaoDuplicar = page.getByRole('button', { name: 'Duplicar' })
    await expect(botaoDuplicar).toBeVisible()

    const respostaClone = page.waitForResponse(
      (r) => r.url().endsWith(`/api/v1/projects/${projeto}/targets/${alvoId}/clone`) && r.request().method() === 'POST',
    )
    await botaoDuplicar.click()
    const cloneHTTP = await respostaClone
    expect(cloneHTTP.status(), 'clonar alvo pelo botão Duplicar').toBe(201)
    const { id: copiaId } = (await cloneHTTP.json()) as { id: string }
    desfazer.unshift({
      nome: `apagar cópia via UI ${copiaId}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${copiaId}`, { headers: c }),
    })

    await expect(page).toHaveURL(new RegExp(`/projects/${projeto}/targets/${copiaId}$`), { timeout: 20_000 })
    await expect(page.getByRole('heading', { level: 1, name: nomeCopia })).toBeVisible({ timeout: 20_000 })
    for (const tag of tags) {
      await expect(page.getByText(tag, { exact: true })).toBeVisible()
    }

    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: nomeCopia })).toBeVisible({ timeout: 20_000 })
    for (const tag of tags) {
      await expect(page.getByText(tag, { exact: true })).toBeVisible()
    }

    // Validação via API Key sem cookies de sessão: read -> 403, write -> 201
    const apiChave = await playwright.request.newContext({ baseURL })
    try {
      const rRead = await apiChave.post(`/api/v1/projects/${projeto}/targets/${alvoId}/clone`, {
        headers: { Authorization: `Bearer ${tokenRead}` },
      })
      expect(rRead.status(), 'API Key read não pode clonar alvo').toBe(403)

      const rWrite = await apiChave.post(`/api/v1/projects/${projeto}/targets/${alvoId}/clone`, {
        headers: { Authorization: `Bearer ${tokenWrite}` },
      })
      expect(rWrite.status(), 'API Key write deve clonar alvo').toBe(201)
      const copiaApi = (await rWrite.json()) as { id: string; name: string; tags: string[] }
      desfazer.unshift({
        nome: `apagar cópia via API key ${copiaApi.id}`,
        fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${copiaApi.id}`, { headers: c }),
      })
      expect(copiaApi.name).toBe(nomeCopia)
      expect([...copiaApi.tags].sort()).toEqual([...tags].sort())
    } finally {
      await apiChave.dispose()
    }

    await controlePositivo(page, 'v4 jornada 2: clonar alvo na UI e via API Key')
  } finally {
    await encerrar()
  }
})

const LARGURAS_MOBILE = [
  { nome: '360px', width: 360, height: 800 },
  { nome: '390x844', width: 390, height: 844 },
] as const

for (const tema of ['claro', 'escuro'] as const) {
  for (const vp of LARGURAS_MOBILE) {
    test(`v4 a11y, CSP e mobile ${vp.nome} sem overflow (Canais Slack, Detalhe 3x2 + Duplicar, /api/docs), tema ${tema}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: vp.width, height: vp.height })
      await page.emulateMedia({ colorScheme: tema === 'escuro' ? 'dark' : 'light' })
      await imitarApi(page)

      await page.route('**/api/v1/projects/proj-padrao/channels*', (route) =>
        route.fulfill({
          status: 200,
          json: {
            items: [
              canal({ id: 'c1', created_at: agora }),
              canal({ id: 'c-slack', kind: 'slack', hint: 'slack …B123', status: 'verified', created_at: agora }),
            ],
          },
        }),
      )

      await page.route('**/api/v1/projects/proj-padrao/targets/a1', (route) =>
        route.fulfill({
          status: 200,
          json: alvo({ id: 'a1', kind: 'http', tags: ['prod', 'critico'], created_at: agora }),
        }),
      )

      const verificarTela = async (contexto: string) => {
        const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze()
        expect(
          axe.violations.map((v) => `${contexto}: ${v.id} (${v.nodes.map((n) => n.target.join(' ')).join(', ')})`),
        ).toEqual([])
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
          `${contexto}: overflow horizontal em ${vp.nome}`,
        ).toBe(true)
        await controlePositivo(page, contexto)
      }

      // 1. Canais com diálogo Novo canal -> Slack aberto
      await page.goto(`${P}/channels`)
      await expect(page.getByText('slack …B123')).toBeVisible()
      await page.getByRole('button', { name: 'Novo canal' }).click()
      const dialogoCanal = page.getByRole('dialog', { name: 'Novo canal' })
      await dialogoCanal.getByRole('radio', { name: 'Slack' }).check()
      await expect(dialogoCanal.getByLabel('URL do webhook')).toBeVisible()
      await verificarTela(`v4 canais slack (${vp.nome}, ${tema})`)
      await page.keyboard.press('Escape')

      // 2. Detalhe do alvo: botão Duplicar + seletor de janela 3x2 sem órfão
      await page.goto(`${P}/targets/a1`)
      await expect(page.getByRole('button', { name: 'Duplicar' })).toBeVisible()
      const seletor = page.getByRole('radiogroup', { name: 'Janela do gráfico' })
      await expect(seletor).toBeVisible()
      const linhasDoSeletor = await seletor.locator('[role="radio"]').evaluateAll((botoes) => {
        const tops = new Set(botoes.map((b) => Math.round(b.getBoundingClientRect().top)))
        return tops.size
      })
      expect(linhasDoSeletor, `seletor de janela deve formar 2 linhas (3x2) em ${vp.nome}`).toBe(2)
      await verificarTela(`v4 detalhe alvo 3x2 + duplicar (${vp.nome}, ${tema})`)

      // 3. /api/docs estático (zero JS, WCAG 2.2 AA, zero overflow)
      await page.goto('/api/docs')
      expect(await page.locator('script').count(), '/api/docs não pode conter <script>').toBe(0)
      await expect(page.getByRole('heading', { level: 1, name: /StillOn API · OpenAPI 3\.1\.0/ })).toBeVisible()
      await verificarTela(`v4 api docs (${vp.nome}, ${tema})`)
    })
  }
}
