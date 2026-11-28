import { useSyncExternalStore } from 'react'

// Chromium's install event isn't in the DOM typings; only what is used here is declared.
interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>
  readonly userChoice: Promise<{ outcome: 'accepted' | 'dismissed'; platform: string }>
}

// iOS Safari marks a home-screen launch with this non-standard flag.
interface NavigatorWithStandalone extends Navigator {
  standalone?: boolean
}

let held: BeforeInstallPromptEvent | null = null
let installed = false
const listeners = new Set<() => void>()

function emit() {
  for (const listener of listeners) listener()
}

function runningInstalled(): boolean {
  if (installed) return true
  if (window.matchMedia('(display-mode: standalone)').matches) return true
  return (navigator as NavigatorWithStandalone).standalone === true
}

/**
 * Starts listening for the browser's install offer. It must run before React renders: the browser
 * fires `beforeinstallprompt` once, early, and an event nobody caught is gone until the next load.
 */
export function listenForInstallPrompt() {
  window.addEventListener('beforeinstallprompt', (event) => {
    // Without this the browser shows its own mini-bar; the account menu offers it instead.
    event.preventDefault()
    held = event as BeforeInstallPromptEvent
    emit()
  })
  window.addEventListener('appinstalled', () => {
    held = null
    installed = true
    emit()
  })
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function getCanInstall(): boolean {
  return held !== null && !runningInstalled()
}

async function install() {
  const event = held
  if (!event) return
  try {
    await event.prompt()
    await event.userChoice
  } catch (err) {
    console.error('Install prompt failed', err)
  } finally {
    // The browser allows one prompt() per event, whatever the answer.
    held = null
    emit()
  }
}

export function useInstallPrompt(): { canInstall: boolean; install: () => Promise<void> } {
  const canInstall = useSyncExternalStore(subscribe, getCanInstall, () => false)
  return { canInstall, install }
}
