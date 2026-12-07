import path from 'node:path'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

const NO_NODE_WEBSTORAGE = '--no-experimental-webstorage'

// https://vitest.dev/config/
// Standalone test config: no Tailwind plugin, tests don't need CSS processing.
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  test: {
    environment: 'jsdom',
    // Worker threads start and tear down cheaper than the default child processes; measured over
    // full runs, the suite finishes about a tenth sooner.
    pool: 'threads',
    passWithNoTests: true,
    // The shared packages' tests run with the webmail's, in the same setup.
    include: ['src/**/*.test.{ts,tsx}', '../packages/*/src/**/*.test.{ts,tsx}'],
    // Tests stub CSS imports to empty; the shared theme is let through so theme-contrast.test.ts
    // can read its tokens (`?raw`) and compute their contrast.
    css: { include: [/\/packages\/ui\/src\/styles\.css/] },
    setupFiles: ['./src/test-setup.ts'],
    // Node's own experimental `localStorage` global (on by default since Node 25) shadows
    // jsdom's and is undefined without a storage file. Older Nodes reject an unknown flag.
    execArgv: process.allowedNodeEnvironmentFlags.has(NO_NODE_WEBSTORAGE) ? [NO_NODE_WEBSTORAGE] : [],
    testTimeout: 15000,
    hookTimeout: 15000,
  },
})
