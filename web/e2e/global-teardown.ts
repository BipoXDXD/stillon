import { derrubar } from './pilha'
import { derrubarDiscordFalso } from './discord-falso'

export default async function globalTeardown() {
  try {
    if (process.env.E2E_PILHA_PROPRIA) derrubar()
  } finally {
    await derrubarDiscordFalso()
  }
}
