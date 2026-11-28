import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { useTouch } from '@/hooks/use-touch'

/** A `matchMedia` that answers only `(pointer: coarse)`, from a flag the test flips. The shared
 * test helper answers widths only. */
function installPointer(coarse: boolean) {
  const original = window.matchMedia
  const lists: (EventTarget & { media: string; matches: boolean })[] = []
  let current = coarse
  window.matchMedia = (query: string) => {
    const list = Object.assign(new EventTarget(), { media: query, matches: query === '(pointer: coarse)' && current })
    lists.push(list)
    return list as unknown as MediaQueryList
  }
  return {
    set(next: boolean) {
      current = next
      for (const list of lists) {
        if (list.media !== '(pointer: coarse)') continue
        list.matches = next
        list.dispatchEvent(new Event('change'))
      }
    },
    restore() {
      window.matchMedia = original
    },
  }
}

let pointer: ReturnType<typeof installPointer> | null = null

afterEach(() => {
  pointer?.restore()
  pointer = null
})

describe('useTouch', () => {
  it('is true for a coarse pointer and false for a fine one', () => {
    pointer = installPointer(true)
    expect(renderHook(() => useTouch()).result.current).toBe(true)
    pointer.restore()

    pointer = installPointer(false)
    expect(renderHook(() => useTouch()).result.current).toBe(false)
  })

  it('follows the pointer as it changes', () => {
    pointer = installPointer(false)
    const { result } = renderHook(() => useTouch())
    expect(result.current).toBe(false)

    act(() => pointer?.set(true))
    expect(result.current).toBe(true)

    act(() => pointer?.set(false))
    expect(result.current).toBe(false)
  })
})
