import { screen, waitFor, within } from '@testing-library/react'
import { http } from 'msw'
import { describe, expect, it } from 'vitest'
import type { PapelConhecido } from '@/lib/permissoes'
import { PROJETO_PADRAO, type ApiFalsa } from '@/test/api-falsa'
import { renderizarPainel } from '@/test/renderizar'
import { servidor } from '@/test/setup'
import '@/test/aquecer-estilos'

const MEMBROS = `/projects/${PROJETO_PADRAO}/members`

function comPapel(papel: PapelConhecido) {
  return (f: ApiFalsa) => {
    if (papel !== 'owner') f.definirPapel(PROJETO_PADRAO, papel)
  }
}

function semearAuditoria(f: ApiFalsa) {
  f.estado.auditoria.push(
    {
      id: 'audit-1',
      action: 'maintenance.created',
      entity: 'maintenance_window',
      entity_id: 'mw-12345678',
      actor_type: 'api_key',
      actor_email: null,
      api_key_id: 'key-1',
      api_key_name: 'Deploy CI',
      api_key_prefix: 'stillon_pk_abcd',
      at: '2026-12-07T08:00:00Z',
    },
    {
      id: 'audit-2',
      action: 'target.created',
      entity: 'target',
      entity_id: 'tgt-87654321',
      actor_type: 'user',
      actor_email: 'dono@exemplo.com',
      api_key_id: null,
      api_key_name: null,
      api_key_prefix: null,
      at: '2026-12-07T07:55:00Z',
    },
  )
}

describe('seção de auditoria do projeto', () => {
  it.each<PapelConhecido>(['owner', 'manager'])(
    '%s vê a auditoria com selo de API Key e Sessão humana',
    async (papel) => {
      await renderizarPainel(MEMBROS, {
        antes: (f) => {
          comPapel(papel)(f)
          semearAuditoria(f)
        },
      })

      const secao = await screen.findByRole('region', { name: 'Auditoria' })
      const tabela = await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })
      expect(within(tabela).getByText('Manutenção criada')).toBeInTheDocument()
      expect(within(tabela).getByText('Alvo criado')).toBeInTheDocument()
      expect(within(tabela).getByText('API Key')).toBeInTheDocument()
      expect(within(tabela).getByText(/Deploy CI \(stillon_pk_abcd…\)/)).toBeInTheDocument()
      expect(within(tabela).getByText('Sessão')).toBeInTheDocument()
      expect(within(tabela).getByText('dono@exemplo.com')).toBeInTheDocument()
    },
  )

  it.each<PapelConhecido>(['member', 'viewer'])(
    '%s não vê a seção de auditoria e não dispara GET /audit-logs',
    async (papel) => {
      const { falsa } = await renderizarPainel(MEMBROS, { antes: comPapel(papel) })
      await screen.findByRole('list', { name: 'Pessoas da equipe' })
      expect(screen.queryByRole('region', { name: 'Auditoria' })).not.toBeInTheDocument()
      expect(falsa.chamadas('GET /projects/:projectId/audit-logs')).toBe(0)
    },
  )

  it('filtra por entidade e ação e limpa os filtros', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, { antes: semearAuditoria })
    const secao = await screen.findByRole('region', { name: 'Auditoria' })
    await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })

    await usuario.selectOptions(within(secao).getByLabelText('Entidade'), 'target')
    const tabelaFiltrada = await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })
    await waitFor(() => expect(within(tabelaFiltrada).queryByText('Manutenção criada')).not.toBeInTheDocument())
    expect(within(tabelaFiltrada).getByText('Alvo criado')).toBeInTheDocument()

    await usuario.selectOptions(within(secao).getByLabelText('Ação'), 'maintenance.created')
    expect(await within(secao).findByText('Nenhum evento encontrado')).toBeInTheDocument()

    await usuario.click(within(secao).getByRole('button', { name: 'Limpar filtros' }))
    const tabelaCompleta = await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })
    expect(within(tabelaCompleta).getByText('Manutenção criada')).toBeInTheDocument()
    expect(within(tabelaCompleta).getByText('Alvo criado')).toBeInTheDocument()
  })

  it('pagina com cursor ao clicar em Carregar mais', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: (f) => {
        for (let i = 1; i <= 25; i++) {
          f.estado.auditoria.push({
            id: `audit-${i}`,
            action: 'target.updated',
            entity: 'target',
            entity_id: `tgt-${i}`,
            actor_type: 'user',
            actor_email: `user${i}@exemplo.com`,
            api_key_id: null,
            api_key_name: null,
            api_key_prefix: null,
            at: `2026-12-07T08:${String(25 - i).padStart(2, '0')}:00Z`,
          })
        }
      },
    })

    const secao = await screen.findByRole('region', { name: 'Auditoria' })
    const tabela = await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })
    expect(within(tabela).getAllByRole('row')).toHaveLength(21) // cabeçalho + 20 linhas

    const botao = within(secao).getByRole('button', { name: 'Carregar mais' })
    await usuario.click(botao)

    await waitFor(() => expect(within(tabela).getAllByRole('row')).toHaveLength(26)) // cabeçalho + 25 linhas
    expect(within(secao).queryByRole('button', { name: 'Carregar mais' })).not.toBeInTheDocument()
  })

  it('exibe estado vazio quando não há eventos', async () => {
    await renderizarPainel(MEMBROS)
    const secao = await screen.findByRole('region', { name: 'Auditoria' })
    expect(await within(secao).findByText('Nenhum evento registrado')).toBeInTheDocument()
  })

  it('exibe carregamento e recupera de erro ao tentar de novo', async () => {
    let liberar!: () => void
    const bloqueio = new Promise<void>((r) => {
      liberar = r
    })
    const { falsa, usuario } = await renderizarPainel(MEMBROS, {
      antes: (f) => {
        semearAuditoria(f)
        f.estado.forcar.set('GET /projects/:projectId/audit-logs', { status: 500, code: 'internal_error' })
        servidor.use(
          http.get(
            '/api/v1/projects/:projectId/audit-logs',
            async () => {
              await bloqueio
              return undefined
            },
            { once: true },
          ),
        )
      },
    })

    const secao = await screen.findByRole('region', { name: 'Auditoria' })
    expect(within(secao).getByText('Carregando…')).toBeInTheDocument()

    liberar()
    expect(await within(secao).findByRole('alert')).toBeInTheDocument()

    falsa.estado.forcar.delete('GET /projects/:projectId/audit-logs')
    await usuario.click(within(secao).getByRole('button', { name: 'Tentar de novo' }))
    const tabela = await within(secao).findByRole('table', { name: 'Registros de auditoria do projeto' })
    expect(within(tabela).getByText('Manutenção criada')).toBeInTheDocument()
  })
})
