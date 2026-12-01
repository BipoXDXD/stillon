import { createHash, randomBytes } from 'node:crypto'
import { createServer, type Server, type ServerResponse } from 'node:http'

// Provedor exclusivo do harness: não usa credencial nem rede externa. Fica
// no processo do globalSetup; fechar o servidor também encerra conexões.
let servidor: Server | undefined
const CLIENTE = '100000000000000001'
const SEGREDO = 'segredo-ficticio-e2e'
const BOT = 'bot-ficticio-e2e'
const MEMBRO = '100000000000000004'
const CARGO = '100000000000000003'
const CAMINHO_MEMBRO = `/api/v10/guilds/100000000000000002/members/${MEMBRO}`

function novoEstado() {
  return { cargo: false, permitirCargo: false, membro: true, triagem: false,
    aceitos: 0, recusados: 0, adicoes: 0, remocoes: 0,
    trocas: [] as { code: string; verifier: string }[] }
}
let estado = novoEstado()
const tentativas = new Map<string, { challenge: string; redirect: string; consumido: boolean }>()
const tokens = new Set<string>()

function responder(r: ServerResponse, status: number, dados: unknown) {
  r.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
  r.end(JSON.stringify(dados))
}

export async function subirDiscordFalso(): Promise<string> {
  if (servidor) throw new Error('E2E: Discord falso já está de pé')
  estado = novoEstado()
  tentativas.clear()
  tokens.clear()
  const s = createServer(async (req, res) => {
    try {
      let corpo = ''
      for await (const parte of req) {
        corpo += String(parte)
        if (corpo.length > 16_384) { responder(res, 413, {}); return }
      }
      if (req.url === '/controle' && (req.method === 'GET' || req.method === 'POST')) {
        if (req.method === 'POST') {
          const dados = JSON.parse(corpo) as Record<string, unknown>
          if (dados.reiniciar) { estado = novoEstado(); tentativas.clear(); tokens.clear() }
          for (const campo of ['permitirCargo', 'membro', 'triagem'] as const) {
            if (typeof dados[campo] === 'boolean') estado[campo] = dados[campo]
          }
        }
        responder(res, 200, estado)
        return
      }
      if (req.url === '/consentimento' && req.method === 'POST') {
        const dados = JSON.parse(corpo) as { authorization_url: string; cancelar?: boolean; pkceErrado?: boolean }
        const url = new URL(dados.authorization_url)
        const q = url.searchParams
        const redirect = q.get('redirect_uri') ?? ''
        const challenge = q.get('code_challenge') ?? ''
        const state = q.get('state') ?? ''
        if (url.origin !== 'https://discord.com' || url.pathname !== '/oauth2/authorize'
          || q.get('scope') !== 'identify' || q.get('response_type') !== 'code'
          || q.get('client_id') !== CLIENTE || q.get('code_challenge_method') !== 'S256'
          || !/^[A-Za-z0-9_-]{43}$/.test(challenge) || !/^[A-Za-z0-9_-]{43}$/.test(state)
          || !/^http:\/\/127\.0\.0\.1:[1-9][0-9]*\/api\/v1\/oauth\/discord\/callback$/.test(redirect)) {
          responder(res, 400, { erro: 'autorizacao_invalida' }); return
        }
        const code = `code-ficticio-${randomBytes(16).toString('hex')}`
        tentativas.set(code, { challenge: dados.pkceErrado ? 'challenge-divergente' : challenge, redirect, consumido: false })
        const callback = new URL(redirect)
        callback.searchParams.set('state', state)
        callback.searchParams.set(dados.cancelar ? 'error' : 'code', dados.cancelar ? 'access_denied' : code)
        responder(res, 200, { callback: callback.href, code, state, challenge })
        return
      }
      if (req.url === '/api/v10/oauth2/token' && req.method === 'POST') {
        const form = new URLSearchParams(corpo)
        const tentativa = tentativas.get(form.get('code') ?? '')
        const verifier = form.get('code_verifier') ?? ''
        // Observação privada do harness, só em memória e apagada no reset.
        // Inclui a troca recusada por PKCE, sem escrever credenciais em log.
        if (tentativa && /^[A-Za-z0-9_-]{43}$/.test(verifier)) {
          estado.trocas.push({ code: form.get('code')!, verifier })
        }
        if (req.headers.authorization !== `Basic ${Buffer.from(`${CLIENTE}:${SEGREDO}`).toString('base64')}`
          || form.get('grant_type') !== 'authorization_code' || !tentativa || tentativa.consumido
          || tentativa.redirect !== form.get('redirect_uri') || !/^[A-Za-z0-9_-]{43}$/.test(verifier)
          || createHash('sha256').update(verifier).digest('base64url') !== tentativa.challenge) {
          estado.recusados++
          responder(res, 400, { error: 'invalid_grant' }); return
        }
        tentativa.consumido = true
        estado.aceitos++
        const token = `acesso-ficticio-${randomBytes(16).toString('hex')}`
        tokens.add(token)
        responder(res, 200, { access_token: token, token_type: 'Bearer' })
        return
      }
      if (req.url === '/api/v10/users/@me' && req.method === 'GET'
        && tokens.has((req.headers.authorization ?? '').replace(/^Bearer /, ''))) {
        responder(res, 200, { id: MEMBRO, username: 'pessoa.e2e', global_name: 'Pessoa fictícia E2E' })
        return
      }
      if (req.headers.authorization !== `Bot ${BOT}`) { responder(res, 401, {}); return }
      if (req.url === CAMINHO_MEMBRO && req.method === 'GET') {
        responder(res, estado.membro ? 200 : 404, estado.membro
          ? { roles: estado.cargo ? [CARGO] : [], pending: estado.triagem }
          : { code: 10007, message: 'Unknown Member' })
        return
      }
      if (req.url === `${CAMINHO_MEMBRO}/roles/${CARGO}`) {
        if (req.method === 'PUT') {
          if (!estado.permitirCargo) { responder(res, 503, {}); return }
          estado.cargo = true
          estado.adicoes++
        } else if (req.method === 'DELETE') {
          estado.cargo = false
          estado.remocoes++
        } else { responder(res, 405, {}); return }
        res.writeHead(204).end()
        return
      }
      responder(res, 404, {})
    } catch {
      // Não refletir URL/corpo de requisição nos logs ou na resposta.
      responder(res, 400, { erro: 'requisicao_invalida' })
    }
  })
  servidor = s
  try {
    await new Promise<void>((ok, falha) => { s.once('error', falha); s.listen(0, '127.0.0.1', ok) })
    const endereco = s.address()
    if (!endereco || typeof endereco === 'string') throw new Error('E2E: Discord falso sem porta')
    return `http://127.0.0.1:${endereco.port}`
  } catch (e) {
    await derrubarDiscordFalso()
    throw e
  }
}

export async function derrubarDiscordFalso() {
  const s = servidor
  servidor = undefined
  if (!s) return
  await new Promise<void>((ok, falha) => {
    s.close((e) => e ? falha(e) : ok())
    s.closeAllConnections()
  })
}
