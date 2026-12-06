import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AppConnectionContext, type AppConnectionValue } from '@/context/connection-context'
import { useFilters } from '@/hooks/use-filters'
import type { ApiErrorCode, FiltersResponse, Rule } from '@eigenpost/api/types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getFilters: vi.fn(),
    putFilters: vi.fn(),
    activateFilters: vi.fn(),
  }
})

import { activateFilters, ApiError, getFilters, putFilters } from '@/lib/api'

function rule(id: string): Rule {
  return {
    id,
    name: '',
    on: true,
    match: 'all',
    conditions: [{ field: 'from', op: 'contains', value: `${id}@example.com` }],
    actions: [{ type: 'read' }],
  }
}

function response(rules: Rule[], overrides: Partial<FiltersResponse> = {}): FiltersResponse {
  return { rules, extensions: { mailbox: true, imap4flags: true, copy: true }, active: true, otherActive: null, ...overrides }
}

/** A promise the test settles by hand. */
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const a = rule('a')
const b = rule('b')
const c = rule('c')

describe('useFilters', () => {
  beforeEach(() => {
    vi.mocked(getFilters).mockReset()
    vi.mocked(putFilters).mockReset()
    vi.mocked(activateFilters).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  describe('loading', () => {
    it('goes from loading to ready with the rules', async () => {
      const read = deferred<FiltersResponse>()
      vi.mocked(getFilters).mockReturnValueOnce(read.promise)

      const { result } = renderHook(() => useFilters('test'))
      expect(result.current.status).toBe('loading')
      expect(result.current.data).toBeNull()

      act(() => read.resolve(response([a])))

      await waitFor(() => expect(result.current.status).toBe('ready'))
      expect(result.current.data?.rules).toEqual([a])
      expect(result.current.error).toBeNull()
      expect(getFilters).toHaveBeenCalledWith('test', undefined, expect.any(AbortSignal))
    })

    it.each<[string, ApiErrorCode]>([
      ['not-configured', 'sieve_not_configured'],
      ['unsupported', 'unsupported_extension'],
    ])('is %s on a 404 %s', async (status, code) => {
      vi.mocked(getFilters).mockRejectedValueOnce(new ApiError({ status: 404, code, message: 'nope' }))

      const { result } = renderHook(() => useFilters('test'))

      await waitFor(() => expect(result.current.status).toBe(status))
      expect(result.current.data).toBeNull()
    })

    it('is error with the ApiError on any other failure', async () => {
      const error = new ApiError({ status: 502, code: 'imap_unavailable', message: 'server down' })
      vi.mocked(getFilters).mockRejectedValueOnce(error)

      const { result } = renderHook(() => useFilters('test'))

      await waitFor(() => expect(result.current.status).toBe('error'))
      expect(result.current.error).toBe(error)
    })

    it('asks nothing while offline', () => {
      const offline: AppConnectionValue = {
        offline: true,
        eigenpostDown: false,
        mailDown: false,
        setEigenpostDown: () => {},
        setMailDown: () => {},
      }
      const wrapper = ({ children }: { children: ReactNode }) => (
        <AppConnectionContext value={offline}>{children}</AppConnectionContext>
      )

      const { result } = renderHook(() => useFilters('test'), { wrapper })

      expect(getFilters).not.toHaveBeenCalled()
      expect(result.current.status).toBe('loading')
    })

    it("never shows the previous account's rules after a switch", async () => {
      const second = deferred<FiltersResponse>()
      vi.mocked(getFilters).mockResolvedValueOnce(response([a])).mockReturnValueOnce(second.promise)

      const { result, rerender } = renderHook(({ id }) => useFilters(id), { initialProps: { id: 'one' } })
      await waitFor(() => expect(result.current.status).toBe('ready'))

      rerender({ id: 'two' })
      expect(result.current.status).toBe('loading')
      expect(result.current.data).toBeNull()

      act(() => second.resolve(response([b])))
      await waitFor(() => expect(result.current.data?.rules).toEqual([b]))
    })
  })

  describe('save', () => {
    async function ready(rules: Rule[]) {
      vi.mocked(getFilters).mockResolvedValueOnce(response(rules))
      const hook = renderHook(() => useFilters('test'))
      await waitFor(() => expect(hook.result.current.status).toBe('ready'))
      return hook
    }

    it('shows the new rules at once, then what the server answers', async () => {
      const { result } = await ready([a])
      const put = deferred<FiltersResponse>()
      vi.mocked(putFilters).mockReturnValueOnce(put.promise)

      let saving!: Promise<void>
      act(() => {
        saving = result.current.save([a, b])
      })
      expect(result.current.data?.rules).toEqual([a, b])
      expect(putFilters).toHaveBeenCalledWith('test', [a, b])

      await act(async () => {
        put.resolve(response([a, b], { active: true }))
        await saving
      })
      expect(result.current.data?.rules).toEqual([a, b])
    })

    it('puts the confirmed rules back and rejects with the ApiError when refused', async () => {
      const { result } = await ready([a])
      const refused = new ApiError({ status: 400, code: 'invalid_request', message: 'bad rule' })
      vi.mocked(putFilters).mockRejectedValueOnce(refused)

      let caught: unknown
      await act(async () => {
        await result.current.save([a, b]).catch((err: unknown) => {
          caught = err
        })
      })

      expect(caught).toBe(refused)
      expect(result.current.data?.rules).toEqual([a])
    })

    it('lets only the newest save put the list back', async () => {
      const { result } = await ready([a])
      const first = deferred<FiltersResponse>()
      const second = deferred<FiltersResponse>()
      vi.mocked(putFilters).mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)

      let firstSave!: Promise<void>
      let secondSave!: Promise<void>
      act(() => {
        firstSave = result.current.save([a, b])
      })
      act(() => {
        secondSave = result.current.save([a, b, c])
      })
      expect(result.current.data?.rules).toEqual([a, b, c])

      // The older save fails: the newer change stays shown.
      let firstError: unknown
      await act(async () => {
        first.reject(new ApiError({ status: 422, code: 'script_rejected', message: 'no' }))
        await firstSave.catch((err: unknown) => {
          firstError = err
        })
      })
      expect(firstError).toBeInstanceOf(ApiError)
      expect(result.current.data?.rules).toEqual([a, b, c])

      // The newest save fails too: it goes back to what the server last confirmed.
      await act(async () => {
        second.reject(new ApiError({ status: 422, code: 'script_rejected', message: 'no' }))
        await secondSave.catch(() => undefined)
      })
      expect(result.current.data?.rules).toEqual([a])
    })

    it('rolls the newest failure back to an older save the server confirmed', async () => {
      const { result } = await ready([a])
      const first = deferred<FiltersResponse>()
      const second = deferred<FiltersResponse>()
      vi.mocked(putFilters).mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)

      let firstSave!: Promise<void>
      let secondSave!: Promise<void>
      act(() => {
        firstSave = result.current.save([a, b])
      })
      act(() => {
        secondSave = result.current.save([a, b, c])
      })

      await act(async () => {
        first.resolve(response([a, b]))
        await firstSave
      })
      // An older success doesn't replace the newer change on screen.
      expect(result.current.data?.rules).toEqual([a, b, c])

      await act(async () => {
        second.reject(new ApiError({ status: 422, code: 'script_rejected', message: 'no' }))
        await secondSave.catch(() => undefined)
      })
      expect(result.current.data?.rules).toEqual([a, b])
    })

    it('rejects without asking the server before the rules have loaded', async () => {
      vi.mocked(getFilters).mockReturnValueOnce(new Promise(() => {}))
      const { result } = renderHook(() => useFilters('test'))

      await expect(result.current.save([a])).rejects.toBeInstanceOf(ApiError)
      expect(putFilters).not.toHaveBeenCalled()
    })
  })

  describe('activate', () => {
    it("takes the server's answer", async () => {
      vi.mocked(getFilters).mockResolvedValueOnce(response([a], { active: false, otherActive: 'other' }))
      const { result } = renderHook(() => useFilters('test'))
      await waitFor(() => expect(result.current.status).toBe('ready'))
      vi.mocked(activateFilters).mockResolvedValueOnce(response([a], { active: true, otherActive: null }))

      await act(async () => {
        await result.current.activate()
      })

      expect(activateFilters).toHaveBeenCalledWith('test')
      expect(result.current.data?.active).toBe(true)
      expect(result.current.data?.otherActive).toBeNull()
    })

    it('rejects with the ApiError and keeps the rules', async () => {
      vi.mocked(getFilters).mockResolvedValueOnce(response([a], { active: false, otherActive: 'other' }))
      const { result } = renderHook(() => useFilters('test'))
      await waitFor(() => expect(result.current.status).toBe('ready'))
      const refused = new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' })
      vi.mocked(activateFilters).mockRejectedValueOnce(refused)

      let caught: unknown
      await act(async () => {
        await result.current.activate().catch((err: unknown) => {
          caught = err
        })
      })

      expect(caught).toBe(refused)
      expect(result.current.data?.otherActive).toBe('other')
    })
  })
})
