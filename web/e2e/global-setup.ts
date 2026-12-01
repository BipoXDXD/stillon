import { EMAIL, SENHA, subir } from './pilha'
import { derrubarDiscordFalso, subirDiscordFalso } from './discord-falso'

export default async function globalSetup() {
  if (process.env.E2E_BASE_URL) {
    if (process.env.E2E_DISCORD === '1') throw new Error('E2E: Discord requer pilha própria, sem E2E_BASE_URL')
    // Pilha externa (o compose do Plano 7): o usuário já existe.
    if (!process.env.E2E_EMAIL || !process.env.E2E_PASSWORD) {
      throw new Error('E2E: com E2E_BASE_URL, informe também E2E_EMAIL e E2E_PASSWORD')
    }
    return
  }
  let baseURL: string
  try {
    if (process.env.E2E_DISCORD === '1') process.env.E2E_DISCORD_FALSO_URL = await subirDiscordFalso()
    const pilha = await subir()
    baseURL = pilha.baseURL
  } catch (e) {
    await derrubarDiscordFalso()
    throw e
  }
  // As variáveis do globalSetup chegam aos workers.
  process.env.E2E_BASE_URL = baseURL
  process.env.E2E_EMAIL = EMAIL
  process.env.E2E_PASSWORD = SENHA
  process.env.E2E_PILHA_PROPRIA = '1'
}
