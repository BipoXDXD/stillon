import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { PapelConhecido } from '@/lib/permissoes'
import { PROJETO_PADRAO, type ApiFalsa } from '@/test/api-falsa'
import { renderizarPainel } from '@/test/renderizar'
import '@/test/aquecer-estilos'

const MEMBROS = `/projects/${PROJETO_PADRAO}/members`

function comPapel(papel: PapelConhecido) {
  return (f: ApiFalsa) => {
    if (papel !== 'owner') f.definirPapel(PROJETO_PADRAO, papel)
  }
}

describe('seção de chaves de API por projeto', () => {
  it('Administrador cria chave, copia token único e revoga com confirmação', async () => {
    const { usuario } = await renderizarPainel(MEMBROS)

    const secao = await screen.findByRole('region', { name: 'Chaves de API' })
    expect(within(secao).getByText(PROJETO_PADRAO)).toBeInTheDocument()
    expect(within(secao).getByRole('link', { name: /Documentação OpenAPI/ })).toHaveAttribute('href', '/api/docs')

    await within(secao).findByText('Nenhuma chave de API ativa neste projeto.')

    await usuario.click(within(secao).getByRole('button', { name: 'Nova chave' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Nova chave de API' })
    await usuario.type(within(dialogo).getByLabelText('Nome da chave'), 'Terraform prod')
    await usuario.click(within(dialogo).getByRole('radio', { name: /Leitura e escrita/ }))
    await usuario.click(within(dialogo).getByRole('button', { name: 'Criar chave' }))

    // Token completo aparece uma única vez para cópia e item entra mascarado na lista.
    const avisoToken = await within(secao).findByRole('status')
    expect(avisoToken).toHaveTextContent(/stillon_pk_/)
    await usuario.click(within(avisoToken).getByRole('button', { name: 'Copiar token' }))
    expect(await navigator.clipboard.readText()).toMatch(/^stillon_pk_/)

    const lista = await within(secao).findByRole('list', { name: 'Chaves de API do projeto' })
    expect(within(lista).getByText('Terraform prod')).toBeInTheDocument()
    expect(within(lista).getByText('Leitura e escrita')).toBeInTheDocument()

    await usuario.click(within(lista).getByRole('button', { name: 'Revogar Terraform prod' }))
    const confirmacao = await screen.findByRole('alertdialog', { name: /Revogar a chave/ })
    await usuario.click(within(confirmacao).getByRole('button', { name: 'Revogar chave' }))

    await waitFor(() =>
      expect(within(secao).getByText('Nenhuma chave de API ativa neste projeto.')).toBeInTheDocument(),
    )
  })

  it('mostra erro de cota quando o projeto atinge o limite de 5 chaves', async () => {
    const { usuario, falsa } = await renderizarPainel(MEMBROS)
    for (let i = 1; i <= 5; i++) {
      falsa.estado.chavesAPI.push({
        id: `key-${i}`,
        project_id: PROJETO_PADRAO,
        name: `Chave ${i}`,
        prefix: `stillon_pk_000${i}`,
        scope: 'read',
        last_used_at: null,
        created_at: '2026-12-01T10:00:00Z',
      })
    }

    const secao = await screen.findByRole('region', { name: 'Chaves de API' })
    await usuario.click(within(secao).getByRole('button', { name: 'Nova chave' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Nova chave de API' })
    await usuario.type(within(dialogo).getByLabelText('Nome da chave'), 'Excedente')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Criar chave' }))

    expect(await within(dialogo).findByRole('alert')).toHaveTextContent(
      'Limite de chaves de API deste projeto atingido.',
    )
  })

  it.each<PapelConhecido>(['manager', 'member', 'viewer'])(
    '%s não vê a seção de chaves de API e não dispara GET /api-keys',
    async (papel) => {
      const { falsa } = await renderizarPainel(MEMBROS, { antes: comPapel(papel) })
      await screen.findByRole('list', { name: 'Pessoas da equipe' })
      expect(screen.queryByRole('region', { name: 'Chaves de API' })).not.toBeInTheDocument()
      expect(falsa.chamadas('GET /projects/:projectId/api-keys')).toBe(0)
    },
  )
})
