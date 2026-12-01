import { act, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { lembrarProjeto } from '@/app/escolher-projeto'
import { chaves, INTERVALO_PENDENTE_MS } from '@/lib/api/consultas'
import type { DiscordStatus } from '@/lib/api/schemas'
import { discordStatus } from '@/test/fixtures'
import { renderizarPainel } from '@/test/renderizar'
import { navegacaoDiscord } from './SecaoDiscord'

const DATA = '2026-11-28T12:30:15.123Z'
const URL_OAUTH = 'https://discord.com/oauth2/authorize?client_id=publico&state=teste'
const estados = [
  ['unavailable', 'Integração indisponível.', []],
  ['unlinked', 'Nenhuma conta Discord vinculada.', ['Vincular Discord']],
  ['awaiting_member', 'Entre no servidor para receber o cargo.', ['Entrar no servidor', 'Verificar participação', 'Desvincular Discord']],
  ['awaiting_screening', 'Conclua a triagem no Discord.', ['Abrir o servidor', 'Verificar participação', 'Desvincular Discord']],
  ['role_pending', 'Aguardando a confirmação do cargo.', ['Verificar participação', 'Desvincular Discord']],
  ['confirmed', 'Cargo confirmado', ['Verificar participação', 'Desvincular Discord']],
  ['removal_pending', 'Remoção do cargo pendente.', []],
  ['paused', 'Ação temporariamente indisponível.', ['Tentar novamente', 'Desvincular Discord']],
] as const
async function montar(state: DiscordStatus['state'] = 'unlinked', extra: Partial<DiscordStatus> = {}) {
  const r = await renderizarPainel('/settings', { antes: (f) => {
    f.estado.discord = discordStatus({ state, enabled: state !== 'unavailable', ...extra })
  } })
  await waitFor(() => expect(r.falsa.chamadas('GET /me/discord')).toBeGreaterThan(0))
  return r
}
function secao() { return screen.getByRole('region', { name: 'Discord' }) }
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

describe('seção Discord', () => {
  it.each(estados)('%s mostra estado e ações concretas', async (state, texto, acoes) => {
    await montar(state, { display_name: 'Fulano', confirmed_at: DATA })
    expect(await within(secao()).findByText(texto)).toBeInTheDocument()
    expect(within(secao()).queryAllByText('Cargo confirmado')).toHaveLength(state === 'confirmed' ? 1 : 0)
    const botoes = within(secao()).queryAllByRole('button').map((b) => b.textContent)
    const links = within(secao()).queryAllByRole('link').filter((l) => l.textContent !== 'Configurar alertas em Canais').map((l) => l.textContent)
    expect([...botoes, ...links].sort()).toEqual([...acoes].sort())
    expect(within(secao()).getByRole('link', { name: 'Configurar alertas em Canais' })).toHaveAttribute('href', '/projects/proj-padrao/channels')
  })
  it.each([
    ['cancelled', 'A autorização foi cancelada. Vincule novamente quando quiser.'],
    ['expired', 'A autorização expirou. Inicie a vinculação novamente.'],
    ['failed', 'Não foi possível autorizar a conta. Inicie a vinculação novamente.'],
  ] as const)('orienta iniciar de novo após %s', async (last_result, texto) => {
    await montar('unlinked', { last_result })
    expect(await within(secao()).findByText(texto)).toBeInTheDocument()
  })
  it('TestNomeDeExibicaoRenderizaComoTexto', async () => {
    const nome = '<img src=x onerror=alert(1)>'
    await montar('confirmed', { display_name: nome })
    expect(await within(secao()).findByText(nome)).toBeInTheDocument()
    expect(secao().querySelector('img')).toBeNull()
  })
  it('só exibe data de confirmação no estado confirmado', async () => {
    await montar('role_pending', { confirmed_at: DATA })
    await within(secao()).findByText('Aguardando a confirmação do cargo.')
    expect(within(secao()).queryByText(/Última confirmação/)).not.toBeInTheDocument()
  })
  it.each(['confirmed', 'awaiting_member', 'awaiting_screening'] as const)('não apresenta retry_at em %s', async (state) => {
    await montar(state, { retry_at: DATA })
    await within(secao()).findByText(estados.find((e) => e[0] === state)![1])
    expect(within(secao()).queryByText(/Nova tentativa/)).not.toBeInTheDocument()
  })
  it('apresenta retry_at quando há trabalho pendente', async () => {
    await montar('role_pending', { retry_at: DATA })
    expect(await within(secao()).findByText(/Nova tentativa/)).toBeInTheDocument()
  })
  it.each(estados)('atualização automática de %s usa relógio de 4 segundos só nos pendentes', async (state, texto) => {
    const r = await montar(state)
    await within(secao()).findByText(texto)
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    await act(() => r.cliente.invalidateQueries({ queryKey: chaves.discord }))
    const antes = r.falsa.chamadas('GET /me/discord')
    await act(async () => { await vi.advanceTimersByTimeAsync(INTERVALO_PENDENTE_MS - 1) })
    expect(r.falsa.chamadas('GET /me/discord')).toBe(antes)
    await act(async () => { await vi.advanceTimersByTimeAsync(1) })
    const extras = state === 'role_pending' || state === 'removal_pending' ? 1 : 0
    await waitFor(() => expect(r.falsa.chamadas('GET /me/discord')).toBe(antes + extras))
    expect(INTERVALO_PENDENTE_MS).toBe(4000)
  })
  it('duplo clique em Vincular Discord inicia uma só autorização com a resposta presa', async () => {
    const ir = vi.spyOn(navegacaoDiscord, 'ir').mockImplementation(() => {})
    const r = await montar()
    let soltar!: () => void
    r.falsa.estado.esperaDiscordStart = new Promise<void>((resolve) => { soltar = resolve })
    try {
      await r.usuario.dblClick(await within(secao()).findByRole('button', { name: 'Vincular Discord' }))
      await waitFor(() => expect(r.falsa.chamadas('POST /me/discord/authorize')).toBe(1))
    } finally { soltar() }
    await waitFor(() => expect(ir).toHaveBeenCalledOnce())
  })
  it('navega para a autorização oficial validada', async () => {
    const ir = vi.spyOn(navegacaoDiscord, 'ir').mockImplementation(() => {})
    const r = await montar()
    r.falsa.estado.discordAuthorizationURL = URL_OAUTH
    await r.usuario.click(await within(secao()).findByRole('button', { name: 'Vincular Discord' }))
    await waitFor(() => expect(ir).toHaveBeenCalledExactlyOnceWith(URL_OAUTH))
  })
  it.each([
    'https://discord.com.evil.test/oauth2/authorize', 'https://discord.com@evil.test/oauth2/authorize',
    'https://usuario:senha@discord.com/oauth2/authorize', 'http://discord.com/oauth2/authorize',
    'https://discord.com:444/oauth2/authorize', 'https://discord.com:443/oauth2/authorize', 'https://discord.com/outro',
  ])('recusa URL de autorização %s', async (url) => {
    const ir = vi.spyOn(navegacaoDiscord, 'ir').mockImplementation(() => {})
    const r = await montar()
    r.falsa.estado.discordAuthorizationURL = url
    await r.usuario.click(await within(secao()).findByRole('button', { name: 'Vincular Discord' }))
    expect(await within(secao()).findByRole('alert')).toHaveTextContent('O servidor respondeu algo inesperado.')
    expect(ir).not.toHaveBeenCalled()
  })
  it.each([
    [{ status: 409, code: 'discord_already_linked' }, 'Conclua a remoção do vínculo atual antes de vincular novamente.'],
    [{ status: 403, code: 'email_not_verified' }, 'Confirme seu e-mail antes de vincular o Discord.'],
  ] as const)('orienta após %j', async (falha, texto) => {
    const r = await montar()
    r.falsa.estado.forcar.set('POST /me/discord/authorize', falha)
    await r.usuario.click(await within(secao()).findByRole('button', { name: 'Vincular Discord' }))
    expect(await within(secao()).findByRole('alert')).toHaveTextContent(texto)
  })
  it('check apresenta o role_pending do 202, sem presumir confirmação histórica', async () => {
    const r = await montar('confirmed', { confirmed_at: DATA })
    await r.usuario.click(await within(secao()).findByRole('button', { name: 'Verificar participação' }))
    expect(await within(secao()).findByText('Aguardando a confirmação do cargo.')).toBeInTheDocument()
    expect(within(secao()).queryByText('Cargo confirmado')).not.toBeInTheDocument()
    expect(r.falsa.chamadas('POST /me/discord/check')).toBe(1)
  })
  it('desvinculação pede confirmação pelo teclado e apresenta removal_pending do 202', async () => {
    const r = await montar('confirmed')
    const botao = await within(secao()).findByRole('button', { name: 'Desvincular Discord' })
    botao.focus()
    await r.usuario.keyboard('{Enter}')
    const dialogo = await screen.findByRole('alertdialog', { name: 'Desvincular Discord?' })
    expect(within(dialogo).getByText(/O cargo será removido/)).toBeInTheDocument()
    expect(within(dialogo).getByRole('button', { name: 'Cancelar' })).toHaveFocus()
    await r.usuario.keyboard('{Escape}')
    await waitFor(() => expect(botao).toHaveFocus())
    expect(r.falsa.chamadas('DELETE /me/discord')).toBe(0)
    await r.usuario.keyboard('{Enter}')
    await r.usuario.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Desvincular' }))
    expect(await within(secao()).findByText('Remoção do cargo pendente.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Discord' })).toHaveFocus())
    expect(r.falsa.chamadas('DELETE /me/discord')).toBe(1)
    expect(within(secao()).queryByText('Cargo confirmado')).not.toBeInTheDocument()
  })
  it('GET consulta sem iniciar, verificar ou remover vínculo', async () => {
    const r = await montar('confirmed')
    await within(secao()).findByText('Cargo confirmado')
    await act(() => r.cliente.refetchQueries({ queryKey: chaves.discord }))
    for (const rota of ['POST /me/discord/authorize', 'POST /me/discord/check', 'DELETE /me/discord']) expect(r.falsa.chamadas(rota)).toBe(0)
    expect(r.falsa.estado.discord.state).toBe('confirmed')
  })
  it('logout apaga a consulta Discord da conta', async () => {
    const r = await montar('confirmed')
    await within(secao()).findByText('Cargo confirmado')
    expect(chaves.discord).toEqual(['me', 'discord'])
    expect(r.cliente.getQueryData(chaves.discord)).toMatchObject({ state: 'confirmed' })
    await r.usuario.click(screen.getByRole('button', { name: 'Sair' }))
    await waitFor(() => expect(r.sessao.estado()).toBe('anonimo'))
    expect(r.cliente.getQueryData(chaves.discord)).toBeUndefined()
  })
  it('a resposta do check após o logout não repovoa o cache da conta', async () => {
    const r = await montar('confirmed')
    await within(secao()).findByText('Cargo confirmado')
    let soltar!: (d: DiscordStatus) => void
    const resposta = new Promise<DiscordStatus>((resolve) => { soltar = resolve })
    const verificar = vi.spyOn(r.api, 'verificarDiscord').mockReturnValue(resposta)
    await r.usuario.click(within(secao()).getByRole('button', { name: 'Verificar participação' }))
    expect(verificar).toHaveBeenCalledOnce()
    await r.usuario.click(screen.getByRole('button', { name: 'Sair' }))
    await waitFor(() => expect(r.sessao.estado()).toBe('anonimo'))
    await act(async () => { soltar(discordStatus({ state: 'role_pending' })); await resposta })
    expect(r.cliente.getQueryData(chaves.discord)).toBeUndefined()
  })
  it('a resposta da autorização após o logout não navega para o Discord', async () => {
    const ir = vi.spyOn(navegacaoDiscord, 'ir').mockImplementation(() => {})
    const r = await montar()
    await within(secao()).findByText('Nenhuma conta Discord vinculada.')
    let soltar!: (d: { authorization_url: string; expires_at: string }) => void
    const resposta = new Promise<{ authorization_url: string; expires_at: string }>((resolve) => { soltar = resolve })
    vi.spyOn(r.api, 'iniciarDiscord').mockReturnValue(resposta)
    await r.usuario.click(within(secao()).getByRole('button', { name: 'Vincular Discord' }))
    await r.usuario.click(screen.getByRole('button', { name: 'Sair' }))
    await waitFor(() => expect(r.sessao.estado()).toBe('anonimo'))
    await act(async () => { soltar({ authorization_url: URL_OAUTH, expires_at: DATA }); await resposta })
    expect(ir).not.toHaveBeenCalled()
  })
  it('CTA de alertas preserva o projeto lembrado e abre Canais', async () => {
    lembrarProjeto('proj-2')
    const r = await renderizarPainel('/settings', { antes: (f) => { f.criarProjeto('Clientes') } })
    const link = await within(secao()).findByRole('link', { name: 'Configurar alertas em Canais' })
    expect(link).toHaveAttribute('href', '/projects/proj-2/channels')
    await r.usuario.click(link)
    await waitFor(() => expect(r.router.state.location.pathname).toBe('/projects/proj-2/channels'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Canais de notificação' })).toBeInTheDocument()
  })
  it('CTA de alertas sem projeto orienta escolher ou criar um', async () => {
    await renderizarPainel('/settings', { antes: (f) => { f.estado.projetos = [] } })
    expect(within(secao()).getByRole('link', { name: 'Escolher ou criar projeto' })).toHaveAttribute('href', '/')
    expect(within(secao()).queryByRole('link', { name: 'Configurar alertas em Canais' })).not.toBeInTheDocument()
  })
  it('Discord fica entre 2FA e sessões e independe da consulta /me', async () => {
    const r = await montar()
    await within(secao()).findByText('Nenhuma conta Discord vinculada.')
    const titulos = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
    expect(titulos.indexOf('Verificação em duas etapas')).toBeLessThan(titulos.indexOf('Discord'))
    expect(titulos.indexOf('Discord')).toBeLessThan(titulos.indexOf('Sessões ativas'))
    r.falsa.estado.forcar.set('GET /me', { status: 500, code: 'internal_error' })
    await act(() => r.cliente.resetQueries({ queryKey: chaves.me, exact: true }))
    expect(secao()).toHaveTextContent('Nenhuma conta Discord vinculada.')
  })
})
