import { http, HttpResponse } from 'msw'
import { readFileSync } from 'node:fs'
import { resolve as resolverCaminho } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { EMAIL, SENHA, PROJETO_PADRAO } from '@/test/api-falsa'
import { buscarDoTeste, novaSessao, usarApiFalsa } from '@/test/ambiente'
import { servidor } from '@/test/setup'
import { PreviaDaExclusao } from './schemas'

async function logado() {
  const falsa = usarApiFalsa()
  const s = novaSessao()
  await s.sessao.entrar(EMAIL, SENHA)
  return { falsa, ...s }
}

const previa = { operator: false, blocking_projects: [], projects_to_delete: [] }

describe('contratos dos dados e exclusão', () => {
  it('a prévia é estrita e exige listas e flags de cada bloqueante', async () => {
    expect(PreviaDaExclusao.parse(previa)).toEqual(previa)
    for (const invalida of [
      { ...previa, discord_link_active: true },
      { ...previa, blocking_projects: null },
      { ...previa, blocking_projects: [{ id: 'a', name: 'A', is_default: false }] },
      { ...previa, projects_to_delete: [{ id: 'a', name: 'A', segredo: 'não' }] },
    ]) expect(PreviaDaExclusao.safeParse(invalida).success).toBe(false)
    const r = await logado()
    servidor.use(http.get('*/api/v1/me/deletion-preview', () => HttpResponse.json({ ...previa, operator: 'false' })))
    await expect(r.api.previaDaExclusao()).rejects.toMatchObject({ code: 'unexpected' })
  })

  it('exporta Blob completo e mantém refresh no 401 unauthorized', async () => {
    const r = await logado()
    r.falsa.expirarAcessos()
    const n = r.falsa.chamadas('POST /auth/refresh')
    const resultado = await r.api.exportarDados()
    expect(await resultado.arquivo.text()).toContain('format_version')
    expect(resultado.nome).toBe('stillon-export-2026-09-24.json')
    expect(r.falsa.chamadas('POST /auth/refresh')).toBe(n + 1)
  })

  it.each(['../../conta.json', 'https://fora.exemplo/conta.json', 'arquivo.html', 'conta.json.exe'])('recusa nome de anexo inseguro: %s', async (nome) => {
    const r = await logado()
    servidor.use(http.get('*/api/v1/me/export', () => new HttpResponse('{}', { headers: { 'Content-Disposition': `attachment; filename="${nome}"` } })))
    expect((await r.api.exportarDados()).nome).toBe('stillon-export.json')
  })

  it('preserva prazo do 429 e não o repete', async () => {
    const r = await logado()
    let chamadas = 0
    servidor.use(http.get('*/api/v1/me/export', () => {
      chamadas++
      return HttpResponse.json({ error: { code: 'rate_limited' } }, { status: 429, headers: { 'Retry-After': '125' } })
    }))
    await expect(r.api.exportarDados()).rejects.toMatchObject({ code: 'rate_limited', retryAfter: 125 })
    expect(chamadas).toBe(1)
  })

  it('excluir conta envia as provas e só aceita 204', async () => {
    const r = await logado()
    await expect(r.api.excluirConta({ password: 'errada' })).rejects.toMatchObject({ code: 'invalid_credentials' })
    expect(r.falsa.chamadas('POST /auth/refresh')).toBe(0)
    servidor.use(http.delete('*/api/v1/me', () => HttpResponse.json({ sucesso: true })))
    await expect(r.api.excluirConta({ password: SENHA, totp_code: '123456' })).rejects.toMatchObject({ code: 'unexpected' })
  })

  it('excluir projeto envia nome e apaga inclusive o padrão', async () => {
    const r = await logado()
    await expect(r.api.excluirProjeto(PROJETO_PADRAO, 'Padrão')).resolves.toBeUndefined()
    expect(r.falsa.corpos('DELETE /projects/:projectId')).toEqual([{ name: 'Padrão' }])
    await expect(r.api.projetos()).resolves.toEqual({ items: [] })
  })
})

// Não há fixture JSON compartilhada de exclusão nesta base. Esta guarda
// compara os campos do schema com os DTOs reais, sem simular um teste Go.
it('os campos da prévia correspondem aos DTOs atuais do backend', () => {
  const fonte = readFileSync(resolverCaminho(import.meta.dirname, '../../../../internal/httpapi/exclusaohandlers.go'), 'utf8')
  function campos(nome: string) {
    const corpo = new RegExp(`type ${nome} struct \\{([\\s\\S]*?)\\n\\}`).exec(fonte)?.[1] ?? ''
    return [...corpo.matchAll(/json:"([^"\n]+)"/g)].map((m) => m[1]).sort()
  }
  expect(Object.keys(PreviaDaExclusao.shape).sort()).toEqual(campos('previaResponse'))
  expect(Object.keys(PreviaDaExclusao.shape.blocking_projects.element.shape).sort()).toEqual(campos('projetoBloqueanteResponse'))
  expect(Object.keys(PreviaDaExclusao.shape.projects_to_delete.element.shape).sort()).toEqual(campos('projetoApagadoResponse'))
})

it('exportar espera o fim do stream e não entrega um JSON parcial', async () => {
  usarApiFalsa()
  let controlador!: ReadableStreamDefaultController<Uint8Array>
  const corpo = new ReadableStream<Uint8Array>({ start(c) { controlador = c; c.enqueue(new TextEncoder().encode('{"dados":')) } })
  const s = novaSessao({ buscar: (entrada, init) => entrada.endsWith('/me/export') ? Promise.resolve(new Response(corpo)) : buscarDoTeste(entrada, init) })
  await s.sessao.entrar(EMAIL, SENHA)
  const terminou = vi.fn<(resultado: unknown) => void>()
  const pedido = s.api.exportarDados()
  const observar = pedido.then(terminou, terminou)
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(terminou).not.toHaveBeenCalled()
  controlador.enqueue(new TextEncoder().encode('"completos"}'))
  controlador.close()
  expect(await (await pedido).arquivo.text()).toBe('{"dados":"completos"}')
  await observar
})

it('falha no meio do stream é erro de rede e não um arquivo parcial', async () => {
  usarApiFalsa()
  const corpo = new ReadableStream<Uint8Array>({ start(c) { c.enqueue(new TextEncoder().encode('{')); c.error(new Error('conexão interrompida')) } })
  const s = novaSessao({ buscar: (entrada, init) => entrada.endsWith('/me/export') ? Promise.resolve(new Response(corpo)) : buscarDoTeste(entrada, init) })
  await s.sessao.entrar(EMAIL, SENHA)
  await expect(s.api.exportarDados()).rejects.toMatchObject({ code: 'network' })
})

it.each(['exportar', 'excluir', 'prévia'] as const)('um 401 tardio de %s não repete na sessão seguinte', async (acao) => {
  const falsa = usarApiFalsa()
  let responder!: (resposta: Response) => void
  const resposta = new Promise<Response>((resolve) => { responder = resolve })
  let chamadas = 0
  const s = novaSessao({ buscar: (entrada, init) => {
    if (entrada.endsWith('/me/export') || entrada.endsWith('/me/deletion-preview') || (entrada.endsWith('/me') && init.method === 'DELETE')) {
      chamadas++
      return resposta // O transporte ignora o aborto de propósito.
    }
    return buscarDoTeste(entrada, init)
  } })
  await s.sessao.entrar(EMAIL, SENHA)
  const pedido = acao === 'exportar' ? s.api.exportarDados() : acao === 'excluir' ? s.api.excluirConta({ password: SENHA }) : s.api.previaDaExclusao()
  const observar = pedido.then(() => null, (erro: unknown) => erro)
  s.sessao.encerrar('saiu')
  await s.sessao.entrar(EMAIL, SENHA)
  responder(HttpResponse.json({ error: { code: 'unauthorized' } }, { status: 401 }))
  expect(await observar).toMatchObject({ name: 'AbortError' })
  expect(chamadas).toBe(1)
  expect(falsa.chamadas('POST /auth/refresh')).toBe(0)
  expect(s.sessao.estado()).toBe('autenticado')
})
