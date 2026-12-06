import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { PROJETO_PADRAO } from '@/test/api-falsa'
import { canal, heartbeat, itemDoResumo, pagina, projeto, resumoDeSLA } from '@/test/fixtures'
import { renderizarPainel } from '@/test/renderizar'

describe('FaixaDeSLA', () => {
  it('fica oculta quando o projeto não tem alvos HTTP (mesmo com heartbeats)', async () => {
    await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.estado.resumo = []
        falsa.estado.heartbeats = [heartbeat()]
      },
    })
    await screen.findByText('Backup noturno')
    expect(screen.queryByRole('region', { name: 'Resumo de SLA do projeto' })).not.toBeInTheDocument()
  })

  it('mostra uptime 24 h, 7 dias, 30 dias e P50 / P95 (24 h) em tabular-nums quando há alvos HTTP', async () => {
    await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.estado.resumo = [itemDoResumo()]
        falsa.estado.sla = resumoDeSLA({
          uptime_24h: 0.9993,
          uptime_7d: 0.9985,
          uptime_30d: 0.99999,
          p50_24h_ms: 84,
          p95_24h_ms: 312,
        })
      },
    })

    const faixa = await screen.findByRole('region', { name: 'Resumo de SLA do projeto' })
    expect(within(faixa).getByText('Uptime 24 h')).toBeInTheDocument()
    expect(within(faixa).getByText('99,93%')).toHaveClass('tabular-nums')
    expect(within(faixa).getByText('7 dias')).toBeInTheDocument()
    expect(within(faixa).getByText('99,85%')).toHaveClass('tabular-nums')
    expect(within(faixa).getByText('30 dias')).toBeInTheDocument()
    expect(within(faixa).getByText('99,99%')).toHaveClass('tabular-nums')
    expect(within(faixa).getByText('P50 / P95 (24 h)')).toBeInTheDocument()
    expect(within(faixa).getByText('84 ms / 312 ms')).toHaveClass('tabular-nums')
  })

  it('exibe travessão quando as métricas são nulas', async () => {
    await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.estado.resumo = [itemDoResumo({ state: 'unknown', last_checked_at: null, uptime_24h: null })]
        falsa.estado.sla = resumoDeSLA({
          targets_total: 1,
          targets_up: 0,
          open_incidents: 0,
          uptime_24h: null,
          uptime_7d: null,
          uptime_30d: null,
          p50_24h_ms: null,
          p95_24h_ms: null,
        })
      },
    })

    const faixa = await screen.findByRole('region', { name: 'Resumo de SLA do projeto' })
    expect(within(faixa).getAllByText('—')).toHaveLength(4)
  })
})

describe('OnboardingDoProjeto', () => {
  it('exibe os três passos quando não há alvos nem heartbeats e marca canal e página concluídos', async () => {
    await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.estado.resumo = []
        falsa.estado.heartbeats = []
        falsa.estado.canais = [canal({ status: 'verified' })]
        falsa.estado.paginas = [pagina({ published: true })]
      },
    })

    const guia = await screen.findByRole('region', { name: 'Guia inicial do projeto' })
    expect(within(guia).getByText('Primeiros passos')).toBeInTheDocument()
    expect(within(guia).getByText('Configure o básico do projeto (2 de 3 concluídos).')).toBeInTheDocument()
    expect(within(guia).getByRole('link', { name: 'Novo alvo HTTP' })).toHaveAttribute(
      'href',
      '/projects/proj-padrao/targets/new',
    )
    expect(within(guia).getByRole('link', { name: 'Novo heartbeat' })).toHaveAttribute(
      'href',
      '/projects/proj-padrao/heartbeats/new',
    )
    expect(within(guia).getByRole('link', { name: 'Abrir canais' })).toHaveAttribute(
      'href',
      '/projects/proj-padrao/channels',
    )
    expect(within(guia).getByRole('link', { name: 'Abrir página de status' })).toHaveAttribute(
      'href',
      '/projects/proj-padrao/status-pages',
    )
    expect(within(guia).getAllByText('Concluído')).toHaveLength(2)
  })

  it('some quando o projeto já tem alvo ou heartbeat', async () => {
    await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.estado.resumo = [itemDoResumo()]
      },
    })
    await screen.findByRole('heading', { level: 2, name: 'Tudo no ar.' })
    expect(screen.queryByRole('region', { name: 'Guia inicial do projeto' })).not.toBeInTheDocument()
  })

  it('permite dispensar o guia e persiste em localStorage por projectId', async () => {
    const r = await renderizarPainel('/', {
      antes: (falsa) => {
        falsa.criarProjeto('Secundário')
        falsa.estado.projetos[1]!.projeto = projeto({
          id: 'proj-sec',
          name: 'Secundário',
          is_default: false,
        })
      },
    })

    const guia = await screen.findByRole('region', { name: 'Guia inicial do projeto' })
    await r.usuario.click(within(guia).getByRole('button', { name: 'Dispensar guia' }))

    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Guia inicial do projeto' })).not.toBeInTheDocument(),
    )
    expect(localStorage.getItem(`stillon.onboarding.dispensado.${PROJETO_PADRAO}`)).toBe('1')
    expect(localStorage.getItem('stillon.onboarding.dispensado.proj-sec')).toBeNull()

    // Outro projeto que não foi dispensado continua exibindo o guia.
    await r.router.navigate('/projects/proj-sec')
    expect(await screen.findByRole('region', { name: 'Guia inicial do projeto' })).toBeInTheDocument()
  })
})
