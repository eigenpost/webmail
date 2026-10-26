import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useTheme } from '@/hooks/use-theme'

describe('useTheme with blocked storage (F26)', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    window.localStorage.clear()
    document.documentElement.classList.remove('dark')
  })

  it('falls back to the system theme and still switches when getItem/setItem throw', () => {
    const blocked = () => {
      throw new DOMException('blocked', 'SecurityError')
    }
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(blocked)
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(blocked)

    const { result } = renderHook(() => useTheme())
    expect(result.current.theme).toBe('system')

    act(() => result.current.setTheme('dark'))

    expect(result.current.theme).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })

  it('reads and stores the theme when storage works', () => {
    window.localStorage.setItem('imapio-theme', 'light')
    const { result } = renderHook(() => useTheme())
    expect(result.current.theme).toBe('light')

    act(() => result.current.setTheme('dark'))
    expect(JSON.parse(window.localStorage.getItem('imapio-preferences') ?? '{}')).toEqual({
      prefs: {},
      pending: { theme: 'dark' },
      owner: null,
    })
    expect(window.localStorage.getItem('imapio-theme')).toBeNull()
  })
})
