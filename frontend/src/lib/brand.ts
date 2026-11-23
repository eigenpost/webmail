/**
 * The product's name and logo as they are right now: the brand of the web address, painted by
 * `/brand.js` before the app starts, then the signed-in person's once the session says.
 */
import { useSyncExternalStore } from 'react'

export interface BrandPair {
  brand: string
  foreground: string
  text: string
}

export interface Brand {
  name: string
  logoUrl?: string
  light: BrandPair | null
  dark: BrandPair | null
  radius?: string
  surfaces?: {
    background?: string
    card?: string
    sidebar?: string
    muted?: string
    highlight?: string
    foreground?: string
    mutedForeground?: string
    sidebarForeground?: string
    border?: string
    input?: string
  }
}

declare global {
  interface Window {
    imapioBrand?: Brand | null
    imapioHostBrand?: Brand | null
    imapioApplyBrand?: (brand: Brand | null) => void
  }
}

const DEFAULT_NAME = 'Imapio'
/** Keep in step with `/brand.js`, which reads it before the app starts. */
const STORAGE_KEY = 'imapio-brand'

const listeners = new Set<() => void>()

function currentBrand(): Brand | null {
  return window.imapioBrand ?? null
}

export const brand = {
  get name(): string {
    return currentBrand()?.name ?? DEFAULT_NAME
  },
  get logoUrl(): string | undefined {
    return currentBrand()?.logoUrl
  },
}

function show(next: Brand | null) {
  if (window.imapioApplyBrand) window.imapioApplyBrand(next)
  else window.imapioBrand = next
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
 * The signed-in person's brand, `null` when their domain has none. A web address with its own brand
 * keeps it whoever signs in, and then nothing is remembered, so the next load paints the address's
 * brand with no flash of someone else's.
 */
export function setSignedInBrand(next: Brand | null) {
  const host = window.imapioHostBrand ?? null
  store((storage) => {
    if (next && !host) storage.setItem(STORAGE_KEY, JSON.stringify(next))
    else storage.removeItem(STORAGE_KEY)
  })
  show(host ?? next)
}

/** Signed out: back to the brand of the web address. */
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
