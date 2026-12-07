/** This browser's side of notifications (docs/api/pages-and-branding.md#browser-storage, docs/api/preferences.md#notifications). */
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  dismissOffer,
  notificationPermission,
  offerDismissed,
  requestNotificationPermission,
  takeLegacySetting,
} from '@/lib/notification-permission'

function stubNotification(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const requestPermission = vi.fn(() => Promise.resolve(answer))
  vi.stubGlobal('Notification', { permission, requestPermission })
  return requestPermission
}

describe('notification permission', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('is unsupported without the Notification API', async () => {
    expect('Notification' in window).toBe(false)
    expect(notificationPermission()).toBe('unsupported')
    expect(await requestNotificationPermission()).toBe('unsupported')
  })

  it("asks the browser and tells listeners of the answer", async () => {
    const requestPermission = stubNotification('default', 'granted')
    const listener = vi.fn()
    window.addEventListener('eigenpost:notification-permission', listener)
    expect(notificationPermission()).toBe('default')
    expect(await requestNotificationPermission()).toBe('granted')
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(listener).toHaveBeenCalledTimes(1)
    window.removeEventListener('eigenpost:notification-permission', listener)
  })

  it('answers the unchanged permission when asking fails', async () => {
    vi.stubGlobal('Notification', { permission: 'default', requestPermission: () => Promise.reject(new Error('no')) })
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    expect(await requestNotificationPermission()).toBe('default')
  })

  it('keeps Not now on this device', () => {
    expect(offerDismissed()).toBe(false)
    dismissOffer()
    expect(localStorage.getItem('imapio.notifyOfferDismissed')).toBe('1')
    expect(offerDismissed()).toBe(true)
  })

  it('reads the old per-browser switch once', () => {
    localStorage.setItem('imapio.notifications', 'on')
    expect(takeLegacySetting()).toBe(true)
    expect(localStorage.getItem('imapio.notifications')).toBeNull()
    expect(takeLegacySetting()).toBe(false)
    localStorage.setItem('imapio.notifications', 'off')
    expect(takeLegacySetting()).toBe(false)
  })
})
