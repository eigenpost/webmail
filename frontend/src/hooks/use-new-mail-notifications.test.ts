import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessageListResponse } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, listMessages: vi.fn() }
})

import { listMessages } from '@/lib/api'
import { NEW_MAIL_BURST_MS, useNewMailNotifications } from '@/hooks/use-new-mail-notifications'

/** Stands in for the browser's Notification: records each one shown. */
class FakeNotification {
  static permission: NotificationPermission = 'granted'
  static requestPermission = vi.fn(async () => FakeNotification.permission)
  static shown: FakeNotification[] = []
  onclick: (() => void) | null = null
  close = vi.fn()
  title: string
  options: NotificationOptions
  constructor(title: string, options: NotificationOptions = {}) {
    this.title = title
    this.options = options
    FakeNotification.shown.push(this)
  }
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
}

function newest(uid: number): MessageListResponse {
  return {
    uidValidity: 42,
    messages: [
      {
        uid,
        envelope: {
          from: [{ name: 'Alice', mailbox: 'alice', host: 'example.com', email: 'alice@example.com' }],
          to: [],
          subject: 'Lunch',
          date: '2026-10-15T10:00:00Z',
        },
        flags: [],
        size: 1,
        snippet: '',
        hasAttachments: false,
      },
    ],
  }
}

describe('useNewMailNotifications', () => {
  const openMessage = vi.fn<(folder: string, uid: number, uidValidity: number) => void>()
  const openFolder = vi.fn<(folder: string) => void>()

  function setup() {
    return renderHook(() => useNewMailNotifications('acct-1', { openMessage, openFolder })).result
  }

  beforeEach(() => {
    vi.useFakeTimers()
    FakeNotification.permission = 'granted'
    FakeNotification.shown = []
    FakeNotification.requestPermission.mockClear()
    vi.stubGlobal('Notification', FakeNotification)
    window.localStorage.setItem('imapio.notifications', 'on')
    setHidden(true)
    vi.mocked(listMessages).mockReset()
    vi.mocked(listMessages).mockResolvedValue(newest(17))
    openMessage.mockReset()
    openFolder.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    window.localStorage.clear()
    setHidden(false)
  })

  it('notifies sender and subject for one new message, tagged per account', async () => {
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    expect(FakeNotification.shown).toHaveLength(0)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(listMessages).toHaveBeenCalledWith('acct-1', 'INBOX', { limit: 1, deferPreviews: true })
    expect(FakeNotification.shown).toHaveLength(1)
    const [shown] = FakeNotification.shown
    expect(shown.title).toBe('Alice')
    expect(shown.options).toMatchObject({ body: 'Lunch', tag: 'imapio-new-mail-acct-1' })
  })

  it('opens the message on click', async () => {
    const focus = vi.spyOn(window, 'focus').mockImplementation(() => {})
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    FakeNotification.shown[0].onclick?.()
    expect(focus).toHaveBeenCalled()
    expect(openMessage).toHaveBeenCalledWith('INBOX', 17, 42)
    focus.mockRestore()
  })

  it('merges a burst into one "N new messages" that opens INBOX', async () => {
    const focus = vi.spyOn(window, 'focus').mockImplementation(() => {})
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000)
    })
    act(() => result.current(8))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(listMessages).not.toHaveBeenCalled()
    expect(FakeNotification.shown).toHaveLength(1)
    const [shown] = FakeNotification.shown
    expect(shown.title).toBe('3 new messages')
    expect(shown.options.tag).toBe('imapio-new-mail-acct-1')
    shown.onclick?.()
    expect(openFolder).toHaveBeenCalledWith('INBOX')
    focus.mockRestore()
  })

  it('stays silent while the tab is visible', async () => {
    setHidden(false)
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(0)
  })

  it('stays silent when off, the default', async () => {
    window.localStorage.clear()
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(0)
    expect(FakeNotification.requestPermission).not.toHaveBeenCalled()
  })

  it('stays silent without permission', async () => {
    FakeNotification.permission = 'denied'
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(0)
  })

  it('compares the first event with the folder list\'s INBOX count', async () => {
    const { result } = renderHook(() => useNewMailNotifications('acct-1', { openMessage, openFolder }, 5))
    act(() => result.current(6))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(1)
    expect(FakeNotification.shown[0].title).toBe('Alice')
  })

  it('follows a refetched INBOX count while no burst is pending', async () => {
    const { result, rerender } = renderHook(
      ({ exists }) => useNewMailNotifications('acct-1', { openMessage, openFolder }, exists),
      { initialProps: { exists: 5 as number | null } },
    )
    rerender({ exists: 3 })
    act(() => result.current(4))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(1)
    expect(listMessages).toHaveBeenCalledTimes(1)
  })

  it('keeps a pending burst when the INBOX count is refetched', async () => {
    const { result, rerender } = renderHook(
      ({ exists }) => useNewMailNotifications('acct-1', { openMessage, openFolder }, exists),
      { initialProps: { exists: 5 as number | null } },
    )
    act(() => result.current(6))
    // A refetch that already sees the next arrival must not swallow it.
    rerender({ exists: 7 })
    act(() => result.current(7))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(1)
    expect(FakeNotification.shown[0].title).toBe('2 new messages')
  })

  it('without a folder count, takes the first event as the baseline and ignores decreases', async () => {
    const result = setup()
    act(() => result.current(5))
    act(() => result.current(4))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NEW_MAIL_BURST_MS)
    })
    expect(FakeNotification.shown).toHaveLength(0)
  })
})
