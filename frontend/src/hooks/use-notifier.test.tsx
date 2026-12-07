/**
 * New-mail notifications in the browser: one tab holds the lock and the stream, the others hear
 * over the channel; the two switches and focus decide what shows.
 */
import { act, render, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyContext, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { SessionContext, type SessionContextValue } from '@/context/session-context'
import { useNotifier } from '@/hooks/use-notifier'
import type { AccountListItem } from '@eigenpost/api/types'
import { registerMailOpener } from '@/lib/mail-opener'
import type { Arrived, ArrivedMessage, NotificationStreamOptions } from '@/lib/notification-stream'
import { notifyFoldersKey, type NotifyDetail, type Preferences } from '@/lib/preferences'
import { setInboxUnread } from '@/lib/tab-badge'

const mocks = vi.hoisted(() => ({
  streams: [] as { options: NotificationStreamOptions; close: () => void }[],
  playChime: vi.fn(),
  refetchAccounts: vi.fn(),
  pushState: 'off' as 'on' | 'off' | 'unavailable',
}))

const ACCOUNTS: AccountListItem[] = [
  { id: 'a1', imapUsername: 'alice@example.org', address: 'alice@example.org', isPrimary: true, credentialStatus: 'ok' },
  { id: 'a2', imapUsername: 'bob@example.net', address: 'bob@example.net', isPrimary: false, credentialStatus: 'ok' },
]

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: () => ({ data: ACCOUNTS, error: null, loading: false, refetch: mocks.refetchAccounts }),
}))
vi.mock('@/lib/push', () => ({
  usePushDevice: () => ({
    state: mocks.pushState,
    busy: false,
    turnOn: () => Promise.resolve(),
    turnOff: () => Promise.resolve(),
  }),
}))
vi.mock('@/lib/chime', () => ({ playChime: mocks.playChime }))
vi.mock('@/lib/mail-cache/store', () => ({ readFolders: () => Promise.resolve(null) }))
vi.mock('@/lib/notification-stream', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/notification-stream')>()),
  connectNotificationStream: (options: NotificationStreamOptions) => {
    const close = vi.fn()
    mocks.streams.push({ options, close })
    return close
  },
}))

/** BroadcastChannel within one page: every other channel of the name hears a post. */
class FakeChannel {
  static open: FakeChannel[] = []
  onmessage: ((event: { data: unknown }) => void) | null = null
  received: unknown[] = []
  readonly name: string
  constructor(name: string) {
    this.name = name
    FakeChannel.open.push(this)
  }
  postMessage(data: unknown) {
    for (const other of FakeChannel.open) {
      if (other === this || other.name !== this.name) continue
      other.received.push(data)
      other.onmessage?.({ data })
    }
  }
  close() {
    FakeChannel.open = FakeChannel.open.filter((c) => c !== this)
  }
}

class FakeNotification {
  static permission: NotificationPermission = 'granted'
  static shown: FakeNotification[] = []
  onclick: (() => void) | null = null
  close = vi.fn()
  readonly title: string
  readonly options: NotificationOptions
  constructor(title: string, options: NotificationOptions) {
    this.title = title
    this.options = options
    FakeNotification.shown.push(this)
  }
}

const USER = 'u1'
let holder: boolean
let lockRequests: number
let focused: boolean
let notify: ReturnType<typeof vi.fn<(input: NotifyInput) => () => void>>
/** Stands for another Eigenpost tab of the same person. */
let peer: FakeChannel

function bob(uid: number, extra: Partial<ArrivedMessage> = {}): ArrivedMessage {
  return {
    accountId: 'a1',
    folder: 'INBOX',
    uid,
    uidValidity: 1,
    from: { name: 'Bob', email: 'bob@example.net' },
    subject: 'Hello',
    ...extra,
  }
}

function Harness() {
  useNotifier(USER)
  return null
}

function renderNotifier(preferences: Preferences) {
  const value: PreferencesValue = {
    preferences,
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
  }
  const session: SessionContextValue = {
    session: { status: 'authenticated', userId: USER, isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'a1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
  const view = render(
    <MemoryRouter>
      <SessionContext value={session}>
        <NotifyContext value={notify}>
          <PreferencesContext value={value}>
            <Harness />
          </PreferencesContext>
        </NotifyContext>
      </SessionContext>
    </MemoryRouter>,
  )
  return { ...view, value }
}

function stream() {
  const last = mocks.streams[mocks.streams.length - 1]
  if (!last) throw new Error('no stream open')
  return last.options
}

/** Lets the arrival's async formatting finish. */
async function flush() {
  await act(async () => {
    for (let i = 0; i < 5; i++) await Promise.resolve()
  })
}

async function arrive(arrived: Arrived) {
  act(() => stream().onArrived(arrived))
  await flush()
}

function fromPeer(message: Record<string, unknown>) {
  act(() => peer.postMessage({ userId: USER, ...message }))
}

describe('useNotifier', () => {
  beforeEach(() => {
    mocks.streams = []
    mocks.playChime.mockClear()
    mocks.refetchAccounts.mockClear()
    mocks.pushState = 'off'
    holder = true
    lockRequests = 0
    focused = false
    notify = vi.fn<(input: NotifyInput) => () => void>(() => () => {})
    FakeChannel.open = []
    FakeNotification.permission = 'granted'
    FakeNotification.shown = []
    vi.stubGlobal('BroadcastChannel', FakeChannel)
    vi.stubGlobal('Notification', FakeNotification)
    Object.defineProperty(navigator, 'locks', {
      configurable: true,
      value: {
        request: (_name: string, _options: LockOptions, callback: () => Promise<void>) => {
          lockRequests++
          return holder ? callback() : new Promise<void>(() => {})
        },
      },
    })
    // Headless browsers and jsdom report focus as they like; each test says.
    vi.spyOn(document, 'hasFocus').mockImplementation(() => focused)
    // jsdom doesn't implement it; clicking a notification calls it.
    vi.spyOn(window, 'focus').mockImplementation(() => {})
    peer = new FakeChannel('eigenpost-notifier')
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    Reflect.deleteProperty(navigator, 'locks')
    Reflect.deleteProperty(navigator, 'serviceWorker')
    localStorage.clear()
  })

  it('the holder opens the stream and counts only notified folders in the title and for other tabs', () => {
    renderNotifier({ notifications: true, [notifyFoldersKey('a2')]: ['INBOX', 'Work'] })
    expect(mocks.streams).toHaveLength(1)
    act(() =>
      stream().onCounts([
        { accountId: 'a1', folder: 'INBOX', unseen: 2 },
        { accountId: 'a1', folder: 'Work', unseen: 5 },
        { accountId: 'a2', folder: 'Work', unseen: 1 },
      ]),
    )
    expect(document.title).toBe('(3) Eigenpost')
    expect(peer.received).toContainEqual({ type: 'total', userId: USER, total: 3 })
  })

  it('the first counts after a reconnect replace the old ones; later ones add', () => {
    renderNotifier({ notifications: true })
    act(() =>
      stream().onCounts([
        { accountId: 'a1', folder: 'INBOX', unseen: 2 },
        { accountId: 'a2', folder: 'INBOX', unseen: 1 },
      ]),
    )
    act(() => stream().onOpen?.())
    act(() => stream().onCounts([{ accountId: 'a1', folder: 'INBOX', unseen: 1 }]))
    expect(document.title).toBe('(1) Eigenpost')
    act(() => stream().onCounts([{ accountId: 'a2', folder: 'inbox', unseen: 4 }]))
    expect(document.title).toBe('(5) Eigenpost')
  })

  it('shows a system notification while no tab is focused, which opens the message', async () => {
    const opener = vi.fn()
    const unregister = registerMailOpener(opener)
    renderNotifier({ notifications: true })
    await arrive({ messages: [bob(7)], count: 1 })
    expect(FakeNotification.shown).toHaveLength(1)
    const [shown] = FakeNotification.shown
    expect(shown.title).toBe('Bob')
    expect(shown.options).toEqual({ body: 'Hello\nalice@example.org', tag: 'eigenpost-new-mail-a1-INBOX-7' })
    expect(mocks.playChime).not.toHaveBeenCalled()
    shown.onclick?.()
    expect(shown.close).toHaveBeenCalled()
    expect(opener).toHaveBeenCalledWith({ accountId: 'a1', folder: 'INBOX', uid: 7, uidValidity: 1 })
    expect(notify).not.toHaveBeenCalled()
    unregister()
  })

  it('plays the sound with a system notification when asked', async () => {
    renderNotifier({ notifications: true, notifySound: true })
    await arrive({ messages: [bob(7)], count: 1 })
    expect(FakeNotification.shown).toHaveLength(1)
    expect(mocks.playChime).toHaveBeenCalledTimes(1)
  })

  it.each<[string, () => void]>([
    ['this tab is focused', () => (focused = true)],
    ['another tab is focused', () => fromPeer({ type: 'focus', tab: 't2', focused: true })],
    ['the browser has not allowed it', () => (FakeNotification.permission = 'default')],
  ])('shows no system notification and plays nothing while %s', async (_situation, arrange) => {
    renderNotifier({ notifications: true, notifySound: true })
    arrange()
    await arrive({ messages: [bob(7)], count: 1 })
    expect(FakeNotification.shown).toHaveLength(0)
    expect(mocks.playChime).not.toHaveBeenCalled()
  })

  it.each<[NotifyDetail, string, string]>([
    ['full', 'Bob', 'Hello\nalice@example.org'],
    ['sender', 'Bob', 'alice@example.org'],
    ['none', 'New mail', 'alice@example.org'],
  ])('detail %s names %s', async (detail, title, body) => {
    renderNotifier({ notifications: true, notifyDetail: detail })
    await arrive({ messages: [bob(7)], count: 1 })
    expect(FakeNotification.shown[0].title).toBe(title)
    expect(FakeNotification.shown[0].options.body).toBe(body)
  })

  it('names a burst by its count', async () => {
    renderNotifier({ notifications: true })
    await arrive({ messages: [bob(7), bob(8), bob(9)], count: 40 })
    expect(FakeNotification.shown).toHaveLength(1)
    expect(FakeNotification.shown[0].title).toBe('40 new messages')
    expect(FakeNotification.shown[0].options.body).toBe('alice@example.org')
  })

  it('shows a banner with Open in the focused holder, with the sound', async () => {
    const opener = vi.fn()
    const unregister = registerMailOpener(opener)
    focused = true
    renderNotifier({ notifications: true, notifySystem: false, notifyBanner: true, notifySound: true })
    await arrive({ messages: [bob(7)], count: 1 })
    expect(notify).toHaveBeenCalledTimes(1)
    const [input] = notify.mock.calls[0]
    expect(input.tone).toBe('neutral')
    expect(input.text).toBe('Bob · Hello · alice@example.org')
    expect(input.action?.label).toBe('Open')
    void input.action?.onAction()
    expect(opener).toHaveBeenCalledWith({ accountId: 'a1', folder: 'INBOX', uid: 7, uidValidity: 1 })
    expect(mocks.playChime).toHaveBeenCalledTimes(1)
    expect(FakeNotification.shown).toHaveLength(0)
    unregister()
  })

  it('with neither switch shows nothing and plays nothing, but still counts', async () => {
    renderNotifier({ notifications: true, notifySystem: false, notifyBanner: false, notifySound: true })
    act(() => stream().onCounts([{ accountId: 'a1', folder: 'INBOX', unseen: 1 }]))
    await arrive({ messages: [bob(7)], count: 1 })
    expect(FakeNotification.shown).toHaveLength(0)
    expect(notify).not.toHaveBeenCalled()
    expect(mocks.playChime).not.toHaveBeenCalled()
    expect(document.title).toBe('(1) Eigenpost')
  })

  it('sends the banner to the tab the person is looking at', async () => {
    renderNotifier({ notifications: true, notifySystem: false, notifyBanner: true })
    fromPeer({ type: 'focus', tab: 't2', focused: true })
    await arrive({ messages: [bob(7)], count: 1 })
    expect(notify).not.toHaveBeenCalled()
    expect(peer.received).toContainEqual(
      expect.objectContaining({ type: 'banner', userId: USER, tab: 't2', banners: [expect.objectContaining({ count: 1 })] }),
    )
  })

  it('holds banners while no tab is focused and shows them as one on return', async () => {
    renderNotifier({ notifications: true, notifySystem: false, notifyBanner: true })
    await arrive({ messages: [bob(7)], count: 1 })
    await arrive({ messages: [bob(8, { folder: 'INBOX' })], count: 1 })
    expect(notify).not.toHaveBeenCalled()
    focused = true
    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    expect(notify).toHaveBeenCalledTimes(1)
    expect(notify.mock.calls[0][0].text).toBe('2 new messages')
  })

  it('hands held banners to another tab when the person returns there', async () => {
    renderNotifier({ notifications: true, notifySystem: false, notifyBanner: true })
    await arrive({ messages: [bob(7)], count: 1 })
    fromPeer({ type: 'focus', tab: 't2', focused: true })
    expect(peer.received).toContainEqual(expect.objectContaining({ type: 'banner', tab: 't2' }))
    expect(notify).not.toHaveBeenCalled()
  })

  it('a tab without the lock opens no stream, shows the shared total and banners sent to it', () => {
    holder = false
    renderNotifier({ notifications: true })
    expect(lockRequests).toBe(1)
    expect(mocks.streams).toHaveLength(0)
    const ask = peer.received.find((m) => (m as { type: string }).type === 'ask') as { tab: string }
    fromPeer({ type: 'total', total: 4 })
    expect(document.title).toBe('(4) Eigenpost')
    fromPeer({ type: 'banner', tab: 'someone-else', banners: [{ text: 'x', count: 1, target: null }] })
    expect(notify).not.toHaveBeenCalled()
    fromPeer({ type: 'banner', tab: ask.tab, banners: [{ text: 'Bob · Hello', count: 1, target: null }] })
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ text: 'Bob · Hello', action: undefined }))
  })

  it("ignores another person's tabs", () => {
    holder = false
    renderNotifier({ notifications: true })
    act(() => peer.postMessage({ type: 'total', userId: 'u2', total: 9 }))
    expect(document.title).toBe('Eigenpost')
  })

  it("with notifications off takes no lock and shows the open account's Inbox unread", () => {
    renderNotifier({})
    expect(lockRequests).toBe(0)
    expect(mocks.streams).toHaveLength(0)
    act(() => setInboxUnread(2))
    expect(document.title).toBe('(2) Eigenpost')
    act(() => setInboxUnread(0))
    expect(document.title).toBe('Eigenpost')
  })

  it('carries the old per-browser switch into the preference', () => {
    localStorage.setItem('imapio.notifications', 'on')
    const { value } = renderNotifier({})
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
  })

  it('closes the stream and clears the title on unmount', () => {
    const { unmount } = renderNotifier({ notifications: true })
    act(() => stream().onCounts([{ accountId: 'a1', folder: 'INBOX', unseen: 3 }]))
    unmount()
    expect(mocks.streams[0].close).toHaveBeenCalled()
    expect(document.title).toBe('Eigenpost')
  })

  describe('through the service worker', () => {
    let showNotification: ReturnType<typeof vi.fn<(title: string, options: NotificationOptions) => Promise<void>>>

    function installWorker(registration: () => Promise<unknown>) {
      Object.defineProperty(navigator, 'serviceWorker', {
        configurable: true,
        value: { getRegistration: vi.fn(registration) },
      })
    }

    beforeEach(() => {
      showNotification = vi.fn(() => Promise.resolve())
    })

    it('shows the notification through the registration, carrying what it opens', async () => {
      installWorker(() => Promise.resolve({ showNotification }))
      renderNotifier({ notifications: true })
      await arrive({ messages: [bob(7)], count: 1 })
      await waitFor(() => expect(showNotification).toHaveBeenCalledTimes(1))
      expect(showNotification).toHaveBeenCalledWith('Bob', {
        body: 'Hello\nalice@example.org',
        tag: 'eigenpost-new-mail-a1-INBOX-7',
        data: { open: { accountId: 'a1', folder: 'INBOX', uid: 7, uidValidity: 1 } },
      })
      expect(FakeNotification.shown).toHaveLength(0)
    })

    it.each<[string, () => Promise<unknown>]>([
      ['no registration', () => Promise.resolve(undefined)],
      ['the registration lookup failing', () => Promise.reject(new Error('broken'))],
    ])('falls back to a page notification with %s', async (_case, registration) => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      installWorker(registration)
      renderNotifier({ notifications: true })
      await arrive({ messages: [bob(7)], count: 1 })
      await waitFor(() => expect(FakeNotification.shown).toHaveLength(1))
      expect(FakeNotification.shown[0].title).toBe('Bob')
    })

    it('with push on for this device shows no system notification, but still the banner', async () => {
      mocks.pushState = 'on'
      installWorker(() => Promise.resolve({ showNotification }))
      renderNotifier({ notifications: true, notifyBanner: true })
      await arrive({ messages: [bob(7)], count: 1 })
      expect(showNotification).not.toHaveBeenCalled()
      expect(FakeNotification.shown).toHaveLength(0)
      focused = true
      act(() => {
        window.dispatchEvent(new Event('focus'))
      })
      expect(notify).toHaveBeenCalledTimes(1)
      expect(notify.mock.calls[0][0].text).toBe('Bob · Hello · alice@example.org')
    })
  })
})
