import { renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useFolders } from '@/hooks/use-folders'
import type { Folder } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listFolders: vi.fn(),
  }
})

import { listFolders } from '@/lib/api'

const folders: Folder[] = [
  { name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 2, unseen: 1 },
]

describe('useFolders', () => {
  beforeEach(() => {
    vi.mocked(listFolders).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts loading, then resolves to success state with data populated', async () => {
    vi.mocked(listFolders).mockResolvedValueOnce(folders)

    const { result } = renderHook(() => useFolders('test'))

    expect(result.current.loading).toBe(true)
    expect(result.current.data).toBeNull()

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toEqual(folders)
    expect(result.current.error).toBeNull()
    expect(listFolders).toHaveBeenCalledWith('test')
  })

  it('sets error state and leaves data null when the API call rejects', async () => {
    vi.mocked(listFolders).mockRejectedValueOnce(new Error('boom'))

    const { result } = renderHook(() => useFolders('test'))

    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.data).toBeNull()
    expect(result.current.error).not.toBeNull()
    expect(result.current.error?.message).toBe('boom')
  })

  it('re-fetches when accountId changes', async () => {
    vi.mocked(listFolders).mockResolvedValue(folders)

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
    vi.mocked(listFolders).mockResolvedValue(folders)

    const { result } = renderHook(() => useFolders('test'))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(listFolders).toHaveBeenCalledTimes(1)

    result.current.refetch()

    await waitFor(() => expect(listFolders).toHaveBeenCalledTimes(2))
  })
})
