import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useTimePassed } from '@/hooks/use-time-passed'

/** Wednesday 25 November 2026, 14:30 UTC. */
const NOW = new Date(Date.UTC(2026, 10, 25, 14, 30))
const DAY_MS = 24 * 3_600_000

/** The instant `ms` from now, as the server writes it. */
const inMs = (ms: number) => new Date(NOW.getTime() + ms).toISOString()

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useTimePassed', () => {
  it('is false before the time and turns true at it', () => {
    const { result } = renderHook(() => useTimePassed(inMs(60_000)))
    expect(result.current).toBe(false)

    act(() => vi.advanceTimersByTime(59_999))
    expect(result.current).toBe(false)

    act(() => vi.advanceTimersByTime(1))
    expect(result.current).toBe(true)
  })

  it('is true at once for a time already gone', () => {
    const { result } = renderHook(() => useTimePassed(inMs(-1_000)))
    expect(result.current).toBe(true)
  })

  it.each([undefined, 'not a time', ''])('is never true for %j', (at) => {
    const { result } = renderHook(() => useTimePassed(at))
    expect(result.current).toBe(false)
    act(() => vi.advanceTimersByTime(400 * DAY_MS))
    expect(result.current).toBe(false)
  })

  it('waits out a time further off than one timer can', () => {
    const { result } = renderHook(() => useTimePassed(inMs(30 * DAY_MS)))

    act(() => vi.advanceTimersByTime(2 ** 31 - 1))
    expect(result.current).toBe(false)

    act(() => vi.advanceTimersByTime(30 * DAY_MS - (2 ** 31 - 1) - 1))
    expect(result.current).toBe(false)

    act(() => vi.advanceTimersByTime(1))
    expect(result.current).toBe(true)
  })

  it('follows a new time', () => {
    const { result, rerender } = renderHook(({ at }) => useTimePassed(at), { initialProps: { at: inMs(-1_000) } })
    expect(result.current).toBe(true)

    rerender({ at: inMs(10_000) })
    expect(result.current).toBe(false)

    act(() => vi.advanceTimersByTime(10_000))
    expect(result.current).toBe(true)
  })
})
