/**
 * This browser's side of new-mail notifications: the browser's permission, which only the
 * browser keeps and is asked once per browser, and the offer's "Not now", kept on this device.
 * Whether notifications are on is the person's preference (`notifications`), on every device.
 */
import { useSyncExternalStore } from 'react'

export type PermissionState = NotificationPermission | 'unsupported'

const PERMISSION_EVENT = 'eigenpost:notification-permission'
const OFFER_DISMISSED_KEY = 'imapio.notifyOfferDismissed' // Stored name, kept from before the rename.
/** The old per-browser switch, carried into the preference once. */
const LEGACY_KEY = 'imapio.notifications' // Stored name, kept from before the rename.

export function notificationsSupported(): boolean {
  return typeof window !== 'undefined' && 'Notification' in window
}

export function notificationPermission(): PermissionState {
  return notificationsSupported() ? Notification.permission : 'unsupported'
}

/** Asks the browser; resolves with its answer, or the unchanged permission when asking failed. */
export async function requestNotificationPermission(): Promise<PermissionState> {
  if (!notificationsSupported()) return 'unsupported'
  try {
    return await Notification.requestPermission()
  } catch (err) {
    console.warn('Asking for notification permission failed', err)
    return Notification.permission
  } finally {
    window.dispatchEvent(new Event(PERMISSION_EVENT))
  }
}

function subscribe(listener: () => void): () => void {
  window.addEventListener(PERMISSION_EVENT, listener)
  // The person can change it in the browser's settings at any time; it is read again
  // whenever they come back to the page.
  window.addEventListener('focus', listener)
  document.addEventListener('visibilitychange', listener)
  let status: PermissionStatus | null = null
  let unsubscribed = false
  if (typeof navigator !== 'undefined' && 'permissions' in navigator) {
    navigator.permissions.query({ name: 'notifications' }).then(
      (result) => {
        if (unsubscribed) return
        status = result
        status.addEventListener('change', listener)
      },
      (err: unknown) => console.warn('Watching the notification permission failed', err),
    )
  }
  return () => {
    unsubscribed = true
    window.removeEventListener(PERMISSION_EVENT, listener)
    window.removeEventListener('focus', listener)
    document.removeEventListener('visibilitychange', listener)
    status?.removeEventListener('change', listener)
  }
}

/** The browser's notification permission, kept current. */
export function useNotificationPermission(): PermissionState {
  return useSyncExternalStore(subscribe, notificationPermission, () => 'unsupported')
}

export function offerDismissed(): boolean {
  try {
    return window.localStorage.getItem(OFFER_DISMISSED_KEY) === '1'
  } catch (err) {
    console.warn('Reading the notification offer flag failed', err)
    return false
  }
}

export function dismissOffer(): void {
  try {
    window.localStorage.setItem(OFFER_DISMISSED_KEY, '1')
  } catch (err) {
    // The offer comes back on the next visit; nothing else is lost.
    console.warn('Saving the notification offer flag failed', err)
  }
}

/** Whether the old per-browser switch was on; removes it, so this answers true once. */
export function takeLegacySetting(): boolean {
  try {
    const on = window.localStorage.getItem(LEGACY_KEY) === 'on'
    window.localStorage.removeItem(LEGACY_KEY)
    return on
  } catch (err) {
    console.warn('Reading the old notification setting failed', err)
    return false
  }
}
