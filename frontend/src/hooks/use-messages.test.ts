import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mergePreviews, useMessages } from '@/hooks/use-messages'
import type { MessageListResponse, MessageSummary } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listMessages: vi.fn(),
    fetchPreviews: vi.fn(),
  }
})

import { fetchPreviews, listMessages } from '@/lib/api'

const messages: MessageSummary[] = [
  {
    uid: 991,
    envelope: {
      from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
      to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
      subject: 'Hi',
      date: '2026-07-24T10:00:00Z',
    },
    flags: ['\\Seen'],
    size: 4096,
    snippet: '',
    hasAttachments: false,
  },
]

function listed(rows: MessageSummary[]): MessageListResponse {
  return { messages: rows, uidValidity: 7 }
}

describe('useMessages', () => {
  beforeEach(() => {
    vi.mocked(listMessages).mockReset()
    vi.mocked(fetchPreviews).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('does not call the API when folder is null', async () => {
    const { result } = renderHook(() => useMessages('test', null, {}))

    expect(result.current.loading).toBe(false)
    expect(result.current.data).toBeNull()
    expect(result.current.dataFor).toBeNull()
    expect(listMessages).not.toHaveBeenCalled()
  })

  it('starts loading, then resolves to success state with data populated', async () => {
    vi.mocked(listMessages).mockResolvedValueOnce(listed(messages))

    const { result } = renderHook(() => useMessages('test', 'INBOX', { limit: 20 }))

    expect(result.current.loading).toBe(true)

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toEqual(messages)
    expect(result.current.uidValidity).toBe(7)
    expect(result.current.error).toBeNull()
    expect(result.current.dataFor).toEqual({ accountId: 'test', folder: 'INBOX' })
    expect(listMessages).toHaveBeenCalledWith('test', 'INBOX', { limit: 20, deferPreviews: true })
  })

  it('sets error state and leaves data null when the API call rejects', async () => {
    vi.mocked(listMessages).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useMessages('test', 'INBOX', {}))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toBeNull()
    expect(result.current.error?.message).toBe('boom')
    expect(result.current.dataFor).toEqual({ accountId: 'test', folder: 'INBOX' })
  })

  it('re-fetches when folder changes', async () => {
    vi.mocked(listMessages).mockResolvedValue(listed(messages))

    const { result, rerender } = renderHook(({ folder }) => useMessages('test', folder, {}), {
      initialProps: { folder: 'INBOX' },
    })

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)
    expect(listMessages).toHaveBeenLastCalledWith('test', 'INBOX', { deferPreviews: true })

    rerender({ folder: 'Sent' })

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
    expect(listMessages).toHaveBeenLastCalledWith('test', 'Sent', { deferPreviews: true })
  })

  it('re-fetches when the window (limit/before) changes', async () => {
    vi.mocked(listMessages).mockResolvedValue(listed(messages))

    const { result, rerender } = renderHook(({ win }) => useMessages('test', 'INBOX', win), {
      initialProps: { win: { limit: 20 } as { limit?: number; before?: number } },
    })

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)

    rerender({ win: { limit: 20, before: 500 } })

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
    expect(listMessages).toHaveBeenLastCalledWith('test', 'INBOX', { limit: 20, before: 500, deferPreviews: true })
  })

  it('keeps the previous folder as dataFor until the new folder lands, and drops a cancelled page', async () => {
    let resolveInbox!: (page: MessageListResponse) => void
    let resolveSent!: (page: MessageListResponse) => void
    vi.mocked(listMessages)
      .mockResolvedValueOnce(listed(messages))
      .mockReturnValueOnce(new Promise((resolve) => (resolveInbox = resolve)))
      .mockReturnValueOnce(new Promise((resolve) => (resolveSent = resolve)))
    const { result, rerender } = renderHook(({ folder }) => useMessages('test', folder, {}), {
      initialProps: { folder: 'Drafts' },
    })
    await waitFor(() => expect(result.current.dataFor).toEqual({ accountId: 'test', folder: 'Drafts' }))

    rerender({ folder: 'INBOX' })
    rerender({ folder: 'Sent' })
    expect(result.current.dataFor).toEqual({ accountId: 'test', folder: 'Drafts' })

    const sentRows = [{ ...messages[0], uid: 5 }]
    await act(async () => {
      resolveInbox(listed([{ ...messages[0], uid: 4 }]))
      resolveSent(listed(sentRows))
    })
    expect(result.current.data).toEqual(sentRows)
    expect(result.current.dataFor).toEqual({ accountId: 'test', folder: 'Sent' })
  })

  it('refetch() manually triggers another call', async () => {
    vi.mocked(listMessages).mockResolvedValue(listed(messages))

    const { result } = renderHook(() => useMessages('test', 'INBOX', {}))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)

    result.current.refetch()

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
  })
})

describe('useMessages deferred previews', () => {
  const pendingRow = (uid: number): MessageSummary => ({
    ...messages[0],
    uid,
    snippet: '',
    previewPending: true,
  })

  beforeEach(() => {
    vi.mocked(listMessages).mockReset()
    vi.mocked(fetchPreviews).mockReset()
  })

  it('requests rows without previews and leaves fetching them to the caller', async () => {
    vi.mocked(listMessages).mockResolvedValueOnce(listed([pendingRow(1), pendingRow(2)]))

    const { result } = renderHook(() => useMessages('test', 'INBOX', { limit: 50 }))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.data?.map((m) => m.previewPending)).toEqual([true, true])
    expect(listMessages).toHaveBeenCalledWith('test', 'INBOX', { limit: 50, deferPreviews: true })
    expect(fetchPreviews).not.toHaveBeenCalled()
  })

  it('mergePreviews touches only the given UIDs', () => {
    const rows = [pendingRow(1), pendingRow(2), { ...messages[0], uid: 3, snippet: 'kept' }]
    const merged = mergePreviews(rows, { 1: 'one' }, [1, 2])
    expect(merged.map((m) => [m.snippet, m.previewPending])).toEqual([
      ['one', false],
      ['', false],
      ['kept', undefined],
    ])
  })
})
