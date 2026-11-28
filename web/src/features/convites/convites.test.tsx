import { act, cleanup, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { EMAIL, type ApiFalsa } from '@/test/api-falsa'
import { renderizarPainel } from '@/test/renderizar'
import { servidor } from '@/test/setup'
import { CHAVE_DO_CONVITE, esquecerConvite } from './CapturaDoConvite'

// O aceite do convite pelo link do e-mail (Task 14 do PR 4.4b): /invite lê o
// token do fragmento, guarda no sessionStorage e segue para /invite/accept,
// que fica atrás do login e só aceita no clique.

// As URLs de todas as requisições: o token do convite nunca vai numa URL.
const urls: string[] = []
const anotar = ({ request }: { request: Request }) => {
  urls.push(request.url)
}

beforeEach(() => {
  urls.length = 0
  servidor.events.on('request:start', anotar)
})
afterEach(() => {
  servidor.events.removeListener('request:start', anotar)
  esquecerConvite()
  sessionStorage.clear()
  vi.restoreAllMocks()
})

// Um projeto de outro titular com um convite pendente para `email`; o token
// é o que o e-mail levaria.
function prepararConvite(email = EMAIL) {
  const ref = { token: '', projeto: '' }
  return {
    ref,
    antes: (falsa: ApiFalsa) => {
      const alheio = falsa.criarProjetoAlheio('Aurora')
      ref.projeto = alheio.projeto.id
      ref.token = falsa.adicionarConvite(alheio.projeto.id, { email, role: 'member' })
    },
  }
}

const SEM_TOKEN_NA_URL = (token: string) => expect(urls.filter((u) => u.includes(token))).toEqual([])

describe('captura do link', () => {
  it('guarda o token, limpa o fragmento e segue para /invite/accept', async () => {
    await renderizarPainel('/invite#token=abc', { navegador: true })
    expect(await screen.findByRole('heading', { name: 'Aceitar convite', level: 1 })).toBeInTheDocument()
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBe('abc')
    expect(window.location.hash).toBe('')
    expect(window.location.pathname).toBe('/invite/accept')
    expect(window.location.href).not.toContain('abc')
    SEM_TOKEN_NA_URL('abc')
  })

  it('sem sessão, cai no login com next=/invite/accept e o token fora da query', async () => {
    await renderizarPainel('/invite#token=abc', { navegador: true, logado: false })
    expect(await screen.findByRole('heading', { name: 'Entrar no StillOn' })).toBeInTheDocument()
    expect(window.location.pathname).toBe('/login')
    expect(window.location.search).toBe('?next=%2Finvite%2Faccept')
    expect(window.location.href).not.toContain('abc')
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBe('abc')
    SEM_TOKEN_NA_URL('abc')
  })

  it('recarregar /invite/accept mantém o token', async () => {
    const { ref, antes } = prepararConvite()
    // A primeira carga guarda; a segunda é o F5, com o módulo esquecido.
    const primeira = await renderizarPainel('/login', { navegador: true, antes })
    await act(() => primeira.router.navigate(`/invite#token=${ref.token}`))
    await screen.findByRole('heading', { name: 'Aceitar convite', level: 1 })
    cleanup()
    const { falsa, usuario } = await renderizarPainel('/invite/accept', { navegador: true, antes })
    // A falsa nova gravou o mesmo token (mesma sequência).
    await usuario.click(await screen.findByRole('button', { name: 'Aceitar convite' }))
    await screen.findByRole('heading', { name: 'Painel', level: 1 })
    expect(falsa.corpos('POST /invitations/accept')).toEqual([{ token: ref.token }])
    SEM_TOKEN_NA_URL(ref.token)
  })

  it('sem sessionStorage, segue com o token na memória e avisa para não recarregar', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('cheio', 'QuotaExceededError')
    })
    const { ref, antes } = prepararConvite()
    const { falsa, router, usuario } = await renderizarPainel('/login', { navegador: true, antes })
    await act(() => router.navigate(`/invite#token=${ref.token}`))
    await screen.findByRole('heading', { name: 'Aceitar convite', level: 1 })
    expect(screen.getByText('Não recarregue esta página: o navegador não guardou o convite.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Aceitar convite' }))
    await screen.findByRole('heading', { name: 'Painel', level: 1 })
    expect(falsa.corpos('POST /invitations/accept')).toEqual([{ token: ref.token }])
  })
})

describe('tela de aceite', () => {
  it('mostra a conta da sessão e não aceita sozinha', async () => {
    sessionStorage.setItem(CHAVE_DO_CONVITE, 'abc')
    const { falsa } = await renderizarPainel('/invite/accept')
    await screen.findByRole('heading', { name: 'Aceitar convite', level: 1 })
    const main = screen.getByRole('main')
    expect(main).toHaveTextContent(`Você está entrando como ${EMAIL}.`)
    expect(main).toHaveTextContent('Ao aceitar, o projeto aparece no seu painel com o papel definido por quem convidou.')
    expect(within(main).getByText(/Não é esta conta\?/)).toBeInTheDocument()
    expect(within(main).getByRole('button', { name: 'Entrar com outra conta' })).toBeInTheDocument()
    // Sem as abas do painel: o cartão do login (D6-5 B).
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
    expect(falsa.chamadas('POST /invitations/accept')).toBe(0)
  })

  it('clique duplo em "Aceitar convite" manda um POST só', async () => {
    const { ref, antes } = prepararConvite()
    const { falsa, usuario } = await renderizarPainel('/invite/accept', {
      antes: (f) => {
        antes(f)
        sessionStorage.setItem(CHAVE_DO_CONVITE, ref.token)
      },
    })
    // A resposta demora: o segundo clique chega com o primeiro em voo.
    servidor.use(
      http.post('*/api/v1/invitations/accept', async () => {
        await new Promise((ok) => setTimeout(ok, 50))
        return undefined
      }),
    )
    await usuario.dblClick(await screen.findByRole('button', { name: 'Aceitar convite' }))
    await screen.findByRole('heading', { name: 'Painel', level: 1 })
    expect(falsa.chamadas('POST /invitations/accept')).toBe(1)
  })

  it('no sucesso, apaga o token, avisa e abre o projeto', async () => {
    const { ref, antes } = prepararConvite()
    const { usuario } = await renderizarPainel('/invite/accept', {
      navegador: true,
      antes: (f) => {
        antes(f)
        sessionStorage.setItem(CHAVE_DO_CONVITE, ref.token)
      },
    })
    await usuario.click(await screen.findByRole('button', { name: 'Aceitar convite' }))
    await screen.findByRole('heading', { name: 'Painel', level: 1 })
    expect(window.location.pathname).toBe(`/projects/${ref.projeto}/`)
    expect(screen.getByRole('button', { name: /^Projeto:/ })).toHaveAccessibleName('Projeto: Aurora')
    expect(await screen.findByText('Você entrou em Aurora.')).toBeInTheDocument()
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBeNull()
    SEM_TOKEN_NA_URL(ref.token)
  })

  it('token_invalid mostra "Convite indisponível"', async () => {
    sessionStorage.setItem(CHAVE_DO_CONVITE, 'abc')
    const { usuario } = await renderizarPainel('/invite/accept')
    await usuario.click(await screen.findByRole('button', { name: 'Aceitar convite' }))
    expect(await screen.findByRole('heading', { name: 'Convite indisponível', level: 1 })).toBeInTheDocument()
    const main = screen.getByRole('main')
    expect(main).toHaveTextContent('Este convite venceu, já foi usado ou foi revogado.')
    expect(main).toHaveTextContent('Peça um convite novo a quem convidou você. Cada convite vale por 7 dias e funciona uma vez.')
    expect(within(main).getByRole('link', { name: 'Ir para o painel' })).toHaveAttribute('href', '/')
    expect(within(main).queryByRole('button', { name: 'Aceitar convite' })).not.toBeInTheDocument()
    // O token morto sai: voltar ao aceite na mesma aba não mostra o "pronto".
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBeNull()
    cleanup()
    await renderizarPainel('/invite/accept')
    expect(await screen.findByRole('heading', { name: 'Convite indisponível', level: 1 })).toBeInTheDocument()
  })

  it('invitation_other_account mostra a tela de outra conta, e o Sair leva ao login com o token guardado', async () => {
    const { ref, antes } = prepararConvite('outra@exemplo.com')
    const { sessao, usuario } = await renderizarPainel('/invite/accept', {
      navegador: true,
      antes: (f) => {
        antes(f)
        sessionStorage.setItem(CHAVE_DO_CONVITE, ref.token)
      },
    })
    await usuario.click(await screen.findByRole('button', { name: 'Aceitar convite' }))
    expect(await screen.findByRole('heading', { name: 'Convite de outro e-mail', level: 1 })).toBeInTheDocument()
    const main = screen.getByRole('main')
    expect(main).toHaveTextContent(`Você entrou como ${EMAIL}, mas o convite foi enviado para outro endereço.`)
    expect(main).toHaveTextContent('Saia e entre com a conta do e-mail que recebeu o convite.')
    expect(within(main).getByRole('link', { name: 'Ir para o painel' })).toHaveAttribute('href', '/')
    const sair = vi.spyOn(sessao, 'sair')
    await usuario.click(within(main).getByRole('button', { name: 'Sair e entrar com outra conta' }))
    expect(await screen.findByRole('heading', { name: 'Entrar no StillOn' })).toBeInTheDocument()
    expect(sair).toHaveBeenCalledTimes(1)
    expect(window.location.search).toBe('?next=%2Finvite%2Faccept')
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBe(ref.token)
  })

  it('"Entrar com outra conta" sai e volta ao login com next=/invite/accept', async () => {
    sessionStorage.setItem(CHAVE_DO_CONVITE, 'abc')
    const { sessao, usuario } = await renderizarPainel('/invite/accept', { navegador: true })
    const sair = vi.spyOn(sessao, 'sair')
    await usuario.click(await screen.findByRole('button', { name: 'Entrar com outra conta' }))
    expect(await screen.findByRole('heading', { name: 'Entrar no StillOn' })).toBeInTheDocument()
    expect(sair).toHaveBeenCalledTimes(1)
    expect(window.location.search).toBe('?next=%2Finvite%2Faccept')
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBe('abc')
  })

  it('429 mostra o prazo do Retry-After e mantém o botão', async () => {
    sessionStorage.setItem(CHAVE_DO_CONVITE, 'abc')
    const { usuario } = await renderizarPainel('/invite/accept')
    servidor.use(
      http.post('*/api/v1/invitations/accept', () =>
        HttpResponse.json(
          { error: { code: 'rate_limited', message: '' }, trace_id: 't' },
          { status: 429, headers: { 'Retry-After': '120' } },
        ),
      ),
    )
    await usuario.click(await screen.findByRole('button', { name: 'Aceitar convite' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Muitas tentativas. Aguarde 2 minutos e tente de novo.')
    expect(screen.getByRole('button', { name: 'Aceitar convite' })).toBeInTheDocument()
    expect(sessionStorage.getItem(CHAVE_DO_CONVITE)).toBe('abc')
  })

  it('sem token guardado, mostra a tela do inválido e não manda POST', async () => {
    const { falsa } = await renderizarPainel('/invite/accept')
    expect(await screen.findByRole('heading', { name: 'Convite indisponível', level: 1 })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Aceitar convite' })).not.toBeInTheDocument()
    await waitFor(() => expect(falsa.chamadas('POST /invitations/accept')).toBe(0))
  })
})
