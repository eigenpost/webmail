import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useSieveScripts } from '@/hooks/use-sieve-scripts'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    listScripts: vi.fn(),
    putScript: vi.fn(),
    deleteScript: vi.fn(),
    activateScript: vi.fn(),
  }
})

import { activateScript, ApiError, deleteScript, listScripts, putScript } from '@/lib/api'

const scripts = [
  { name: 'a', active: true },
  { name: 'b', active: false },
]

describe('useSieveScripts', () => {
  beforeEach(() => {
    vi.mocked(listScripts).mockReset()
    vi.mocked(putScript).mockReset()
    vi.mocked(deleteScript).mockReset()
    vi.mocked(activateScript).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts idle, then transitions loading -> ready on mount success', async () => {
    let resolveList!: (value: typeof scripts) => void
    vi.mocked(listScripts).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveList = resolve
      }),
    )

    const { result } = renderHook(() => useSieveScripts('test'))

    await waitFor(() => expect(result.current.status).toBe('loading'))

    act(() => {
      resolveList(scripts)
    })

    await waitFor(() => expect(result.current.status).toBe('ready'))
    expect(result.current.scripts).toEqual(scripts)
    expect(result.current.error).toBeNull()
    expect(listScripts).toHaveBeenCalledWith('test')
  })

  it('transitions to not-configured on a sieve_not_configured ApiError', async () => {
    vi.mocked(listScripts).mockRejectedValueOnce(
      new ApiError({ status: 404, code: 'sieve_not_configured', message: 'no sieve here' }),
    )

    const { result } = renderHook(() => useSieveScripts('test'))

    await waitFor(() => expect(result.current.status).toBe('not-configured'))
    expect(result.current.error).toBeNull()
    expect(result.current.scripts).toEqual([])
  })

  it('transitions to unsupported on an unsupported_extension ApiError', async () => {
    vi.mocked(listScripts).mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'unsupported_extension', message: 'no managesieve' }),
    )

    const { result } = renderHook(() => useSieveScripts('test'))

    await waitFor(() => expect(result.current.status).toBe('unsupported'))
    expect(result.current.error).toBeNull()
  })

  it('transitions to error on any other ApiError, populating error', async () => {
    vi.mocked(listScripts).mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' }),
    )

    const { result } = renderHook(() => useSieveScripts('test'))

    await waitFor(() => expect(result.current.status).toBe('error'))
    expect(result.current.error).toBeInstanceOf(ApiError)
    expect(result.current.error?.code).toBe('imap_unavailable')
  })

  it('save() calls putScript and refreshes the list on success', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    vi.mocked(putScript).mockResolvedValueOnce(undefined)

    await act(async () => {
      await result.current.save('a', 'require ["fileinto"];')
    })

    expect(putScript).toHaveBeenCalledWith('test', 'a', 'require ["fileinto"];')
    expect(listScripts).toHaveBeenCalledTimes(2)
    expect(result.current.status).toBe('ready')
  })

  it('save() rejecting with script_rejected surfaces the error without clearing scripts or status', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    const rejection = new ApiError({ status: 422, code: 'script_rejected', message: 'line 3: syntax error' })
    vi.mocked(putScript).mockRejectedValueOnce(rejection)

    await expect(result.current.save('a', 'bad script')).rejects.toBe(rejection)

    expect(result.current.status).toBe('ready')
    expect(result.current.scripts).toEqual(scripts)
    // refresh() is not called again on failure — listScripts still called only for mount
    expect(listScripts).toHaveBeenCalledTimes(1)
  })

  it('activate() calls activateScript and refreshes the list on success', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    vi.mocked(activateScript).mockResolvedValueOnce(undefined)

    await act(async () => {
      await result.current.activate('b')
    })

    expect(activateScript).toHaveBeenCalledWith('test', 'b')
    expect(listScripts).toHaveBeenCalledTimes(2)
  })

  it('activate() rejecting surfaces the error without clearing scripts or status', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    const rejection = new ApiError({ status: 404, code: 'not_found', message: 'no such script' })
    vi.mocked(activateScript).mockRejectedValueOnce(rejection)

    await expect(result.current.activate('missing')).rejects.toBe(rejection)

    expect(result.current.status).toBe('ready')
    expect(result.current.scripts).toEqual(scripts)
  })

  it('remove() calls deleteScript and refreshes the list on success', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    vi.mocked(deleteScript).mockResolvedValueOnce(undefined)

    await act(async () => {
      await result.current.remove('b')
    })

    expect(deleteScript).toHaveBeenCalledWith('test', 'b')
    expect(listScripts).toHaveBeenCalledTimes(2)
  })

  it('remove() rejecting surfaces the error without clearing scripts or status', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    const rejection = new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' })
    vi.mocked(deleteScript).mockRejectedValueOnce(rejection)

    await expect(result.current.remove('b')).rejects.toBe(rejection)

    expect(result.current.status).toBe('ready')
    expect(result.current.scripts).toEqual(scripts)
  })

  it('refresh() can be called manually and re-runs the list fetch', async () => {
    vi.mocked(listScripts).mockResolvedValue(scripts)

    const { result } = renderHook(() => useSieveScripts('test'))
    await waitFor(() => expect(result.current.status).toBe('ready'))

    await act(async () => {
      await result.current.refresh()
    })

    expect(listScripts).toHaveBeenCalledTimes(2)
  })
})
