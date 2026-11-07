import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useFolders } from '@/hooks/use-folders'
import type { Folder, FoldersResponse, SpecialFolders } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listFolders: vi.fn(),
  }
})

import { ApiError, listFolders } from '@/lib/api'

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 1, uidNext: 1 },
]

const specialFolders: SpecialFolders = { trash: 'Trash', archive: null }

const response: FoldersResponse = { folders, specialFolders, subscriptionKnown: true }

describe('useFolders', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts loading, then resolves to success state with data and specialFolders populated', async () => {
    vi.mocked(listFolders).mockResolvedValueOnce(response)

    const { result } = renderHook(() => useFolders('test'))

    expect(result.current.loading).toBe(true)
    expect(result.current.data).toBeNull()

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toEqual(folders)
    expect(result.current.specialFolders).toEqual(specialFolders)
    expect(result.current.error).toBeNull()
    expect(listFolders).toHaveBeenCalledWith('test')
  })

  it('sets error state and leaves data/specialFolders null when the API call rejects', async () => {
    vi.mocked(listFolders).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useFolders('test'))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toBeNull()
    expect(result.current.specialFolders).toBeNull()
    expect(result.current.error).not.toBeNull()
    expect(result.current.error?.message).toBe('boom')
  })

  it('re-fetches when accountId changes', async () => {
    vi.mocked(listFolders).mockResolvedValue(response)

    const { result, rerender } = renderHook(({ accountId }) => useFolders(accountId), {
      initialProps: { accountId: 'acct-1' },
    })

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listFolders).toHaveBeenCalledTimes(1)
    expect(listFolders).toHaveBeenLastCalledWith('acct-1')

    rerender({ accountId: 'acct-2' })

    await waitFor(() => expect(listFolders).toHaveBeenCalledTimes(2))
    expect(listFolders).toHaveBeenLastCalledWith('acct-2')
  })

  it('refetch() manually triggers another call', async () => {
    vi.mocked(listFolders).mockResolvedValue(response)

    const { result } = renderHook(() => useFolders('test'))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listFolders).toHaveBeenCalledTimes(1)

    result.current.refetch()

    await waitFor(() => expect(listFolders).toHaveBeenCalledTimes(2))
  })

  it('refetch() revalidates silently — loading never flips back to true once data has loaded once', async () => {
    // Mark read/unread, archive, and delete all call refetch() after every single
    // action; if this ever regresses, the whole sidebar rail flashes back to its
    // loading skeleton on every one of those actions instead of updating quietly.
    let resolveSecondFetch!: (value: FoldersResponse) => void
    vi.mocked(listFolders)
      .mockResolvedValueOnce(response)
      .mockImplementationOnce(() => new Promise((resolve) => (resolveSecondFetch = resolve)))

    const { result } = renderHook(() => useFolders('test'))
    await waitFor(() => expect(result.current.loading).toBe(false))

    result.current.refetch()
    await waitFor(() => expect(listFolders).toHaveBeenCalledTimes(2))

    // The second fetch is still in flight (its promise is deliberately unresolved
    // above) — loading must stay false throughout, and the previous data must stay
    // visible, not flash to null while waiting.
    expect(result.current.loading).toBe(false)
    expect(result.current.data).toEqual(folders)

    resolveSecondFetch(response)
    await waitFor(() => expect(result.current.data).toEqual(folders))
    expect(result.current.loading).toBe(false)
  })

  it('a failed refetch keeps the last-known-good data/specialFolders instead of blanking them', async () => {
    vi.mocked(listFolders).mockResolvedValueOnce(response).mockRejectedValueOnce(new Error('transient'))

    const { result } = renderHook(() => useFolders('test'))
    await waitFor(() => expect(result.current.data).toEqual(folders))

    result.current.refetch()

    await waitFor(() => expect(result.current.error?.message).toBe('transient'))
    // The rail should still show the last folders it successfully loaded, not go
    // blank over one failed background revalidation.
    expect(result.current.data).toEqual(folders)
    expect(result.current.specialFolders).toEqual(specialFolders)
  })
})

describe('useFolders setFolderCounts', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
  })

  it('updates one folder in place without a request', async () => {
    vi.mocked(listFolders).mockResolvedValueOnce({
      folders: [
        { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 1, uidNext: 1 },
        { name: 'Sent', delimiter: '/', attributes: [], uidValidity: 2, exists: 3, unseen: 0, uidNext: 1 },
      ],
      specialFolders: { trash: null, archive: null },
      subscriptionKnown: true,
    } satisfies FoldersResponse)
    const { result } = renderHook(() => useFolders('acct'))
    await waitFor(() => expect(result.current.data).not.toBeNull())

    act(() => result.current.setFolderCounts('inbox', { exists: 6, unseen: 2 }))

    expect(result.current.data?.[0]).toMatchObject({ name: 'INBOX', exists: 6, unseen: 2 })
    expect(result.current.data?.[1]).toMatchObject({ name: 'Sent', exists: 3, unseen: 0 })
    expect(listFolders).toHaveBeenCalledTimes(1)
  })
})

describe('useFolders without an account', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
  })

  it('makes no request and reports an idle state while accountId is empty', async () => {
    vi.mocked(listFolders).mockResolvedValue(response)

    const { result } = renderHook(() => useFolders(''))

    await act(async () => {})

    expect(listFolders).not.toHaveBeenCalled()
    expect(result.current.loading).toBe(false)
    expect(result.current.data).toBeNull()
    expect(result.current.specialFolders).toBeNull()
    expect(result.current.error).toBeNull()
  })

  it('fetches once when accountId changes from empty to a real ID, showing loading first', async () => {
    vi.mocked(listFolders).mockResolvedValue(response)

    const { result, rerender } = renderHook(({ id }) => useFolders(id), { initialProps: { id: '' } })
    rerender({ id: 'test' })

    expect(result.current.loading).toBe(true)
    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(listFolders).toHaveBeenCalledTimes(1)
    expect(listFolders).toHaveBeenCalledWith('test')
    expect(result.current.data).toEqual(folders)
  })
})

describe('useFolders retry while the server is unreachable', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  const unavailable = () => new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' })

  /** Lets the pending listFolders promise settle. */
  async function settle() {
    await act(async () => {})
  }

  it('retries a 502 first load every 10 s and stops once it succeeds', async () => {
    vi.mocked(listFolders)
      .mockRejectedValueOnce(unavailable())
      .mockRejectedValueOnce(unavailable())
      .mockResolvedValue(response)
    const { result } = renderHook(() => useFolders('test'))
    await settle()
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(listFolders).toHaveBeenCalledTimes(1)

    await act(async () => vi.advanceTimersByTime(9_999))
    expect(listFolders).toHaveBeenCalledTimes(1)
    await act(async () => vi.advanceTimersByTime(1))
    expect(listFolders).toHaveBeenCalledTimes(2)
    // The error stays shown while retrying.
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.loading).toBe(false)

    await act(async () => vi.advanceTimersByTime(10_000))
    expect(listFolders).toHaveBeenCalledTimes(3)
    expect(result.current.data).toEqual(folders)
    expect(result.current.error).toBeNull()

    await act(async () => vi.advanceTimersByTime(60_000))
    expect(listFolders).toHaveBeenCalledTimes(3)
  })

  it('retries a network error', async () => {
    vi.mocked(listFolders).mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue(response)
    const { result } = renderHook(() => useFolders('test'))
    await settle()

    await act(async () => vi.advanceTimersByTime(10_000))

    expect(listFolders).toHaveBeenCalledTimes(2)
    expect(result.current.data).toEqual(folders)
  })

  it.each([
    ['404', new ApiError({ status: 404, code: 'not_found', message: 'x' })],
    ['reauth_required', new ApiError({ status: 409, code: 'reauth_required', message: 'x' })],
  ])('does not retry a %s', async (_name, err) => {
    vi.mocked(listFolders).mockRejectedValueOnce(err)
    renderHook(() => useFolders('test'))
    await settle()

    await act(async () => vi.advanceTimersByTime(60_000))

    expect(listFolders).toHaveBeenCalledTimes(1)
  })

  it('does not retry a failed refetch while folders are shown', async () => {
    vi.mocked(listFolders).mockResolvedValueOnce(response).mockRejectedValueOnce(unavailable())
    const { result } = renderHook(() => useFolders('test'))
    await settle()
    act(() => result.current.refetch())
    await settle()
    expect(result.current.error).toBeInstanceOf(ApiError)

    await act(async () => vi.advanceTimersByTime(60_000))

    expect(listFolders).toHaveBeenCalledTimes(2)
    expect(result.current.data).toEqual(folders)
  })

  it('stops retrying on unmount', async () => {
    vi.mocked(listFolders).mockRejectedValue(unavailable())
    const { unmount } = renderHook(() => useFolders('test'))
    await settle()
    unmount()

    await act(async () => vi.advanceTimersByTime(60_000))

    expect(listFolders).toHaveBeenCalledTimes(1)
  })
})

describe('useFolders subscriptionKnown (specs/020 contracts/preferences.md)', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it.each([true, false])('passes the reply’s subscriptionKnown (%s) through', async (known) => {
    vi.mocked(listFolders).mockResolvedValueOnce({ ...response, subscriptionKnown: known })

    const { result } = renderHook(() => useFolders('test'))
    expect(result.current.subscriptionKnown).toBe(false)

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.subscriptionKnown).toBe(known)
  })

  it('is false after a failed first load', async () => {
    vi.mocked(listFolders).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useFolders('test'))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.subscriptionKnown).toBe(false)
  })

  it('is false without an account', () => {
    const { result } = renderHook(() => useFolders(''))
    expect(result.current.subscriptionKnown).toBe(false)
  })

  it('follows the account it is for', async () => {
    vi.mocked(listFolders).mockImplementation(async (accountId: string) => ({
      ...response,
      subscriptionKnown: accountId === 'known',
    }))

    const { result, rerender } = renderHook(({ id }) => useFolders(id), { initialProps: { id: 'known' } })
    await waitFor(() => expect(result.current.subscriptionKnown).toBe(true))

    rerender({ id: 'unknown' })
    await waitFor(() => expect(listFolders).toHaveBeenLastCalledWith('unknown'))
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.subscriptionKnown).toBe(false)
  })
})
