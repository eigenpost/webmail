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
    expect(listScripts).toHaveBeenCalledWith('test', undefined, expect.any(AbortSignal))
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

  describe('account scoping (F17)', () => {
    const scriptsA = [{ name: 'alice-filters', active: true }]
    const scriptsB = [{ name: 'bob-filters', active: true }]

    function deferred<T>() {
      let resolve!: (value: T) => void
      let reject!: (reason: unknown) => void
      const promise = new Promise<T>((res, rej) => {
        resolve = res
        reject = rej
      })
      return { promise, resolve, reject }
    }

    it("A's slow response resolving after the switch to B leaves B's scripts shown", async () => {
      const listA = deferred<typeof scriptsA>()
      vi.mocked(listScripts).mockImplementation((accountId) =>
        accountId === 'acct-a' ? listA.promise : Promise.resolve(scriptsB),
      )

      const { result, rerender } = renderHook(({ id }) => useSieveScripts(id), { initialProps: { id: 'acct-a' } })
      await waitFor(() => expect(result.current.status).toBe('loading'))

      rerender({ id: 'acct-b' })
      await waitFor(() => expect(result.current.status).toBe('ready'))
      expect(result.current.scripts).toEqual(scriptsB)

      await act(async () => {
        listA.resolve(scriptsA)
        await listA.promise
      })

      expect(result.current.scripts).toEqual(scriptsB)
      expect(result.current.status).toBe('ready')
      expect(result.current.error).toBeNull()
    })

    it("A's request is aborted on the switch and its rejection is not shown", async () => {
      const listA = deferred<typeof scriptsA>()
      const listB = deferred<typeof scriptsB>()
      vi.mocked(listScripts).mockImplementation((accountId) => (accountId === 'acct-a' ? listA.promise : listB.promise))

      const { result, rerender } = renderHook(({ id }) => useSieveScripts(id), { initialProps: { id: 'acct-a' } })
      await waitFor(() => expect(result.current.status).toBe('loading'))
      const signalA = vi.mocked(listScripts).mock.calls[0][2]

      rerender({ id: 'acct-b' })
      expect(signalA?.aborted).toBe(true)
      expect(result.current.scripts).toEqual([])

      await act(async () => {
        listA.reject(new DOMException('aborted', 'AbortError'))
        await listA.promise.catch((err: unknown) => err)
      })
      expect(result.current.error).toBeNull()
      expect(result.current.status).toBe('loading')

      await act(async () => {
        listB.resolve(scriptsB)
        await listB.promise
      })
      expect(result.current.status).toBe('ready')
      expect(result.current.scripts).toEqual(scriptsB)
    })

    it('does not show the previous account’s scripts while the next one loads', async () => {
      const listB = deferred<typeof scriptsB>()
      vi.mocked(listScripts).mockImplementation((accountId) =>
        accountId === 'acct-a' ? Promise.resolve(scriptsA) : listB.promise,
      )

      const { result, rerender } = renderHook(({ id }) => useSieveScripts(id), { initialProps: { id: 'acct-a' } })
      await waitFor(() => expect(result.current.status).toBe('ready'))
      expect(result.current.scripts).toEqual(scriptsA)

      rerender({ id: 'acct-b' })
      expect(result.current.scripts).toEqual([])
      expect(result.current.status).toBe('loading')
    })

    it('a save on A finishing after the switch to B does not reload A', async () => {
      vi.mocked(listScripts).mockImplementation((accountId) =>
        Promise.resolve(accountId === 'acct-a' ? scriptsA : scriptsB),
      )
      const put = deferred<undefined>()
      vi.mocked(putScript).mockReturnValueOnce(put.promise)

      const { result, rerender } = renderHook(({ id }) => useSieveScripts(id), { initialProps: { id: 'acct-a' } })
      await waitFor(() => expect(result.current.status).toBe('ready'))

      const saveA = result.current.save('alice-filters', 'keep;')
      rerender({ id: 'acct-b' })
      await waitFor(() => expect(result.current.scripts).toEqual(scriptsB))

      await act(async () => {
        put.resolve(undefined)
        await saveA
      })

      expect(vi.mocked(listScripts).mock.calls.map((call) => call[0])).toEqual(['acct-a', 'acct-b'])
      expect(result.current.scripts).toEqual(scriptsB)
      expect(result.current.status).toBe('ready')
    })

    it('unmount aborts the in-flight request', async () => {
      vi.mocked(listScripts).mockReturnValueOnce(new Promise(() => {}))

      const { unmount } = renderHook(() => useSieveScripts('acct-a'))
      await waitFor(() => expect(listScripts).toHaveBeenCalledTimes(1))
      const signal = vi.mocked(listScripts).mock.calls[0][2]
      expect(signal?.aborted).toBe(false)

      unmount()
      expect(signal?.aborted).toBe(true)
    })

    it('an error for the current account is still shown after a switch', async () => {
      vi.mocked(listScripts).mockImplementation((accountId) =>
        accountId === 'acct-a'
          ? Promise.resolve(scriptsA)
          : Promise.reject(new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' })),
      )

      const { result, rerender } = renderHook(({ id }) => useSieveScripts(id), { initialProps: { id: 'acct-a' } })
      await waitFor(() => expect(result.current.status).toBe('ready'))

      rerender({ id: 'acct-b' })
      await waitFor(() => expect(result.current.status).toBe('error'))
      expect(result.current.error?.code).toBe('imap_unavailable')
      expect(result.current.scripts).toEqual([])
    })
  })
})
