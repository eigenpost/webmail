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
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              // A language loads as one chunk when chosen, not one request per area file. Its
              // `common` file stays in the main bundle: the language picker needs every name.
              name: (id) => {
                const match = /\/src\/i18n\/locales\/([^/]+)\/(?!common\.json)[^/]+\.json$/.exec(id)
                return match && match[1] !== 'en' ? `locale-${match[1]}` : null
              },
            },
          ],
        },
      },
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
