import { act, render, screen, fireEvent, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { NOTIFICATION_REASON_MS } from '@/components/notification-settings-section'
import { SettingsView } from '@/components/settings-view'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/components/appearance-settings-section', () => ({
  AppearanceSettingsSection: () => <div>Appearance section content</div>,
}))
vi.mock('@/components/reading-settings-section', () => ({
  ReadingSettingsSection: () => <div>Reading section content</div>,
}))
vi.mock('@/components/actions-settings-section', () => ({
  ActionsSettingsSection: () => <div>Actions section content</div>,
}))
vi.mock('@/components/account-settings-section', () => ({
  AccountSettingsSection: () => <div>Accounts section content</div>,
}))
vi.mock('@/components/folder-settings-section', () => ({
  FolderSettingsSection: () => <div>Folders section content</div>,
}))
vi.mock('@/components/security-settings', () => ({
  SecuritySettings: () => <div>Security section content</div>,
}))
vi.mock('@/components/invitations-section', () => ({
  InvitationsSection: () => <div>Invitations section content</div>,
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
    const group = screen.getByRole('group', { name: 'New mail notifications' })
    return {
      on: within(group).getByRole('button', { name: 'On' }),
      off: within(group).getByRole('button', { name: 'Off' }),
    }
  }

  it('is off by default and asks nothing', () => {
    const { off } = openNotifications()

    expect(off).toHaveAttribute('aria-pressed', 'true')
    expect(requestPermission).not.toHaveBeenCalled()
  })

  it('asks for permission when turned on and stores it', async () => {
    const { on } = openNotifications()

    await act(async () => {
      fireEvent.click(on)
    })

    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(on).toHaveAttribute('aria-pressed', 'true')
    expect(window.localStorage.getItem('imapio.notifications')).toBe('on')
  })

  it('stays off with the reason when the browser refuses, briefly', async () => {
    answer = 'denied'
    const { on, off } = openNotifications()
    vi.useFakeTimers()

    await act(async () => {
      fireEvent.click(on)
    })

    expect(off).toHaveAttribute('aria-pressed', 'true')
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
    const { on, off } = openNotifications()
    expect(on).toHaveAttribute('aria-pressed', 'true')

    await act(async () => {
      fireEvent.click(off)
    })

    expect(off).toHaveAttribute('aria-pressed', 'true')
    expect(window.localStorage.getItem('imapio.notifications')).toBeNull()
  })

  it('shows off when stored on but the browser no longer allows it', () => {
    permission = 'denied'
    window.localStorage.setItem('imapio.notifications', 'on')

    expect(openNotifications().off).toHaveAttribute('aria-pressed', 'true')
  })

  it('is disabled without the Notification API', () => {
    vi.unstubAllGlobals()
    const saved = Object.getOwnPropertyDescriptor(window, 'Notification')
    Reflect.deleteProperty(window, 'Notification')
    try {
      expect(openNotifications().on).toBeDisabled()
    } finally {
      if (saved) Object.defineProperty(window, 'Notification', saved)
    }
  })
  // R14: an On · Off group with a description, like every other option.
  it('is an On and Off group with its description', () => {
    openNotifications()

    expect(screen.getByRole('group', { name: 'New mail notifications' })).toHaveAccessibleDescription(
      'Show a notification when new mail arrives.',
    )
  })

  it('asks nothing when the pressed choice is pressed again', async () => {
    permission = 'granted'
    window.localStorage.setItem('imapio.notifications', 'on')
    const { on, off } = openNotifications()

    await act(async () => {
      fireEvent.click(on)
    })

    expect(requestPermission).not.toHaveBeenCalled()
    expect(on).toHaveAttribute('aria-pressed', 'true')
    expect(off).toHaveAttribute('aria-pressed', 'false')
    expect(window.localStorage.getItem('imapio.notifications')).toBe('on')
  })
})

describe('SettingsView section tabs below 768 px (R14)', () => {
  beforeEach(() => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  // jsdom has no layout: these pin the classes that make the tabs one sideways-scrolling
  // row on phones and a column from md up.
  it('is one row that scrolls sideways, a column from md', () => {
    renderSettingsView()

    const nav = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(nav).toHaveClass('overflow-x-auto', 'md:overflow-x-visible')
    const list = within(nav).getByRole('list')
    expect(list).toHaveClass('flex', 'md:flex-col')
    expect(list.className).not.toMatch(/(^|\s)flex-wrap(\s|$)/)
    for (const item of within(list).getAllByRole('listitem')) expect(item).toHaveClass('shrink-0')
    for (const link of within(list).getAllByRole('link')) expect(link).toHaveClass('whitespace-nowrap')
  })

  it("scrolls the open section's tab into view", () => {
    const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView')
    renderSettingsView()

    expect(scrollIntoView.mock.contexts.at(-1)).toBe(screen.getByRole('link', { name: 'Appearance' }))

    fireEvent.click(screen.getByRole('link', { name: 'Trusted senders' }))

    expect(scrollIntoView.mock.contexts.at(-1)).toBe(screen.getByRole('link', { name: 'Trusted senders' }))
    expect(scrollIntoView).toHaveBeenLastCalledWith({ block: 'nearest', inline: 'nearest' })
  })
})

/** Shows where the router ended up. */
function Location() {
  const location = useLocation()
  return <output data-testid="location">{location.pathname}</output>
}

/** SettingsView behind the app's settings routes, starting at `path`. */
function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/settings/:section" element={<SettingsView />} />
        <Route path="/settings/accounts/:accountId" element={<SettingsView />} />
      </Routes>
      <Location />
    </MemoryRouter>,
  )
}

describe('SettingsView routes (specs/020 R9, contracts/ui.md "Routes")', () => {
  beforeEach(() => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))
  })

  it('lists the sections in order, Recovery only for an administrator', () => {
    renderAt('/settings/appearance')
    const nav = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(within(nav).getAllByRole('link').map((link) => link.textContent)).toEqual([
      'Appearance',
      'Reading',
      'Actions',
      'Accounts',
      'Signatures',
      'Auto-reply',
      'Filters',
      'Folders',
      'Notifications',
      'Contacts',
      'Trusted senders',
      'Security',
    ])
  })

  it.each([
    ['appearance', 'Appearance', 'Appearance section content'],
    ['reading', 'Reading', 'Reading section content'],
    ['actions', 'Actions', 'Actions section content'],
    ['accounts', 'Accounts', 'Accounts section content'],
    ['folders', 'Folders', 'Folders section content'],
    ['trusted-senders', 'Trusted senders', 'Trusted senders section content'],
    ['security', 'Security', 'Security section content'],
  ])('/settings/%s shows that section', (section, label, content) => {
    renderAt(`/settings/${section}`)

    expect(screen.getByText(content)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: label })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: label })).toHaveAttribute('href', `/settings/${section}`)
    expect(screen.getByTestId('location')).toHaveTextContent(`/settings/${section}`)
  })

  it('moves to a section by its URL', () => {
    renderAt('/settings/appearance')
    fireEvent.click(screen.getByRole('link', { name: 'Reading' }))

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/reading')
    expect(screen.getByText('Reading section content')).toBeInTheDocument()
  })

  it('redirects an unknown section to Appearance', () => {
    renderAt('/settings/nonsense')

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/appearance')
    expect(screen.getByText('Appearance section content')).toBeInTheDocument()
  })

  it('redirects Recovery to Appearance for a non-administrator', () => {
    renderAt('/settings/recovery')

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/appearance')
    expect(screen.queryByText('Recovery section content')).not.toBeInTheDocument()
  })

  it('shows Recovery at its URL for an administrator', () => {
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: true, twoFactorEnabled: false },
      }),
    )
    renderAt('/settings/recovery')

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/recovery')
    expect(screen.getByText('Recovery section content')).toBeInTheDocument()
  })

  it('shows Accounts for /settings/accounts/:accountId', () => {
    renderAt('/settings/accounts/acct-2')

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-2')
    expect(screen.getByText('Accounts section content')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Accounts' })).toHaveAttribute('aria-current', 'page')
  })

  it('titles the page Settings', () => {
    renderAt('/settings/appearance')
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeInTheDocument()
  })
})
