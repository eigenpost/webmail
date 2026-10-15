/**
 * The new-mail notification setting (spec 014 FR-008, data-model.md "Notification
 * setting"): `imapio.notifications` is `"on"` or absent, per browser. Storage is
 * guarded (011): blocked storage reads as off and a failed write is reported.
 */
const STORAGE_KEY = 'imapio.notifications'

/** Whether this browser has the Notification API at all. */
export function notificationsSupported(): boolean {
  return typeof window !== 'undefined' && 'Notification' in window
}

export function readNotificationsSetting(): boolean {
  try {
    return window.localStorage.getItem(STORAGE_KEY) === 'on'
  } catch (err) {
    console.warn('Reading the notification setting failed', err)
    return false
  }
}

/** Stores the setting; returns false when storage is blocked. */
export function storeNotificationsSetting(on: boolean): boolean {
  try {
    if (on) window.localStorage.setItem(STORAGE_KEY, 'on')
    else window.localStorage.removeItem(STORAGE_KEY)
    return true
  } catch (err) {
    console.warn('Saving the notification setting failed', err)
    return false
  }
}

/** On, and the browser allows notifications. */
export function notificationsActive(): boolean {
  return notificationsSupported() && Notification.permission === 'granted' && readNotificationsSetting()
}
