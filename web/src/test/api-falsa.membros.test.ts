import { describe, expect, it } from 'vitest'
import { usarApiFalsa } from './ambiente'
import { EMAIL, PROJETO_PADRAO, USUARIO } from './api-falsa'

// As rotas da equipe na API falsa imitam as guardas do servidor: sem isso, as
// telas de membros passariam num estado que o servidor recusa.

const TOKEN = 'acesso-do-teste'
// Os ids de usuário são uuid, como no servidor.
const U2 = '00000000-0000-4000-8000-000000000002'
const U3 = '00000000-0000-4000-8000-000000000003'

function apiLogada() {
  const falsa = usarApiFalsa()
  falsa.estado.acessos.set(TOKEN, falsa.estado.familia)
  return falsa
}

function pedir(metodo: string, caminho: string, corpo?: unknown) {
  const headers = new Headers({ 'X-Requested-With': 'stillon', Authorization: `Bearer ${TOKEN}` })
  const init: RequestInit = { method: metodo, headers }
  if (corpo !== undefined) {
    headers.set('Content-Type', 'application/json')
    init.body = JSON.stringify(corpo)
  }
  return fetch(new URL(`/api/v1${caminho}`, location.origin), init)
}

async function codigo(r: Response) {
  return { status: r.status, code: ((await r.json()) as { error: { code: string } }).error.code }
}

// Um projeto do usuário (titular) com a equipe dada.
function projetoComEquipe(falsa: ReturnType<typeof apiLogada>) {
  const pf = falsa.criarProjeto('Loja')
  return { pf, base: `/projects/${pf.projeto.id}` }
}

describe('a equipe na API falsa', () => {
  it('corpo com campo a mais é 400', async () => {
    const falsa = apiLogada()
    const { base } = projetoComEquipe(falsa)
    const r = await pedir('POST', `${base}/invitations`, { email: 'a@exemplo.com', role: 'viewer', papel: 'x' })
    expect(await codigo(r)).toEqual({ status: 400, code: 'validation_failed' })
    expect(falsa.estado.projetos.find((p) => p.projeto.name === 'Loja')!.convites).toEqual([])
  })

  it('viewer convidando é 403', async () => {
    const falsa = apiLogada()
    falsa.definirPapel(PROJETO_PADRAO, 'viewer')
    const r = await pedir('POST', `/projects/${PROJETO_PADRAO}/invitations`, { email: 'a@exemplo.com', role: 'viewer' })
    expect(await codigo(r)).toEqual({ status: 403, code: 'forbidden' })
  })

  it('manager convidando manager é 403, e convidando member passa', async () => {
    const falsa = apiLogada()
    falsa.definirPapel(PROJETO_PADRAO, 'manager')
    const base = `/projects/${PROJETO_PADRAO}`
    expect(await codigo(await pedir('POST', `${base}/invitations`, { email: 'a@exemplo.com', role: 'manager' }))).toEqual({
      status: 403,
      code: 'forbidden',
    })
    expect((await pedir('POST', `${base}/invitations`, { email: 'a@exemplo.com', role: 'member' })).status).toBe(201)
  })

  // O teto conta os membros além do titular e os convites pendentes.
  // Sabotagem: tirar os convites da conta → o 4º passa.
  it('o 4º além do titular é 409 member_limit_reached, contando convites pendentes', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'member' })
    falsa.adicionarConvite(pf.projeto.id, { email: 'c@exemplo.com', role: 'viewer' })
    expect((await pedir('POST', `${base}/invitations`, { email: 'd@exemplo.com', role: 'viewer' })).status).toBe(201)
    const r = await pedir('POST', `${base}/invitations`, { email: 'e@exemplo.com', role: 'viewer' })
    expect(await codigo(r)).toEqual({ status: 409, code: 'member_limit_reached' })
    // Reconvidar um e-mail pendente troca o convite: mesma vaga.
    expect((await pedir('POST', `${base}/invitations`, { email: 'c@exemplo.com', role: 'member' })).status).toBe(201)
    expect(pf.convites.map((c) => [c.email, c.role])).toEqual([
      ['d@exemplo.com', 'viewer'],
      ['c@exemplo.com', 'member'],
    ])
  })

  it('aceitar o convite de outro e-mail é 403 invitation_other_account', async () => {
    const falsa = apiLogada()
    const alheio = falsa.criarProjetoAlheio('Outra')
    const token = falsa.adicionarConvite(alheio.projeto.id, { email: 'outra@exemplo.com', role: 'viewer' })
    const r = await pedir('POST', '/invitations/accept', { token })
    expect(await codigo(r)).toEqual({ status: 403, code: 'invitation_other_account' })
  })

  it('o token já usado é 400 token_invalid', async () => {
    const falsa = apiLogada()
    const alheio = falsa.criarProjetoAlheio('Outra')
    const token = falsa.adicionarConvite(alheio.projeto.id, { email: EMAIL, role: 'member' })
    const aceito = await pedir('POST', '/invitations/accept', { token })
    expect(aceito.status).toBe(200)
    expect(await aceito.json()).toMatchObject({ id: alheio.projeto.id, role: 'member', pending_titular: false })
    expect(falsa.estado.projetos.some((p) => p.projeto.id === alheio.projeto.id)).toBe(true)
    expect(await codigo(await pedir('POST', '/invitations/accept', { token }))).toEqual({
      status: 400,
      code: 'token_invalid',
    })
  })

  // ClearTitularTransferTo do 4.3: rebaixar o pendente apaga a proposta.
  it('rebaixar o pendente limpa a proposta', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'owner' })
    expect((await pedir('POST', `${base}/titular-transfer`, { user_id: U2 })).status).toBe(202)
    expect(pf.pendente).toBe(U2)
    const lista = (await (await pedir('GET', `${base}/members`)).json()) as { items: { user_id: string; pending_titular: boolean }[] }
    expect(lista.items.map((m) => [m.user_id, m.pending_titular])).toEqual([
      [USUARIO, false],
      [U2, true],
    ])
    const r = await pedir('PATCH', `${base}/members/${U2}`, { role: 'manager' })
    expect(r.status).toBe(200)
    expect(await r.json()).toMatchObject({ user_id: U2, role: 'manager', pending_titular: false })
    expect(pf.pendente).toBeNull()
  })

  it('mexer no titular é 409 titular_protected, e ele não sai', async () => {
    const falsa = apiLogada()
    const { base } = projetoComEquipe(falsa)
    expect(await codigo(await pedir('PATCH', `${base}/members/${USUARIO}`, { role: 'viewer' }))).toEqual({
      status: 409,
      code: 'titular_protected',
    })
    expect(await codigo(await pedir('DELETE', `${base}/members/${USUARIO}`))).toEqual({
      status: 409,
      code: 'titular_protected',
    })
  })

  it('propor ao projeto padrão ou a quem não é owner é 409 titular_transfer_target', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'manager' })
    falsa.adicionarMembro(PROJETO_PADRAO, { user_id: U3, email: 'c@exemplo.com', role: 'owner' })
    for (const [caminho, alvo] of [
      [`${base}/titular-transfer`, U2],
      [`/projects/${PROJETO_PADRAO}/titular-transfer`, U3],
    ] as const) {
      expect(await codigo(await pedir('POST', caminho, { user_id: alvo }))).toEqual({
        status: 409,
        code: 'titular_transfer_target',
      })
    }
  })

  it('quem recebe a proposta vê pending_titular, aceita e vira titular', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'owner' })
    // O usuário deixa de ser titular: outro titular propõe a ele.
    for (const m of pf.membros) m.is_titular = m.user_id === U2
    falsa.proporTransferenciaA(pf.projeto.id, USUARIO)
    const projetos = (await (await pedir('GET', '/projects')).json()) as { items: { id: string; pending_titular: boolean }[] }
    expect(projetos.items.find((p) => p.id === pf.projeto.id)?.pending_titular).toBe(true)
    const r = await pedir('POST', `${base}/titular-transfer/accept`)
    expect(r.status).toBe(200)
    expect(pf.membros.find((m) => m.is_titular)?.user_id).toBe(USUARIO)
    expect(pf.pendente).toBeNull()
  })

  // apagarConvitesQueNaoPoderiaMandar: rebaixar quem convidou apaga os
  // pendentes que o papel novo não poderia mandar; os dos outros ficam.
  // Sabotagem: não apagar → o convite do rebaixado continua na lista.
  it('rebaixar quem convidou apaga os convites que ele não pode mais mandar', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'manager' })
    falsa.adicionarConvite(pf.projeto.id, { email: 'c@exemplo.com', role: 'member', por: U2 })
    falsa.adicionarConvite(pf.projeto.id, { email: 'd@exemplo.com', role: 'viewer' })
    expect((await pedir('PATCH', `${base}/members/${U2}`, { role: 'member' })).status).toBe(200)
    const lista = (await (await pedir('GET', `${base}/invitations`)).json()) as { items: { email: string }[] }
    expect(lista.items.map((c) => c.email)).toEqual(['d@exemplo.com'])
  })
  // DeletePendingInvitationsBy: o link não sobrevive a quem o assinou.
  it('remover quem convidou apaga os convites pendentes dele e devolve as vagas', async () => {
    const falsa = apiLogada()
    const { pf, base } = projetoComEquipe(falsa)
    falsa.adicionarMembro(pf.projeto.id, { user_id: U2, email: 'b@exemplo.com', role: 'manager' })
    const token = falsa.adicionarConvite(pf.projeto.id, { email: 'c@exemplo.com', role: 'member', por: U2 })
    falsa.adicionarConvite(pf.projeto.id, { email: 'd@exemplo.com', role: 'viewer', por: U2 })
    expect((await pedir('DELETE', `${base}/members/${U2}`)).status).toBe(204)
    const lista = (await (await pedir('GET', `${base}/invitations`)).json()) as { items: unknown[] }
    expect(lista.items).toEqual([])
    expect(await codigo(await pedir('POST', '/invitations/accept', { token }))).toEqual({
      status: 400,
      code: 'token_invalid',
    })
    // Sem o titular, cabem três: as duas vagas dos convites voltaram.
    for (const email of ['e@exemplo.com', 'f@exemplo.com', 'g@exemplo.com']) {
      expect((await pedir('POST', `${base}/invitations`, { email, role: 'viewer' })).status).toBe(201)
    }
  })

  // InsertMemberFromInvitation com ON CONFLICT DO NOTHING: quem já é membro
  // aceita, o convite é gasto e o papel fica como estava.
  it('quem já é membro aceita o convite com 200, sem mudar de papel', async () => {
    const falsa = apiLogada()
    const { pf } = projetoComEquipe(falsa)
    const token = falsa.adicionarConvite(pf.projeto.id, { email: EMAIL, role: 'viewer' })
    const r = await pedir('POST', '/invitations/accept', { token })
    expect(r.status).toBe(200)
    expect(await r.json()).toMatchObject({ id: pf.projeto.id, role: 'owner' })
    expect(pf.convites).toEqual([])
    expect(pf.membros.filter((m) => m.user_id === USUARIO)).toHaveLength(1)
  })

  // ProjectHandlers.Rename decodifica e valida o nome antes de autorizar.
  it('renomear com nome vazio é 400 mesmo para quem não pode renomear', async () => {
    const falsa = apiLogada()
    falsa.definirPapel(PROJETO_PADRAO, 'viewer')
    const r = await pedir('PATCH', `/projects/${PROJETO_PADRAO}`, { name: '' })
    expect(await codigo(r)).toEqual({ status: 400, code: 'validation_failed' })
  })

  // O teto de projetos conta as titularidades, não o papel owner.
  it('ser owner de projeto alheio não gasta a cota de criar projetos', async () => {
    const falsa = apiLogada()
    falsa.criarProjeto('Loja')
    const alheio = falsa.criarProjetoAlheio('Outra')
    const token = falsa.adicionarConvite(alheio.projeto.id, { email: EMAIL, role: 'owner' })
    expect((await pedir('POST', '/invitations/accept', { token })).status).toBe(200)
    expect((await pedir('POST', '/projects', { name: 'Nova' })).status).toBe(201)
  })

  // ProposeTransfer: user_id que não é uuid é 400; no caminho de /members,
  // id malformado é o 404 de membro inexistente (escopoEMembro).
  // Sabotagem: aceitar qualquer string não vazia → o 400 vira 409.
  it('user_id que não é uuid: 400 na proposta e 404 no caminho', async () => {
    const falsa = apiLogada()
    const { base } = projetoComEquipe(falsa)
    expect(await codigo(await pedir('POST', `${base}/titular-transfer`, { user_id: 'nao-e-uuid' }))).toEqual({
      status: 400,
      code: 'validation_failed',
    })
    expect(await codigo(await pedir('PATCH', `${base}/members/nao-e-uuid`, { role: 'viewer' }))).toEqual({
      status: 404,
      code: 'not_found',
    })
    expect(await codigo(await pedir('DELETE', `${base}/members/nao-e-uuid`))).toEqual({ status: 404, code: 'not_found' })
  })
})

// As rotas de recurso conferem o papel como tenancy.Role.Can: escrever em
// monitores pede edit_monitors; em canais, manage_channels; na status page,
// manage_status_page. Ler é de todos. O mesmo nas rotas legadas, que caem no
// projeto padrão. Sabotagem: tirar a conferência do rotaR → os 403 viram 2xx/4xx.
describe('o papel nas rotas de recurso da API falsa', () => {
  it.each<[string, 'viewer' | 'member' | 'manager', string, string, unknown]>([
    ['viewer cria alvo', 'viewer', 'POST', '/targets', {}],
    ['viewer apaga heartbeat', 'viewer', 'DELETE', '/heartbeats/hb-1', undefined],
    ['viewer reconhece incidente', 'viewer', 'POST', '/incidents/inc-1/ack', undefined],
    ['member cria canal', 'member', 'POST', '/channels', {}],
    ['member muda canal', 'member', 'PATCH', '/channels/c-1', { enabled: false }],
    ['member cria status page', 'member', 'POST', '/status-pages', {}],
    ['manager passa do papel na status page (e cai no 404)', 'manager', 'PATCH', '/status-pages/p-1', {}],
  ])('%s: no projeto e na rota legada', async (_caso, papel, metodo, caminho, corpo) => {
    const falsa = apiLogada()
    falsa.definirPapel(PROJETO_PADRAO, papel)
    const esperado = papel === 'manager' ? { status: 404, code: 'not_found' } : { status: 403, code: 'forbidden' }
    expect(await codigo(await pedir(metodo, `/projects/${PROJETO_PADRAO}${caminho}`, corpo))).toEqual(esperado)
    expect(await codigo(await pedir(metodo, caminho, corpo))).toEqual(esperado)
  })

  it('viewer lê os recursos', async () => {
    const falsa = apiLogada()
    falsa.definirPapel(PROJETO_PADRAO, 'viewer')
    for (const caminho of ['/targets', '/heartbeats', '/channels', '/status-pages', '/incidents']) {
      expect((await pedir('GET', `/projects/${PROJETO_PADRAO}${caminho}`)).status).toBe(200)
    }
  })
})
