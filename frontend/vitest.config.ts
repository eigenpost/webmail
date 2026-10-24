import path from 'node:path'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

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
    passWithNoTests: true,
    // Tests stub CSS imports to empty; index.css is let through so theme-contrast.test.ts
    // can read the theme tokens (`?raw`) and compute their contrast.
    css: { include: [/\/src\/index\.css/] },
    setupFiles: ['./src/test-setup.ts'],
    testTimeout: 15000,
    hookTimeout: 15000,
  },
})
