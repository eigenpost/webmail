/**
 * Push on this device: why it's unavailable, turning it on and off, and the sign-out and start-up
 * paths. The browser's push manager, worker and permission are small fakes.
 */
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PushKey } from '@eigenpost/api/types'

const api = vi.hoisted(() => ({
  getPushKey: vi.fn<() => Promise<PushKey>>(),
  putPushDevice: vi.fn<(device: unknown) => Promise<void>>(),
  deletePushDevice: vi.fn<(endpoint: string) => Promise<void>>(),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  getPushKey: api.getPushKey,
  putPushDevice: api.putPushDevice,
  deletePushDevice: api.deletePushDevice,
}))

// base64url of [4, 1, 2, 3] and of [4, 255, 254]: the second needs the URL-safe alphabet.
const KEY = 'BAECAw'
const KEY_BYTES = [4, 1, 2, 3]
const OTHER_KEY = 'BP_-'
const OTHER_KEY_BYTES = [4, 255, 254]
// p256dh [1, 2, 3] and auth [251, 255], as base64url without padding.
const DEVICE_KEYS = { p256dh: 'AQID', auth: '-_8' }

interface FakeSubscription {
  endpoint: string
  options: { applicationServerKey: ArrayBuffer | null }
  getKey: (name: string) => ArrayBuffer | null
  unsubscribe: ReturnType<typeof vi.fn<() => Promise<boolean>>>
}

let current: FakeSubscription | null
let registered: boolean
let readyReads: number
let permission: NotificationPermission
let answer: NotificationPermission
let requestPermission: ReturnType<typeof vi.fn<() => Promise<NotificationPermission>>>
let subscribe: ReturnType<typeof vi.fn<(options: PushSubscriptionOptionsInit) => Promise<FakeSubscription>>>
let subscriptionsMade: number

function subscription(endpoint: string, key: number[]): FakeSubscription {
  const made: FakeSubscription = {
    endpoint,
    options: { applicationServerKey: new Uint8Array(key).buffer },
    getKey: (name) => (name === 'p256dh' ? new Uint8Array([1, 2, 3]).buffer : new Uint8Array([251, 255]).buffer),
    unsubscribe: vi.fn(() => {
      if (current === made) current = null
      return Promise.resolve(true)
    }),
  }
  return made
}

function installBrowser() {
  const pushManager = {
    getSubscription: vi.fn(() => Promise.resolve(current)),
    subscribe,
  }
  const registration = { pushManager }
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: {
      getRegistration: vi.fn(() => Promise.resolve(registered ? registration : undefined)),
      get ready() {
        readyReads++
        return Promise.resolve(registration)
      },
    },
  })
  vi.stubGlobal('PushManager', class {})
  vi.stubGlobal('Notification', {
    get permission() {
      return permission
    },
    requestPermission,
  })
}

function setUserAgent(userAgent: string, maxTouchPoints = 0) {
  Object.defineProperty(navigator, 'userAgent', { configurable: true, value: userAgent })
  Object.defineProperty(navigator, 'maxTouchPoints', { configurable: true, value: maxTouchPoints })
}

/** A fresh module: it keeps the state and the server's key for the life of the page. */
async function load() {
  vi.resetModules()
  return import('@/lib/push')
}

async function renderPush() {
  const push = await load()
  const view = renderHook(() => push.usePushDevice())
  return { push, view }
}

async function settled(view: { result: { current: { state: string; reason?: string; busy: boolean } } }, state: string) {
  await waitFor(() => expect(view.result.current.state).toBe(state))
  await waitFor(() => expect(view.result.current.busy).toBe(false))
}

describe('usePushDevice', () => {
  beforeEach(() => {
    vi.stubEnv('PROD', true)
    current = null
    registered = true
    readyReads = 0
    permission = 'default'
    answer = 'granted'
    subscriptionsMade = 0
    requestPermission = vi.fn(() => {
      permission = answer
      return Promise.resolve(answer)
    })
    subscribe = vi.fn((options: PushSubscriptionOptionsInit) => {
      subscriptionsMade++
      const key = options.applicationServerKey
      const bytes = key instanceof Uint8Array ? [...key] : []
      current = subscription(`https://fcm.googleapis.com/fcm/send/device-${subscriptionsMade}`, bytes)
      return Promise.resolve(current)
    })
    api.getPushKey.mockReset().mockResolvedValue({ enabled: true, publicKey: KEY })
    api.putPushDevice.mockReset().mockResolvedValue(undefined)
    api.deletePushDevice.mockReset().mockResolvedValue(undefined)
    installBrowser()
    setUserAgent('Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36')
    vi.spyOn(console, 'warn').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.unstubAllEnvs()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    Reflect.deleteProperty(navigator, 'serviceWorker')
    Reflect.deleteProperty(navigator, 'userAgent')
    Reflect.deleteProperty(navigator, 'maxTouchPoints')
    Reflect.deleteProperty(navigator, 'standalone')
  })

  describe('unavailable', () => {
    it.each<[string, () => void, string]>([
      ['no push manager', () => vi.stubGlobal('PushManager', undefined), 'Not supported by this browser'],
      ['no service worker', () => Reflect.deleteProperty(navigator, 'serviceWorker'), 'Not supported by this browser'],
      ['no notifications', () => vi.stubGlobal('Notification', undefined), 'Not supported by this browser'],
      [
        'an iPhone in a Safari tab',
        () => setUserAgent('Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 Version/17.4 Mobile/15E148 Safari/604.1'),
        'Add Eigenpost to your home screen first',
      ],
      [
        'an iPad asking for desktop pages',
        () => setUserAgent('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/17.4 Safari/605.1.15', 5),
        'Add Eigenpost to your home screen first',
      ],
      ['a build without the worker', () => vi.stubEnv('PROD', false), 'Not offered here'],
      ['the permission denied', () => (permission = 'denied'), 'Blocked in browser settings'],
      ['push turned off at the server', () => api.getPushKey.mockResolvedValue({ enabled: false }), 'Not offered here'],
    ])('with %s', async (_case, arrange, reason) => {
      // `in` checks need the property gone, not undefined.
      arrange()
      if ((window as unknown as Record<string, unknown>).PushManager === undefined) Reflect.deleteProperty(window, 'PushManager')
      if ((window as unknown as Record<string, unknown>).Notification === undefined) Reflect.deleteProperty(window, 'Notification')
      const { view } = await renderPush()
      await waitFor(() => expect(view.result.current.reason).toBe(reason))
      expect(view.result.current.state).toBe('unavailable')
    })

    it('has no reason while the first check runs', async () => {
      api.getPushKey.mockReturnValue(new Promise<PushKey>(() => {}))
      const { view } = await renderPush()
      expect(view.result.current.state).toBe('unavailable')
      expect(view.result.current.reason).toBeUndefined()
    })
  })

  it('is offered on an iPhone running installed', async () => {
    setUserAgent('Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 Version/17.4 Mobile/15E148 Safari/604.1')
    Object.defineProperty(navigator, 'standalone', { configurable: true, value: true })
    const { view } = await renderPush()
    await settled(view, 'off')
  })

  it('is off without a worker registration, and on with a subscription and permission', async () => {
    permission = 'granted'
    registered = false
    current = subscription('https://fcm.googleapis.com/fcm/send/old', KEY_BYTES)
    const first = await renderPush()
    await settled(first.view, 'off')
    first.view.unmount()
    registered = true
    const second = await renderPush()
    await settled(second.view, 'on')
  })

  describe('turnOn', () => {
    it('asks permission before anything else, subscribes with the server key and sends the device', async () => {
      const { view } = await renderPush()
      await settled(view, 'off')
      const readsBefore = readyReads
      let done: Promise<void> = Promise.resolve()
      act(() => {
        done = view.result.current.turnOn()
      })
      // Asked in the same task as the tap, before the worker is awaited.
      expect(requestPermission).toHaveBeenCalledTimes(1)
      expect(readyReads).toBe(readsBefore)
      await act(() => done)
      expect(subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: new Uint8Array(KEY_BYTES) })
      expect(api.putPushDevice).toHaveBeenCalledWith({ endpoint: 'https://fcm.googleapis.com/fcm/send/device-1', keys: DEVICE_KEYS })
      await settled(view, 'on')
    })

    it('stops when permission is refused', async () => {
      answer = 'denied'
      const { view } = await renderPush()
      await settled(view, 'off')
      await act(() => view.result.current.turnOn())
      expect(subscribe).not.toHaveBeenCalled()
      expect(api.putPushDevice).not.toHaveBeenCalled()
      await waitFor(() => expect(view.result.current.reason).toBe('Blocked in browser settings'))
    })

    it('keeps a subscription made with the same key', async () => {
      const existing = subscription('https://fcm.googleapis.com/fcm/send/kept', KEY_BYTES)
      current = existing
      const { view } = await renderPush()
      await settled(view, 'off')
      await act(() => view.result.current.turnOn())
      expect(subscribe).not.toHaveBeenCalled()
      expect(existing.unsubscribe).not.toHaveBeenCalled()
      expect(api.putPushDevice).toHaveBeenCalledWith({ endpoint: 'https://fcm.googleapis.com/fcm/send/kept', keys: DEVICE_KEYS })
    })

    it('subscribes again when the server key changed, dropping the old one at the server', async () => {
      api.getPushKey.mockResolvedValue({ enabled: true, publicKey: OTHER_KEY })
      const old = subscription('https://fcm.googleapis.com/fcm/send/old', KEY_BYTES)
      current = old
      const { view } = await renderPush()
      await settled(view, 'off')
      await act(() => view.result.current.turnOn())
      expect(api.deletePushDevice).toHaveBeenCalledWith('https://fcm.googleapis.com/fcm/send/old')
      expect(old.unsubscribe).toHaveBeenCalled()
      expect(subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: new Uint8Array(OTHER_KEY_BYTES) })
      expect(api.putPushDevice).toHaveBeenCalledWith({ endpoint: 'https://fcm.googleapis.com/fcm/send/device-1', keys: DEVICE_KEYS })
    })

    it('undoes the subscription and rethrows when the server refuses it', async () => {
      const refused = new Error('push_endpoint_refused')
      api.putPushDevice.mockRejectedValue(refused)
      const { view } = await renderPush()
      await settled(view, 'off')
      const made = subscription('https://fcm.googleapis.com/fcm/send/refused', KEY_BYTES)
      subscribe.mockImplementationOnce(() => {
        current = made
        return Promise.resolve(made)
      })
      await act(() => expect(view.result.current.turnOn()).rejects.toBe(refused))
      expect(made.unsubscribe).toHaveBeenCalled()
      await settled(view, 'off')
    })
  })

  it('turnOff removes the device at the server, then unsubscribes', async () => {
    permission = 'granted'
    const existing = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES)
    current = existing
    const { view } = await renderPush()
    await settled(view, 'on')
    await act(() => view.result.current.turnOff())
    expect(api.deletePushDevice).toHaveBeenCalledWith('https://fcm.googleapis.com/fcm/send/on')
    expect(api.deletePushDevice.mock.invocationCallOrder[0]).toBeLessThan(existing.unsubscribe.mock.invocationCallOrder[0])
    await settled(view, 'off')
  })

  describe('signOutDevice', () => {
    it('removes the device and never throws', async () => {
      const existing = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES)
      existing.unsubscribe.mockRejectedValue(new Error('gone'))
      current = existing
      api.deletePushDevice.mockRejectedValue(new Error('offline'))
      const push = await load()
      await expect(push.signOutDevice()).resolves.toBeUndefined()
      expect(api.deletePushDevice).toHaveBeenCalledWith('https://fcm.googleapis.com/fcm/send/on')
      expect(existing.unsubscribe).toHaveBeenCalled()
    })

    it('asks the server for its key again afterwards', async () => {
      const { push, view } = await renderPush()
      await settled(view, 'off')
      expect(api.getPushKey).toHaveBeenCalledTimes(1)
      await act(() => push.signOutDevice())
      await waitFor(() => expect(api.getPushKey).toHaveBeenCalledTimes(2))
    })

    it('does nothing without push', async () => {
      Reflect.deleteProperty(navigator, 'serviceWorker')
      const push = await load()
      await expect(push.signOutDevice()).resolves.toBeUndefined()
      expect(api.deletePushDevice).not.toHaveBeenCalled()
    })
  })

  describe('syncPushDevice', () => {
    it('sends the existing subscription again', async () => {
      permission = 'granted'
      current = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES)
      const push = await load()
      await push.syncPushDevice()
      expect(subscribe).not.toHaveBeenCalled()
      expect(api.putPushDevice).toHaveBeenCalledWith({ endpoint: 'https://fcm.googleapis.com/fcm/send/on', keys: DEVICE_KEYS })
    })

    it('moves the subscription to a new server key', async () => {
      permission = 'granted'
      api.getPushKey.mockResolvedValue({ enabled: true, publicKey: OTHER_KEY })
      const old = subscription('https://fcm.googleapis.com/fcm/send/old', KEY_BYTES)
      current = old
      const push = await load()
      await push.syncPushDevice()
      expect(old.unsubscribe).toHaveBeenCalled()
      expect(api.putPushDevice).toHaveBeenCalledWith({ endpoint: 'https://fcm.googleapis.com/fcm/send/device-1', keys: DEVICE_KEYS })
    })

    it.each<[string, () => void]>([
      ['no subscription', () => (permission = 'granted')],
      ['no permission', () => (current = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES))],
      [
        'push turned off at the server',
        () => {
          permission = 'granted'
          current = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES)
          api.getPushKey.mockResolvedValue({ enabled: false })
        },
      ],
    ])('sends nothing with %s', async (_case, arrange) => {
      arrange()
      const push = await load()
      await push.syncPushDevice()
      expect(api.putPushDevice).not.toHaveBeenCalled()
    })

    it('never throws', async () => {
      permission = 'granted'
      current = subscription('https://fcm.googleapis.com/fcm/send/on', KEY_BYTES)
      api.putPushDevice.mockRejectedValue(new Error('offline'))
      const push = await load()
      await expect(push.syncPushDevice()).resolves.toBeUndefined()
    })
  })
})
