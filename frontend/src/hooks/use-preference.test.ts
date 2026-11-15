/** `usePreference`: one preference, or its default outside the provider. */
import { renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import { usePreference } from '@/hooks/use-preference'
import type { Preferences } from '@/lib/preferences'

function withPreferences(preferences: Preferences) {
  const value: PreferencesValue = { preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }
  return ({ children }: { children: ReactNode }) => createElement(PreferencesContext, { value }, children)
}

describe('usePreference', () => {
  it('gives the default outside a PreferencesProvider', () => {
    expect(renderHook(() => usePreference('undoSeconds')).result.current).toBe(5)
    expect(renderHook(() => usePreference('swipeLeft')).result.current).toBe('archive')
    expect(renderHook(() => usePreference('shortcuts')).result.current).toBe(true)
  })

  it('gives the stored value', () => {
    const wrapper = withPreferences({ undoSeconds: 20, shortcuts: false })
    expect(renderHook(() => usePreference('undoSeconds'), { wrapper }).result.current).toBe(20)
    expect(renderHook(() => usePreference('shortcuts'), { wrapper }).result.current).toBe(false)
  })

  it('gives the default for a field the document lacks', () => {
    const wrapper = withPreferences({ theme: 'dark' })
    expect(renderHook(() => usePreference('markRead'), { wrapper }).result.current).toBe('delay')
  })
})
