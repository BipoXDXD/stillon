import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import '@/features/alvos/PaginaDetalhe'
import '@/test/aquecer-estilos'
import { alvo, itemDoResumo } from '@/test/fixtures'
import { renderizarPainel } from '@/test/renderizar'
import { fasesDeLatencia } from './serie'

describe('fasesDeLatencia', () => {
  it('omite fases nulas e mantém a ordem DNS, TCP, TLS, TTFB', () => {
    expect(
      fasesDeLatencia({
        checked_at: '2026-09-24T11:00:00Z',
        status: 'up',
        latency_ms: 90,
        status_code: 200,
        error_kind: null,
        dns_ms: 8,
        tcp_ms: 14,
        tls_ms: null,
        ttfb_ms: 65,
      }),
    ).toEqual([
      { rotulo: 'DNS', ms: 8 },
      { rotulo: 'TCP', ms: 14 },
      { rotulo: 'TTFB', ms: 65 },
    ])
    expect(fasesDeLatencia(undefined)).toEqual([])
  })
})

describe('formulário com protocolo HTTP / TCP / DNS', () => {
  it('oculta campos HTTP quando TCP é selecionado e cadastra alvo TCP', async () => {
    const r = await renderizarPainel('/targets/new')
    await r.usuario.click(await screen.findByRole('radio', { name: 'TCP' }))

    expect(screen.getByLabelText('Endereço TCP')).toBeInTheDocument()
    expect(screen.queryByLabelText('Método')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Status HTTP esperado')).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Headers' })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Verificar o conteúdo da resposta' })).not.toBeInTheDocument()

    await r.usuario.type(screen.getByLabelText('Nome'), 'Postgres')
    await r.usuario.type(screen.getByLabelText('Endereço TCP'), 'tcp://db.exemplo.com:5432')
    await r.usuario.click(screen.getByRole('button', { name: 'Cadastrar' }))

    await waitFor(() => expect(r.falsa.corpos('POST /projects/:projectId/targets')).toHaveLength(1))
    expect(r.falsa.corpos('POST /projects/:projectId/targets')[0]).toEqual({
      kind: 'tcp',
      name: 'Postgres',
      url: 'tcp://db.exemplo.com:5432',
      interval_sec: 60,
      timeout_ms: 10000,
      enabled: true,
    })
    expect(await screen.findByText(/TCP · tcp:\/\/db\.exemplo\.com:5432/)).toBeInTheDocument()
  })

  it('mostra campos de DNS quando DNS é selecionado e cadastra alvo DNS', async () => {
    const r = await renderizarPainel('/targets/new')
    await r.usuario.click(await screen.findByRole('radio', { name: 'DNS' }))

    expect(screen.getByLabelText('Domínio DNS')).toBeInTheDocument()
    expect(screen.getByLabelText('Tipo de registro')).toBeInTheDocument()
    expect(screen.getByLabelText('Valor esperado (opcional)')).toBeInTheDocument()

    await r.usuario.type(screen.getByLabelText('Nome'), 'SPF')
    await r.usuario.type(screen.getByLabelText('Domínio DNS'), 'dns://exemplo.com')
    await r.usuario.selectOptions(screen.getByLabelText('Tipo de registro'), 'TXT')
    await r.usuario.type(screen.getByLabelText('Valor esperado (opcional)'), 'v=spf1 -all')
    await r.usuario.click(screen.getByRole('button', { name: 'Cadastrar' }))

    await waitFor(() => expect(r.falsa.corpos('POST /projects/:projectId/targets')).toHaveLength(1))
    expect(r.falsa.corpos('POST /projects/:projectId/targets')[0]).toEqual({
      kind: 'dns',
      name: 'SPF',
      url: 'dns://exemplo.com',
      interval_sec: 60,
      timeout_ms: 10000,
      enabled: true,
      dns_record_type: 'TXT',
      dns_expected: 'v=spf1 -all',
    })
  })
})

describe('selo discreto na tabela e breakdown de latência no detalhe', () => {
  it('mostra selo TCP e DNS na tabela, sem selo para HTTP', async () => {
    const r = await renderizarPainel('/')
    r.falsa.estado.resumo = [
      itemDoResumo({ id: 'h1', kind: 'http', name: 'Web API' }),
      itemDoResumo({ id: 't1', kind: 'tcp', name: 'Banco TCP' }),
      itemDoResumo({ id: 'd1', kind: 'dns', name: 'Zona DNS' }),
    ]
    await r.cliente.refetchQueries()

    const tabela = await screen.findByRole('table', { name: /^Monitores/ })
    const linhaWeb = within(tabela).getByRole('row', { name: /Web API/ })
    const linhaTCP = within(tabela).getByRole('row', { name: /Banco TCP/ })
    const linhaDNS = within(tabela).getByRole('row', { name: /Zona DNS/ })

    expect(within(linhaWeb).queryByText(/^http$/i)).not.toBeInTheDocument()
    expect(within(linhaTCP).getByText('tcp')).toBeInTheDocument()
    expect(within(linhaDNS).getByText('dns')).toBeInTheDocument()
  })

  it('exibe breakdown DNS · TCP · TLS · TTFB omitindo fases nulas e ocultando em checks legados', async () => {
    const r = await renderizarPainel('/targets/alvo-1')
    r.falsa.estado.alvos = [alvo()]
    r.falsa.estado.serie = {
      resolution: 'raw',
      items: [
        {
          checked_at: '2026-09-24T11:00:00Z',
          status: 'up',
          latency_ms: 95,
          status_code: 200,
          error_kind: null,
          dns_ms: 5,
          tcp_ms: 12,
          tls_ms: 28,
          ttfb_ms: 50,
        },
      ],
    }
    await r.cliente.refetchQueries()

    const breakdown = await screen.findByLabelText('Breakdown de latência')
    expect(breakdown).toHaveTextContent('DNS 5 ms · TCP 12 ms · TLS 28 ms · TTFB 50 ms')

    // Check legado sem breakdown não exibe a faixa.
    r.falsa.estado.serie = {
      resolution: 'raw',
      items: [
        {
          checked_at: '2026-09-24T11:01:00Z',
          status: 'up',
          latency_ms: 40,
          status_code: 200,
          error_kind: null,
        },
      ],
    }
    await r.cliente.refetchQueries()
    await waitFor(() => expect(screen.queryByLabelText('Breakdown de latência')).not.toBeInTheDocument())
  })
})
