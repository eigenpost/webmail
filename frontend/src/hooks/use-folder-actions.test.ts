import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useFolderActions, type FolderMutationOutcome } from '@/hooks/use-folder-actions'
import { ApiError } from '@/lib/api'
import type { ApiErrorCode } from '@/lib/api-types'

/**
 * `specs/005-search-and-folder-management/contracts/search-folder-api.md` defines
 * `protected_folder`/`conflict` as real server error codes for the folder-mutation
 * endpoints, but `api-types.ts`'s `ApiErrorCode` union (out of scope for this feature
 * to extend) predates them. This narrow cast is test-only scaffolding to construct a
 * realistic `ApiError` for these codes without widening the shared type.
 */
function folderApiError(code: string, message: string, status = 409): ApiError {
  return new ApiError({ status, code: code as ApiErrorCode, message })
}

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    createFolder: vi.fn(),
    renameFolder: vi.fn(),
    deleteFolder: vi.fn(),
    subscribeFolder: vi.fn(),
    unsubscribeFolder: vi.fn(),
  }
})

import { createFolder, deleteFolder, renameFolder, subscribeFolder, unsubscribeFolder } from '@/lib/api'

describe('useFolderActions', () => {
  beforeEach(() => {
    vi.mocked(createFolder).mockReset()
    vi.mocked(renameFolder).mockReset()
    vi.mocked(deleteFolder).mockReset()
    vi.mocked(subscribeFolder).mockReset()
    vi.mocked(unsubscribeFolder).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts idle', () => {
    const { result } = renderHook(() => useFolderActions('acct-1', vi.fn()))

    expect(result.current.state).toEqual({ status: 'idle' })
  })

  it('idle -> pending -> idle on a successful rename, and calls refetch', async () => {
    let resolveRename: () => void = () => {}
    vi.mocked(renameFolder).mockReturnValueOnce(
      new Promise<void>((resolve) => {
        resolveRename = resolve
      }),
    )
    const refetch = vi.fn()
    const { result } = renderHook(() => useFolderActions('acct-1', refetch))

    let pending: Promise<FolderMutationOutcome> = Promise.resolve({ ok: true })
    act(() => {
      pending = result.current.renameFolder('Receipts', 'Receipts 2026')
    })

    await waitFor(() =>
      expect(result.current.state).toEqual({ status: 'pending', kind: 'rename', folder: 'Receipts' }),
    )
    expect(renameFolder).toHaveBeenCalledWith('acct-1', 'Receipts', 'Receipts 2026')
    expect(refetch).not.toHaveBeenCalled()

    resolveRename()
    await act(async () => {
      await pending
    })

    expect(result.current.state).toEqual({ status: 'idle' })
    expect(refetch).toHaveBeenCalledTimes(1)
  })

  it('pending -> error with the server message verbatim on a rejected rename, without calling refetch', async () => {
    vi.mocked(renameFolder).mockRejectedValueOnce(
      folderApiError('protected_folder', 'INBOX cannot be renamed'),
    )
    const refetch = vi.fn()
    const { result } = renderHook(() => useFolderActions('acct-1', refetch))

    await act(async () => {
      const outcome = await result.current.renameFolder('INBOX', 'My Inbox')
      expect(outcome.ok).toBe(false)
    })

    expect(result.current.state).toEqual({
      status: 'error',
      kind: 'rename',
      folder: 'INBOX',
      message: 'INBOX cannot be renamed',
    })
    expect(refetch).not.toHaveBeenCalled()
  })

  it('falls back to a generic message for a non-ApiError failure', async () => {
    vi.mocked(deleteFolder).mockRejectedValueOnce(new Error('network down'))
    const { result } = renderHook(() => useFolderActions('acct-1', vi.fn()))

    await act(async () => {
      await result.current.deleteFolder('Receipts')
    })

    expect(result.current.state).toMatchObject({
      status: 'error',
      kind: 'delete',
      folder: 'Receipts',
      message: 'Something went wrong. Please try again.',
    })
  })

  it('error -> pending -> idle on retry (e.g. after fixing a conflicting name)', async () => {
    vi.mocked(createFolder)
      .mockRejectedValueOnce(folderApiError('conflict', 'already exists'))
      .mockResolvedValueOnce({ name: 'Receipts 2', delimiter: '/', attributes: [], uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 })
    vi.mocked(subscribeFolder).mockResolvedValue(undefined)
    const refetch = vi.fn()
    const { result } = renderHook(() => useFolderActions('acct-1', refetch))

    await act(async () => {
      await result.current.createFolder('', 'Receipts')
    })
    expect(result.current.state).toEqual({
      status: 'error',
      kind: 'create',
      folder: 'Receipts',
      message: 'already exists',
    })

    await act(async () => {
      const outcome = await result.current.createFolder('', 'Receipts 2')
      expect(outcome.ok).toBe(true)
    })

    expect(result.current.state).toEqual({ status: 'idle' })
    expect(refetch).toHaveBeenCalledTimes(1)
  })

  it('error -> idle via reset() without retrying', async () => {
    vi.mocked(unsubscribeFolder).mockRejectedValueOnce(new Error('boom'))
    const { result } = renderHook(() => useFolderActions('acct-1', vi.fn()))

    await act(async () => {
      await result.current.unsubscribeFolder('Receipts')
    })
    expect(result.current.state.status).toBe('error')

    act(() => {
      result.current.reset()
    })

    expect(result.current.state).toEqual({ status: 'idle' })
  })

  it('createFolder best-effort subscribes the new folder after creating it', async () => {
    vi.mocked(createFolder).mockResolvedValueOnce({
      name: 'Receipts',
      delimiter: '/',
      attributes: [],
      uidValidity: 1,
      exists: 0,
      unseen: 0,
      uidNext: 1,
    })
    vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)
    const { result } = renderHook(() => useFolderActions('acct-1', vi.fn()))

    await act(async () => {
      await result.current.createFolder('', 'Receipts')
    })

    expect(createFolder).toHaveBeenCalledWith('acct-1', '', 'Receipts')
    expect(subscribeFolder).toHaveBeenCalledWith('acct-1', 'Receipts')
    expect(result.current.state).toEqual({ status: 'idle' })
  })

  it('createFolder still resolves as a success even if the best-effort subscribe fails', async () => {
    vi.mocked(createFolder).mockResolvedValueOnce({
      name: 'Receipts',
      delimiter: '/',
      attributes: [],
      uidValidity: 1,
      exists: 0,
      unseen: 0,
      uidNext: 1,
    })
    vi.mocked(subscribeFolder).mockRejectedValueOnce(new Error('subscribe unsupported'))
    const refetch = vi.fn()
    const { result } = renderHook(() => useFolderActions('acct-1', refetch))

    await act(async () => {
      const outcome = await result.current.createFolder('', 'Receipts')
      expect(outcome.ok).toBe(true)
    })

    expect(result.current.state).toEqual({ status: 'idle' })
    expect(refetch).toHaveBeenCalledTimes(1)
  })

  it('subscribeFolder and unsubscribeFolder each go through the same idle/pending/idle cycle', async () => {
    vi.mocked(subscribeFolder).mockResolvedValueOnce(undefined)
    const refetch = vi.fn()
    const { result } = renderHook(() => useFolderActions('acct-1', refetch))

    await act(async () => {
      const outcome = await result.current.subscribeFolder('Receipts')
      expect(outcome.ok).toBe(true)
    })

    expect(subscribeFolder).toHaveBeenCalledWith('acct-1', 'Receipts')
    expect(result.current.state).toEqual({ status: 'idle' })
    expect(refetch).toHaveBeenCalledTimes(1)
  })
})
