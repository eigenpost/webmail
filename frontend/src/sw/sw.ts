/// <reference lib="webworker" />
import { ruleFor } from './routes'

// Written in by the build: the app's own files and a version taken from their names.
declare const __SHELL_FILES__: string[]
declare const __SHELL_VERSION__: string

declare const self: ServiceWorkerGlobalScope

const storePrefix = 'imapio-shell-'
const storeName = `${storePrefix}${__SHELL_VERSION__}`

self.addEventListener('install', (event) => {
  // No skipWaiting: the new version waits until the person chooses to reload, so an open draft is saved
  // first.
  event.waitUntil(caches.open(storeName).then((store) => store.addAll(__SHELL_FILES__)))
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys()
      await Promise.all(
        names
          .filter((name) => name.startsWith(storePrefix) && name !== storeName)
          .map((name) => caches.delete(name)),
      )
      await self.clients.claim()
    })(),
  )
})

self.addEventListener('message', (event) => {
  const data: unknown = event.data
  if (typeof data === 'object' && data !== null && 'type' in data && data.type === 'take-over') {
    event.waitUntil(self.skipWaiting())
  }
})

self.addEventListener('fetch', (event) => {
  const { request } = event
  switch (ruleFor(request, self.location.origin)) {
    case 'navigate':
      event.respondWith(navigate(request))
      return
    case 'precached':
    case 'kept':
      event.respondWith(storeFirst(request, event))
      return
    case 'brand-script':
      event.respondWith(networkFirst(request, event))
      return
    case 'pass':
      return
  }
})

function isApi(url: string): boolean {
  const path = new URL(url).pathname
  return path === '/api' || path.startsWith('/api/')
}

// Only whole, successful answers from this address are kept: an error page or a partial body would
// otherwise be served offline for as long as the version lives.
async function keep(request: Request, response: Response): Promise<void> {
  if (!response.ok || response.status !== 200 || response.type !== 'basic' || isApi(request.url)) return
  const store = await caches.open(storeName)
  await store.put(request, response)
}

function keepLater(event: FetchEvent, request: Request, response: Response): void {
  event.waitUntil(
    keep(request, response.clone()).catch((error: unknown) => {
      console.warn('service worker: could not keep', request.url, error)
    }),
  )
}

// A reload online always gets the newest page; offline, the stored page starts the app from its store.
async function navigate(request: Request): Promise<Response> {
  try {
    return await fetch(request)
  } catch (error) {
    const page = await caches.match('/index.html', { cacheName: storeName })
    if (page) return page
    throw error
  }
}

async function storeFirst(request: Request, event: FetchEvent): Promise<Response> {
  // Looks in every version's store: a tab still on the old version can load its lazy chunks after a
  // deploy has removed them from the server, until the new version takes over.
  const stored = await caches.match(request)
  if (stored) return stored
  const response = await fetch(request)
  keepLater(event, request, response)
  return response
}

async function networkFirst(request: Request, event: FetchEvent): Promise<Response> {
  try {
    const response = await fetch(request)
    keepLater(event, request, response)
    return response
  } catch (error) {
    const stored = await caches.match(request, { cacheName: storeName })
    if (stored) return stored
    throw error
  }
}
