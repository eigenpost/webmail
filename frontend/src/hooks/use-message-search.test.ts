import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useMessageSearch } from '@/hooks/use-message-search'
import type { SearchFilters, SearchResult } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    searchMessages: vi.fn(),
  }
})

import { searchMessages } from '@/lib/api'

const results: SearchResult[] = [
  {
    folder: 'INBOX',
    uidValidity: 7,
    message: {
      uid: 1,
      envelope: {
        from: [{ name: '', mailbox: 'a', host: 'example.com', email: 'a@example.com' }],
        to: [{ name: '', mailbox: 'b', host: 'example.com', email: 'b@example.com' }],
        subject: 'Invoice',
        date: '2026-07-01T10:00:00Z',
      },
      flags: [],
      size: 100,
      snippet: '',
      hasAttachments: false,
    },
  },
]

describe('useMessageSearch', () => {
  beforeEach(() => {
    vi.mocked(searchMessages).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('never calls searchMessages for an empty query', async () => {
    const { result } = renderHook(() => useMessageSearch('acct-1', '', 'folder', 'INBOX', 0))

    // Give any (incorrect) debounced fetch a chance to fire before asserting it didn't.
    await new Promise((resolve) => setTimeout(resolve, 10))

    expect(searchMessages).not.toHaveBeenCalled()
    expect(result.current.hasActiveSearch).toBe(false)
    expect(result.current.results).toEqual([])
    expect(result.current.loading).toBe(false)
  })

  it('never calls searchMessages for a whitespace-only query', async () => {
    const { result } = renderHook(() => useMessageSearch('acct-1', '   ', 'folder', 'INBOX', 0))

    await new Promise((resolve) => setTimeout(resolve, 10))

    expect(searchMessages).not.toHaveBeenCalled()
    expect(result.current.hasActiveSearch).toBe(false)
  })

  it('starts loading, then resolves to a success state with results populated', async () => {
    vi.mocked(searchMessages).mockResolvedValueOnce({ results })

    const { result } = renderHook(() => useMessageSearch('acct-1', 'invoice', 'folder', 'INBOX', 0))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.hasActiveSearch).toBe(true)
    expect(result.current.results).toEqual(results)
    expect(result.current.error).toBeNull()
    expect(searchMessages).toHaveBeenCalledWith('acct-1', { q: 'invoice', scope: 'folder', folder: 'INBOX' })
  })

  it('passes scope: all_folders through and omits folder as undefined when null', async () => {
    vi.mocked(searchMessages).mockResolvedValueOnce({ results: [] })

    renderHook(() => useMessageSearch('acct-1', 'invoice', 'all_folders', null, 0))

    await waitFor(() =>
      expect(searchMessages).toHaveBeenCalledWith('acct-1', {
        q: 'invoice',
        scope: 'all_folders',
        folder: undefined,
      }),
    )
  })

  it('sets error state and clears results when the API call rejects', async () => {
    vi.mocked(searchMessages).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useMessageSearch('acct-1', 'invoice', 'folder', 'INBOX', 0))

    await waitFor(() => expect(result.current.error).not.toBeNull())

    expect(result.current.results).toEqual([])
    expect(result.current.error?.message).toBe('boom')
    expect(result.current.loading).toBe(false)
  })

  it('resolves with an empty results array on a 200 with no matches (not an error)', async () => {
    vi.mocked(searchMessages).mockResolvedValueOnce({ results: [] })

    const { result } = renderHook(() => useMessageSearch('acct-1', 'nomatch', 'folder', 'INBOX', 0))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.hasActiveSearch).toBe(true)
    expect(result.current.results).toEqual([])
    expect(result.current.error).toBeNull()
  })

  it('re-fetches when the debounced query changes', async () => {
    vi.mocked(searchMessages).mockResolvedValue({ results })

    const { rerender } = renderHook(({ query }) => useMessageSearch('acct-1', query, 'folder', 'INBOX', 0), {
      initialProps: { query: 'invoice' },
    })

    await waitFor(() => expect(searchMessages).toHaveBeenCalledTimes(1))

    rerender({ query: 'receipt' })

    await waitFor(() => expect(searchMessages).toHaveBeenCalledTimes(2))
    expect(searchMessages).toHaveBeenLastCalledWith('acct-1', { q: 'receipt', scope: 'folder', folder: 'INBOX' })
  })

  it('clearing the query back to empty returns to the no-active-search state without another fetch', async () => {
    vi.mocked(searchMessages).mockResolvedValueOnce({ results })

    const { result, rerender } = renderHook(({ query }) => useMessageSearch('acct-1', query, 'folder', 'INBOX', 0), {
      initialProps: { query: 'invoice' },
    })

    await waitFor(() => expect(result.current.results).toEqual(results))

    rerender({ query: '' })

    await waitFor(() => expect(result.current.hasActiveSearch).toBe(false))
    expect(result.current.results).toEqual([])
    expect(searchMessages).toHaveBeenCalledTimes(1)
  })
  // The debounced query used to outlive a folder switch, so the old query ran
  // once in the new folder before the cleared input caught up.
  it('drops the debounced query when the folder changes, so it never runs in the new folder', async () => {
    vi.mocked(searchMessages).mockResolvedValue({ results })

    const { result, rerender } = renderHook(
      ({ query, folder }) => useMessageSearch('acct-1', query, 'folder', folder, 50),
      { initialProps: { query: '', folder: 'INBOX' } },
    )
    rerender({ query: 'invoice', folder: 'INBOX' })
    await waitFor(() => expect(result.current.results).toEqual(results))
    expect(searchMessages).toHaveBeenCalledTimes(1)

    // The list switches folder, then clears its search input. Fake time runs every debounce out
    // without waiting it out.
    vi.useFakeTimers()
    try {
      rerender({ query: 'invoice', folder: 'Archive' })
      expect(result.current.hasActiveSearch).toBe(false)
      rerender({ query: '', folder: 'Archive' })
      await act(async () => {
        await vi.advanceTimersByTimeAsync(150)
      })
    } finally {
      vi.useRealTimers()
    }

    expect(searchMessages).toHaveBeenCalledTimes(1)
    expect(result.current.hasActiveSearch).toBe(false)
    expect(result.current.results).toEqual([])
  })

  it('refetch re-runs the current search once, and does nothing without one', async () => {
    const fresh = [{ ...results[0], uidValidity: 8 }]
    vi.mocked(searchMessages).mockResolvedValueOnce({ results }).mockResolvedValueOnce({ results: fresh })

    const { result, rerender } = renderHook(({ query }) => useMessageSearch('acct-1', query, 'folder', 'INBOX', 0), {
      initialProps: { query: '' },
    })
    act(() => result.current.refetch())
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(searchMessages).not.toHaveBeenCalled()

    rerender({ query: 'invoice' })
    await waitFor(() => expect(result.current.results).toEqual(results))

    act(() => result.current.refetch())
    await waitFor(() => expect(result.current.results).toEqual(fresh))
    expect(searchMessages).toHaveBeenCalledTimes(2)
    expect(searchMessages).toHaveBeenLastCalledWith('acct-1', { q: 'invoice', scope: 'folder', folder: 'INBOX' })
  })

  describe('filters', () => {
    function mountWith(initial: SearchFilters | undefined, query = '', debounceMs = 0) {
      return renderHook(
        ({ filters }) => useMessageSearch('acct-1', query, 'folder', 'INBOX', debounceMs, filters),
        { initialProps: { filters: initial } },
      )
    }

    it('makes a search with no words', async () => {
      vi.mocked(searchMessages).mockResolvedValueOnce({ results })

      const { result } = mountWith({ unread: true })

      await waitFor(() => expect(result.current.results).toEqual(results))
      expect(result.current.hasActiveSearch).toBe(true)
      expect(searchMessages).toHaveBeenCalledWith('acct-1', {
        q: '',
        scope: 'folder',
        folder: 'INBOX',
        filters: { unread: true },
      })
    })

    it('searches again once a change has settled, not per change', async () => {
      vi.mocked(searchMessages).mockResolvedValue({ results })
      const { rerender } = mountWith({ unread: true }, 'invoice', 50)
      await waitFor(() => expect(searchMessages).toHaveBeenCalledTimes(1))

      rerender({ filters: { unread: true, flagged: true } })
      rerender({ filters: { unread: true, flagged: true, largerMb: 5 } })
      expect(searchMessages).toHaveBeenCalledTimes(1)

      await waitFor(() => expect(searchMessages).toHaveBeenCalledTimes(2))
      expect(searchMessages).toHaveBeenLastCalledWith('acct-1', {
        q: 'invoice',
        scope: 'folder',
        folder: 'INBOX',
        filters: { unread: true, flagged: true, largerMb: 5 },
      })
    })

    it('does not search again for equal filters in a new object', async () => {
      vi.mocked(searchMessages).mockResolvedValue({ results })
      const { rerender } = mountWith({ from: 'alice' })
      await waitFor(() => expect(searchMessages).toHaveBeenCalledTimes(1))

      rerender({ filters: { from: 'alice' } })
      await new Promise((resolve) => setTimeout(resolve, 20))

      expect(searchMessages).toHaveBeenCalledTimes(1)
    })

    it('exposes skipped, and resets it with the next answer and when the search ends', async () => {
      vi.mocked(searchMessages)
        .mockResolvedValueOnce({ results, skipped: ['attachments'] })
        .mockResolvedValueOnce({ results })
      const { result, rerender } = mountWith({ attachments: true })
      await waitFor(() => expect(result.current.skipped).toEqual(['attachments']))

      rerender({ filters: { attachments: true, unread: true } })
      await waitFor(() => expect(result.current.skipped).toEqual([]))
      expect(searchMessages).toHaveBeenCalledTimes(2)

      vi.mocked(searchMessages).mockResolvedValueOnce({ results, skipped: ['since', 'until'] })
      rerender({ filters: { since: '2026-11-20', until: '2026-11-27' } })
      await waitFor(() => expect(result.current.skipped).toEqual(['since', 'until']))

      rerender({ filters: undefined })
      await waitFor(() => expect(result.current.hasActiveSearch).toBe(false))
      expect(result.current.skipped).toEqual([])
    })
  })
})
