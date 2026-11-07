import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'

let media: MatchMediaControl | null = null

afterEach(() => {
  media?.restore()
  media = null
})

describe('useLayoutMode', () => {
  it.each([
    [360, 'phone'],
    [767, 'phone'],
    [768, 'tablet'],
    [1023, 'tablet'],
    [1024, 'desktop'],
    [1280, 'desktop'],
  ] as const)('at %i px is %s', (width, mode) => {
    media = installMatchMedia(width)
    const { result } = renderHook(() => useLayoutMode())
    expect(result.current).toBe(mode)
  })

  it('follows the width as it changes', () => {
    media = installMatchMedia(1280)
    const { result } = renderHook(() => useLayoutMode())
    expect(result.current).toBe('desktop')

    act(() => media?.setWidth(820))
    expect(result.current).toBe('tablet')

    act(() => media?.setWidth(390))
    expect(result.current).toBe('phone')

    act(() => media?.setWidth(1024))
    expect(result.current).toBe('desktop')
  })
})
