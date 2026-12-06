import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  // The webmail's public files: its icon and the pre-paint theme script, which reads this host's own
  // (empty) preferences and so follows the system theme.
  publicDir: '../frontend/public',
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
              // A language loads as one chunk when chosen, as in the webmail: the shared phrases and
              // the admin app's together. Its `common` file stays in the main bundle.
              name: (id) => {
                const match = /\/i18n\/locales\/([^/]+)\/(?!common\.json)[^/]+\.json$/.exec(id)
                return match && match[1] !== 'en' ? `locale-${match[1]}` : null
              },
            },
          ],
        },
      },
    },
  },
  server: {
    // The backend proxies admin hosts to this port (EIGENPOST_DEV_ADMIN_FRONTEND), so it can't move.
    port: 5174,
    strictPort: true,
    // The page comes through the backend on admin.localhost:8080, but the hot reload socket connects
    // straight here, as the webmail's does, so a Go restart doesn't reload the page.
    ws: { clientPort: 5174 },
    // The local mail server's hosts (local/compose.yaml), which reach this server through the backend.
    allowedHosts: ['.example.test'],
    // Vite would otherwise serve any file in the workspace, backend/ included.
    fs: { allow: ['.', '../node_modules', '../packages', '../frontend/public'] },
  },
})
