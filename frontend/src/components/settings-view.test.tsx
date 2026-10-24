import { act, render, screen, fireEvent } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { NOTIFICATION_REASON_MS } from '@/components/notification-settings-section'
import { SettingsView } from '@/components/settings-view'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/components/appearance-settings-section', () => ({
  AppearanceSettingsSection: () => <div>Appearance section content</div>,
}))
vi.mock('@/components/account-settings-section', () => ({
  AccountSettingsSection: () => <div>Accounts section content</div>,
}))
vi.mock('@/components/folder-settings-section', () => ({
  FolderSettingsSection: () => <div>Folders section content</div>,
}))
vi.mock('@/components/two-factor-settings', () => ({
  TwoFactorSettings: () => <div>Security section content</div>,
}))
vi.mock('@/components/trusted-senders-section', () => ({
  TrustedSendersSection: () => <div>Trusted senders section content</div>,
}))
vi.mock('@/components/account-recovery-section', () => ({
  AccountRecoverySection: () => <div>Recovery section content</div>,
}))
vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

import { useSession } from '@/hooks/use-session'

const mockedUseSession = vi.mocked(useSession)

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

function renderSettingsView() {
  return render(
    <MemoryRouter initialEntries={['/settings/appearance']}>
      <Routes>
        <Route path="/settings/:section" element={<SettingsView />} />
        <Route path="/" element={<div>Mailbox root</div>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('SettingsView', () => {
  it('defaults to the Appearance section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()

    expect(screen.getByText('Appearance section content')).toBeInTheDocument()
    expect(screen.queryByText('Security section content')).not.toBeInTheDocument()
  })

  it('switches to the Folders section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: 'Folders' }))

    expect(screen.getByText('Folders section content')).toBeInTheDocument()
    expect(screen.queryByText('Appearance section content')).not.toBeInTheDocument()
  })

  it('switches to the Security section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: 'Security' }))

    expect(screen.getByText('Security section content')).toBeInTheDocument()
    expect(screen.queryByText('Appearance section content')).not.toBeInTheDocument()
  })

  it('switches to the Trusted senders section', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: 'Trusted senders' }))

    expect(screen.getByText('Trusted senders section content')).toBeInTheDocument()
  })

  it('hides the Recovery tab for a non-administrator', () => {
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
      }),
    )

    renderSettingsView()

    expect(screen.queryByRole('link', { name: 'Recovery' })).not.toBeInTheDocument()
  })

  it('shows and switches to the Recovery tab for an administrator', () => {
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: true, twoFactorEnabled: false },
      }),
    )

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: 'Recovery' }))

    expect(screen.getByText('Recovery section content')).toBeInTheDocument()
  })

  it('links back to the mailbox root', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: /back to mail/i }))

    expect(screen.getByText('Mailbox root')).toBeInTheDocument()
  })
})

describe('SettingsView notifications', () => {
  let permission: NotificationPermission
  let answer: NotificationPermission
  const requestPermission = vi.fn(async () => {
    permission = answer
    return answer
  })

  beforeEach(() => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))
    permission = 'default'
    answer = 'granted'
    requestPermission.mockClear()
    vi.stubGlobal('Notification', {
      get permission() {
        return permission
      },
      requestPermission,
    })
    window.localStorage.clear()
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    window.localStorage.clear()
  })

  function openNotifications() {
    renderSettingsView()
    fireEvent.click(screen.getByRole('link', { name: 'Notifications' }))
    return screen.getByRole('switch', { name: 'New mail notifications' })
  }

  it('is off by default and asks nothing', () => {
    const toggle = openNotifications()

    expect(toggle).toHaveAttribute('aria-checked', 'false')
    expect(requestPermission).not.toHaveBeenCalled()
  })

  it('asks for permission when turned on and stores it', async () => {
    const toggle = openNotifications()

    await act(async () => {
      fireEvent.click(toggle)
    })

    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(toggle).toHaveAttribute('aria-checked', 'true')
    expect(window.localStorage.getItem('imapio.notifications')).toBe('on')
  })

  it('stays off with the reason when the browser refuses, briefly', async () => {
    answer = 'denied'
    const toggle = openNotifications()
    vi.useFakeTimers()

    await act(async () => {
      fireEvent.click(toggle)
    })

    expect(toggle).toHaveAttribute('aria-checked', 'false')
    expect(window.localStorage.getItem('imapio.notifications')).toBeNull()
    expect(screen.getByRole('status')).toHaveTextContent('Blocked by the browser')
    act(() => {
      vi.advanceTimersByTime(NOTIFICATION_REASON_MS)
    })
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('turns off', async () => {
    permission = 'granted'
    window.localStorage.setItem('imapio.notifications', 'on')
    const toggle = openNotifications()
    expect(toggle).toHaveAttribute('aria-checked', 'true')

    await act(async () => {
      fireEvent.click(toggle)
    })

    expect(toggle).toHaveAttribute('aria-checked', 'false')
    expect(window.localStorage.getItem('imapio.notifications')).toBeNull()
  })

  it('shows off when stored on but the browser no longer allows it', () => {
    permission = 'denied'
    window.localStorage.setItem('imapio.notifications', 'on')

    expect(openNotifications()).toHaveAttribute('aria-checked', 'false')
  })

  it('is disabled without the Notification API', () => {
    vi.unstubAllGlobals()
    const saved = Object.getOwnPropertyDescriptor(window, 'Notification')
    Reflect.deleteProperty(window, 'Notification')
    try {
      expect(openNotifications()).toHaveAttribute('aria-disabled', 'true')
    } finally {
      if (saved) Object.defineProperty(window, 'Notification', saved)
    }
  })
})
