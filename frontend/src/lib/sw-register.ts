import { useSyncExternalStore } from 'react'

// How often a tab coming back into view asks the server for a newer worker.
const UPDATE_CHECK_INTERVAL_MS = 60 * 60 * 1000

let registration: ServiceWorkerRegistration | null = null
let waiting = false
let lastUpdateCheck = 0
const listeners = new Set<() => void>()

function setWaiting(value: boolean) {
  if (waiting === value) return
  waiting = value
  for (const listener of listeners) listener()
}

function watch(reg: ServiceWorkerRegistration) {
  if (reg.waiting) setWaiting(true)
  reg.addEventListener('updatefound', () => {
    const incoming = reg.installing
    if (!incoming) return
    incoming.addEventListener('statechange', () => {
      // With no controller this is the first install, not an update; there is nothing to reload.
      if (incoming.state === 'installed' && navigator.serviceWorker.controller) setWaiting(true)
    })
  })
}

function checkForUpdate() {
  if (document.visibilityState !== 'visible' || !registration) return
  const now = Date.now()
  if (now - lastUpdateCheck < UPDATE_CHECK_INTERVAL_MS) return
  lastUpdateCheck = now
  registration.update().catch((err: unknown) => {
    console.warn('Service worker update check failed', err)
  })
}

/**
 * Registers the offline worker in production builds only: in development the page comes through
 * the backend's proxy with hot reload, and a worker keeping old files would fight it.
 */
export function registerServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return
  navigator.serviceWorker.register('/sw.js').then(
    (reg) => {
      registration = reg
      lastUpdateCheck = Date.now()
      watch(reg)
    },
    (err: unknown) => {
      console.error('Service worker registration failed', err)
    },
  )
  // An installed app can stay open for days; checking when it comes back into view lets it learn
  // of a deploy without polling.
  document.addEventListener('visibilitychange', checkForUpdate)
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function getWaiting() {
  return waiting
}

/** True once a newer version has installed and is waiting for the person to reload. */
export function useWaitingUpdate(): boolean {
  return useSyncExternalStore(subscribe, getWaiting, () => false)
}

/** Lets the waiting worker take over, then reloads once onto the new version. */
export function applyUpdate() {
  const next = registration?.waiting
  if (!next) return
  let reloaded = false
  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (reloaded) return
    reloaded = true
    window.location.reload()
  })
  next.postMessage({ type: 'take-over' })
}
