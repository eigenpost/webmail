import { createHash } from 'node:crypto'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { build, defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// Builds the service worker into dist/sw.js once the app is built, with the app's file list written in.
// It keeps a fixed name so the browser can find a new version at the same address.
function serviceWorker(): Plugin {
  let outDir = ''
  let publicDir = ''
  let shellFiles: string[] = []
  return {
    name: 'eigenpost-service-worker',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir)
      publicDir = config.publicDir
    },
    // After writing, not while generating: Vite drops chunks that only carried CSS (a font's
    // stylesheet) late in the build, and listing one of those would fail the worker's install.
    writeBundle(_options, bundle) {
      // Other languages' chunks are left out: each one is kept the first time someone picks it, rather
      // than every install downloading every language.
      const built = Object.keys(bundle)
        .filter((name) => !path.basename(name).startsWith('locale-'))
        .map((name) => `/${name}`)
      // /brand.js is stored at install too, so the first offline open has this address's look and language.
      shellFiles = [
        ...new Set([...built, '/', '/index.html', '/brand.js', '/theme-init.js', '/favicon.svg', ...iconFiles(publicDir)]),
      ].sort()
    },
    async closeBundle() {
      // Also called when the app's build failed; there's nothing to list then.
      if (shellFiles.length === 0) return
      // Hashed names change with their content, so the list's hash changes whenever the app does. The
      // public files (the icon, theme-init.js) keep their names when they change, so their bytes count too:
      // a new logo alone must still replace the stored one.
      const hash = createHash('sha256').update(shellFiles.join('\n'))
      for (const file of shellFiles) {
        const source = publicDir && path.join(publicDir, file)
        if (source && statSync(source, { throwIfNoEntry: false })?.isFile()) hash.update(readFileSync(source))
      }
      const version = hash.digest('hex').slice(0, 12)
      // A separate build: the worker is a classic script that must not share chunks with the app.
      await build({
        configFile: false,
        root: __dirname,
        publicDir: false,
        logLevel: 'warn',
        define: {
          __SHELL_FILES__: JSON.stringify(shellFiles),
          __SHELL_VERSION__: JSON.stringify(version),
        },
        build: {
          outDir,
          emptyOutDir: false,
          copyPublicDir: false,
          rolldownOptions: {
            input: path.resolve(__dirname, 'src/sw/sw.ts'),
            output: { format: 'iife', entryFileNames: 'sw.js' },
          },
        },
      })
    },
  }
}

// The app's icons in public/icons, as the paths the server answers them at.
function iconFiles(publicDir: string): string[] {
  try {
    return readdirSync(path.join(publicDir, 'icons'), { withFileTypes: true })
      .filter((entry) => entry.isFile())
      .map((entry) => `/icons/${entry.name}`)
  } catch (error) {
    // No icons folder yet is fine; anything else should stop the build.
    if (error instanceof Error && 'code' in error && error.code === 'ENOENT') return []
    throw error
  }
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss(), serviceWorker()],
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
              // A language loads as one chunk when chosen, not one request per area file: the
              // webmail's files and the shared ones in @eigenpost/i18n together. Its `common` file
              // stays in the main bundle: the language picker needs every name.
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
    // The backend proxies to this port (EIGENPOST_DEV_FRONTEND), so it can't move.
    port: 5173,
    strictPort: true,
    // The page comes through the backend on :8080, but the hot reload socket connects straight
    // here. Through the backend, every Go restart would drop it, and Vite reloads the page then.
    ws: { clientPort: 5173 },
    // The local mail server's hosts (local/compose.yaml), which reach this server through the backend.
    allowedHosts: ['.example.test'],
    // Vite would otherwise serve any file in the workspace, backend/ included. The shared packages
    // are served from their sources.
    fs: { allow: ['.', '../node_modules', '../packages'] },
  },
})
