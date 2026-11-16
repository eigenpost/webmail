/** The mail screen's line offering new-mail notifications. */
import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { NotificationOffer } from '@/components/notification-offer'
import { PreferencesContext, type PreferencesValue } from '@/context/preferences-context'
import type { Preferences } from '@/lib/preferences'

function stubPermission(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const requestPermission = vi.fn(() => Promise.resolve(answer))
  vi.stubGlobal('Notification', { permission, requestPermission })
  return requestPermission
}

function renderOffer(preferences: Preferences = {}) {
  const value: PreferencesValue = {
    preferences,
    setPreference: vi.fn(),
    resetLayout: vi.fn(),
    setFolderOrder: vi.fn(),
    setNotifyFolders: vi.fn(),
  }
  const onDismissed = vi.fn()
  const { container } = render(
    <PreferencesContext value={value}>
      <NotificationOffer onDismissed={onDismissed} />
    </PreferencesContext>,
  )
  return { value, onDismissed, container }
}

describe('NotificationOffer', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
  })

  it('Turn on asks the browser and on yes turns notifications on', async () => {
    const requestPermission = stubPermission('default', 'granted')
    const { value } = renderOffer()
    expect(screen.getByText('Get notified of new mail')).toBeInTheDocument()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Turn on' })))
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(value.setPreference).toHaveBeenCalledWith('notifications', true)
  })

  it('leaves notifications off on no', async () => {
    stubPermission('default', 'denied')
    const { value } = renderOffer()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Turn on' })))
    expect(value.setPreference).not.toHaveBeenCalled()
  })

  it('offers Allow here when on but this browser was never asked', async () => {
    const requestPermission = stubPermission('default', 'granted')
    const { value } = renderOffer({ notifications: true })
    expect(screen.getByText('Allow notifications here')).toBeInTheDocument()
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Allow' })))
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(value.setPreference).not.toHaveBeenCalled()
  })

  it.each<[string, Preferences, NotificationPermission | 'unsupported']>([
    ['on and allowed', { notifications: true }, 'granted'],
    ['blocked', {}, 'denied'],
    ['unsupported', {}, 'unsupported'],
  ])('shows nothing when %s', (_situation, preferences, permission) => {
    if (permission !== 'unsupported') stubPermission(permission)
    const { container } = renderOffer(preferences)
    expect(container).toBeEmptyDOMElement()
  })

  it('Not now hides it on this device for good', () => {
    stubPermission('default')
    const { onDismissed, container } = renderOffer()
    fireEvent.click(screen.getByRole('button', { name: 'Not now' }))
    expect(onDismissed).toHaveBeenCalledTimes(1)
    expect(container).toBeEmptyDOMElement()
    expect(localStorage.getItem('imapio.notifyOfferDismissed')).toBe('1')
    const again = renderOffer()
    expect(again.container).toBeEmptyDOMElement()
  })
})
