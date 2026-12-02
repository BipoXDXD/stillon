import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it, vi } from 'vitest'
import { CHAVE_DO_ULTIMO_PROJETO } from '@/app/escolher-projeto'
import { chaves } from '@/lib/api/consultas'
import type { ListaDeProjetos } from '@/lib/api/schemas'
import type { PapelConhecido } from '@/lib/permissoes'
import { PROJETO_PADRAO, type ApiFalsa } from '@/test/api-falsa'
import { EMAIL, renderizarPainel, SENHA } from '@/test/renderizar'
import { servidor } from '@/test/setup'
import '@/test/aquecer-estilos'

const PROJETO = 'proj-2'
const NOME = 'Operação São Luís'
const EQUIPE = `/projects/${PROJETO}/members`
const ROTA = `*/api/v1/projects/${PROJETO}`

function projeto(papel: PapelConhecido = 'owner') {
  return (f: ApiFalsa) => {
    f.criarProjeto(NOME)
    if (papel !== 'owner') f.definirPapel(PROJETO, papel)
  }
}

async function abrir() {
  await screen.findByRole('heading', { name: 'Equipe e projeto', level: 1 })
  const botao = await screen.findByRole('button', { name: 'Excluir projeto' })
  return botao
}

describe('exclusão de projeto', () => {
  it.each(['manager', 'member', 'viewer'] as const)('%s não recebe a ação de excluir', async (papel) => {
    await renderizarPainel(EQUIPE, { antes: projeto(papel) })
    await screen.findByRole('list', { name: 'Pessoas da equipe' })
    expect(screen.queryByRole('button', { name: 'Excluir projeto' })).not.toBeInTheDocument()
  })

  it('projeto padrão oferece excluir para owner', async () => {
    await renderizarPainel(`/projects/${PROJETO_PADRAO}/members`)
    await screen.findByRole('list', { name: 'Pessoas da equipe' })
    expect(screen.getByRole('button', { name: 'Excluir projeto' })).toBeInTheDocument()

    cleanup()
    await renderizarPainel(`/projects/${PROJETO_PADRAO}/members`, {
      antes: (f) => { f.definirPapel(PROJETO_PADRAO, 'manager') },
    })
    await screen.findByRole('list', { name: 'Pessoas da equipe' })
    expect(screen.queryByRole('button', { name: 'Excluir projeto' })).not.toBeInTheDocument()
  })

  it('abre explicando a perda dos recursos, foca o nome e devolve o foco ao cancelar', async () => {
    const { usuario } = await renderizarPainel(EQUIPE, { antes: projeto() })
    const botao = await abrir()
    await usuario.click(botao)
    const dialogo = await screen.findByRole('dialog', { name: 'Excluir projeto?' })
    expect(dialogo).toHaveTextContent(/alvos, heartbeats, canais, status pages, convites e acesso da equipe/)
    expect(within(dialogo).getByLabelText('Nome do projeto')).toHaveFocus()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cancelar' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(botao).toHaveFocus()
    await usuario.click(botao)
    await usuario.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(botao).toHaveFocus()
  })

  it.each(['', 'operação São Luís', 'Operacao São Luís', 'Operação São Luis'])('recusa o nome %j, inclusive Enter e clique no aria-disabled', async (nome) => {
    const { usuario } = await renderizarPainel(EQUIPE, { antes: projeto() })
    let pedidos = 0
    servidor.use(http.delete(ROTA, () => {
      pedidos++
      return new HttpResponse(null, { status: 204 })
    }))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    const campo = within(dialogo).getByLabelText('Nome do projeto')
    if (nome) await usuario.type(campo, nome)
    const confirmar = within(dialogo).getByRole('button', { name: 'Excluir projeto' })
    expect(confirmar).toHaveAttribute('aria-disabled', 'true')
    expect(confirmar).not.toBeDisabled()
    await usuario.click(confirmar)
    await usuario.type(campo, '{Enter}')
    expect(campo).toHaveAttribute('aria-invalid', 'true')
    expect(campo).toHaveFocus()
    expect(pedidos).toBe(0)
    expect(dialogo).toBeInTheDocument()
  })

  it('nome exato aparado exclui, remove dados e memória do projeto e navega ao padrão', async () => {
    const { usuario, falsa, cliente, router } = await renderizarPainel(EQUIPE, { antes: projeto() })
    const pedidos: unknown[] = []
    servidor.use(http.delete(ROTA, async ({ request }) => {
      pedidos.push(await request.json())
      falsa.estado.projetos = falsa.estado.projetos.filter((p) => p.projeto.id !== PROJETO)
      return new HttpResponse(null, { status: 204 })
    }))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    cliente.setQueryData(chaves.doProjeto(PROJETO).alvo('sigiloso'), { name: 'Alvo do projeto apagado' })
    cliente.setQueryData(chaves.doProjeto(PROJETO_PADRAO).alvo('preservado'), { name: 'Alvo de outro projeto' })
    expect(localStorage.getItem(CHAVE_DO_ULTIMO_PROJETO)).toBe(PROJETO)
    await usuario.type(within(dialogo).getByLabelText('Nome do projeto'), `  ${NOME}  `)
    const confirmar = within(dialogo).getByRole('button', { name: 'Excluir projeto' })
    expect(confirmar).not.toHaveAttribute('aria-disabled', 'true')
    await usuario.click(confirmar)
    await waitFor(() => expect(router.state.location.pathname).toBe(`/projects/${PROJETO_PADRAO}/`))
    expect(pedidos).toEqual([{ name: NOME }])
    expect(cliente.getQueryData<ListaDeProjetos>(chaves.projetos)?.items.some((p) => p.id === PROJETO)).toBe(false)
    expect(cliente.getQueriesData({ queryKey: chaves.doProjeto(PROJETO).todas })).toEqual([])
    expect(cliente.getQueryData(chaves.doProjeto(PROJETO_PADRAO).alvo('preservado'))).toEqual({ name: 'Alvo de outro projeto' })
    // A rota chega antes do efeito que lembra o próximo projeto.
    await waitFor(() => expect(localStorage.getItem(CHAVE_DO_ULTIMO_PROJETO)).toBe(PROJETO_PADRAO))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(await screen.findByText(`Projeto ${NOME} excluído.`)).toBeInTheDocument()
  })

  it.each([
    [403, 'forbidden', 'Seu papel neste projeto não permite esta ação.'],
    [404, 'not_found', 'Este projeto não está mais disponível. Volte ao painel para escolher outro.'],
    [500, 'internal_error', 'Erro interno do servidor.'],
  ] as const)('erro %i mantém o diálogo, o nome e o foco no aviso', async (status, code, texto) => {
    const { usuario, router, cliente } = await renderizarPainel(EQUIPE, { antes: projeto() })
    servidor.use(http.delete(ROTA, () => HttpResponse.json({ error: { code, message: '' } }, { status })))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Nome do projeto'), NOME)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
    const aviso = await within(dialogo).findByRole('alert')
    expect(aviso).toHaveTextContent(texto)
    expect(aviso).toHaveFocus()
    expect(within(dialogo).getByLabelText('Nome do projeto')).toHaveValue(NOME)
    expect(router.state.location.pathname).toBe(EQUIPE)
    expect(cliente.getQueryData<ListaDeProjetos>(chaves.projetos)?.items.some((p) => p.id === PROJETO)).toBe(true)
  })

  it('sem outros projetos, limpa o projeto lembrado e apresenta uma saída válida para criar outro', async () => {
    const { usuario, falsa, router } = await renderizarPainel(EQUIPE, { antes: (f) => {
      projeto()(f)
      f.estado.projetos = f.estado.projetos.filter((p) => p.projeto.id === PROJETO)
    } })
    servidor.use(http.delete(ROTA, () => {
      falsa.estado.projetos = []
      return new HttpResponse(null, { status: 204 })
    }))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Nome do projeto'), NOME)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
    expect(await screen.findByRole('heading', { name: 'Nenhum projeto', level: 1 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Criar projeto' })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/')
    expect(localStorage.getItem(CHAVE_DO_ULTIMO_PROJETO)).toBeNull()
  })

  it('projeto renomeado enquanto o diálogo está aberto atualiza ajuda e confirmação e permite excluir com o nome novo', async () => {
    const { usuario, falsa, router } = await renderizarPainel(EQUIPE, { antes: projeto() })
    const pedidos: unknown[] = []
    const nomeNovo = 'Operação Recife'
    servidor.use(http.delete(ROTA, async ({ request }) => {
      const corpo = await request.json() as { name: string }
      pedidos.push(corpo)
      if (corpo.name !== nomeNovo) return HttpResponse.json({ error: { code: 'validation_failed', message: '', fields: [{ field: 'name', reason: 'mismatch' }] } }, { status: 400 })
      falsa.estado.projetos = falsa.estado.projetos.filter((p) => p.projeto.id !== PROJETO)
      return new HttpResponse(null, { status: 204 })
    }))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    const campo = within(dialogo).getByLabelText('Nome do projeto')
    falsa.estado.projetos.find((p) => p.projeto.id === PROJETO)!.projeto.name = nomeNovo
    await usuario.type(campo, NOME)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
    await waitFor(() => expect(campo).toHaveAttribute('aria-invalid', 'true'))
    await waitFor(() => expect(campo).toHaveAccessibleDescription(`Para confirmar, digite ${nomeNovo}. Espaços nas pontas são ignorados; letras e acentos precisam ser iguais. O nome não corresponde ao nome atual do projeto. Confira o nome e tente de novo.`))
    expect(campo).toHaveValue(NOME)
    expect(campo).toHaveFocus()
    expect(within(dialogo).getByRole('button', { name: 'Excluir projeto' })).toHaveAttribute('aria-disabled', 'true')
    expect(dialogo).toBeInTheDocument()
    await usuario.clear(campo)
    await usuario.type(campo, nomeNovo)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
    await waitFor(() => expect(router.state.location.pathname).toBe(`/projects/${PROJETO_PADRAO}/`))
    expect(pedidos).toEqual([{ name: NOME }, { name: nomeNovo }])
    expect(await screen.findByText(`Projeto ${nomeNovo} excluído.`)).toBeInTheDocument()
  })

  it.each(['GET 500', 'GET 200 sem projeto', 'GET 200 fora do contrato'] as const)('%s ao reler o nome preserva o último nome confirmado e a entrada e permite atualizar antes de nova exclusão', async (resposta) => {
    const { usuario, falsa, router } = await renderizarPainel(EQUIPE, { antes: projeto() })
    const nomeNovo = 'Operação Recife'
    const pedidos: unknown[] = []
    let falharReleitura = true
    let leituras = 0
    servidor.use(
      http.get('*/api/v1/projects', () => {
        leituras++
        if (!falharReleitura) return HttpResponse.json({ items: falsa.estado.projetos.map((p) => ({ ...p.projeto, pending_titular: false })) })
        if (resposta === 'GET 200 sem projeto') return HttpResponse.json({ items: falsa.estado.projetos.filter((p) => p.projeto.id !== PROJETO).map((p) => ({ ...p.projeto, pending_titular: false })) })
        if (resposta === 'GET 200 fora do contrato') return HttpResponse.json({ items: [{ id: PROJETO, name: nomeNovo }] })
        return HttpResponse.json({ error: { code: 'internal_error', message: '' } }, { status: 500 })
      }),
      http.delete(ROTA, async ({ request }) => {
        const corpo = await request.json() as { name: string }
        pedidos.push(corpo)
        if (corpo.name !== nomeNovo) return HttpResponse.json({ error: { code: 'validation_failed', message: '', fields: [{ field: 'name', reason: 'mismatch' }] } }, { status: 400 })
        falsa.estado.projetos = falsa.estado.projetos.filter((p) => p.projeto.id !== PROJETO)
        return new HttpResponse(null, { status: 204 })
      }),
    )
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    const campo = within(dialogo).getByLabelText('Nome do projeto')
    falsa.estado.projetos.find((p) => p.projeto.id === PROJETO)!.projeto.name = nomeNovo
    await usuario.type(campo, NOME)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
    const aviso = await within(dialogo).findByRole('alert')
    expect(aviso).toHaveTextContent(resposta === 'GET 200 sem projeto'
      ? 'Este projeto não está mais disponível. Volte ao painel para escolher outro.'
      : 'Não foi possível atualizar o nome do projeto. Tente atualizar o nome de novo.')
    expect(aviso).toHaveFocus()
    expect(leituras).toBe(1)
    expect(campo).toHaveValue(NOME)
    expect(campo).toHaveAccessibleDescription(new RegExp(`Para confirmar, digite ${NOME}`))
    expect(campo).not.toHaveAccessibleDescription(new RegExp(nomeNovo))
    expect(router.state.location.pathname).toBe(EQUIPE)
    const confirmar = await within(dialogo).findByRole('button', { name: 'Excluir projeto' })
    expect(confirmar).toHaveAttribute('aria-disabled', 'true')
    await usuario.click(confirmar)
    expect(pedidos).toEqual([{ name: NOME }])
    expect(leituras).toBe(1)
    await usuario.clear(campo)
    await usuario.type(campo, nomeNovo)
    expect(confirmar).toHaveAttribute('aria-disabled', 'true')
    await usuario.click(confirmar)
    expect(pedidos).toEqual([{ name: NOME }])
    falharReleitura = false
    await usuario.click(within(dialogo).getByRole('button', { name: 'Atualizar nome do projeto' }))
    await waitFor(() => expect(campo).toHaveAccessibleDescription(new RegExp(`Para confirmar, digite ${nomeNovo}`)))
    expect(campo).toHaveValue(nomeNovo)
    expect(campo).toHaveFocus()
    expect(leituras).toBe(2)
    expect(within(dialogo).queryByRole('alert')).not.toBeInTheDocument()
    expect(confirmar).not.toHaveAttribute('aria-disabled', 'true')
    await usuario.click(confirmar)
    await waitFor(() => expect(router.state.location.pathname).toBe(`/projects/${PROJETO_PADRAO}/`))
    expect(pedidos).toEqual([{ name: NOME }, { name: nomeNovo }])
  })

  it.each(['encerramento da sessão', 'novo login', 'desmontagem', 'troca de sessão sem desmontar'] as const)('releitura tardia após %s não repovoa nem sobrescreve o cache', async (termino) => {
    const { usuario, api, sessao, cliente, router } = await renderizarPainel(EQUIPE, { antes: projeto() })
    const listaOriginal = structuredClone(cliente.getQueryData<ListaDeProjetos>(chaves.projetos)!)
    const respostaAntiga = structuredClone(listaOriginal)
    respostaAntiga.items.find((p) => p.id === PROJETO)!.name = 'Nome da conta anterior'
    let soltar!: (lista: ListaDeProjetos) => void
    const resposta = new Promise<ListaDeProjetos>((resolve) => { soltar = resolve })
    let sinal: AbortSignal | undefined
    // Na fronteira da API, este transporte deliberadamente ignora o sinal:
    // o teste precisa provar descarte lógico além do aborto da requisição.
    const consultar = vi.spyOn(api, 'projetos').mockImplementationOnce((recebido) => {
      sinal = recebido
      return resposta
    })
    servidor.use(http.delete(ROTA, () => HttpResponse.json({ error: { code: 'validation_failed', message: '', fields: [{ field: 'name', reason: 'mismatch' }] } }, { status: 400 })))
    try {
      await usuario.click(await abrir())
      const dialogo = await screen.findByRole('dialog')
      await usuario.type(within(dialogo).getByLabelText('Nome do projeto'), NOME)
      await usuario.click(within(dialogo).getByRole('button', { name: 'Excluir projeto' }))
      await waitFor(() => expect(consultar).toHaveBeenCalledTimes(1))
      if (termino === 'encerramento da sessão' || termino === 'novo login') {
        await act(async () => { sessao.encerrar('saiu') })
      }
      expect(cliente.getQueryData(chaves.projetos)).toEqual(termino === 'encerramento da sessão' || termino === 'novo login' ? undefined : listaOriginal)
      if (termino !== 'troca de sessão sem desmontar') {
        // Fora da moldura autenticada, nenhum GET de projeto novo interfere
        // nesta resposta em espera nem na lista sintética da próxima sessão.
        await act(async () => { await router.navigate('/termos') })
      }
      expect(dialogo.isConnected).toBe(termino === 'troca de sessão sem desmontar')
      let esperado: ListaDeProjetos | undefined = termino === 'desmontagem' ? listaOriginal : undefined
      if (termino === 'novo login' || termino === 'troca de sessão sem desmontar') {
        await act(async () => { await sessao.entrar(EMAIL, SENHA) })
      }
      expect(sessao.estado()).toBe(termino === 'encerramento da sessão' ? 'anonimo' : 'autenticado')
      expect(dialogo.isConnected).toBe(termino === 'troca de sessão sem desmontar')
      if (termino === 'novo login') {
        esperado = { items: [{ ...listaOriginal.items[0]!, id: 'projeto-da-nova-sessao', name: 'Projeto da nova sessão' }] }
        cliente.setQueryData(chaves.projetos, esperado)
      }
      if (termino === 'troca de sessão sem desmontar') {
        esperado = { items: [{ ...listaOriginal.items.find((p) => p.id === PROJETO)!, name: 'Projeto da nova sessão' }] }
        await act(async () => { cliente.setQueryData(chaves.projetos, esperado) })
      }
      expect(dialogo.isConnected).toBe(termino === 'troca de sessão sem desmontar')
      await act(async () => { soltar(respostaAntiga); await resposta })
      expect(cliente.getQueryData(chaves.projetos)).toEqual(esperado)
      expect(sinal?.aborted).toBe(true)
    } finally {
      await act(async () => { soltar(respostaAntiga); await resposta })
      consultar.mockRestore()
    }
  })

  it('dois submits no mesmo instante mandam uma exclusão e o diálogo permanece durante o envio', async () => {
    const { usuario } = await renderizarPainel(EQUIPE, { antes: projeto() })
    let pedidos = 0
    let liberar!: () => void
    const resposta = new Promise<void>((resolve) => { liberar = resolve })
    servidor.use(http.delete(ROTA, async () => {
      pedidos++
      await resposta
      return HttpResponse.json({ error: { code: 'internal_error', message: '' } }, { status: 500 })
    }))
    await usuario.click(await abrir())
    const dialogo = await screen.findByRole('dialog')
    await usuario.type(within(dialogo).getByLabelText('Nome do projeto'), NOME)
    const formulario = dialogo.querySelector('form')!
    act(() => {
      fireEvent.submit(formulario)
      fireEvent.submit(formulario)
    })
    await waitFor(() => expect(pedidos).toBe(1))
    expect(within(dialogo).getByRole('button', { name: 'Excluindo…' })).toHaveAttribute('aria-disabled', 'true')
    await usuario.click(within(dialogo).getByRole('button', { name: 'Cancelar' }))
    await usuario.keyboard('{Escape}')
    expect(dialogo).toBeInTheDocument()
    liberar()
    expect(await within(dialogo).findByRole('alert')).toHaveTextContent('Erro interno do servidor.')
    expect(pedidos).toBe(1)
  })
})
