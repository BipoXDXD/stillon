import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Marca } from './Marca'

describe('Marca', () => {
  it('o nome é texto em Fraunces e o emblema verde com pulso é decorativo', () => {
    const { container } = render(<Marca />)
    expect(screen.getByText('StillOn')).toHaveClass('font-display', 'text-xl')
    const emblema = container.querySelector('[aria-hidden="true"]')
    expect(emblema).toHaveClass('bg-primaria', 'text-primaria-texto', 'rounded-full')
    expect(emblema?.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
  })

  it('a grande, da entrada, tem 28 px', () => {
    render(<Marca tamanho="grande" />)
    expect(screen.getByText('StillOn')).toHaveClass('text-3xl')
  })
})
