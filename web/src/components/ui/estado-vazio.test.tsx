import { Activity } from 'lucide-react'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { EstadoVazio } from './estado-vazio'

describe('EstadoVazio', () => {
  it('renderiza emblema decorativo, título, descrição e ação sem esconder conteúdo', () => {
    const { container } = render(
      <EstadoVazio
        icone={<Activity className="size-6" />}
        titulo={<h1>Nenhum projeto</h1>}
        descricao="Crie um para continuar."
        acao={<button type="button">Criar projeto</button>}
      />,
    )
    expect(screen.getByRole('heading', { name: 'Nenhum projeto' })).toBeInTheDocument()
    expect(screen.getByText('Crie um para continuar.')).toHaveClass('text-suave')
    expect(screen.getByRole('button', { name: 'Criar projeto' })).toBeInTheDocument()
    expect(container.querySelector('[aria-hidden="true"]')).toHaveClass('rounded-full', 'bg-primaria-100', 'text-primaria')
  })
})
