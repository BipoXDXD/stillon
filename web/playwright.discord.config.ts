import { defineConfig } from '@playwright/test'
import principal from './playwright.config'

process.env.E2E_DISCORD = '1'

export default defineConfig({
  ...principal,
  testMatch: '**/discord.spec.ts',
  testIgnore: [],
})
