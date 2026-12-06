import { useDirection } from '@base-ui/react/direction-provider'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'
import { applyDocumentLanguage, directionOf } from './document-language'
import { getLanguage, setLanguage, useT } from './index'
import { LanguageRoot } from './language-root'

function resetDocument() {
  document.documentElement.removeAttribute('lang')
  document.documentElement.removeAttribute('dir')
}

beforeEach(async () => {
  resetDocument()
  await setLanguage('en')
  // jsdom has no font loading, so switching to Arabic logs that its font fell back.
  vi.spyOn(console, 'error').mockImplementation(() => {})
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('applyDocumentLanguage', () => {
  it.each([
    ['ar', 'rtl'],
    ['de', 'ltr'],
    ['pt-BR', 'ltr'],
    ['zh-Hans', 'ltr'],
  ])('puts %s on <html> as %s', (code, dir) => {
    applyDocumentLanguage(code)
    expect(document.documentElement).toHaveAttribute('lang', code)
    expect(document.documentElement).toHaveAttribute('dir', dir)
    expect(directionOf(code)).toBe(dir)
  })
})

/** State of its own, to show a language switch doesn't remount what's inside the root. */
function Child() {
  const t = useT()
  const direction = useDirection()
  const [clicks, setClicks] = useState(0)
  return (
    <>
      <button type="button" onClick={() => setClicks(clicks + 1)}>
        {clicks}
      </button>
      <output data-testid="direction">{direction}</output>
      <span data-testid="label">{t('settings.appearance.language.label')}</span>
    </>
  )
}

function root(preferences: Preferences) {
  const value: PreferencesValue = {
    preferences,
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
  }
  return (
    <PreferencesContext value={value}>
      <LanguageRoot>
        <Child />
      </LanguageRoot>
    </PreferencesContext>
  )
}

describe('LanguageRoot', () => {
  it('starts on the language the browser picks without a preference', async () => {
    render(root({}))
    await waitFor(() => expect(document.documentElement).toHaveAttribute('lang', 'en'))
    expect(document.documentElement).toHaveAttribute('dir', 'ltr')
    expect(screen.getByTestId('direction')).toHaveTextContent('ltr')
  })

  it('switches live with the preference, keeping what is inside', async () => {
    const { rerender } = render(root({}))
    const counter = screen.getByRole('button')
    fireEvent.click(counter)
    fireEvent.click(counter)
    expect(counter).toHaveTextContent('2')

    rerender(root({ language: 'ar' }))
    await waitFor(() => expect(document.documentElement).toHaveAttribute('dir', 'rtl'))
    expect(document.documentElement).toHaveAttribute('lang', 'ar')
    expect(screen.getByTestId('direction')).toHaveTextContent('rtl')
    expect(screen.getByTestId('label')).toHaveTextContent('اللغة')
    expect(screen.getByRole('button')).toBe(counter)
    expect(counter).toHaveTextContent('2')

    rerender(root({ language: 'de' }))
    await waitFor(() => expect(document.documentElement).toHaveAttribute('lang', 'de'))
    expect(document.documentElement).toHaveAttribute('dir', 'ltr')
    expect(screen.getByTestId('direction')).toHaveTextContent('ltr')
    expect(screen.getByTestId('label')).toHaveTextContent('Sprache')
    expect(counter).toHaveTextContent('2')
  })

  it('takes the brand language when there is no preference', async () => {
    window.eigenpostHostLanguage = 'ar'
    try {
      render(root({}))
      await waitFor(() => expect(document.documentElement).toHaveAttribute('dir', 'rtl'))
      expect(getLanguage()).toBe('ar')
    } finally {
      delete window.eigenpostHostLanguage
    }
  })

  it('treats an unshipped preference as absent', async () => {
    render(root({ language: 'xx' }))
    await waitFor(() => expect(document.documentElement).toHaveAttribute('lang', 'en'))
    expect(getLanguage()).toBe('en')
  })
})
