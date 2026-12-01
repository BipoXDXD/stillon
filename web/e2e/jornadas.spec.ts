import type { APIRequestContext, APIResponse, Page } from '@playwright/test'
import { imitarCicloDaConta, VERSAO_DOS_TERMOS } from './api-imitada'
import { cadenciarRecursos } from './cadencia'
import { controlePositivo, expect, test } from './fixtures'
import { ENVIOS_NO_LIMITE, enviarLogin, enviarNoLimite, esperarORetryAfter } from './limite'
import { podeRedefinirSenha, redefinirSenha } from './pilha'

// As jornadas críticas que o fluxo.spec.ts não percorre, contra a pilha real:
// publicar a status page pelo painel, editar um alvo e reconhecer o incidente
// dele na aba Incidentes, configurar um canal de aviso (o que a pilha local
// consegue provar: as recusas, sem nada sair para fora) e trocar a senha.
// Os dados de cada teste nascem nele, com nome próprio, e a limpeza é uma
// pilha de desfazer que roda no afterEach, verde ou vermelho.

test.use({ actionTimeout: 15_000 })

const MUTACAO = { 'X-Requested-With': 'stillon' }
// A mesma pausa do fluxo.spec.ts: os baldes do login (5 de burst por IP) e o
// por usuário, que as specs anteriores gastaram, enchem de novo.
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

// Contexto novo: o do teste pode ter ficado ocioso além do IdleTimeout do
// servidor (pagina-publica.spec.ts). O último a entrar sai primeiro, e uma
// etapa que falha não impede as seguintes.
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

async function projetoPadrao(api: APIRequestContext, cabecalhos: Record<string, string>): Promise<string> {
  const r = await api.get('/api/v1/projects', { headers: cabecalhos })
  expect(r.status(), 'listar os projetos').toBe(200)
  const { items } = (await r.json()) as { items: { id: string; is_default: boolean; role: string }[] }
  const projeto = items.find((p) => p.is_default && p.role === 'owner')
  if (!projeto) throw new Error('o usuário da jornada está sem Projeto padrão como owner')
  return projeto.id
}

// O alvo .invalid (RFC 2606) passa pelo cadastro e nunca resolve: fica "fora
// do ar" sem rede externa, como no fluxo.spec.ts.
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

const aba = (page: Page, nome: string | RegExp) => page.getByRole('navigation', { name: 'Principal' }).getByRole('link', { name: nome })

// Jornada de telas com API e Turnstile imitados, como cadastro.spec.ts.
// Os pedidos saem do navegador; a reutilização real do e-mail no banco é
// comprovada por TestExcluirContaApagaProjetosSoDela, na suíte Go.
test('conta: cadastro, exclusão e novo cadastro com o mesmo e-mail (API imitada)', async ({ page, baseURL }) => {
  const estado = await imitarCicloDaConta(page)
  const email = 'conta-descartavel@stillon.example'
  const senha = 'senha sintetica comprida de cadastro'
  const novaSenha = 'outra senha sintetica comprida de cadastro'
  const cadastrar = async (password: string) => {
    await page.goto('/signup')
    await page.getByLabel('E-mail').fill(email)
    await page.getByLabel('Senha', { exact: true }).fill(password)
    await page.getByRole('checkbox', { name: /^Li e aceito os Termos de Uso/ }).check()
    await expect(page.locator('[data-turnstile-imitado]')).toBeAttached()
    const resposta = page.waitForResponse((r) => r.url().endsWith('/api/v1/auth/signup') && r.request().method() === 'POST')
    await page.getByRole('button', { name: 'Criar conta' }).click()
    const recebido = await resposta
    expect(recebido.status()).toBe(202)
    expect(recebido.request().postDataJSON()).toEqual({ email, password, turnstile_token: 'XXXX.DUMMY.TOKEN.XXXX', accepted_terms_version: VERSAO_DOS_TERMOS })
    await expect(page.getByRole('heading', { level: 1, name: 'Confira seu e-mail' })).toBeVisible()
  }
  await cadastrar(senha)
  await entrarPeloPainel(page, email, senha)
  await expect(page).toHaveURL(/\/projects\/proj-cadastro-1\/$/)
  const discord = page.waitForResponse((r) => r.url().endsWith('/api/v1/me/discord') && r.request().method() === 'GET')
  await page.goto('/settings')
  const estadoDiscord = await discord
  expect(estadoDiscord.status()).toBe(200)
  expect(await estadoDiscord.json()).toMatchObject({ enabled: false, state: 'unavailable', invite_url: '' })
  await expect(page.getByRole('region', { name: 'Discord', exact: true }).getByText('Integração indisponível.', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Excluir conta', exact: true }).click()
  const dialogo = page.getByRole('dialog', { name: 'Excluir sua conta?' })
  await expect(dialogo.getByText('Projeto padrão', { exact: true })).toBeVisible()
  await dialogo.getByLabel('Senha da conta').fill(senha)
  const exclusao = page.waitForResponse((r) => r.url().endsWith('/api/v1/me') && r.request().method() === 'DELETE')
  await dialogo.getByRole('button', { name: 'Excluir minha conta' }).click()
  const excluida = await exclusao
  expect(excluida.status()).toBe(204)
  expect(excluida.request().postDataJSON()).toEqual({ password: senha })
  await expect(page).toHaveURL((url) => {
    const parametros = [...url.searchParams]
    return url.origin === new URL(baseURL!).origin && url.pathname === '/login' && url.hash === '' &&
      (parametros.length === 0 || (parametros.length === 1 && parametros[0]?.[0] === 'next' && parametros[0]?.[1] === '/settings'))
  })
  await expect(page.getByText('Sua conta foi excluída.', { exact: true })).toBeVisible()
  await expect(page.getByLabel('E-mail')).toHaveValue('')
  await expect(page.getByLabel('Senha', { exact: true })).toHaveValue('')
  await page.goto('/settings')
  await expect(page).toHaveURL((url) => {
    const parametros = [...url.searchParams]
    return url.origin === new URL(baseURL!).origin && url.pathname === '/login' && url.hash === '' &&
      parametros.length === 1 && parametros[0]?.[0] === 'next' && parametros[0]?.[1] === '/settings'
  })
  await cadastrar(novaSenha)
  await entrarPeloPainel(page, email, novaSenha)
  await expect(page).toHaveURL(/\/projects\/proj-cadastro-2\/$/)
  expect(estado.contasCriadas).toEqual(['cadastro-1', 'cadastro-2'])
  expect(estado.contasExcluidas).toEqual(['cadastro-1'])
  expect(await page.evaluate(() => localStorage.getItem('stillon.projeto-atual'))).toBe('proj-cadastro-2')
  await controlePositivo(page, 'cadastro, exclusão e novo cadastro da conta')
})

test('projeto: confirma o nome, exclui pela API real e volta a um projeto válido', async ({ page, request, credenciais }, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const nome = `Operação São Luís ${Date.now()}`
    const criado = await request.post('/api/v1/projects', { headers: cabecalhos, data: { name: nome } })
    expect(criado.status(), 'criar o projeto descartável').toBe(201)
    const { id } = await criado.json() as { id: string }
    desfazer.unshift({ nome: `excluir o projeto ${nome}`, fazer: (a, c) => a.delete(`/api/v1/projects/${id}`, { headers: c, data: { name: nome } }) })
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })
    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await page.goto(`/projects/${id}/members`)
    await page.getByRole('button', { name: 'Excluir projeto', exact: true }).click()
    const dialogo = page.getByRole('dialog', { name: 'Excluir projeto?' })
    const campo = dialogo.getByLabel('Nome do projeto')
    await expect(campo).toBeFocused()
    await campo.fill(nome.toLowerCase())
    await expect(dialogo.getByRole('button', { name: 'Excluir projeto', exact: true })).toHaveAttribute('aria-disabled', 'true')
    await campo.press('Enter')
    await expect(campo).toHaveAttribute('aria-invalid', 'true')
    await campo.fill(`  ${nome}  `)
    const resposta = page.waitForResponse((r) => r.url().endsWith(`/api/v1/projects/${id}`) && r.request().method() === 'DELETE')
    await dialogo.getByRole('button', { name: 'Excluir projeto', exact: true }).click()
    const excluido = await resposta
    expect(excluido.status()).toBe(204)
    expect(excluido.request().postDataJSON()).toEqual({ name: nome })
    await expect(page.getByRole('heading', { name: 'Painel', level: 1 })).toBeVisible()
    await expect(page).not.toHaveURL(new RegExp(`/projects/${id}(?:/|$)`))
    expect(await page.evaluate(() => localStorage.getItem('stillon.projeto-atual'))).not.toBe(id)
    const atualizados = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projetos = await request.get('/api/v1/projects', { headers: atualizados })
    expect(projetos.status()).toBe(200)
    expect((await projetos.json() as { items: { id: string }[] }).items.some((p) => p.id === id)).toBe(false)
    const membros = await request.get(`/api/v1/projects/${id}/members`, { headers: atualizados })
    expect(membros.status()).toBe(404)
    await controlePositivo(page, 'exclusão real de projeto')
  } finally {
    await encerrar()
  }
})

type Pagina = { id: string; slug: string; title: string; published: boolean; items: { target_id: string; display_name: string }[] }

test('status page pelo painel: publicar com um alvo, abrir a página pública e despublicar', async ({ page, request, credenciais }, info) => {
  test.setTimeout(120_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const nomeDoAlvo = `E2E status ${marca}`
    const exibicao = `Serviço exibido ${marca}`
    const titulo = `Status E2E ${marca}`
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    await criarAlvo(request, cabecalhos, projeto, nomeDoAlvo)

    // Há uma status page por projeto: a que existir volta a ser o que era; a
    // criada aqui sai do ar, vazia (a API não apaga status page).
    const lista = await request.get(`/api/v1/projects/${projeto}/status-pages`, { headers: cabecalhos })
    expect(lista.status(), 'listar as status pages').toBe(200)
    const original = ((await lista.json()) as { items: Pagina[] }).items[0]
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
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await aba(page, 'Status').click()
    await expect(page.getByRole('heading', { level: 1, name: 'Status page' })).toBeVisible()
    // Sem status page, o slug é o sugerido pelo título ao sair do campo.
    await page.getByLabel('Título').fill(titulo)
    await page.getByLabel('Título').blur()
    if (!original) await expect(page.getByLabel('Endereço (slug)')).toHaveValue(`status-e2e-${marca}`)
    const slug = await page.getByLabel('Endereço (slug)').inputValue()
    await page.getByLabel(/^Publicada/).check()
    await page.getByLabel('Acrescentar alvo').selectOption({ label: nomeDoAlvo })
    await page.getByRole('button', { name: 'Acrescentar', exact: true }).click()
    await page.getByLabel(`Nome de exibição de ${nomeDoAlvo}`).fill(exibicao)
    await page.getByRole('button', { name: /^(Salvar|Criar status page)$/ }).click()
    await expect(page.getByText(/^Status page salva\./)).toBeVisible()
    // O link público aparece com o slug salvo, e só publicado ganha o Abrir.
    await expect(page.getByText(new RegExp(`/p/${slug}$`))).toBeVisible()
    await expect(page.getByRole('link', { name: 'Abrir' })).toHaveAttribute('href', new RegExp(`/p/${slug}$`))

    // A página pública, sem sessão nenhuma envolvida: o título e o nome de
    // exibição escolhidos no painel, nunca o nome interno do alvo.
    await page.goto(`/p/${slug}`)
    await expect(page.getByRole('heading', { level: 1, name: titulo })).toBeVisible()
    await expect(page.getByText(exibicao, { exact: true })).toBeVisible()
    await expect(page.getByText(nomeDoAlvo)).toHaveCount(0)
    await controlePositivo(page, 'a página pública publicada pelo painel')

    // Despublicar: o painel avisa, e a página some. O request não tem o cache
    // do navegador (max-age=30), então o 404 é o do servidor agora.
    await page.goto('/status-pages')
    await expect(page.getByLabel(/^Publicada/)).toBeChecked()
    await page.getByLabel(/^Publicada/).uncheck()
    await page.getByRole('button', { name: 'Salvar', exact: true }).click()
    await expect(page.getByText('A página só fica acessível depois de publicada.')).toBeVisible()
    expect((await request.get(`/p/${slug}`)).status(), 'a página despublicada').toBe(404)
    await controlePositivo(page, 'a status page despublicada')
  } finally {
    await encerrar()
  }
})

// O detector abre o incidente na 3ª falha seguida (incident.Default); com o
// intervalo de 30 s, são uns 60 s depois da edição, mais o poll da aba.
const ESPERA_DO_INCIDENTE_MS = 150_000

test('alvo: editar pelo painel, ver o incidente aberto na aba Incidentes e reconhecê-lo', async ({ page, request, credenciais }, info) => {
  test.setTimeout(240_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const marca = Date.now()
    const nome = `E2E incidente ${marca}`
    const nomeNovo = `${nome} editado`
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const padrao = await projetoPadrao(request, cabecalhos)
    const id = await criarAlvo(request, cabecalhos, padrao, nome)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })

    // 1. Editar: o formulário abre com o que está gravado; o F5 prova que o
    //    detalhe vem do servidor. O link de antes dos projetos leva ao
    //    detalhe no Projeto padrão, onde a API criou o alvo.
    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    //    A cadência dá um GET por segundo: o redirecionamento pede a lista de
    //    projetos antes, e o detalhe chega depois dos 10 s padrão do expect.
    await page.goto(`/targets/${id}`)
    await expect(page.getByRole('heading', { name: nome })).toBeVisible({ timeout: 30_000 })
    await expect(page).toHaveURL(new RegExp(`/projects/${padrao}/targets/${id}$`))
    await page.getByRole('link', { name: 'Editar' }).click()
    await expect(page.getByLabel('Nome', { exact: true })).toHaveValue(nome)
    await page.getByLabel('Nome', { exact: true }).fill(nomeNovo)
    await page.getByLabel('Intervalo', { exact: true }).selectOption({ label: '30 segundos' })
    await page.getByRole('button', { name: 'Salvar' }).click()
    await expect(page.getByRole('heading', { name: nomeNovo })).toBeVisible()
    await page.reload()
    await expect(page.getByRole('heading', { name: nomeNovo })).toBeVisible()
    await expect(page.getByText(/a cada 30 s$/)).toBeVisible()

    // 2. O incidente abre sozinho e aparece em Abertos, à espera de
    //    reconhecimento. A aba se atualiza pelo próprio poll.
    await aba(page, /^Incidentes/).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Incidentes' })).toBeVisible()
    const cartao = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: nomeNovo, exact: true }) })
    await expect(cartao.getByText('Em andamento')).toBeVisible({ timeout: ESPERA_DO_INCIDENTE_MS })

    // 3. Reconhecer para os lembretes e não resolve: o cartão segue aberto,
    //    agora reconhecido, também depois do F5.
    await cartao.getByRole('button', { name: `Reconhecer o incidente de ${nomeNovo}` }).click()
    await expect(cartao.getByText('Reconhecido', { exact: true })).toBeVisible()
    await expect(cartao.getByText(/^Reconhecido em .* · lembretes parados$/)).toBeVisible()
    await page.reload()
    await expect(cartao.getByText(/^Reconhecido em .* · lembretes parados$/)).toBeVisible()
    await expect(cartao.getByRole('button', { name: /^Reconhecer/ })).toHaveCount(0)
    await controlePositivo(page, 'o incidente reconhecido')
  } finally {
    await encerrar()
  }
})

// A pilha local não tem Resend nem um webhook de verdade, e o cadastro de um
// canal manda a mensagem de teste na hora: o caminho feliz não cabe aqui sem
// rede externa. O que cabe: as duas recusas do servidor chegam ao diálogo, e
// nenhum canal nasce delas. Cada envio gasta uma ficha do balde de envio
// (5 de burst, 1 a cada 6 min).
test('canais: o cadastro mostra as recusas do servidor e não cria canal', async ({ page, request, credenciais }, info) => {
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const cabecalhos = await entrarPelaApi(request, credenciais.email, credenciais.senha)
    const projeto = await projetoPadrao(request, cabecalhos)
    const contar = async () => {
      const r = await request.get(`/api/v1/projects/${projeto}/channels`, { headers: cabecalhos })
      expect(r.status(), 'listar os canais').toBe(200)
      return ((await r.json()) as { items: unknown[] }).items.length
    }
    const antes = await contar()

    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await aba(page, 'Canais').click()
    await page.getByRole('button', { name: 'Novo canal' }).click()
    const dialogo = page.getByRole('dialog', { name: 'Novo canal' })

    // E-mail sem envio configurado: o servidor recusa o tipo.
    await dialogo.getByRole('radio', { name: 'E-mail' }).check()
    await dialogo.getByRole('textbox', { name: 'E-mail' }).fill('avisos@stillon-e2e.invalid')
    await dialogo.getByRole('button', { name: 'Cadastrar canal' }).click()
    await expect(dialogo.getByText('O envio de e-mail não está configurado neste servidor.')).toBeVisible()

    // Uma URL que não é de webhook do Discord: recusada antes de qualquer envio.
    await dialogo.getByRole('radio', { name: 'Discord' }).check()
    await dialogo.getByLabel('URL do webhook').fill('https://stillon-e2e.invalid/api/webhooks/1/x')
    await dialogo.getByRole('button', { name: 'Cadastrar canal' }).click()
    await expect(dialogo.getByText('Use a URL do webhook do Discord (https://discord.com/api/webhooks/…).')).toBeVisible()

    await page.keyboard.press('Escape')
    await expect(dialogo).toHaveCount(0)
    expect(await contar(), 'canais depois das recusas').toBe(antes)
    await request.post('/api/v1/auth/logout', { headers: MUTACAO })
    await controlePositivo(page, 'as recusas do cadastro de canal')
  } finally {
    await encerrar()
  }
})

// O StillOn tem um usuário só, o das outras specs. A troca de senha o deixa
// com outra senha até o fim do teste; o afterAll a devolve pelo CLI (stillon
// user set-password) mesmo com o teste vermelho, como o troca.spec.ts faz com
// o 2FA. Sem como rodar o CLI, o teste é pulado.
let senhaTrocada = false

test.afterAll(() => {
  if (senhaTrocada && podeRedefinirSenha()) redefinirSenha(process.env.E2E_EMAIL!, process.env.E2E_PASSWORD!)
  senhaTrocada = false
})

test('senha: login errado recusado, trocar pelo painel, a antiga deixa de entrar e voltar à original', async ({ page, credenciais }, info) => {
  test.skip(!podeRedefinirSenha(), 'sem como devolver a senha pelo CLI: o teste troca a senha do único usuário')
  test.setTimeout(180_000)
  const encerrar = await cadenciarRecursos(page, performance.now() + info.timeout)
  try {
    const nova = `${credenciais.senha} trocada pelo E2E`
    const entrarComSenhaErrada = async (senha: string) => {
      await page.goto('/login')
      await enviarLogin(page, credenciais.email, senha, page.getByText('E-mail ou senha incorretos.'))
      await expect(page.getByRole('heading', { name: 'Entrar no StillOn' })).toBeVisible()
    }
    const trocar = async (atual: string, outra: string) => {
      await aba(page, 'Conta').click()
      await page.getByLabel('Senha atual', { exact: true }).fill(atual)
      await page.getByLabel('Senha nova', { exact: true }).fill(outra)
      await page.getByLabel('Confirme a senha nova', { exact: true }).fill(outra)
      await enviarNoLimite(page, '/api/v1/auth/password', () => page.getByRole('button', { name: 'Trocar a senha' }).click(), page.getByText(/^Senha alterada\./))
    }

    // 1. Uma senha errada não entra e diz por quê, sem dizer qual campo errou.
    await entrarComSenhaErrada(`${credenciais.senha}x`)

    // 2. Trocar pelo painel. A partir daqui a senha do usuário é a nova.
    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    senhaTrocada = true
    await trocar(credenciais.senha, nova)

    // 3. Sair: a antiga não entra mais, a nova entra.
    await page.getByRole('button', { name: 'Sair' }).click()
    await expect(page.getByRole('heading', { name: 'Entrar no StillOn' })).toBeVisible()
    await entrarComSenhaErrada(credenciais.senha)
    await entrarPeloPainel(page, credenciais.email, nova)

    // 4. Voltar à original pelo mesmo caminho.
    await trocar(nova, credenciais.senha)
    senhaTrocada = false
    await page.getByRole('button', { name: 'Sair' }).click()
    await expect(page.getByRole('heading', { name: 'Entrar no StillOn' })).toBeVisible()
    await entrarPeloPainel(page, credenciais.email, credenciais.senha)
    await controlePositivo(page, 'a troca de senha')
  } finally {
    await encerrar()
  }
})
