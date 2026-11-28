/** Reading the new-mail stream (docs/api/live-and-notifications.md#new-mail-stream). */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api'
import type { OpenEventStreamOptions } from '@/lib/event-stream'
import { RECONNECT_DELAYS_MS } from '@/lib/event-stream'
import {
  connectNotificationStream,
  NOTIFICATIONS_PATH,
  parseArrived,
  parseCounts,
  type NotificationStreamOptions,
} from '@/lib/notification-stream'

const message = {
  accountId: 'a1',
  folder: 'INBOX',
  uid: 7,
  uidValidity: 1,
  from: { name: 'Bob', email: 'bob@example.net' },
  subject: 'Hello',
}

describe('parseArrived', () => {
  it('reads messages and the count of all of them', () => {
    expect(parseArrived(JSON.stringify({ messages: [message], count: 40 }))).toEqual({ messages: [message], count: 40 })
  })

  it('fills a missing sender and subject, drops a message without its place, and never counts fewer than listed', () => {
    const arrived = parseArrived(
      JSON.stringify({ messages: [{ accountId: 'a1', folder: 'INBOX', uid: 8, uidValidity: 1 }, { uid: 9 }], count: 0 }),
    )
    expect(arrived).toEqual({
      messages: [{ accountId: 'a1', folder: 'INBOX', uid: 8, uidValidity: 1, from: { name: '', email: '' }, subject: '' }],
      count: 1,
    })
  })

  it('ignores nothing new and unreadable data', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    expect(parseArrived(JSON.stringify({ messages: [], count: 0 }))).toBeNull()
    expect(parseArrived('{')).toBeNull()
    expect(parseArrived(JSON.stringify({ count: 3 }))).toBeNull()
    vi.restoreAllMocks()
  })
})

describe('parseCounts', () => {
  it('keeps well-formed folders only', () => {
    const data = JSON.stringify({
      folders: [
        { accountId: 'a1', folder: 'INBOX', unseen: 3 },
        { accountId: 'a1', folder: 'Work', unseen: -1 },
        { accountId: 'a2', folder: 'INBOX' },
        'x',
      ],
    })
    expect(parseCounts(data)).toEqual([{ accountId: 'a1', folder: 'INBOX', unseen: 3 }])
    expect(parseCounts(JSON.stringify({}))).toBeNull()
  })
})

describe('connectNotificationStream', () => {
  let opened: OpenEventStreamOptions[]
  let paths: string[]
  let closes: ReturnType<typeof vi.fn>[]

  beforeEach(() => {
    vi.useFakeTimers()
    opened = []
    paths = []
    closes = []
    vi.spyOn(console, 'warn').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  function connect(extra: Partial<NotificationStreamOptions> = {}) {
    const options = {
      onArrived: vi.fn(),
      onCounts: vi.fn(),
      onOpen: vi.fn(),
      onStopped: vi.fn(),
      openStream: (path: string, stream: OpenEventStreamOptions) => {
        paths.push(path)
        opened.push(stream)
        const close = vi.fn()
        closes.push(close)
        return close
      },
      ...extra,
    }
    const close = connectNotificationStream(options)
    return { options, close, last: () => opened[opened.length - 1] }
  }

  it('opens the stream and hands on arrived and counts', () => {
    const { options, last } = connect()
    expect(paths).toEqual([NOTIFICATIONS_PATH])
    last().onOpen?.()
    last().onEvent({ id: null, event: 'counts', data: JSON.stringify({ folders: [{ accountId: 'a1', folder: 'INBOX', unseen: 1 }] }) })
    last().onEvent({ id: null, event: 'arrived', data: JSON.stringify({ messages: [message], count: 1 }) })
    last().onEvent({ id: null, event: 'server', data: JSON.stringify({ accountId: 'a1', reachable: false }) })
    expect(options.onOpen).toHaveBeenCalledTimes(1)
    expect(options.onCounts).toHaveBeenCalledWith([{ accountId: 'a1', folder: 'INBOX', unseen: 1 }])
    expect(options.onArrived).toHaveBeenCalledWith({ messages: [message], count: 1 })
  })

  it('stops for good on off', () => {
    const { options, last } = connect()
    last().onEvent({ id: null, event: 'off', data: '' })
    expect(options.onStopped).toHaveBeenCalledWith('off')
    expect(closes[0]).toHaveBeenCalled()
    vi.advanceTimersByTime(60_000)
    expect(opened).toHaveLength(1)
  })

  it.each<[number, string]>([
    [401, 'signed-out'],
    [404, 'unavailable'],
  ])('stops on %i as %s', (status, reason) => {
    const { options, last } = connect()
    last().onEnd(new ApiError({ status, code: undefined, message: 'no' }))
    expect(options.onStopped).toHaveBeenCalledWith(reason)
  })

  it('reconnects after a network failure with backoff', () => {
    const { options, last } = connect()
    last().onEnd(new TypeError('network'))
    vi.advanceTimersByTime(RECONNECT_DELAYS_MS[0] - 1)
    expect(opened).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(opened).toHaveLength(2)
    last().onEnd(new ApiError({ status: 503, code: undefined, message: 'busy' }))
    vi.advanceTimersByTime(RECONNECT_DELAYS_MS[1])
    expect(opened).toHaveLength(3)
    expect(options.onStopped).not.toHaveBeenCalled()
  })

  it('refreshes the token and reconnects when it expired, and stops when it cannot', async () => {
    const refreshToken = vi.fn().mockResolvedValueOnce(true).mockResolvedValueOnce(false)
    const { options, last } = connect({ refreshToken })
    last().onEvent({ id: null, event: 'token-expired', data: '' })
    last().onEnd(null)
    await vi.waitFor(() => expect(opened).toHaveLength(2))
    last().onEvent({ id: null, event: 'token-expired', data: '' })
    last().onEnd(null)
    await vi.waitFor(() => expect(options.onStopped).toHaveBeenCalledWith('signed-out'))
    expect(opened).toHaveLength(2)
  })

  it('closing ends the stream and any reconnect', () => {
    const { close, last } = connect()
    last().onEnd(new TypeError('network'))
    close()
    vi.advanceTimersByTime(60_000)
    expect(opened).toHaveLength(1)
  })
})
