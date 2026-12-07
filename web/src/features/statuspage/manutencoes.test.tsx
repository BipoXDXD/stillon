import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { alvo, manutencao } from '@/test/fixtures'
import { renderizarPainel } from '@/test/renderizar'

describe('janelas de manutenção na status page', () => {
  it('agenda janela para todos os alvos e para alvos específicos, publica update e cancela com confirmação', async () => {
    const r = await renderizarPainel('/status-pages')
    r.falsa.estado.alvos = [alvo(), alvo({ id: 'alvo-2', name: 'Banco' })]
    await r.cliente.refetchQueries()

    expect(await screen.findByText('Nenhuma manutenção agendada.')).toBeInTheDocument()

    await r.usuario.type(screen.getByLabelText('Título da manutenção'), 'Troca de certificado')
    fireEvent.change(screen.getByLabelText('Início'), { target: { value: '2026-09-24T13:00' } })
    fireEvent.change(screen.getByLabelText('Fim'), { target: { value: '2026-09-24T14:00' } })
    await r.usuario.type(screen.getByLabelText('Mensagem pública (opcional)'), 'Sem perda de requisições.')
    await r.usuario.click(screen.getByRole('radio', { name: 'Alvos específicos' }))
    await r.usuario.click(screen.getByRole('checkbox', { name: 'Banco' }))
    await r.usuario.click(screen.getByRole('button', { name: 'Agendar manutenção' }))

    await waitFor(() => expect(r.falsa.chamadas('POST /projects/:projectId/maintenances')).toBe(1))
    expect(r.falsa.corpos('POST /projects/:projectId/maintenances')[0]).toMatchObject({
      title: 'Troca de certificado',
      message: 'Sem perda de requisições.',
      scope: 'targets',
      target_ids: ['alvo-2'],
    })

    const item = (await screen.findByText('Troca de certificado')).closest('li') as HTMLElement
    expect(within(item).getByText(/Alvos: Banco/)).toBeInTheDocument()

    await r.usuario.click(within(item).getByRole('button', { name: 'Publicar atualização' }))
    await r.usuario.selectOptions(within(item).getByLabelText('Situação'), 'completed')
    await r.usuario.type(within(item).getByLabelText('Mensagem da atualização'), 'Concluída antes do previsto.')
    await r.usuario.click(within(item).getByRole('button', { name: 'Enviar atualização' }))

    await waitFor(() => expect(r.falsa.chamadas('POST /projects/:projectId/maintenances/:id/updates')).toBe(1))
    expect(await within(item).findByText(/Concluída antes do previsto\./)).toBeInTheDocument()

    await r.usuario.click(within(item).getByRole('button', { name: 'Cancelar manutenção' }))
    const dialogo = await screen.findByRole('alertdialog', { name: 'Cancelar manutenção?' })
    await r.usuario.click(within(dialogo).getByRole('button', { name: 'Cancelar manutenção' }))

    await waitFor(() => expect(r.falsa.chamadas('DELETE /projects/:projectId/maintenances/:id')).toBe(1))
    expect(await screen.findByText('Nenhuma manutenção agendada.')).toBeInTheDocument()
  }, 15_000)

  it('valida fim após início e alvos obrigatórios quando escopo é targets', async () => {
    const r = await renderizarPainel('/status-pages')
    r.falsa.estado.alvos = [alvo()]
    await r.cliente.refetchQueries()

    await r.usuario.type(await screen.findByLabelText('Título da manutenção'), 'Janela inválida')
    fireEvent.change(screen.getByLabelText('Início'), { target: { value: '2026-09-24T15:00' } })
    fireEvent.change(screen.getByLabelText('Fim'), { target: { value: '2026-09-24T14:00' } })
    await r.usuario.click(screen.getByRole('radio', { name: 'Alvos específicos' }))
    await r.usuario.click(screen.getByRole('button', { name: 'Agendar manutenção' }))

    expect(await screen.findByText('O fim precisa ser depois do início.')).toBeInTheDocument()
    expect(screen.getByText('Escolha ao menos um alvo.')).toBeInTheDocument()
    expect(r.falsa.chamadas('POST /projects/:projectId/maintenances')).toBe(0)
  }, 15_000)

  it('viewer lê manutenções sem ver formulário nem botões de ação', async () => {
    const r = await renderizarPainel('/status-pages')
    r.falsa.definirPapel('proj-padrao', 'viewer')
    r.falsa.estado.manutencoes = [manutencao()]
    await r.cliente.refetchQueries()

    expect(await screen.findByText('Atualização do banco')).toBeInTheDocument()
    expect(screen.getByText('Só Membros, Gestores e Administradores agendam ou atualizam manutenções.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Agendar manutenção' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Cancelar manutenção' })).not.toBeInTheDocument()
  })
})
