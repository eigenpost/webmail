/**
 * Push on this device: whether this browser can receive mail notifications from the server while
 * Eigenpost is closed, and turning that on and off. The subscription lives in the browser's push manager;
 * the server keeps a copy tied to the session, so signing out ends it.
 */
import { useSyncExternalStore } from 'react'
import { t } from '@/i18n'
import { deletePushDevice, getPushKey, putPushDevice } from '@/lib/api'
import type { PushDevice } from '@eigenpost/api/types'
import { brand } from '@eigenpost/session/brand'
import { requestNotificationPermission } from '@/lib/notification-permission'

export type PushDeviceState = 'on' | 'off' | 'unavailable'

type UnavailableReason = 'homeScreen' | 'unsupported' | 'blocked' | 'notOffered'

interface Snapshot {
  state: PushDeviceState
  /** Set only when unavailable, and not while the first check is still running. */
  reason?: UnavailableReason
  busy: boolean
}

export interface PushDeviceControls {
  state: PushDeviceState
  /** Why it's unavailable, in the active language. */
  reason?: string
  /** A change is under way; the switch waits for it. */
  busy: boolean
  /** Must be called from the person's tap: iOS only asks for permission then. Throws `ApiError`. */
  turnOn: () => Promise<void>
  turnOff: () => Promise<void>
}

// Phones and some desktops only offer push to a page that has a worker, and the worker is built only
// for production.
const workerAvailable = import.meta.env.PROD

let snapshot: Snapshot = { state: 'unavailable', busy: false }
const listeners = new Set<() => void>()
let watching = false
let keyRequest: Promise<string | null> | null = null

function publish(next: Snapshot) {
  if (next.state === snapshot.state && next.reason === snapshot.reason && next.busy === snapshot.busy) return
  snapshot = next
  for (const listener of listeners) listener()
}

// iOS Safari marks a home-screen launch with this non-standard flag.
interface NavigatorWithStandalone extends Navigator {
  standalone?: boolean
}

/** iPhone and iPad, including an iPad asking for desktop pages, which says Macintosh but has touch. */
function isAppleMobile(): boolean {
  const userAgent = navigator.userAgent
  return /iPhone|iPad|iPod/.test(userAgent) || (/Macintosh/.test(userAgent) && navigator.maxTouchPoints > 1)
}

function runningInstalled(): boolean {
  return (
    window.matchMedia('(display-mode: standalone)').matches || (navigator as NavigatorWithStandalone).standalone === true
  )
}

/** What rules push out before asking the server or the worker, if anything. */
function localReason(): UnavailableReason | null {
  // On iPhone and iPad push exists only in the installed app; Safari's tab has no PushManager at all.
  if (isAppleMobile() && !runningInstalled()) return 'homeScreen'
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
    return 'unsupported'
  }
  if (!workerAvailable) return 'notOffered'
  if (Notification.permission === 'denied') return 'blocked'
  return null
}

/** The server's key, asked once per page; `null` when the operator turned push off. */
function serverKey(): Promise<string | null> {
  keyRequest ??= getPushKey().then(
    (reply) => (reply.enabled ? reply.publicKey : null),
    (error: unknown) => {
      // Asked again next time instead of keeping a failure for the life of the page.
      keyRequest = null
      throw error
    },
  )
  return keyRequest
}

function decodeBase64Url(text: string): Uint8Array<ArrayBuffer> {
  const base64 = text.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(text.length / 4) * 4, '=')
  const binary = atob(base64)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
  return bytes
}

function encodeBase64Url(buffer: ArrayBuffer): string {
  let binary = ''
  for (const byte of new Uint8Array(buffer)) binary += String.fromCharCode(byte)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function sameKey(subscription: PushSubscription, key: Uint8Array): boolean {
  const used = subscription.options.applicationServerKey
  if (!used || used.byteLength !== key.byteLength) return false
  const bytes = new Uint8Array(used)
  return bytes.every((byte, i) => byte === key[i])
}

function deviceOf(subscription: PushSubscription): PushDevice {
  const p256dh = subscription.getKey('p256dh')
  const auth = subscription.getKey('auth')
  if (!p256dh || !auth) throw new Error('Push subscription has no keys')
  return { endpoint: subscription.endpoint, keys: { p256dh: encodeBase64Url(p256dh), auth: encodeBase64Url(auth) } }
}

// Not `ready`: it never settles when the worker failed to register, and sign-out waits on this.
async function currentSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.getRegistration()
  return registration ? registration.pushManager.getSubscription() : null
}

/**
 * This browser's subscription for `key`. One made with an older key can't be used with the new one, so
 * it is dropped first, at the server too.
 */
async function subscribeWith(key: string): Promise<PushSubscription> {
  const registration = await navigator.serviceWorker.ready
  const applicationServerKey = decodeBase64Url(key)
  const existing = await registration.pushManager.getSubscription()
  if (existing && sameKey(existing, applicationServerKey)) return existing
  if (existing) {
    await deletePushDevice(existing.endpoint).catch((error: unknown) => {
      console.warn('Removing the old push subscription failed', error)
    })
    await existing.unsubscribe()
  }
  return registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey })
}

async function check(): Promise<void> {
  const reason = localReason()
  if (reason) {
    publish({ state: 'unavailable', reason, busy: snapshot.busy })
    return
  }
  let key: string | null
  try {
    key = await serverKey()
  } catch (error) {
    console.warn('Reading the push key failed', error)
    return
  }
  if (key === null) {
    publish({ state: 'unavailable', reason: 'notOffered', busy: snapshot.busy })
    return
  }
  const subscription = await currentSubscription()
  const on = subscription !== null && Notification.permission === 'granted'
  publish({ state: on ? 'on' : 'off', busy: snapshot.busy })
}

function recheck() {
  check().catch((error: unknown) => {
    console.warn('Checking push on this device failed', error)
  })
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  if (!watching) {
    watching = true
    // Permission can be changed in the browser's settings at any time; read again on coming back.
    document.addEventListener('visibilitychange', recheck)
    recheck()
  }
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) {
      watching = false
      document.removeEventListener('visibilitychange', recheck)
    }
  }
}

function getSnapshot(): Snapshot {
  return snapshot
}

async function whileBusy(work: () => Promise<void>): Promise<void> {
  if (snapshot.busy) return
  publish({ ...snapshot, busy: true })
  try {
    await work()
  } finally {
    publish({ ...snapshot, busy: false })
    recheck()
  }
}

async function turnOn(): Promise<void> {
  await whileBusy(async () => {
    // First, before anything else is awaited: iOS only asks while the tap is still being handled.
    const permission = await requestNotificationPermission()
    if (permission !== 'granted') return
    const key = await serverKey()
    if (key === null) return
    const subscription = await subscribeWith(key)
    try {
      await putPushDevice(deviceOf(subscription))
    } catch (error) {
      // A subscription the server doesn't know would look on here and never deliver.
      await subscription.unsubscribe().catch((unsubscribeError: unknown) => {
        console.warn('Undoing the push subscription failed', unsubscribeError)
      })
      throw error
    }
  })
}

/** Removes this browser's subscription here and at the server. Errors from the server are logged:
 * the push service reports an ended subscription as gone, and the server drops it then. */
async function removeSubscription(): Promise<void> {
  const subscription = await currentSubscription()
  if (!subscription) return
  await deletePushDevice(subscription.endpoint).catch((error: unknown) => {
    console.warn('Removing the push device at the server failed', error)
  })
  await subscription.unsubscribe()
}

async function turnOff(): Promise<void> {
  await whileBusy(removeSubscription)
}

/** For signing out, while the session still works. Never throws: sign-out must not wait on push. */
export async function signOutDevice(): Promise<void> {
  if (!workerAvailable || !('serviceWorker' in navigator) || !('PushManager' in window)) return
  try {
    await removeSubscription()
  } catch (error) {
    console.warn('Ending push on this device failed', error)
  }
  // The next account to sign in here may be on another server's key.
  keyRequest = null
  recheck()
}

/**
 * Sends this browser's subscription again when the app starts signed in. That keeps it tied to the
 * current session, moves it to a new server key, and registers one the worker had to renew while no page
 * was open (the worker has no access token to send it itself). Never throws.
 */
export async function syncPushDevice(): Promise<void> {
  if (localReason() !== null || Notification.permission !== 'granted') return
  try {
    const existing = await currentSubscription()
    if (!existing) return
    const key = await serverKey()
    // Push turned off here: the server keeps the device unused, so it's left as it is.
    if (key === null) return
    await putPushDevice(deviceOf(await subscribeWith(key)))
  } catch (error) {
    console.warn('Sending the push subscription again failed', error)
  } finally {
    recheck()
  }
}

const REASON_KEYS = {
  homeScreen: 'settings.notifications.device.homeScreen',
  unsupported: 'settings.notifications.device.unsupported',
  blocked: 'settings.notifications.device.blocked',
  notOffered: 'settings.notifications.device.notOffered',
} as const

export function usePushDevice(): PushDeviceControls {
  const current = useSyncExternalStore(subscribe, getSnapshot, getSnapshot)
  return {
    state: current.state,
    reason: current.reason ? t(REASON_KEYS[current.reason], { brand: brand.name }) : undefined,
    busy: current.busy,
    turnOn,
    turnOff,
  }
}
