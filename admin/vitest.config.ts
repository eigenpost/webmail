import path from 'node:path'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

const NO_NODE_WEBSTORAGE = '--no-experimental-webstorage'

// https://vitest.dev/config/
// Standalone test config, as the webmail's: no Tailwind plugin, tests don't need CSS processing.
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  test: {
    environment: 'jsdom',
    // Worker threads start and tear down cheaper than the default child processes, as in the
    // webmail's config.
    pool: 'threads',
    passWithNoTests: true,
    include: ['src/**/*.test.{ts,tsx}'],
    setupFiles: ['./src/test-setup.ts'],
    // Node's own experimental `localStorage` global (on by default since Node 25) shadows
    // jsdom's and is undefined without a storage file. Older Nodes reject an unknown flag.
    execArgv: process.allowedNodeEnvironmentFlags.has(NO_NODE_WEBSTORAGE) ? [NO_NODE_WEBSTORAGE] : [],
    testTimeout: 15000,
    hookTimeout: 15000,
  },
})
