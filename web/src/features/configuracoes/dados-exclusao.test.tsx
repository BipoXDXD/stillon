import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it, onTestFinished, vi } from 'vitest'
import { RECUPERACAO_OK, TOTP_OK } from '@/test/api-falsa'
import { discordStatus, previaDaExclusao } from '@/test/fixtures'
import { renderizarPainel, SENHA } from '@/test/renderizar'
import { servidor } from '@/test/setup'

function portao() {
  let soltar!: () => void
  const aberto = new Promise<void>((resolve) => { soltar = resolve })
  return { aberto, soltar }
}

function download() {
  const antes = { criar: URL.createObjectURL, revogar: URL.revokeObjectURL }
  const criar = vi.fn<(arquivo: Blob) => string>(() => 'blob:exportacao-da-conta')
  const revogar = vi.fn<(url: string) => void>()
  URL.createObjectURL = criar
  URL.revokeObjectURL = revogar
  const clicar = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  const agendarOriginal = window.setTimeout.bind(window)
  let revogarDepois: (() => void) | undefined
  const agendar = vi.spyOn(window, 'setTimeout').mockImplementation((acao, prazo, ...args) => {
    if (prazo === 40_000 && typeof acao === 'function') {
      revogarDepois = () => acao(...args)
      return 0 as unknown as ReturnType<typeof globalThis.setTimeout>
    }
    return agendarOriginal(acao, prazo, ...args) as unknown as ReturnType<typeof globalThis.setTimeout>
  })
  onTestFinished(() => { URL.createObjectURL = antes.criar; URL.revokeObjectURL = antes.revogar; clicar.mockRestore(); agendar.mockRestore() })
  return { criar, revogar, clicar, revogarDepois: () => revogarDepois?.() }
}

async function abrir(r: Awaited<ReturnType<typeof renderizarPainel>>) {
  await r.usuario.click(await screen.findByRole('button', { name: 'Excluir conta' }))
  return within(await screen.findByRole('dialog', { name: 'Excluir sua conta?' }))
}

async function confirmar(r: Awaited<ReturnType<typeof renderizarPainel>>, senha = SENHA) {
  const d = await abrir(r)
  await r.usuario.type(await d.findByLabelText('Senha da conta'), senha)
  return d
}

describe('seus dados', () => {
  it('baixa somente o Blob completo, usa nome seguro e revoga a URL local', async () => {
    const r = await renderizarPainel('/settings')
    const baixar = download()
    const p = portao()
    let chamadas = 0
    servidor.use(http.get('*/api/v1/me/export', async () => {
      chamadas++
      await p.aberto
      return new HttpResponse('{"dados":"completos"}', { headers: { 'Content-Disposition': 'attachment; filename="stillon-export-2026-11-30.json"' } })
    }))
    try {
      const botao = await screen.findByRole('button', { name: 'Exportar meus dados' })
      await r.usuario.click(botao)
      await act(async () => { fireEvent.click(botao); await new Promise((resolve) => setTimeout(resolve, 0)) })
      expect(chamadas).toBe(1)
      expect(baixar.clicar).not.toHaveBeenCalled()
      p.soltar()
      await waitFor(() => expect(baixar.clicar).toHaveBeenCalledTimes(1))
      expect(baixar.criar.mock.calls[0]?.[0]).toBeInstanceOf(Blob)
      expect(baixar.clicar.mock.instances[0]).toHaveAttribute('download', 'stillon-export-2026-11-30.json')
      expect(baixar.clicar.mock.instances[0]).toHaveAttribute('href', 'blob:exportacao-da-conta')
      expect(baixar.revogar).not.toHaveBeenCalled()
      baixar.revogarDepois()
      expect(baixar.revogar).toHaveBeenCalledExactlyOnceWith('blob:exportacao-da-conta')
    } finally { p.soltar() }
  })

  it('mostra o prazo do 429 sem criar arquivo', async () => {
    const r = await renderizarPainel('/settings')
    const baixar = download()
    servidor.use(http.get('*/api/v1/me/export', () => HttpResponse.json({ error: { code: 'rate_limited' } }, { status: 429, headers: { 'Retry-After': '125' } })))
    await r.usuario.click(await screen.findByRole('button', { name: 'Exportar meus dados' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('3 minutos')
    expect(baixar.criar).not.toHaveBeenCalled()
  })

  it('uma resposta tardia depois de sair não baixa dados da conta anterior', async () => {
    const r = await renderizarPainel('/settings')
    const baixar = download()
    const p = portao()
    let chegou = false
    servidor.use(http.get('*/api/v1/me/export', async () => { chegou = true; await p.aberto; return HttpResponse.json({ segredo: 'antigo' }) }))
    try {
      await r.usuario.click(await screen.findByRole('button', { name: 'Exportar meus dados' }))
      await waitFor(() => expect(chegou).toBe(true))
      await act(async () => { r.sessao.encerrar('saiu') })
      await act(async () => { p.soltar(); await new Promise((resolve) => setTimeout(resolve, 10)) })
      expect(baixar.criar).not.toHaveBeenCalled()
    } finally { p.soltar() }
  })
})

describe('excluir conta', () => {
  it('só consulta a prévia ao abrir e lista os projetos que serão excluídos', async () => {
    const r = await renderizarPainel('/settings')
    await screen.findByRole('button', { name: 'Excluir conta' })
    expect(r.falsa.chamadas('GET /me/deletion-preview')).toBe(0)
    const d = await abrir(r)
    expect(await d.findByText('Padrão')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'Exportar meus dados' })).toBeInTheDocument()
    expect(await d.findByLabelText('Senha da conta')).toHaveAttribute('autocomplete', 'current-password')
    expect(r.falsa.chamadas('GET /me/deletion-preview')).toBe(1)
  })

  it('bloqueio lista projetos com caminhos adequados e não coleta provas', async () => {
    const r = await renderizarPainel('/settings')
    servidor.use(http.get('*/api/v1/me/deletion-preview', () => HttpResponse.json(previaDaExclusao({ blocking_projects: [
      { id: 'a', name: 'Padrão compartilhado', is_default: true, transfer_pending: false },
      { id: 'b', name: 'Equipe', is_default: false, transfer_pending: false },
      { id: 'c', name: 'Transferindo', is_default: false, transfer_pending: true },
    ] }))))
    const d = await abrir(r)
    expect(await d.findByRole('link', { name: 'Gerenciar membros de Padrão compartilhado' })).toHaveAttribute('href', '/projects/a/members')
    expect(d.getByRole('link', { name: 'Transferir titularidade de Equipe' })).toHaveAttribute('href', '/projects/b/members#titularidade')
    expect(d.getByRole('link', { name: 'Acompanhar transferência de Transferindo' })).toHaveAttribute('href', '/projects/c/members#titularidade')
    expect(d.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
    expect(d.queryByRole('button', { name: 'Excluir minha conta' })).not.toBeInTheDocument()
  })

  it('operador e erro da prévia não oferecem senha ou confirmação', async () => {
    const r = await renderizarPainel('/settings', { antes: (f) => { f.estado.operador = true } })
    const d = await abrir(r)
    expect(await d.findByText(/A conta do operador não pode ser excluída/)).toBeInTheDocument()
    expect(d.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
    await r.usuario.click(d.getByRole('button', { name: 'Cancelar' }))
    r.falsa.estado.operador = false
    r.falsa.estado.forcar.set('GET /me/deletion-preview', { status: 500, code: 'internal_error' })
    const erro = await abrir(r)
    expect(await erro.findByRole('alert')).toHaveTextContent('Erro interno')
    expect(erro.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
  })

  it.each([TOTP_OK, RECUPERACAO_OK])('relê 2FA ao abrir, exige código e manda as provas somente uma vez: %s', async (prova) => {
    const r = await renderizarPainel('/settings')
    await screen.findByRole('button', { name: 'Excluir conta' })
    r.falsa.estado.totpLigado = true
    const d = await confirmar(r)
    const codigo = await d.findByLabelText('Código do autenticador')
    expect(codigo).toHaveAttribute('autocomplete', 'one-time-code')
    // Sem uma restrição numérica: recuperação usa Base32 e precisa de letras no celular.
    expect(codigo.getAttribute('inputmode') ?? 'text').toBe('text')
    await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
    expect(r.falsa.chamadas('DELETE /me')).toBe(0)
    await r.usuario.type(codigo, prova)
    await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
    expect(await screen.findByText('Sua conta foi excluída.')).toBeInTheDocument()
    expect(r.falsa.corpos('DELETE /me')).toEqual([{ password: SENHA, totp_code: prova }])
  })

  it('204 encerra localmente, limpa o cache, avisa no login e libera o e-mail', async () => {
    const r = await renderizarPainel('/settings')
    r.cliente.setQueryData(['dado-anterior'], { email: 'privado' })
    const d = await confirmar(r)
    await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
    expect(await screen.findByText('Sua conta foi excluída.')).toBeInTheDocument()
    expect(r.router.state.location.pathname).toBe('/login')
    expect(r.sessao.estado()).toBe('anonimo')
    expect(r.cliente.getQueryData(['dado-anterior'])).toBeUndefined()
    expect(r.cliente.getQueryData(['me'])).toBeUndefined()
    expect(r.falsa.chamadas('POST /auth/logout')).toBe(0)
    expect(r.falsa.estado.cadastro.contas.size).toBe(0)
  })

  it('credencial incorreta não renova, apaga as provas e fechar/reabrir não as retém', async () => {
    const r = await renderizarPainel('/settings', { antes: (f) => { f.estado.totpLigado = true } })
    const d = await confirmar(r, 'senha incorreta')
    await r.usuario.type(d.getByLabelText('Código do autenticador'), TOTP_OK)
    const refresh = r.falsa.chamadas('POST /auth/refresh')
    await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
    expect(await d.findByRole('alert')).toHaveTextContent('Senha ou código incorretos.')
    expect(r.falsa.chamadas('POST /auth/refresh')).toBe(refresh)
    expect(d.getByLabelText('Senha da conta')).toHaveValue('')
    expect(d.getByLabelText('Código do autenticador')).toHaveValue('')
    await r.usuario.click(d.getByRole('button', { name: 'Cancelar' }))
    const novo = await abrir(r)
    expect(await novo.findByLabelText('Senha da conta')).toHaveValue('')
  })

  it.each(['account_deletion_blocked', 'operator_account', 'discord_link_active'] as const)('409 %s explica e retira as provas', async (code) => {
    const r = await renderizarPainel('/settings')
    const d = await confirmar(r)
    r.falsa.estado.forcar.set('DELETE /me', { status: 409, code })
    await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
    const alerta = await d.findByRole('alert')
    expect(alerta).toHaveTextContent(code === 'discord_link_active' ? /Discord.*remoção/ : code === 'operator_account' ? /operador/ : /titularidade/)
    expect(alerta).toHaveFocus()
    expect(d.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
    expect(d.queryByRole('button', { name: 'Excluir minha conta' })).not.toBeInTheDocument()
    expect(r.sessao.estado()).toBe('autenticado')
  })

  it('429 mostra prazo e o envio em voo não se duplica nem fecha', async () => {
    const r = await renderizarPainel('/settings')
    const d = await confirmar(r)
    const p = portao()
    let chamadas = 0
    servidor.use(http.delete('*/api/v1/me', async () => { chamadas++; await p.aberto; return HttpResponse.json({ error: { code: 'rate_limited' } }, { status: 429, headers: { 'Retry-After': '90' } }) }))
    try {
      const botao = d.getByRole('button', { name: 'Excluir minha conta' })
      fireEvent.click(botao)
      fireEvent.click(botao)
      await waitFor(() => expect(chamadas).toBe(1))
      await r.usuario.keyboard('{Escape}')
      expect(screen.getByRole('dialog')).toBeInTheDocument()
      p.soltar()
      expect(await d.findByRole('alert')).toHaveTextContent('2 minutos')
      expect(chamadas).toBe(1)
    } finally { p.soltar() }
  })
})


it('Cancelar recebe foco, Esc fecha, devolve o foco e limpa as provas', async () => {
  const r = await renderizarPainel('/settings')
  const botao = await screen.findByRole('button', { name: 'Excluir conta' })
  const d = await confirmar(r)
  await r.usuario.click(d.getByRole('button', { name: 'Cancelar' }))
  expect(botao).toHaveFocus()
  const reaberto = await abrir(r)
  expect(reaberto.getByRole('button', { name: 'Cancelar' })).toHaveFocus()
  await r.usuario.keyboard('{Escape}')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(botao).toHaveFocus()
  const novo = await abrir(r)
  expect(await novo.findByLabelText('Senha da conta')).toHaveValue('')
})

it('sessão encerrada durante a prévia não repovoa o cache da conta', async () => {
  const r = await renderizarPainel('/settings')
  const p = portao()
  let chegou = false
  servidor.use(http.get('*/api/v1/me/deletion-preview', async () => { chegou = true; await p.aberto; return HttpResponse.json(previaDaExclusao()) }))
  try {
    await abrir(r)
    await waitFor(() => expect(chegou).toBe(true))
    await act(async () => { r.sessao.encerrar('saiu') })
    await act(async () => { p.soltar(); await new Promise((resolve) => setTimeout(resolve, 10)) })
    expect(r.cliente.getQueryData(['me', 'deletion-preview'])).toBeUndefined()
    expect(screen.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
  } finally { p.soltar() }
})

it('401 de sessão remove o diálogo e suas credenciais', async () => {
  const r = await renderizarPainel('/settings')
  const d = await confirmar(r)
  r.falsa.estado.familiaRevogada = true
  await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
  expect(await screen.findByText('Sua sessão terminou. Entre de novo.')).toBeInTheDocument()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
  expect(r.falsa.chamadas('DELETE /me')).toBe(0)
})

it('2FA ativado com o diálogo aberto pede o código antes de gastar uma prova', async () => {
  const r = await renderizarPainel('/settings')
  const d = await confirmar(r)
  r.falsa.estado.totpLigado = true
  await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
  expect(await d.findByRole('alert')).toHaveTextContent('A verificação em duas etapas foi ativada.')
  expect(d.getByLabelText('Código do autenticador')).toBeInTheDocument()
  expect(d.getByLabelText('Senha da conta')).toHaveValue('')
  expect(r.falsa.chamadas('DELETE /me')).toBe(0)
})

it('200 inesperado não anuncia exclusão nem encerra a sessão', async () => {
  const r = await renderizarPainel('/settings')
  const d = await confirmar(r)
  servidor.use(http.delete('*/api/v1/me', () => HttpResponse.json({ sucesso: true })))
  await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
  expect(await d.findByRole('alert')).toHaveTextContent('O servidor respondeu algo inesperado.')
  expect(r.sessao.estado()).toBe('autenticado')
  expect(r.router.state.location.pathname).toBe('/settings')
  expect(d.getByLabelText('Senha da conta')).toHaveValue('')
})


it('uma prévia antiga não autoriza excluir quando a releitura falha', async () => {
  const r = await renderizarPainel('/settings')
  const d = await confirmar(r)
  await r.usuario.click(d.getByRole('button', { name: 'Cancelar' }))
  r.falsa.estado.forcar.set('GET /me/deletion-preview', { status: 500, code: 'internal_error' })
  const nova = await abrir(r)
  expect(await nova.findByRole('alert')).toHaveTextContent('Erro interno')
  expect(nova.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
  expect(nova.queryByRole('button', { name: 'Excluir minha conta' })).not.toBeInTheDocument()
})


async function conferirBloqueioDoDiscord(r: Awaited<ReturnType<typeof renderizarPainel>>) {
  // A senha errada torna visível qualquer consumo indevido de uma prova:
  // HasLink no backend recusa antes de reservar/verificar as credenciais.
  const d = await confirmar(r, 'senha incorreta')
  await r.usuario.click(d.getByRole('button', { name: 'Excluir minha conta' }))
  expect(await d.findByRole('alert')).toHaveTextContent('Desvincule a conta do Discord e aguarde a remoção')
  expect(r.falsa.estado.provasErradas.get(r.falsa.estado.familia) ?? 0).toBe(0)
  expect(r.falsa.chamadas('DELETE /me')).toBe(1)
  expect(r.sessao.estado()).toBe('autenticado')
  expect(d.queryByLabelText('Senha da conta')).not.toBeInTheDocument()
  return d
}

it.each(['awaiting_member', 'awaiting_screening', 'role_pending', 'confirmed', 'removal_pending', 'paused'] as const)(
  'o vínculo Discord em %s bloqueia excluir antes de gastar provas', async (state) => {
    const r = await renderizarPainel('/settings', { antes: (f) => { f.estado.discord = discordStatus({ state }) } })
    await conferirBloqueioDoDiscord(r)
    expect(r.falsa.estado.discord.state).toBe(state)
  },
)

it('o vínculo Discord oculto com a função desligada continua bloqueando excluir', async () => {
  const r = await renderizarPainel('/settings', { antes: (f) => {
    f.estado.discord = discordStatus({ enabled: false, state: 'unavailable', invite_url: '' })
    f.estado.vinculoDiscordAtivo = true
  } })
  await conferirBloqueioDoDiscord(r)
  expect(r.falsa.estado.vinculoDiscordAtivo).toBe(true)
})

it('desvincular Discord mantém o bloqueio até a remoção terminar', async () => {
  const r = await renderizarPainel('/settings', { antes: (f) => { f.estado.discord = discordStatus({ state: 'confirmed' }) } })
  await expect(r.api.desvincularDiscord()).resolves.toMatchObject({ state: 'removal_pending' })
  const bloqueado = await conferirBloqueioDoDiscord(r)
  await r.usuario.click(bloqueado.getByRole('button', { name: 'Cancelar' }))
  // O reconciliador terminou a remoção: o backend já não tem linha de vínculo.
  r.falsa.estado.discord = discordStatus({ state: 'unlinked' })
  const livre = await confirmar(r)
  await r.usuario.click(livre.getByRole('button', { name: 'Excluir minha conta' }))
  expect(await screen.findByText('Sua conta foi excluída.')).toBeInTheDocument()
})
