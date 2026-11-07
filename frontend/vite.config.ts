import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    // The backend proxies to this port (IMAPIO_DEV_FRONTEND), so it can't move.
    port: 5173,
    strictPort: true,
    // The page comes through the backend on :8080, but the hot reload socket connects straight
    // here. Through the backend, every Go restart would drop it, and Vite reloads the page then.
    ws: { clientPort: 5173 },
    // Vite would otherwise serve any file in the workspace, backend/ included.
    fs: { allow: ['.', '../node_modules'] },
  },
})
