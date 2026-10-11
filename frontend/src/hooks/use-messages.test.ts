import { renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useMessages } from '@/hooks/use-messages'
import type { MessageSummary } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listMessages: vi.fn(),
  }
})

import { listMessages } from '@/lib/api'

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

describe('useMessages', () => {
  beforeEach(() => {
    vi.mocked(listMessages).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('does not call the API when folder is null', async () => {
    const { result } = renderHook(() => useMessages('test', null, {}))

    expect(result.current.loading).toBe(false)
    expect(result.current.data).toBeNull()
    expect(listMessages).not.toHaveBeenCalled()
  })

  it('starts loading, then resolves to success state with data populated', async () => {
    vi.mocked(listMessages).mockResolvedValueOnce(messages)

    const { result } = renderHook(() => useMessages('test', 'INBOX', { limit: 20 }))

    expect(result.current.loading).toBe(true)

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toEqual(messages)
    expect(result.current.error).toBeNull()
    expect(listMessages).toHaveBeenCalledWith('test', 'INBOX', { limit: 20 })
  })

  it('sets error state and leaves data null when the API call rejects', async () => {
    vi.mocked(listMessages).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useMessages('test', 'INBOX', {}))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toBeNull()
    expect(result.current.error?.message).toBe('boom')
  })

  it('re-fetches when folder changes', async () => {
    vi.mocked(listMessages).mockResolvedValue(messages)

    const { result, rerender } = renderHook(({ folder }) => useMessages('test', folder, {}), {
      initialProps: { folder: 'INBOX' },
    })

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)
    expect(listMessages).toHaveBeenLastCalledWith('test', 'INBOX', {})

    rerender({ folder: 'Sent' })

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
    expect(listMessages).toHaveBeenLastCalledWith('test', 'Sent', {})
  })

  it('re-fetches when the window (limit/before) changes', async () => {
    vi.mocked(listMessages).mockResolvedValue(messages)

    const { result, rerender } = renderHook(({ win }) => useMessages('test', 'INBOX', win), {
      initialProps: { win: { limit: 20 } as { limit?: number; before?: number } },
    })

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)

    rerender({ win: { limit: 20, before: 500 } })

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
    expect(listMessages).toHaveBeenLastCalledWith('test', 'INBOX', { limit: 20, before: 500 })
  })

  it('refetch() manually triggers another call', async () => {
    vi.mocked(listMessages).mockResolvedValue(messages)

    const { result } = renderHook(() => useMessages('test', 'INBOX', {}))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listMessages).toHaveBeenCalledTimes(1)

    result.current.refetch()

    await waitFor(() => expect(listMessages).toHaveBeenCalledTimes(2))
  })
})
