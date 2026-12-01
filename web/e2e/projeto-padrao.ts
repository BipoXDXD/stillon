import type { APIRequestContext } from '@playwright/test'
import { expect } from './fixtures'

export async function projetoPadrao(api: APIRequestContext, cabecalhos: Record<string, string>): Promise<string> {
  const r = await api.get('/api/v1/projects', { headers: cabecalhos })
  expect(r.status(), 'listar os projetos').toBe(200)
  const { items } = (await r.json()) as { items: { id: string; is_default: boolean; role: string }[] }
  const projeto = items.find((p) => p.is_default && p.role === 'owner')
  if (!projeto) throw new Error('o usuário da jornada está sem Projeto padrão como owner')
  return projeto.id
}
