/**
 * The product's name and logo as they are right now: the brand of the web address, painted by
 * `/brand.js` before the app starts, then the signed-in person's once the session says.
 */
import { useSyncExternalStore } from 'react'
import type { Brand } from '@eigenpost/api/types'

export type { Brand, BrandPair } from '@eigenpost/api/types'

declare global {
  interface Window {
    eigenpostBrand?: Brand | null
    eigenpostHostBrand?: Brand | null
    eigenpostApplyBrand?: (brand: Brand | null) => void
  }
}

const DEFAULT_NAME = 'Eigenpost'
/** Keep in step with `/brand.js`, which reads it before the app starts. */
const STORAGE_KEY = 'imapio-brand' // Stored name, kept from before the rename.

const listeners = new Set<() => void>()

function currentBrand(): Brand | null {
  return window.eigenpostBrand ?? null
}

export const brand = {
  get name(): string {
    return currentBrand()?.name ?? DEFAULT_NAME
  },
  get logoUrl(): string | undefined {
    return currentBrand()?.logoUrl
  },
  /** The logo in dark mode: its own, else the light one. */
  get logoDarkUrl(): string | undefined {
    return currentBrand()?.logoDarkUrl ?? currentBrand()?.logoUrl
  },
  /** The full logo's height in CSS pixels. */
  get logoHeight(): number {
    return currentBrand()?.logoHeight ?? 24
  },
  get iconUrl(): string | undefined {
    return currentBrand()?.iconUrl
  },
  /** The browser tab's icon as `/brand.js` sets it: the favicon, else the icon, else Eigenpost's. */
  get tabIconUrl(): string {
    return currentBrand()?.faviconUrl ?? currentBrand()?.iconUrl ?? '/favicon.svg'
  },
}

function show(next: Brand | null) {
  if (window.eigenpostApplyBrand) window.eigenpostApplyBrand(next)
  else window.eigenpostBrand = next
  listeners.forEach((listener) => listener())
}

function store(update: (storage: Storage) => void) {
  try {
    update(localStorage)
  } catch (err) {
    // Blocked storage only costs a flash of the address's brand on the next load.
    console.warn('brand: storage unavailable', err)
  }
}

/**
 * The signed-in person's brand (their own, else their domain's), `null` when they have none. It wins
 * over the web address's and is kept for the next load at this address; without one the address's
 * brand shows and nothing is kept, so no one else's brand flashes up there.
 */
export function setSignedInBrand(next: Brand | null) {
  const host = window.eigenpostHostBrand ?? null
  store((storage) => {
    if (next) storage.setItem(STORAGE_KEY, JSON.stringify(next))
    else storage.removeItem(STORAGE_KEY)
  })
  show(next ?? host)
}

/** Signed out: back to the brand of the web address, and the kept copy forgotten. */
export function clearSignedInBrand() {
  setSignedInBrand(null)
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** Re-renders when the brand changes. */
export function useBrand(): Brand | null {
  return useSyncExternalStore(subscribe, currentBrand)
}
