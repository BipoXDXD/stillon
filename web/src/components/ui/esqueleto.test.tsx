import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Esqueleto } from './esqueleto'

describe('Esqueleto', () => {
  it('marca o bloco como decorativo e respeita redução de movimento', () => {
    const { container } = render(<Esqueleto className="h-12 w-full" />)
    const bloco = container.querySelector('[data-slot="esqueleto"]')
    expect(bloco).toHaveAttribute('aria-hidden', 'true')
    expect(bloco).toHaveClass('animate-pulse', 'rounded-padrao', 'bg-painel', 'motion-reduce:animate-none', 'h-12', 'w-full')
  })
})
