import { act, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { PROJETO_PADRAO } from '@/test/api-falsa'
import { renderizarPainel } from '@/test/renderizar'

describe('página inicial pública', () => {
  it('em / sem sessão, exibe a página inicial com links para criar conta e entrar', async () => {
    const { router } = await renderizarPainel('/', { logado: false })
    expect(await screen.findByRole('heading', { name: 'Saiba antes quando um serviço sair do ar.', level: 1 })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/')

    const linksCadastro = screen.getAllByRole('link', { name: /Criar conta/ })
    expect(linksCadastro.length).toBeGreaterThanOrEqual(2)
    for (const link of linksCadastro) {
      expect(link).toHaveAttribute('href', '/signup')
    }

    const linksLogin = screen.getAllByRole('link', { name: /Entrar/ })
    expect(linksLogin.length).toBeGreaterThanOrEqual(2)
    for (const link of linksLogin) {
      expect(link).toHaveAttribute('href', '/login')
    }
  })

  it('oculta links de cadastro, termos e privacidade quando signup-config está desligado', async () => {
    await renderizarPainel('/', {
      logado: false,
      antes: (falsa) => {
        falsa.estado.cadastro.habilitado = false
      },
    })
    expect(await screen.findByRole('heading', { name: 'Saiba antes quando um serviço sair do ar.', level: 1 })).toBeInTheDocument()

    await waitFor(() => {
      expect(screen.queryByRole('link', { name: /Criar conta/ })).not.toBeInTheDocument()
    })
    expect(screen.queryByRole('link', { name: 'Termos de Uso' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Política de Privacidade' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: /Entrar/ }).length).toBeGreaterThanOrEqual(2)
  })

  it('alterna as três visualizações da prévia por clique e teclado', async () => {
    const { usuario } = await renderizarPainel('/', { logado: false })
    await screen.findByRole('heading', { name: 'Saiba antes quando um serviço sair do ar.', level: 1 })

    const abaHttp = screen.getByRole('radio', { name: 'Monitores' })
    const abaHeartbeats = screen.getByRole('radio', { name: 'Heartbeats' })
    const abaStatus = screen.getByRole('radio', { name: 'Status' })

    expect(abaHttp).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByText('API de pagamentos')).toBeInTheDocument()

    await usuario.click(abaHeartbeats)
    expect(abaHeartbeats).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByText('Backup noturno do Postgres')).toBeInTheDocument()
    expect(screen.queryByText('API de pagamentos')).not.toBeInTheDocument()

    abaHeartbeats.focus()
    await usuario.keyboard('{ArrowRight}')
    expect(abaStatus).toHaveAttribute('aria-checked', 'true')
    expect(abaStatus).toHaveFocus()
    expect(screen.getByText('Todos os sistemas no ar')).toBeInTheDocument()
    expect(screen.queryByText('Backup noturno do Postgres')).not.toBeInTheDocument()

    await usuario.keyboard('{ArrowRight}')
    expect(abaHttp).toHaveAttribute('aria-checked', 'true')
    expect(abaHttp).toHaveFocus()
    expect(screen.getByText('API de pagamentos')).toBeInTheDocument()
  })

  it('em / autenticado, redireciona direto para o painel do projeto', async () => {
    const { router } = await renderizarPainel('/')
    expect(await screen.findByRole('heading', { name: 'Painel', level: 1 })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe(`/projects/${PROJETO_PADRAO}/`)
    expect(screen.queryByRole('heading', { name: 'Saiba antes quando um serviço sair do ar.' })).not.toBeInTheDocument()
  })

  it('quando a sessão expira, redireciona para /login com o motivo em vez de mostrar a página inicial', async () => {
    const { sessao, router } = await renderizarPainel('/')
    await screen.findByRole('heading', { name: 'Painel', level: 1 })

    await act(async () => {
      sessao.encerrar('expirou')
    })

    const titulo = await screen.findByRole('heading', { name: 'Entrar no StillOn', level: 1 })
    expect(titulo).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/login')
    expect(titulo).toHaveAccessibleDescription('Sua sessão terminou. Entre de novo.')
  })
})
