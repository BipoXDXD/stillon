/// <reference types="node" />
import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { createHash } from 'node:crypto'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { http, passthrough } from 'msw'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { servidor } from './setup'

// A limpeza da pilha do E2E, com processos de verdade. A pasta de trabalho é
// própria (E2E_TMP): uma rodada do Playwright na mesma árvore não é tocada.

type Pilha = typeof import('../../e2e/pilha')

// Só a consulta ao index embutido aponta para a fixture desta rodada.
// O restante do filesystem continua real, sem tocar no dist do workspace.
const painelDaFixture = vi.hoisted(() => ({ real: '', arquivo: '' }))
vi.mock('node:fs', async (importarOriginal) => {
  const fs = await importarOriginal<typeof import('node:fs')>()
  return {
    ...fs,
    existsSync: (arquivo: Parameters<typeof fs.existsSync>[0]) =>
      fs.existsSync(arquivo === painelDaFixture.real ? painelDaFixture.arquivo : arquivo),
  }
})

const sleepReal = execFileSync('sh', ['-c', 'command -v sleep'], { encoding: 'utf8' }).trim()

let tmp: string
let pilha: Pilha
let vivos: ChildProcess[]

beforeEach(async () => {
  tmp = mkdtempSync(path.join(tmpdir(), 'pilha-'))
  vivos = []
  vi.stubEnv('E2E_TMP', tmp)
  vi.stubEnv('PATH', `${path.join(tmp, 'bin')}:${process.env.PATH}`)
  vi.resetModules()
  pilha = await import('../../e2e/pilha')
  painelDaFixture.real = path.join(pilha.RAIZ, 'internal/webui/dist/index.html')
  painelDaFixture.arquivo = path.join(tmp, 'painel-index.html')
})

afterEach(() => {
  for (const p of vivos) p.kill('SIGKILL')
  vi.unstubAllEnvs()
  rmSync(tmp, { recursive: true, force: true })
})

const registro = () => path.join(tmp, 'pilha.json')

function registrar(e: { pid?: number; container?: string }) {
  writeFileSync(registro(), JSON.stringify({ pid: 0, container: '', ...e }))
}

// Um processo que o `ps` mostra como <tmp>/<nome>, como o binário que o E2E
// compila. É o argv0 que o nomeia: o macOS mata a cópia de um binário do sistema.
function iniciar(nome: string) {
  const p = spawn(sleepReal, ['60'], { stdio: 'ignore', argv0: path.join(tmp, nome) })
  vivos.push(p)
  return p
}

// O docker da limpeza: registra os argumentos e faz o que o teste mandar.
function dockerFalso(comportamento: string) {
  const bin = path.join(tmp, 'bin')
  mkdirSync(bin, { recursive: true })
  const script = path.join(bin, 'docker')
  writeFileSync(script, `#!/bin/sh\necho "$*" >>"${tmp}/docker.log"\n${comportamento}\n`)
  chmodSync(script, 0o755)
}

const sinalDeSaida = (p: ChildProcess) =>
  new Promise<NodeJS.Signals | null>((ok) => p.once('exit', (_codigo, sinal) => ok(sinal)))

describe('uma rodada morta no meio', () => {
  it('derruba o binário dela', async () => {
    const binario = iniciar('stillon')
    const saida = sinalDeSaida(binario)
    registrar({ pid: binario.pid })

    pilha.limparPilhaVelha()

    expect(await saida).toBe('SIGTERM')
    expect(existsSync(registro())).toBe(false)
  })

  it('não derruba outro programa que herdou o pid', () => {
    const matar = vi.spyOn(process, 'kill')
    registrar({ pid: iniciar('sleep').pid })

    pilha.limparPilhaVelha()

    expect(matar).not.toHaveBeenCalled()
  })

  it('não confunde outro binário com nome parecido com o nosso', () => {
    const matar = vi.spyOn(process, 'kill')
    registrar({ pid: iniciar('stillon-velho').pid })

    pilha.limparPilhaVelha()

    expect(matar).not.toHaveBeenCalled()
  })

  it('aceita o pid que já não existe', async () => {
    const morto = iniciar('stillon')
    const saida = sinalDeSaida(morto)
    morto.kill('SIGKILL')
    await saida
    const matar = vi.spyOn(process, 'kill')
    registrar({ pid: morto.pid })

    pilha.limparPilhaVelha()

    expect(matar).not.toHaveBeenCalled()
    expect(existsSync(registro())).toBe(false)
  })
})

describe('o container da rodada', () => {
  const REGISTRO = { container: 'c-da-rodada' }

  it('sai e o registro vai junto', () => {
    dockerFalso('exit 0')
    registrar(REGISTRO)

    pilha.derrubar()

    expect(readFileSync(path.join(tmp, 'docker.log'), 'utf8')).toBe('rm -f c-da-rodada\n')
    expect(existsSync(registro())).toBe(false)
  })

  it('que já saiu não é erro', () => {
    const avisar = vi.spyOn(console, 'error')
    dockerFalso('echo "Error response from daemon: No such container: c-da-rodada" >&2; exit 1')
    registrar(REGISTRO)

    pilha.derrubar()

    expect(existsSync(registro())).toBe(false)
    expect(avisar).not.toHaveBeenCalled()
  })

  it('com o Docker parado fica no registro, e o aviso diz qual é', () => {
    const avisar = vi.spyOn(console, 'error').mockImplementation(() => {})
    dockerFalso('echo "Cannot connect to the Docker daemon" >&2; exit 1')
    registrar(REGISTRO)

    pilha.derrubar()

    expect(existsSync(registro())).toBe(true)
    expect(avisar).toHaveBeenCalledWith(expect.stringMatching(/c-da-rodada.*Cannot connect to the Docker daemon/s))
  })

  it('com o Docker pendurado o prazo vence e fica no registro', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    dockerFalso('exec sleep 30')
    registrar(REGISTRO)
    vi.stubEnv('E2E_PRAZO_DOCKER_MS', '300')
    vi.resetModules()
    const comPrazoCurto: Pilha = await import('../../e2e/pilha')

    comPrazoCurto.derrubar()

    expect(existsSync(registro())).toBe(true)
  })

  it('órfão de uma rodada velha impede subir outra por cima do registro', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    dockerFalso('echo "Cannot connect to the Docker daemon" >&2; exit 1')
    registrar(REGISTRO)

    expect(() => pilha.limparPilhaVelha()).toThrow(/rodada anterior/)
    expect(existsSync(registro())).toBe(true)
  })
})

// Regressões: esquecer -tags e2e ou vazar a configuração Discord para a
// suíte comum. Só as fronteiras lentas (compilador e Docker) são executáveis
// falsos; subir() e o processo que recebe o ambiente são os reais.
const NOMES_DISCORD = [
  'DISCORD_OAUTH_CLIENT_ID', 'DISCORD_OAUTH_CLIENT_SECRET', 'DISCORD_BOT_TOKEN',
  'DISCORD_GUILD_ID', 'DISCORD_VERIFIED_ROLE_ID', 'DISCORD_INVITE_URL',
  'DISCORD_ALLOW_INSECURE_LOOPBACK', 'STILLON_E2E_DISCORD_ORIGEM',
]

function prepararSubida(painelDisponivel = true) {
  if (painelDisponivel) writeFileSync(painelDaFixture.arquivo, '<!doctype html><title>Painel fictício</title>')
  servidor.use(http.all(/^http:\/\/127\.0\.0\.1:\d+\//, () => passthrough()))
  dockerFalso('case "$1" in run) echo c-de-teste;; port) echo 127.0.0.1:5432;; esac')
  const executavel = path.join(tmp, 'servidor')
  writeFileSync(executavel, `#!${process.execPath}
const fs = require('node:fs');
if (process.argv[2] === 'user') process.exit(0);
fs.writeFileSync(${JSON.stringify(path.join(tmp, 'env.json'))}, JSON.stringify(process.env));
require('node:http').createServer((_, res) => res.end('ok')).listen(Number(process.env.HTTP_ADDR.split(':').pop()), '127.0.0.1');
`)
  chmodSync(executavel, 0o755)
  const compilador = path.join(tmp, 'bin', 'go')
  writeFileSync(compilador, `#!/bin/sh
printf '%s\\n' "$@" >"${tmp}/go.log"
while [ "$1" != '-o' ]; do shift; done
cp "${executavel}" "$2"
`)
  chmodSync(compilador, 0o755)
}

describe('a configuração Discord é exclusiva da pilha própria D3', () => {
  afterEach(() => pilha.derrubar())

  it('compila com a tag e entrega as oito variáveis fictícias ao binário', async () => {
    prepararSubida(false)
    vi.stubEnv('E2E_DISCORD', '1')
    vi.stubEnv('E2E_DISCORD_FALSO_URL', 'http://127.0.0.1:32123')

    // A fixture começa como um checkout limpo. A guarda real deve recusar
    // antes de qualquer compilação/container, mesmo com o dist local pronto.
    const resultado = await pilha.subir().then(() => 'subiu sem painel', (e: unknown) => String(e))
    expect({ resultado, executouGo: existsSync(path.join(tmp, 'go.log')), executouDocker: existsSync(path.join(tmp, 'docker.log')) })
      .toEqual({ resultado: expect.stringMatching(/rode "npm run build" antes/), executouGo: false, executouDocker: false })

    writeFileSync(painelDaFixture.arquivo, '<!doctype html><title>Painel fictício</title>')
    await pilha.subir()

    const args = readFileSync(path.join(tmp, 'go.log'), 'utf8').trim().split('\n')
    expect(args).toEqual(['build', '-tags', 'e2e', '-o', path.join(tmp, 'stillon'), './cmd/stillon'])
    const env = JSON.parse(readFileSync(path.join(tmp, 'env.json'), 'utf8'))
    expect(Object.fromEntries(NOMES_DISCORD.map((nome) => [nome, env[nome]]))).toEqual({
      DISCORD_OAUTH_CLIENT_ID: '100000000000000001',
      DISCORD_OAUTH_CLIENT_SECRET: 'segredo-ficticio-e2e',
      DISCORD_BOT_TOKEN: 'bot-ficticio-e2e',
      DISCORD_GUILD_ID: '100000000000000002',
      DISCORD_VERIFIED_ROLE_ID: '100000000000000003',
      DISCORD_INVITE_URL: 'https://discord.gg/stillon-e2e',
      DISCORD_ALLOW_INSECURE_LOOPBACK: 'true',
      STILLON_E2E_DISCORD_ORIGEM: 'http://127.0.0.1:32123',
    })
  })

  it('sem a flag não compila a tag nem herda variáveis Discord do terminal', async () => {
    prepararSubida()
    vi.stubEnv('E2E_DISCORD', '')
    for (const nome of NOMES_DISCORD) vi.stubEnv(nome, 'nao-herdar-do-terminal')

    await pilha.subir()

    expect(readFileSync(path.join(tmp, 'go.log'), 'utf8').trim().split('\n'))
      .toEqual(['build', '-o', path.join(tmp, 'stillon'), './cmd/stillon'])
    const env = JSON.parse(readFileSync(path.join(tmp, 'env.json'), 'utf8'))
    expect(Object.fromEntries(NOMES_DISCORD.map((nome) => [nome, env[nome]])))
      .toEqual(Object.fromEntries(NOMES_DISCORD.map((nome) => [nome, undefined])))
  })
})

describe('o ciclo de vida do Discord falso', () => {
  beforeEach(() => {
    servidor.use(http.all(/^http:\/\/127\.0\.0\.1:\d+\//, () => passthrough()))
    for (const nome of ['E2E_BASE_URL', 'E2E_EMAIL', 'E2E_PASSWORD', 'E2E_PILHA_PROPRIA', 'E2E_DISCORD_FALSO_URL']) vi.stubEnv(nome, '')
    vi.stubEnv('E2E_DISCORD', '1')
  })
  afterEach(async () => {
    const { derrubarDiscordFalso } = await import('../../e2e/discord-falso')
    await derrubarDiscordFalso()
  })

  it('observa o verifier recebido na troca fictícia e o descarta ao reiniciar', async () => {
    const { subirDiscordFalso } = await import('../../e2e/discord-falso')
    const origem = await subirDiscordFalso()
    const verifier = 'B'.repeat(43)
    const authorization = new URL('https://discord.com/oauth2/authorize')
    authorization.search = new URLSearchParams({
      client_id: '100000000000000001', scope: 'identify', response_type: 'code',
      redirect_uri: 'http://127.0.0.1:32124/api/v1/oauth/discord/callback',
      state: 'C'.repeat(43), code_challenge_method: 'S256',
      code_challenge: createHash('sha256').update(verifier).digest('base64url'),
    }).toString()
    const consentimento = await fetch(`${origem}/consentimento`, {
      method: 'POST', body: JSON.stringify({ authorization_url: authorization.href }),
    })
    expect(consentimento.status).toBe(200)
    const { code } = await consentimento.json() as { code: string }
    const troca = await fetch(`${origem}/api/v10/oauth2/token`, {
      method: 'POST',
      headers: { Authorization: `Basic ${Buffer.from('100000000000000001:segredo-ficticio-e2e').toString('base64')}` },
      body: new URLSearchParams({ grant_type: 'authorization_code', code, code_verifier: verifier,
        redirect_uri: 'http://127.0.0.1:32124/api/v1/oauth/discord/callback' }),
    })
    expect(troca.status).toBe(200)
    expect(await (await fetch(`${origem}/controle`)).json()).toMatchObject({ trocas: [{ code, verifier }] })

    const reinicio = await fetch(`${origem}/controle`, { method: 'POST', body: JSON.stringify({ reiniciar: true }) })
    expect(await reinicio.json()).toMatchObject({ trocas: [] })
  })

  it('falha de subida fecha o provedor mesmo sem globalTeardown', async () => {
    vi.spyOn(pilha, 'subir').mockImplementation(async () => {
      expect((await fetch(`${process.env.E2E_DISCORD_FALSO_URL}/controle`)).status).toBe(200)
      throw new Error('subida recusada')
    })
    const { default: setup } = await import('../../e2e/global-setup')

    await expect(setup()).rejects.toThrow('subida recusada')

    const url = process.env.E2E_DISCORD_FALSO_URL
    expect(url).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/)
    await expect(fetch(`${url}/controle`)).rejects.toThrow(/fetch failed/)
  })

  it('teardown fecha o provedor mesmo se a limpeza da pilha falhar', async () => {
    vi.spyOn(pilha, 'subir').mockResolvedValue({ baseURL: 'http://127.0.0.1:32124' })
    vi.spyOn(pilha, 'derrubar').mockImplementation(() => { throw new Error('limpeza recusada') })
    const { default: setup } = await import('../../e2e/global-setup')
    const { default: teardown } = await import('../../e2e/global-teardown')
    await setup()
    const url = process.env.E2E_DISCORD_FALSO_URL
    expect((await fetch(`${url}/controle`)).status).toBe(200)

    await expect(teardown()).rejects.toThrow('limpeza recusada')

    await expect(fetch(`${url}/controle`)).rejects.toThrow(/fetch failed/)
  })
})
