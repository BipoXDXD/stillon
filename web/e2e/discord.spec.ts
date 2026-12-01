import { createHash } from 'node:crypto'
import type { Page } from '@playwright/test'
import { controlePositivo, expect, test } from './fixtures'
import { lerLogDaPilha } from './pilha'

const OFICIAL = 'https://discord.com/oauth2/authorize*'
const MUTACAO = { 'X-Requested-With': 'stillon' }
const secao = (page: Page) => page.getByRole('region', { name: 'Discord', exact: true })
test.use({ actionTimeout: 15_000 })
type Consentimento = { callback: string; code: string; state: string; challenge: string; verifier: string }
type Retrato = { aceitos: number; recusados: number; adicoes: number; remocoes: number; cargo: boolean;
  trocas: { code: string; verifier: string }[] }

async function controle(dados?: Record<string, unknown>): Promise<Retrato> {
  const url = process.env.E2E_DISCORD_FALSO_URL
  if (!url) throw new Error('E2E: provedor Discord falso ausente')
  const r = await fetch(`${url}/controle`, dados ? {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(dados),
  } : undefined)
  expect(r.status).toBe(200)
  return r.json()
}

async function entrar(page: Page, email: string, senha: string) {
  await page.goto('/login?next=%2Fsettings')
  await page.getByLabel('E-mail', { exact: true }).fill(email)
  await page.getByLabel('Senha', { exact: true }).fill(senha)
  await page.getByRole('button', { name: 'Entrar', exact: true }).click()
  await expect(page).toHaveURL(/\/settings$/)
  await expect(secao(page).getByText('Nenhuma conta Discord vinculada.', { exact: true })).toBeVisible()
}

async function consentimento(page: Page, opcoes: { cancelar?: boolean; pkceErrado?: boolean } = {}) {
  let visto!: Consentimento
  await page.route(OFICIAL, async (rota) => {
    expect(rota.request().isNavigationRequest()).toBe(true)
    const r = await fetch(`${process.env.E2E_DISCORD_FALSO_URL}/consentimento`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ authorization_url: rota.request().url(), ...opcoes }),
    })
    expect(r.status).toBe(200)
    const recebido = await r.json() as Omit<Consentimento, 'verifier'>
    // Só a pilha fictícia: cancelamento e revogação não chegam ao token.
    // O hash liga o cookie real ao challenge, sem alterar o contrato OAuth.
    const ponte = (await page.context().cookies()).find((c) => c.name === 'stillon_discord_oauth')
    if (!ponte) throw new Error('E2E: cookie de ponte fictício ausente')
    expect(ponte.value).toMatch(/^[A-Za-z0-9_-]{43}$/)
    expect(createHash('sha256').update(ponte.value).digest('base64url')).toBe(recebido.challenge)
    visto = { ...recebido, verifier: ponte.value }
    // A página oficial continua na origem oficial. Só seu consentimento é
    // substituído: callback, cookies, token, API e worker são os reais.
    await rota.fulfill({ contentType: 'text/html', body:
      `<!doctype html><html lang="pt-BR"><title>Discord fictício</title><a href="${visto.callback.replaceAll('&', '&amp;')}">Continuar no StillOn</a></html>`,
    })
  })
  return () => visto
}

async function voltar(page: Page) {
  await page.getByRole('link', { name: 'Continuar no StillOn' }).click()
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByRole('heading', { name: 'Configurações', exact: true })).toBeVisible()
}

async function semVazamento(page: Page, vistos: Consentimento[], logs: string[], pedidos: string[], trocaEsperada = true) {
  const storage = await page.evaluate(async () => ({
    local: { ...localStorage }, session: { ...sessionStorage }, historico: history.state,
    caches: await Promise.all((await caches.keys()).map(async (nome) => {
      const cache = await caches.open(nome)
      return Promise.all((await cache.keys()).map(async (req) => [req.url, await (await cache.match(req))?.text()]))
    })),
  }))
  const { origins } = await page.context().storageState({ indexedDB: true })
  const material = JSON.stringify({ storage, origins, logs, servidor: lerLogDaPilha(), final: page.url() })
  const { trocas } = await controle()
  for (const { code, state, verifier } of vistos) {
    // Nos fluxos que trocam token, o valor também precisa ter sido observado
    // no POST real ao falso; a tentativa manual com verifier errado não conta.
    expect(trocas.filter((t) => t.code === code && t.verifier === verifier)).toHaveLength(trocaEsperada ? 1 : 0)
    expect(material, 'code fora do callback').not.toContain(code)
    expect(material, 'state fora do callback').not.toContain(state)
    expect(material, 'verifier fora do callback').not.toContain(verifier)
  }
  for (const pedido of pedidos) {
    const next = new URL(pedido).searchParams.get('next') ?? ''
    for (const { code, state, verifier } of vistos) {
      expect(next, 'next não transporta code').not.toContain(code)
      expect(next, 'next não transporta state').not.toContain(state)
      expect(pedido, 'URL não transporta verifier').not.toContain(verifier)
      expect(next, 'next não transporta verifier').not.toContain(verifier)
    }
  }
  expect(await page.context().cookies()).not.toContainEqual(expect.objectContaining({ name: 'stillon_discord_oauth' }))
  await controlePositivo(page, 'volta do OAuth Discord')
}

// authorize e check compartilham burst 3 / 10 s. Recarregar explicitamente
// antes de cada jornada evita depender do tempo de compilação ou do worker.
test.beforeEach(async () => {
  await new Promise((ok) => setTimeout(ok, 11_000))
  await controle({ reiniciar: true })
})

test('ida e volta real: PKCE, clique único, F5, cargo e remoção pelo worker', async ({ page, credenciais }) => {
  test.setTimeout(100_000)
  const logs: string[] = [], pedidos: string[] = []
  page.on('console', (m) => logs.push(m.text()))
  page.on('pageerror', (e) => logs.push(e.message))
  page.on('request', (r) => pedidos.push(r.url()))
  await entrar(page, credenciais.email, credenciais.senha)
  const visto = await consentimento(page)
  // Prende só o transporte; a resposta vem do backend real depois da trava.
  let autorizar = 0
  let soltar!: () => void
  const espera = new Promise<void>((ok) => { soltar = ok })
  await page.route('**/api/v1/me/discord/authorize', async (rota) => {
    autorizar++
    await espera
    await rota.continue()
  })
  const botao = secao(page).getByRole('button', { name: 'Vincular Discord', exact: true })
  try {
    await botao.evaluate((b) => { (b as HTMLButtonElement).click(); (b as HTMLButtonElement).click() })
    await expect.poll(() => autorizar).toBe(1)
    await expect(botao).toHaveAttribute('aria-disabled', 'true')
    // Barreira de rede: ambos os eventos já dispararam, com a resposta presa.
    await page.evaluate(() => new Promise((ok) => requestAnimationFrame(() => requestAnimationFrame(ok))))
    expect(autorizar).toBe(1)
  } finally { soltar() }
  await expect(page.getByRole('link', { name: 'Continuar no StillOn' })).toBeVisible()
  expect(visto().challenge).toMatch(/^[A-Za-z0-9_-]{43}$/)
  // O mesmo code real é recusado com verifier errado; a recusa não o consome.
  const errado = await fetch(`${process.env.E2E_DISCORD_FALSO_URL}/api/v10/oauth2/token`, {
    method: 'POST', headers: { Authorization: `Basic ${Buffer.from('100000000000000001:segredo-ficticio-e2e').toString('base64')}` },
    body: new URLSearchParams({ grant_type: 'authorization_code', code: visto().code,
      redirect_uri: new URL(visto().callback).origin + '/api/v1/oauth/discord/callback', code_verifier: 'A'.repeat(43) }),
  })
  expect(errado.status).toBe(400)
  expect(createHash('sha256').update('A'.repeat(43)).digest('base64url')).not.toBe(visto().challenge)
  await voltar(page)
  await expect(secao(page).getByText('Aguardando a confirmação do cargo.', { exact: true })).toBeVisible()
  await page.reload()
  await expect(page).toHaveURL(/\/settings$/)
  await expect(secao(page).getByText('Aguardando a confirmação do cargo.', { exact: true })).toBeVisible()
  const verificacao = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/me/discord/check'
    && r.request().method() === 'POST', { timeout: 15_000 })
  await secao(page).getByRole('button', { name: 'Verificar participação', exact: true }).click()
  expect((await verificacao).status()).toBe(202)
  await controle({ permitirCargo: true })
  await expect(secao(page).getByText('Cargo confirmado', { exact: true })).toBeVisible({ timeout: 30_000 })
  expect(await controle()).toMatchObject({ aceitos: 1, recusados: 1, cargo: true })
  await secao(page).getByRole('button', { name: 'Desvincular Discord', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Desvincular', exact: true }).click()
  await expect(secao(page).getByText('Remoção do cargo pendente.', { exact: true })).toBeVisible()
  await expect(secao(page).getByText('Nenhuma conta Discord vinculada.', { exact: true })).toBeVisible({ timeout: 30_000 })
  expect(await controle()).toMatchObject({ cargo: false, remocoes: 1 })
  await semVazamento(page, [visto()], logs, pedidos)
})

for (const caso of [
  { nome: 'cancelamento', opcoes: { cancelar: true }, mensagem: 'A autorização foi cancelada. Vincule novamente quando quiser.', aceitos: 0, recusados: 0 },
  { nome: 'PKCE divergente recusado pelo provedor', opcoes: { pkceErrado: true }, mensagem: 'Não foi possível autorizar a conta. Inicie a vinculação novamente.', aceitos: 0, recusados: 1 },
]) {
  test(caso.nome, async ({ page, credenciais }) => {
    const logs: string[] = [], pedidos: string[] = []
    page.on('console', (m) => logs.push(m.text()))
    page.on('pageerror', (e) => logs.push(e.message))
    page.on('request', (r) => pedidos.push(r.url()))
    await entrar(page, credenciais.email, credenciais.senha)
    const visto = await consentimento(page, caso.opcoes)
    await secao(page).getByRole('button', { name: 'Vincular Discord', exact: true }).click()
    await voltar(page)
    await expect(secao(page).getByText(caso.mensagem, { exact: true })).toBeVisible()
    expect(await controle()).toMatchObject({ aceitos: caso.aceitos, recusados: caso.recusados, cargo: false })
    await semVazamento(page, [visto()], logs, pedidos, caso.aceitos + caso.recusados > 0)
  })
}

test('sessão revogada durante o consentimento volta ao login sem code nem state em next', async ({ page, context, credenciais }) => {
  const logs: string[] = [], pedidos: string[] = []
  page.on('console', (m) => logs.push(m.text()))
  page.on('pageerror', (e) => logs.push(e.message))
  page.on('request', (r) => pedidos.push(r.url()))
  await entrar(page, credenciais.email, credenciais.senha)
  const visto = await consentimento(page)
  await secao(page).getByRole('button', { name: 'Vincular Discord', exact: true }).click()
  await expect(page.getByRole('link', { name: 'Continuar no StillOn' })).toBeVisible()
  // O contexto compartilha o cookie de refresh da sessão real do navegador.
  expect((await context.request.post('/api/v1/auth/logout', { headers: MUTACAO })).status()).toBe(204)
  await page.getByRole('link', { name: 'Continuar no StillOn' }).click()
  await expect(page).toHaveURL(/\/login\?next=%2Fsettings$/)
  expect(await controle()).toMatchObject({ aceitos: 0, cargo: false })
  await semVazamento(page, [visto()], logs, pedidos, false)
})

test('logout elimina o cache Discord antes de entrar novamente sem recarregar', async ({ page, credenciais }) => {
  test.setTimeout(90_000)
  const logs: string[] = [], pedidos: string[] = []
  page.on('console', (m) => logs.push(m.text()))
  page.on('pageerror', (e) => logs.push(e.message))
  page.on('request', (r) => pedidos.push(r.url()))
  await entrar(page, credenciais.email, credenciais.senha)
  const visto = await consentimento(page)
  await secao(page).getByRole('button', { name: 'Vincular Discord', exact: true }).click()
  await voltar(page)
  await expect(secao(page).getByText('Pessoa fictícia E2E', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Sair', exact: true }).click()
  await expect(page).toHaveURL(/\/login/)
  // Remove no servidor por outra sessão; o primeiro contexto permanece vivo.
  const r = await page.request.post('/api/v1/auth/login', { headers: MUTACAO, data: { email: credenciais.email, password: credenciais.senha } })
  expect(r.status()).toBe(200)
  const { access_token } = await r.json() as { access_token: string }
  const headers = { ...MUTACAO, Authorization: `Bearer ${access_token}` }
  expect((await page.request.delete('/api/v1/me/discord', { headers })).status()).toBe(202)
  await expect.poll(async () => (await (await page.request.get('/api/v1/me/discord', { headers })).json()).state,
    { timeout: 30_000, intervals: [4000] }).toBe('unlinked')
  await page.request.post('/api/v1/auth/logout', { headers: MUTACAO })
  // O limite geral é 60/min, burst 20, e cobre também a limpeza acima.
  // Enche o balde antes dos GETs do painel na nova sessão.
  await new Promise((ok) => setTimeout(ok, 21_000))
  // Retém o GET real: uma consulta antiga no cache apareceria antes dele.
  let soltar!: () => void
  let chegou = false
  const espera = new Promise<void>((ok) => { soltar = ok })
  await page.route('**/api/v1/me/discord', async (rota) => { chegou = true; await espera; await rota.continue() })
  try {
    await page.getByLabel('E-mail', { exact: true }).fill(credenciais.email)
    await page.getByLabel('Senha', { exact: true }).fill(credenciais.senha)
    await page.getByRole('button', { name: 'Entrar', exact: true }).click()
    await expect(page).toHaveURL(/\/settings$/)
    await expect.poll(() => chegou).toBe(true)
    await expect(secao(page).getByText('Pessoa fictícia E2E', { exact: true })).toHaveCount(0)
  } finally { soltar() }
  await expect(secao(page).getByText('Nenhuma conta Discord vinculada.', { exact: true })).toBeVisible()
  await semVazamento(page, [visto()], logs, pedidos)
})
