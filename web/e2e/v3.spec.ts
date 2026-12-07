import AxeBuilder from '@axe-core/playwright'
import type { APIRequestContext, APIResponse, Page } from '@playwright/test'
import { alvo, canal, pagina } from '../src/test/fixtures'
import { agora, imitarApi, NO_PROJETO as P } from './api-imitada'
import { cadenciarRecursos } from './cadencia'
import { controlePositivo, expect, test } from './fixtures'
import { ENVIOS_NO_LIMITE, enviarLogin, esperarORetryAfter } from './limite'
import { projetoPadrao } from './projeto-padrao'

// Jornadas críticas da v3 contra a pilha real (binário Go + Postgres em container)
// e auditoria A11y / CSP / mobile 360px nos dois temas para todas as 4 frentes.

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

type Pagina = {
  id: string
  slug: string
  title: string
  published: boolean
  allow_subscriptions?: boolean
  items: { target_id: string; display_name: string; group_name?: string }[]
}

function registrarRestauracaoDaPagina(projeto: string, original: Pagina | undefined) {
  desfazer.unshift({
    nome: 'restaurar a status page',
    fazer: async (a, c) => {
      const atual = ((await (await a.get(`/api/v1/projects/${projeto}/status-pages`, { headers: c })).json()) as { items: Pagina[] }).items[0]
      if (!atual) return a.get('/healthz')
      const corpo = original
        ? {
            title: original.title,
            slug: original.slug,
            published: original.published,
            allow_subscriptions: original.allow_subscriptions ?? false,
            items: original.items,
          }
        : { published: false, allow_subscriptions: false, items: [] }
      return a.patch(`/api/v1/projects/${projeto}/status-pages/${atual.id}`, { headers: c, data: corpo })
    },
  })
}

const aba = (page: Page, nome: string | RegExp) => page.getByRole('navigation', { name: 'Principal' }).getByRole('link', { name: nome })

test('v3 jornada 1 (F2): grupos na status page, /p/{slug}.atom, /summary.json com CORP e zero JS', async ({
  page,
  request,
  credenciais,
}, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const slug = `e2e-v3-${marca}`
    const titulo = `Status V3 ${marca}`
    const alvoA = `V3 Core ${marca}`
    const alvoB = `V3 Bordas ${marca}`

    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    const idA = await criarAlvo(request, cabecalhos, projeto, alvoA)
    const idB = await criarAlvo(request, cabecalhos, projeto, alvoB)

    const listaPaginas = await request.get(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos })
    expect(listaPaginas.status()).toBe(200)
    const original = ((await listaPaginas.json()) as { items: Pagina[] }).items[0]
    registrarRestauracaoDaPagina(projeto, original)

    const corpo = {
      title: titulo,
      slug,
      published: true,
      allow_subscriptions: true,
      items: [
        { target_id: idA, display_name: 'API Core', group_name: 'Core' },
        { target_id: idB, display_name: 'Edge CDN', group_name: 'Bordas' },
      ],
    }
    const salva = original
      ? await request.patch(`/api/v1/projects/${projeto}/status-pages/${original.id}`, { headers: cabecalhos, data: corpo })
      : await request.post(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos, data: corpo })
    expect(salva.status()).toBe(original ? 200 : 201)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await page.goto(`/p/${slug}`)
    expect(await page.locator('script').count(), 'status page pública v3 não pode ter <script>').toBe(0)
    await expect(page.getByRole('heading', { level: 1, name: titulo })).toBeVisible()
    await expect(page.getByRole('heading', { level: 2, name: 'Core' })).toBeVisible()
    await expect(page.getByRole('heading', { level: 2, name: 'Bordas' })).toBeVisible()
    await expect(page.getByText('API Core', { exact: true })).toBeVisible()
    await expect(page.getByText('Edge CDN', { exact: true })).toBeVisible()

    const respAtom = await request.get(`/p/${slug}.atom`)
    expect(respAtom.status()).toBe(200)
    expect(respAtom.headers()['content-type']).toMatch(/^application\/atom\+xml\b/)
    expect(respAtom.headers()['cross-origin-resource-policy']).toBe('cross-origin')
    const xml = await respAtom.text()
    expect(xml).toContain('<feed')
    expect(xml).toContain(titulo)

    const respSummary = await request.get(`/p/${slug}/summary.json`)
    expect(respSummary.status()).toBe(200)
    expect(respSummary.headers()['content-type']).toMatch(/^application\/json\b/)
    expect(respSummary.headers()['cross-origin-resource-policy']).toBe('cross-origin')
    const jsonTxt = await respSummary.text()
    expect(jsonTxt).not.toContain(idA)
    expect(jsonTxt).not.toContain('stillon-e2e.invalid')
    const summary = JSON.parse(jsonTxt) as { title: string; groups: { name: string; items: { name: string }[] }[] }
    expect(summary.title).toBe(titulo)
    expect(summary.groups.map((g) => g.name)).toEqual(['Core', 'Bordas'])

    const respAtom404 = await request.get('/p/inexistente-v3.atom')
    expect(respAtom404.status()).toBe(404)
    expect(respAtom404.headers()['cross-origin-resource-policy']).toBe('same-origin')

    await controlePositivo(page, 'v3 jornada 1: status page v3 grupos + feeds + CORP')
  } finally {
    await encerrar()
  }
})

test('v3 jornada 2 (F3): cadastro e persistência de alvos TCP e DNS no painel', async ({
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
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)

    // Cadastro TCP
    await page.goto(`/projects/${projeto}/targets/new`)
    await expect(page.getByRole('heading', { level: 1, name: 'Novo alvo' })).toBeVisible()
    await page.getByRole('radio', { name: 'TCP' }).check()
    await expect(page.getByLabel('Endereço TCP')).toBeVisible()
    await expect(page.getByLabel('Método')).toHaveCount(0)

    const nomeTCP = `E2E TCP ${marca}`
    await page.getByLabel('Nome', { exact: true }).fill(nomeTCP)
    await page.getByLabel('Endereço TCP').fill('tcp://db.stillon-e2e.invalid:5432')
    const criaTCP = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/targets`) && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Cadastrar' }).click()
    const respTCP = await criaTCP
    expect(respTCP.status()).toBe(201)
    const { id: tcpId } = (await respTCP.json()) as { id: string }
    desfazer.unshift({ nome: `apagar alvo TCP ${nomeTCP}`, fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${tcpId}`, { headers: c }) })

    await expect(page).toHaveURL(new RegExp(`/projects/${projeto}/targets/${tcpId}$`))
    await page.reload()
    await expect(page.getByText(/TCP · tcp:\/\/db\.stillon-e2e\.invalid:5432/)).toBeVisible()

    // Cadastro DNS
    await page.goto(`/projects/${projeto}/targets/new`)
    await page.getByRole('radio', { name: 'DNS' }).check()
    const nomeDNS = `E2E DNS ${marca}`
    await page.getByLabel('Nome', { exact: true }).fill(nomeDNS)
    await page.getByLabel('Domínio DNS').fill('dns://stillon-e2e.invalid')
    await page.getByLabel('Tipo de registro').selectOption('TXT')
    await page.getByLabel('Valor esperado (opcional)').fill('v=spf1 -all')
    const criaDNS = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/targets`) && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Cadastrar' }).click()
    const respDNS = await criaDNS
    expect(respDNS.status()).toBe(201)
    const { id: dnsId } = (await respDNS.json()) as { id: string }
    desfazer.unshift({ nome: `apagar alvo DNS ${nomeDNS}`, fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/targets/${dnsId}`, { headers: c }) })

    await expect(page).toHaveURL(new RegExp(`/projects/${projeto}/targets/${dnsId}$`))
    await expect(page.getByText(/DNS \(TXT\) · dns:\/\/stillon-e2e\.invalid · esperado v=spf1 -all/)).toBeVisible()

    await aba(page, 'Painel').click()
    await expect(page.getByText(nomeTCP)).toBeVisible()
    await expect(page.getByText(nomeDNS)).toBeVisible()
    await controlePositivo(page, 'v3 jornada 2: sondas TCP e DNS')
  } finally {
    await encerrar()
  }
})

test('v3 jornada 3 (F4): API keys ampliadas, trilha Auditoria no painel e /api/docs + /api/openapi.yaml', async ({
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
    const nomeChave = `E2E V3 Write ${marca}`
    const tituloManut = `Manut V3 ${marca}`

    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await page.goto(`/projects/${projeto}/members`)
    await expect(page.getByRole('heading', { level: 1, name: 'Equipe e projeto' })).toBeVisible()

    const secaoChaves = page.getByRole('region', { name: 'Chaves de API' })
    await expect(secaoChaves.getByRole('link', { name: /Documentação OpenAPI/ })).toHaveAttribute('href', '/api/docs')

    await secaoChaves.getByRole('button', { name: 'Nova chave' }).click()
    const dialogo = page.getByRole('dialog', { name: 'Nova chave de API' })
    await dialogo.getByLabel('Nome da chave').fill(nomeChave)
    await dialogo.getByRole('radio', { name: /Leitura e escrita/ }).check()
    const criaChave = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${projeto}/api-keys`) && r.request().method() === 'POST')
    await dialogo.getByRole('button', { name: 'Criar chave' }).click()
    const respChave = await criaChave
    expect(respChave.status()).toBe(201)
    const { id: chaveId } = (await respChave.json()) as { id: string }
    desfazer.unshift({
      nome: `revogar chave ${nomeChave}`,
      fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/api-keys/${chaveId}`, { headers: c }),
    })

    const tokenCompleto = (await secaoChaves.getByRole('status').locator('code').innerText()).trim()
    expect(tokenCompleto).toMatch(/^stillon_pk_/)

    // Escopos ampliados da v3 via Bearer stillon_pk_... sem cookie
    const apiChave = await playwright.request.newContext({ baseURL })
    try {
      const authChave = { Authorization: `Bearer ${tokenCompleto}` }
      expect((await apiChave.get(`/api/v1/projects/${projeto}/sla-summary`, { headers: authChave })).status()).toBe(200)

      const inicio = new Date(Date.now() + 3_600_000).toISOString()
      const fim = new Date(Date.now() + 7_200_000).toISOString()
      const criaMW = await apiChave.post(`/api/v1/projects/${projeto}/maintenances`, {
        headers: authChave,
        data: { title: tituloManut, message: 'Janela via API key.', starts_at: inicio, ends_at: fim, scope: 'all' },
      })
      expect(criaMW.status()).toBe(201)
      const { id: mwId } = (await criaMW.json()) as { id: string }
      desfazer.unshift({
        nome: `remover manutenção ${tituloManut}`,
        fazer: (a, c) => a.delete(`/api/v1/projects/${projeto}/maintenances/${mwId}`, { headers: c }),
      })

      expect(
        (
          await apiChave.post(`/api/v1/projects/${projeto}/maintenances/${mwId}/updates`, {
            headers: authChave,
            data: { status: 'in_progress', body: 'Atualização via API Key.' },
          })
        ).status(),
      ).toBe(201)

      expect((await apiChave.get(`/api/v1/projects/${projeto}/audit-logs`, { headers: authChave })).status()).toBe(401)
    } finally {
      await apiChave.dispose()
    }

    // Recarrega Membros e valida seção Auditoria com API Key vs Sessão + filtros
    await page.reload()
    const secaoAuditoria = page.getByRole('region', { name: 'Auditoria' })
    await expect(secaoAuditoria).toBeVisible()
    const tabela = secaoAuditoria.getByRole('table', { name: 'Registros de auditoria do projeto' })
    await expect(tabela).toBeVisible()
    await expect(tabela.getByText('Manutenção criada').first()).toBeVisible()
    await expect(tabela.getByText('API Key').first()).toBeVisible()
    await expect(tabela.getByText(new RegExp(nomeChave)).first()).toBeVisible()
    await expect(tabela.getByText('Chave de API criada').first()).toBeVisible()
    await expect(tabela.getByText('Sessão').first()).toBeVisible()

    await secaoAuditoria.getByLabel('Entidade').selectOption('maintenance_window')
    await expect(tabela.getByText('Manutenção criada').first()).toBeVisible()
    await secaoAuditoria.getByRole('button', { name: 'Limpar filtros' }).click()
    await expect(tabela.getByText('Chave de API criada').first()).toBeVisible()

    // OpenAPI 3.1 e /api/docs
    const respYAML = await request.get('/api/openapi.yaml')
    expect(respYAML.status()).toBe(200)
    const yamlTxt = await respYAML.text()
    expect(yamlTxt).toContain('openapi: 3.1.0')
    expect(yamlTxt).toContain('/api/v1/projects/{projectID}/audit-logs:')
    expect(yamlTxt).toContain('/api/v1/projects/{projectID}/channels/{id}/deliveries:')

    await page.goto('/api/docs')
    expect(await page.locator('script').count(), '/api/docs não pode conter <script>').toBe(0)
    await expect(page.getByRole('heading', { level: 1, name: /StillOn API · OpenAPI 3\.1\.0/ })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Baixar openapi.yaml' })).toHaveAttribute('href', '/api/openapi.yaml')
    await controlePositivo(page, 'v3 jornada 3: api keys, auditoria e /api/docs')
  } finally {
    await encerrar()
  }
})

for (const tema of ['claro', 'escuro'] as const) {
  test(`v3 a11y, CSP e mobile 360px sem overflow nas telas v3, tema ${tema}`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ colorScheme: tema === 'escuro' ? 'dark' : 'light' })
    await imitarApi(page)

    await page.route('**/api/v1/projects/proj-padrao/channels*', (route) => {
      if (route.request().url().includes('/deliveries')) {
        return route.fulfill({
          status: 200,
          json: {
            items: [
              {
                id: 'del-1',
                incident_id: 'inc-1',
                target_name: 'API Principal',
                event: 'opened',
                status: 'sent',
                attempts: 1,
                last_error: null,
                created_at: agora,
                sent_at: agora,
              },
            ],
          },
        })
      }
      if (route.request().method() === 'PATCH' && route.request().url().endsWith('/routing')) {
        return route.fulfill({
          status: 200,
          json: canal({ id: 'c1', created_at: agora }),
        })
      }
      return route.fulfill({
        status: 200,
        json: {
          items: [canal({ id: 'c1', created_at: agora })],
        },
      })
    })

    await page.route('**/api/v1/projects/proj-padrao/status-pages*', (route) =>
      route.fulfill({
        status: 200,
        json: {
          items: [
            pagina({
              id: 'p1',
              published: true,
              allow_subscriptions: true,
              active_subscriber_count: 12,
              items: [{ target_id: 'a1', display_name: 'API', group_name: 'Core' }],
              created_at: agora,
            }),
          ],
          email_enabled: true,
        },
      }),
    )

    await page.route('**/api/v1/projects/proj-padrao/targets/a1', (route) =>
      route.fulfill({
        status: 200,
        json: alvo({ id: 'a1', kind: 'http', created_at: agora }),
      }),
    )

    await page.route('**/api/v1/projects/proj-padrao/targets/a1/checks*', (route) =>
      route.fulfill({
        status: 200,
        json: {
          resolution: 'raw',
          items: [
            {
              checked_at: agora,
              status: 'up',
              latency_ms: 145,
              status_code: 200,
              error_kind: null,
              dns_ms: 12,
              tcp_ms: 18,
              tls_ms: 42,
              ttfb_ms: 73,
            },
          ],
        },
      }),
    )

    await page.route('**/api/v1/projects/proj-padrao/api-keys*', (route) =>
      route.fulfill({
        status: 200,
        json: {
          items: [
            {
              id: 'key-1',
              project_id: 'proj-padrao',
              name: 'Deploy CI',
              prefix: 'stillon_pk_1234',
              scope: 'write',
              last_used_at: agora,
              created_at: agora,
            },
          ],
        },
      }),
    )

    await page.route('**/api/v1/projects/proj-padrao/audit-logs*', (route) =>
      route.fulfill({
        status: 200,
        json: {
          items: [
            {
              id: 'aud-1',
              action: 'maintenance.created',
              entity: 'maintenance_window',
              entity_id: 'mw-1',
              actor_type: 'api_key',
              actor_email: null,
              api_key_id: 'key-1',
              api_key_name: 'Deploy CI',
              api_key_prefix: 'stillon_pk_1234',
              at: agora,
            },
            {
              id: 'aud-2',
              action: 'target.created',
              entity: 'target',
              entity_id: 'a1',
              actor_type: 'user',
              actor_email: 'dono@exemplo.com',
              api_key_id: null,
              api_key_name: null,
              api_key_prefix: null,
              at: agora,
            },
          ],
        },
      }),
    )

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

    // F1: Canais -> Roteamento + Entregas
    await page.goto(`${P}/channels`)
    await page.getByRole('button', { name: 'Roteamento' }).first().click()
    await expect(page.getByRole('dialog', { name: 'Roteamento de alertas' })).toBeVisible()
    await verificarTela(`v3 roteamento (${tema})`)
    await page.keyboard.press('Escape')

    await page.getByRole('button', { name: 'Entregas' }).first().click()
    await expect(page.getByRole('dialog', { name: 'Histórico de entregas' })).toBeVisible()
    await verificarTela(`v3 entregas (${tema})`)
    await page.keyboard.press('Escape')

    // F2: Status page v3 (grupos + assinantes + feeds)
    await page.goto(`${P}/status-pages`)
    await expect(page.getByRole('checkbox', { name: 'Permitir assinatura por e-mail' })).toBeVisible()
    await expect(page.getByText(/Assinantes ativos:\s*12/)).toBeVisible()
    await verificarTela(`v3 status page (${tema})`)

    // F3: Novo alvo (DNS) + Detalhe com Breakdown de latência
    await page.goto(`${P}/targets/new`)
    await page.getByRole('radio', { name: 'DNS' }).check()
    await expect(page.getByLabel('Tipo de registro')).toBeVisible()
    await verificarTela(`v3 novo alvo DNS (${tema})`)

    await page.goto(`${P}/targets/a1`)
    await expect(page.getByLabel('Breakdown de latência')).toBeVisible()
    await verificarTela(`v3 breakdown latência (${tema})`)

    // F4: Membros -> Chaves de API (/api/docs) + Auditoria
    await page.goto(`${P}/members`)
    await expect(page.getByRole('region', { name: 'Auditoria' })).toBeVisible()
    await expect(page.getByRole('table', { name: 'Registros de auditoria do projeto' })).toBeVisible()
    await verificarTela(`v3 auditoria e chaves (${tema})`)
  })
}
