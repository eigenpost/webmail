export type Rule = 'navigate' | 'precached' | 'brand-script' | 'kept' | 'pass'

/** The worker's stores are this plus the build's version, so it can clear the ones it made before. */
export const SHELL_STORE_PREFIX = 'imapio-shell-' // Stored name, kept from before the rename.

export interface RouteRequest {
  url: string
  mode: string
  method: string
}

// Files that never change at a given address but aren't part of the build: kept the first time they load.
const keptPrefixes = ['/brand/logo/', '/brand/icon/', '/icons/']
const keptFiles = new Set(['/theme-init.js', '/favicon.svg', '/apple-touch-icon.png'])

// Decides how the worker treats a request. Anything not listed is left to the browser, as if there were
// no worker, so the API, the per-address manifest and other sites are never answered from a store.
export function ruleFor(request: RouteRequest, origin: string): Rule {
  if (request.method !== 'GET') return 'pass'

  let url: URL
  try {
    url = new URL(request.url)
  } catch {
    // A URL the browser itself couldn't parse isn't ours to answer.
    return 'pass'
  }
  if (url.origin !== origin) return 'pass'

  const path = url.pathname
  // Checked before navigations: opening an API address in a tab must reach the server.
  if (path === '/api' || path.startsWith('/api/')) return 'pass'
  if (path === '/manifest.webmanifest') return 'pass'

  if (request.mode === 'navigate') return 'navigate'
  // Hashed names never change, so the store can answer first. Other languages' chunks aren't stored at
  // install; the same rule keeps them the first time they load.
  if (path.startsWith('/assets/')) return 'precached'
  if (path === '/brand.js') return 'brand-script'
  if (keptFiles.has(path) || keptPrefixes.some((prefix) => path.startsWith(prefix))) return 'kept'
  return 'pass'
}
