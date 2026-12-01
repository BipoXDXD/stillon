import { screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it } from 'vitest'
import type { PapelConhecido } from '@/lib/permissoes'
import { PROJETO_PADRAO, USUARIO, type ApiFalsa, type ProjetoFalso } from '@/test/api-falsa'
import { renderizarPainel } from '@/test/renderizar'
import { servidor } from '@/test/setup'
import '@/test/aquecer-estilos'

// A página Equipe e projeto (T13 do PR 4) contra a API falsa, que confere o
// papel como o servidor.

const U2 = '00000000-0000-4000-8000-000000000002'
const U3 = '00000000-0000-4000-8000-000000000003'
const U4 = '00000000-0000-4000-8000-000000000004'
// O projeto criado pela falsa depois do padrão.
const LOJA = 'proj-2'
const MEMBROS = `/projects/${LOJA}/members`

// As cotas do plano grátis, que o servidor manda no item do projeto.
const LIMITES = { projects: 3, members_per_project: 3, targets: 10, heartbeats: 10, channels_per_project: 5, min_interval_sec: 60 }

// A Loja com a equipe dada, e o usuário com o papel dado (owner: titular).
function loja(papel: PapelConhecido = 'owner', preparar?: (f: ApiFalsa, pf: ProjetoFalso) => void) {
  return (f: ApiFalsa) => {
    const pf = f.criarProjeto('Loja')
    pf.projeto.limits = LIMITES
    if (papel !== 'owner') f.definirPapel(LOJA, papel)
    preparar?.(f, pf)
  }
}

const comBruno = (papel: PapelConhecido) => (f: ApiFalsa) =>
  f.adicionarMembro(LOJA, { user_id: U2, email: 'bruno@exemplo.com', role: papel })

async function abrirEquipe() {
  return screen.findByRole('list', { name: 'Pessoas da equipe' })
}

function linhaDe(lista: HTMLElement, email: string) {
  const linha = within(lista)
    .getAllByRole('listitem')
    .find((li) => li.textContent?.includes(email))
  if (!linha) throw new Error(`sem linha para ${email}`)
  return linha
}

const botao = (nome: string | RegExp) => screen.queryByRole('button', { name: nome })

describe('lista da equipe por papel', () => {
  // Sabotagem: tirar o filtro !is_titular → a linha do titular ganha menu.
  it('Administrador vê o menu de ações em todos, menos no titular, que tem o selo', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        comBruno('manager')(f)
        f.adicionarMembro(LOJA, { user_id: U3, email: 'carla@exemplo.com', role: 'viewer' })
      }),
    })
    const lista = await abrirEquipe()
    await waitFor(() => expect(within(lista).getAllByRole('listitem')).toHaveLength(3))
    const titular = linhaDe(lista, 'dono@exemplo.com')
    expect(within(titular).getByText('Titular')).toBeInTheDocument()
    expect(within(titular).queryByRole('button')).not.toBeInTheDocument()
    expect(within(linhaDe(lista, 'bruno@exemplo.com')).getByText('Gestor')).toBeInTheDocument()
    expect(within(linhaDe(lista, 'carla@exemplo.com')).getByText('Leitor')).toBeInTheDocument()

    expect(botao('Ações para bruno@exemplo.com')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Ações para carla@exemplo.com' }))
    expect(await screen.findByRole('menuitem', { name: 'Mudar papel…' })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Remover da equipe…' })).toBeInTheDocument()
  })

  // Sabotagem: oferecer os quatro papéis a quem só tem invite_basic.
  it('Gestor convida só Editor e Leitor, não mexe nos outros e vê os convites pendentes', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('manager', (f) => {
        f.adicionarConvite(LOJA, { email: 'elisa@exemplo.com', role: 'member' })
      }),
    })
    const lista = await abrirEquipe()
    await waitFor(() => expect(within(lista).getAllByRole('listitem')).toHaveLength(2))
    expect(botao(/^Ações para/)).not.toBeInTheDocument()
    expect(await screen.findByRole('list', { name: 'Convites pendentes' })).toHaveTextContent('elisa@exemplo.com')
    expect(screen.getByText('2 de 3 vagas em uso')).toBeInTheDocument()

    await usuario.click(screen.getByRole('button', { name: 'Convidar' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Convidar para Loja' })
    expect(within(dialogo).getAllByRole('radio').map((r) => r.getAttribute('value'))).toEqual(['member', 'viewer'])
    expect(within(dialogo).getByRole('radio', { name: /^Editor/ })).toBeChecked()
  })

  // Sabotagem: useConvites sem o enabled → o GET sai e volta 403.
  it.each<PapelConhecido>(['member', 'viewer'])('%s vê só a lista e Sair, e a lista de convites nem sai', async (papel) => {
    const { falsa } = await renderizarPainel(MEMBROS, { antes: loja(papel) })
    const lista = await abrirEquipe()
    await waitFor(() => expect(within(lista).getAllByRole('listitem')).toHaveLength(2))
    expect(botao('Sair do projeto')).toBeInTheDocument()
    expect(botao('Convidar')).not.toBeInTheDocument()
    expect(botao('Renomear')).not.toBeInTheDocument()
    expect(screen.queryByText(/vagas em uso/)).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Titularidade' })).not.toBeInTheDocument()
    const rotulo = papel === 'member' ? 'Editor: você cria e edita monitores' : 'Leitor: você vê tudo'
    expect(screen.getByText(new RegExp(`^Seu papel é ${rotulo}`))).toBeInTheDocument()
    expect(falsa.chamadas('GET /projects/:projectId/invitations')).toBe(0)
  })

  it('o titular não vê Sair do projeto', async () => {
    await renderizarPainel(MEMBROS, { antes: loja('owner', comBruno('viewer')) })
    await abrirEquipe()
    expect(await screen.findByRole('heading', { name: 'Titularidade' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Sair do projeto' })).not.toBeInTheDocument()
    expect(botao('Sair do projeto')).not.toBeInTheDocument()
  })
})

describe('sair do projeto', () => {
  // Sabotagem: não invalidar chaves.projetos → a raiz volta à Loja lembrada, e
  // o seletor ainda a lista.
  it('pede confirmação, faz o DELETE do próprio id, relê os projetos e vai à raiz', async () => {
    const { falsa, usuario, router } = await renderizarPainel(MEMBROS, { antes: loja('viewer') })
    await abrirEquipe()
    const leiturasAntes = falsa.chamadas('GET /projects')
    await usuario.click(await screen.findByRole('button', { name: 'Sair do projeto' }))
    const confirmar = await screen.findByRole('alertdialog', { name: 'Sair de Loja?' })
    await usuario.click(within(confirmar).getByRole('button', { name: 'Sair do projeto' }))

    await waitFor(() => expect(router.state.location.pathname).toBe(`/projects/${PROJETO_PADRAO}/`))
    // A lista é relida do servidor, não só podada no cache.
    await waitFor(() => expect(falsa.chamadas('GET /projects')).toBeGreaterThan(leiturasAntes))
    expect(falsa.chamadas('DELETE /projects/:projectId/members/:userId')).toBe(1)
    expect(falsa.estado.projetos.map((p) => p.projeto.id)).toEqual([PROJETO_PADRAO])
    expect(await screen.findByText('Você saiu de Loja.')).toBeInTheDocument()
    await usuario.click(screen.getByRole('button', { name: 'Projeto: Padrão' }))
    expect(await screen.findByRole('menuitemradio', { name: /Padrão/ })).toBeInTheDocument()
    expect(screen.queryByRole('menuitemradio', { name: /Loja/ })).not.toBeInTheDocument()
  })
})

describe('convidar', () => {
  it.each([
    ['already_member', 'bruno@exemplo.com', 'Esta pessoa já faz parte da equipe.'],
    ['member_limit_reached', 'nova@exemplo.com', 'Todas as vagas da equipe estão em uso. Convites pendentes também ocupam vaga.'],
  ])('409 %s fica dentro do diálogo, que continua aberto com o e-mail', async (codigo, email, texto) => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        comBruno('viewer')(f)
        if (codigo === 'member_limit_reached') {
          f.estado.forcar.set('POST /projects/:projectId/invitations', { status: 409, code: codigo })
        }
      }),
    })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Convidar' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Convidar para Loja' })
    await usuario.type(within(dialogo).getByLabelText('E-mail'), email)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Enviar convite' }))
    expect(await within(dialogo).findByRole('alert')).toHaveTextContent(texto)
    expect(screen.getByRole('dialog', { name: 'Convidar para Loja' })).toBeInTheDocument()
    expect(within(dialogo).getByLabelText('E-mail')).toHaveValue(email)
  })

  it('o Administrador convida um Gestor, e o convite entra na lista', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: loja() })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Convidar' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Convidar para Loja' })
    expect(within(dialogo).getAllByRole('radio')).toHaveLength(4)
    await usuario.type(within(dialogo).getByLabelText('E-mail'), 'nova@exemplo.com')
    await usuario.click(within(dialogo).getByRole('radio', { name: /^Gestor/ }))
    await usuario.click(within(dialogo).getByRole('button', { name: 'Enviar convite' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(falsa.corpos('POST /projects/:projectId/invitations')).toEqual([{ email: 'nova@exemplo.com', role: 'manager' }])
    expect(await screen.findByText('Convite enviado para nova@exemplo.com.')).toBeInTheDocument()
    expect(await screen.findByRole('list', { name: 'Convites pendentes' })).toHaveTextContent('nova@exemplo.com')
    expect(screen.getByRole('button', { name: 'Convidar' })).toHaveFocus()
  })

  it('no teto, Convidar fica aria-disabled e diz por quê', async () => {
    await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        comBruno('viewer')(f)
        f.adicionarMembro(LOJA, { user_id: U3, email: 'carla@exemplo.com', role: 'viewer' })
        f.adicionarConvite(LOJA, { email: 'elisa@exemplo.com', role: 'member' })
      }),
    })
    await abrirEquipe()
    expect(await screen.findByText('3 de 3 vagas em uso')).toBeInTheDocument()
    const convidar = screen.getByRole('button', { name: 'Convidar' })
    expect(convidar).toHaveAttribute('aria-disabled', 'true')
    expect(convidar).toHaveAccessibleDescription(
      'Todas as vagas estão em uso. Revogue um convite ou remova alguém para convidar outra pessoa.',
    )
  })
})

describe('convites pendentes', () => {
  it('Reenviar faz o POST com o e-mail e o papel do pendente', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        f.adicionarConvite(LOJA, { email: 'elisa@exemplo.com', role: 'viewer' })
      }),
    })
    await usuario.click(await screen.findByRole('button', { name: 'Reenviar convite para elisa@exemplo.com' }))
    await waitFor(() =>
      expect(falsa.corpos('POST /projects/:projectId/invitations')).toEqual([{ email: 'elisa@exemplo.com', role: 'viewer' }]),
    )
    expect(
      await screen.findByText('Convite reenviado para elisa@exemplo.com. O link anterior deixou de funcionar.'),
    ).toBeInTheDocument()
  })

  it('Reenviar fica aria-disabled enquanto o POST voa', async () => {
    let soltar = () => {}
    const presa = new Promise<void>((r) => (soltar = r))
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        f.adicionarConvite(LOJA, { email: 'elisa@exemplo.com', role: 'viewer' })
        servidor.use(
          http.post('*/api/v1/projects/:projectId/invitations', async () => {
            await presa
            return HttpResponse.json({ error: { code: 'internal', message: '' }, trace_id: 't' }, { status: 500 })
          }),
        )
      }),
    })
    const reenviar = await screen.findByRole('button', { name: 'Reenviar convite para elisa@exemplo.com' })
    await usuario.click(reenviar)
    await waitFor(() => expect(reenviar).toHaveAttribute('aria-disabled', 'true'))
    soltar()
    await waitFor(() => expect(reenviar).not.toHaveAttribute('aria-disabled'))
  })

  it('Revogar pede confirmação e faz o DELETE do convite', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        f.adicionarConvite(LOJA, { email: 'elisa@exemplo.com', role: 'viewer' })
      }),
    })
    await usuario.click(await screen.findByRole('button', { name: 'Revogar convite de elisa@exemplo.com' }))
    const confirmar = await screen.findByRole('alertdialog', { name: 'Revogar o convite de elisa@exemplo.com?' })
    expect(falsa.chamadas('DELETE /projects/:projectId/invitations/:invitationId')).toBe(0)
    await usuario.click(within(confirmar).getByRole('button', { name: 'Revogar convite' }))
    await waitFor(() => expect(falsa.chamadas('DELETE /projects/:projectId/invitations/:invitationId')).toBe(1))
    expect(await screen.findByText('Convite revogado.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Convites pendentes' })).not.toBeInTheDocument())
  })
})

describe('mudar papel e remover', () => {
  it('Mudar papel faz o PATCH e a lista relida mostra o papel novo', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: loja('owner', comBruno('viewer')) })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Ações para bruno@exemplo.com' }))
    await usuario.click(await screen.findByRole('menuitem', { name: 'Mudar papel…' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Papel de bruno@exemplo.com' })
    expect(within(dialogo).getByRole('radio', { name: /^Leitor/ })).toBeChecked()
    await usuario.click(within(dialogo).getByRole('radio', { name: /^Editor/ }))
    await usuario.click(within(dialogo).getByRole('button', { name: 'Salvar papel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(falsa.corpos('PATCH /projects/:projectId/members/:userId')).toEqual([{ role: 'member' }])
    expect(await screen.findByText('Papel de bruno@exemplo.com mudou para Editor.')).toBeInTheDocument()
    await waitFor(() => expect(within(linhaDe(screen.getByRole('list', { name: 'Pessoas da equipe' }), 'bruno@exemplo.com')).getByText('Editor')).toBeInTheDocument())
  })

  it('Remover pede confirmação e faz o DELETE', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: loja('owner', comBruno('viewer')) })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Ações para bruno@exemplo.com' }))
    await usuario.click(await screen.findByRole('menuitem', { name: 'Remover da equipe…' }))
    const confirmar = await screen.findByRole('alertdialog', { name: 'Remover bruno@exemplo.com da equipe?' })
    await usuario.click(within(confirmar).getByRole('button', { name: 'Remover' }))
    await waitFor(() => expect(falsa.chamadas('DELETE /projects/:projectId/members/:userId')).toBe(1))
    expect(await screen.findByText('bruno@exemplo.com saiu da equipe.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('bruno@exemplo.com')).not.toBeInTheDocument())
  })

  // Rebaixar o pendente apaga a proposta (ClearTitularTransferTo).
  it('rebaixar o pendente: o diálogo avisa, e a lista relida não mostra mais a pendência', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        comBruno('owner')(f)
        f.proporTransferenciaA(LOJA, U2)
      }),
    })
    const lista = await abrirEquipe()
    await waitFor(() => expect(within(linhaDe(lista, 'bruno@exemplo.com')).getByText('Titularidade proposta')).toBeInTheDocument())
    await usuario.click(screen.getByRole('button', { name: 'Ações para bruno@exemplo.com' }))
    await usuario.click(await screen.findByRole('menuitem', { name: 'Mudar papel…' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Papel de bruno@exemplo.com' })
    expect(within(dialogo).queryByText(/a proposta de titularidade para esta pessoa é cancelada/)).not.toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('radio', { name: /^Gestor/ }))
    expect(within(dialogo).getByText('Ao mudar o papel, a proposta de titularidade para esta pessoa é cancelada.')).toBeInTheDocument()
    await usuario.click(within(dialogo).getByRole('button', { name: 'Salvar papel' }))
    await waitFor(() => expect(screen.queryByText('Titularidade proposta')).not.toBeInTheDocument())
    expect(screen.queryByText(/Você propôs a titularidade/)).not.toBeInTheDocument()
  })
})

describe('renomear', () => {
  it('faz o PATCH com o nome, e o seletor mostra o nome novo', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: loja() })
    await abrirEquipe()
    const leiturasAntes = falsa.chamadas('GET /projects')
    await usuario.click(await screen.findByRole('button', { name: 'Renomear' }))
    const campo = screen.getByLabelText('Nome do projeto')
    await usuario.clear(campo)
    await usuario.type(campo, 'Loja Aurora')
    await usuario.click(screen.getByRole('button', { name: 'Salvar nome' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Projeto: Loja Aurora' })).toBeInTheDocument())
    expect(falsa.corpos('PATCH /projects/:projectId')).toEqual([{ name: 'Loja Aurora' }])
    await waitFor(() => expect(falsa.chamadas('GET /projects')).toBeGreaterThan(leiturasAntes))
    expect(await screen.findByText('Projeto renomeado para Loja Aurora.')).toBeInTheDocument()
  })

  it('400 name too_long mostra o erro no campo', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        f.estado.forcar.set('PATCH /projects/:projectId', {
          status: 400,
          code: 'validation_failed',
          fields: [{ field: 'name', reason: 'too_long' }],
        })
      }),
    })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Renomear' }))
    await usuario.type(screen.getByLabelText('Nome do projeto'), ' Aurora')
    await usuario.click(screen.getByRole('button', { name: 'Salvar nome' }))
    await waitFor(() => expect(screen.getByLabelText('Nome do projeto')).toHaveAccessibleDescription('Use até 100 caracteres.'))
    expect(screen.getByLabelText('Nome do projeto')).toHaveAttribute('aria-invalid', 'true')
  })
})

describe('titularidade (titular)', () => {
  // Sabotagem: oferecer os managers também.
  it('só owners não titulares são destino; propor faz o POST, e a proposta aparece e se cancela', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) => {
        comBruno('owner')(f)
        f.adicionarMembro(LOJA, { user_id: U3, email: 'carla@exemplo.com', role: 'manager' })
        f.adicionarMembro(LOJA, { user_id: U4, email: 'diego@exemplo.com', role: 'viewer' })
      }),
    })
    await abrirEquipe()
    await usuario.click(await screen.findByRole('button', { name: 'Transferir titularidade' }))
    const dialogo = await screen.findByRole('dialog', { name: 'Transferir titularidade' })
    const opcoes = within(dialogo).getAllByRole('radio')
    expect(opcoes).toHaveLength(1)
    expect(opcoes[0]).toHaveAccessibleName(/^bruno@exemplo\.com/)
    await usuario.click(opcoes[0]!)
    await usuario.click(within(dialogo).getByRole('button', { name: 'Propor transferência' }))
    await waitFor(() => expect(falsa.corpos('POST /projects/:projectId/titular-transfer')).toEqual([{ user_id: U2 }]))
    expect(await screen.findByText('Proposta enviada a bruno@exemplo.com.')).toBeInTheDocument()

    const lista = screen.getByRole('list', { name: 'Pessoas da equipe' })
    await waitFor(() => expect(within(linhaDe(lista, 'bruno@exemplo.com')).getByText('Titularidade proposta')).toBeInTheDocument())
    expect(screen.getByText(/^Você propôs a titularidade a/)).toHaveTextContent(
      'Você propôs a titularidade a bruno@exemplo.com. Até essa pessoa aceitar, você continua titular.',
    )
    await usuario.click(screen.getByRole('button', { name: 'Cancelar proposta' }))
    await waitFor(() => expect(falsa.chamadas('DELETE /projects/:projectId/titular-transfer')).toBe(1))
    expect(await screen.findByText('Proposta cancelada.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Titularidade proposta')).not.toBeInTheDocument())
  })

  it('sem outro Administrador, pede que alguém o seja antes', async () => {
    await renderizarPainel(MEMBROS, { antes: loja('owner', comBruno('manager')) })
    await abrirEquipe()
    expect(await screen.findByText('Para transferir, dê antes o papel de Administrador a alguém da equipe.')).toBeInTheDocument()
    expect(botao('Transferir titularidade')).not.toBeInTheDocument()
  })

  it('no projeto padrão, a seção não oferece transferir', async () => {
    await renderizarPainel(`/projects/${PROJETO_PADRAO}/members`, {
      antes: (f) => f.adicionarMembro(PROJETO_PADRAO, { user_id: U2, email: 'bruno@exemplo.com', role: 'owner' }),
    })
    await abrirEquipe()
    expect(await screen.findByText('O Projeto padrão não pode ser transferido.')).toBeInTheDocument()
    expect(botao('Transferir titularidade')).not.toBeInTheDocument()
  })
})

describe('pedido de titularidade (quem recebe)', () => {
  // O usuário Administrador sem ser titular, com a proposta para ele.
  const proposta = (preparar?: (f: ApiFalsa) => void) =>
    loja('manager', (f) => {
      f.definirPapel(LOJA, 'owner')
      f.proporTransferenciaA(LOJA, USUARIO)
      preparar?.(f)
    })

  it('vê o pedido; Aceitar faz o POST e relê projetos e membros', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: proposta() })
    const faixa = await screen.findByRole('region', { name: 'Proposta de titularidade' })
    expect(faixa).toHaveTextContent('A titularidade de Loja foi proposta a você.')
    const lista = await abrirEquipe()
    expect(within(linhaDe(lista, 'titular@exemplo.com')).getByText('Titular')).toBeInTheDocument()

    await usuario.click(within(faixa).getByRole('button', { name: 'Aceitar titularidade' }))
    await waitFor(() => expect(falsa.chamadas('POST /projects/:projectId/titular-transfer/accept')).toBe(1))
    expect(await screen.findByText('Titularidade aceita. Agora você é titular de Loja.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Proposta de titularidade' })).not.toBeInTheDocument())
    await waitFor(() => expect(within(linhaDe(lista, 'dono@exemplo.com')).getByText('Titular')).toBeInTheDocument())
  })

  it('a faixa aparece também nas outras telas do projeto', async () => {
    await renderizarPainel(`/projects/${LOJA}/`, { antes: proposta() })
    expect(await screen.findByRole('region', { name: 'Proposta de titularidade' })).toBeInTheDocument()
  })

  it('409 target_limit_reached mostra o texto de quem recebe, e a faixa fica', async () => {
    const { usuario } = await renderizarPainel(MEMBROS, {
      antes: proposta((f) =>
        f.estado.forcar.set('POST /projects/:projectId/titular-transfer/accept', { status: 409, code: 'target_limit_reached' }),
      ),
    })
    const faixa = await screen.findByRole('region', { name: 'Proposta de titularidade' })
    await usuario.click(within(faixa).getByRole('button', { name: 'Aceitar titularidade' }))
    expect(await within(faixa).findByRole('alert')).toHaveTextContent(
      'Os alvos deste projeto passariam do limite da sua conta. Apague alvos dos seus projetos, ou peça ao titular que apague alguns deste, e tente de novo.',
    )
    expect(screen.getByRole('region', { name: 'Proposta de titularidade' })).toBeInTheDocument()
  })

  // O caso real: o titular cancelou antes do clique. A releitura tira a
  // faixa, e o aviso tem de sobreviver a ela (fica nos avisos, não na faixa).
  it.each([
    ['Recusar', 'DELETE /projects/:projectId/titular-transfer'],
    ['Aceitar titularidade', 'POST /projects/:projectId/titular-transfer/accept'],
  ])('%s numa proposta que já morreu (404) relê, a faixa some e o aviso fica', async (acao, rotaChave) => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, {
      antes: proposta((f) => f.estado.forcar.set(rotaChave, { status: 404, code: 'not_found' })),
    })
    const faixa = await screen.findByRole('region', { name: 'Proposta de titularidade' })
    const projeto = falsa.estado.projetos.find((p) => p.projeto.id === LOJA)
    if (projeto) projeto.pendente = null
    const leiturasAntes = falsa.chamadas('GET /projects')
    await usuario.click(within(faixa).getByRole('button', { name: acao }))
    await waitFor(() => expect(falsa.chamadas('GET /projects')).toBeGreaterThan(leiturasAntes))
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Proposta de titularidade' })).not.toBeInTheDocument())
    expect(screen.getByText('Esta proposta não vale mais. O titular pode tê-la cancelado.')).toBeInTheDocument()
  })

  it('Recusar faz o DELETE, e a faixa some', async () => {
    const { falsa, usuario } = await renderizarPainel(MEMBROS, { antes: proposta() })
    const faixa = await screen.findByRole('region', { name: 'Proposta de titularidade' })
    await usuario.click(within(faixa).getByRole('button', { name: 'Recusar' }))
    await waitFor(() => expect(falsa.chamadas('DELETE /projects/:projectId/titular-transfer')).toBe(1))
    expect(await screen.findByText('Proposta recusada.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Proposta de titularidade' })).not.toBeInTheDocument())
  })
})

describe('entrada pelo seletor de projeto', () => {
  it('o menu lista o papel de cada projeto e leva à Equipe e projeto', async () => {
    const { usuario, router } = await renderizarPainel(`/projects/${LOJA}/`, { antes: loja('viewer') })
    await usuario.click(await screen.findByRole('button', { name: 'Projeto: Loja' }))
    expect(await screen.findByRole('menuitemradio', { name: 'Loja' })).toHaveAccessibleDescription('Leitor')
    expect(screen.getByRole('menuitemradio', { name: 'Padrão' })).toHaveAccessibleDescription('Administrador')
    await usuario.click(screen.getByRole('menuitem', { name: 'Equipe e projeto' }))
    await waitFor(() => expect(router.state.location.pathname).toBe(MEMBROS))
    expect(await screen.findByRole('heading', { level: 1, name: 'Equipe e projeto' })).toBeInTheDocument()
  })
})

describe('erro ao carregar a equipe', () => {
  it('mostra o texto aprovado e o Tentar de novo', async () => {
    await renderizarPainel(MEMBROS, {
      antes: loja('owner', (f) =>
        f.estado.forcar.set('GET /projects/:projectId/members', { status: 500, code: 'internal_error' }),
      ),
    })
    const secao = await screen.findByRole('region', { name: 'Equipe' })
    expect(await within(secao).findByRole('alert')).toHaveTextContent(
      'Não foi possível carregar a equipe. Confira a conexão e tente de novo.',
    )
    expect(within(secao).getByRole('button', { name: 'Tentar de novo' })).toBeInTheDocument()
  })
})
