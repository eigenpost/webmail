import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { useUnreadTitle } from '@/hooks/use-unread-title'

describe('useUnreadTitle', () => {
  beforeEach(() => {
    document.title = 'Imapio'
  })

  it('shows the unread count', () => {
    renderHook(() => useUnreadTitle(3))
    expect(document.title).toBe('(3) Imapio')
  })

  it('is plain at 0', () => {
    renderHook(() => useUnreadTitle(0))
    expect(document.title).toBe('Imapio')
  })

  it('follows the count', () => {
    const { rerender } = renderHook(({ unseen }) => useUnreadTitle(unseen), { initialProps: { unseen: 2 } })
    rerender({ unseen: 5 })
    expect(document.title).toBe('(5) Imapio')
    rerender({ unseen: 0 })
    expect(document.title).toBe('Imapio')
  })

  it('is plain once unmounted', () => {
    const { unmount } = renderHook(() => useUnreadTitle(4))
    unmount()
    expect(document.title).toBe('Imapio')
  })
})
