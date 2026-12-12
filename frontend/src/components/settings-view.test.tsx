/** Settings as a screen: where each address leads, the list beside the page, Escape, and a phone. */
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import type { AccountListItem } from '@eigenpost/api/types'
import { SettingsView } from '@/components/settings-view'
import type { SessionContextValue } from '@/context/session-context'
import type { UseAccountsResult } from '@/hooks/use-accounts'
import type { UseAssistantsResult } from '@/hooks/use-assistants'

// Each page is its own test's; here a page only says which it is.
vi.mock('@/components/general-settings-section', () => ({ GeneralSettingsSection: () => <h2>General page</h2> }))
vi.mock('@/components/reading-settings-section', () => ({ ReadingSettingsSection: () => <h2>Reading page</h2> }))
vi.mock('@/components/writing-settings-section', () => ({ WritingSettingsSection: () => <h2>Writing page</h2> }))
vi.mock('@/components/notification-settings-section', () => ({ NotificationSettingsSection: () => <h2>Notifications page</h2> }))
vi.mock('@/components/calendar-settings-section', () => ({ CalendarSettingsSection: () => <h2>Calendar page</h2> }))
vi.mock('@/components/contacts-settings-section', () => ({ ContactsSettingsSection: () => <h2>Contacts page</h2> }))
vi.mock('@/components/security-settings', () => ({ SecuritySettings: () => <h2>Security page</h2> }))
vi.mock('@/components/assistants-settings-section', () => ({ AssistantsSettingsSection: () => <h2>Assistants page</h2> }))
vi.mock('@/components/add-account-dialog', () => ({ AddAccountDialog: () => null }))
vi.mock('@/components/settings/account-page', () => ({
  AccountPage: ({ account }: { account: AccountListItem }) => <h2>Account page {account.id}</h2>,
  AccountSubPage: ({ account, page }: { account: AccountListItem; page: string }) => (
    <h2>
      Account {account.id} {page}
    </h2>
  ),
}))
vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/hooks/use-accounts', () => ({ useAccounts: vi.fn() }))
vi.mock('@/hooks/use-assistants', () => ({ useAssistants: vi.fn() }))
vi.mock('@/hooks/use-layout-mode', () => ({ useLayoutMode: vi.fn() }))

import { useSession } from '@/hooks/use-session'
import { useAccounts } from '@/hooks/use-accounts'
import { useAssistants } from '@/hooks/use-assistants'
import { useLayoutMode } from '@/hooks/use-layout-mode'

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }
const BOB: AccountListItem = { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.org', isPrimary: false, credentialStatus: 'ok' }

function session(activeAccountId: string | null) {
  const value: SessionContextValue = {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
  vi.mocked(useSession).mockReturnValue(value)
}

function accounts(data: AccountListItem[] | null, error: Error | null = null) {
  const value: UseAccountsResult = { data, error, loading: data === null && error === null, refetch: vi.fn() }
  vi.mocked(useAccounts).mockReturnValue(value)
}

function assistants(state: 'on' | 'off' | 'pending') {
  const value: UseAssistantsResult = {
    data: state === 'on' ? { address: 'https://mail.example.com/mcp', connections: [] } : null,
    error: null,
    off: state === 'off',
    refetch: vi.fn(),
    replace: vi.fn(),
    remove: vi.fn(),
  }
  vi.mocked(useAssistants).mockReturnValue(value)
}

/** Where the router is now, with the address's `?` and `#` parts. */
function Where() {
  const { pathname, search, hash } = useLocation()
  return <div data-testid="where">{pathname + search + hash}</div>
}

/** The screen at `path`, routed as the app routes it. */
function renderAt(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/settings" element={<SettingsView />} />
        <Route path="/settings/:section" element={<SettingsView />} />
        <Route path="/settings/accounts/:accountId" element={<SettingsView />} />
        <Route path="/settings/accounts/:accountId/:page" element={<SettingsView />} />
        <Route path="/" element={<div>Mailbox root</div>} />
      </Routes>
      <Where />
    </MemoryRouter>,
  )
}

const where = () => screen.getByTestId('where').textContent

beforeEach(() => {
  vi.mocked(useLayoutMode).mockReturnValue('desktop')
  session('acct-2')
  accounts([ALICE, BOB])
  assistants('off')
})

describe('SettingsView on a computer', () => {
  it('opens on General, the list beside it', () => {
    renderAt('/settings')

    expect(where()).toBe('/settings/general')
    expect(screen.getByRole('heading', { name: 'General page' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'General' })).toHaveAttribute('aria-current', 'page')
  })

  it.each([
    ['/settings/reading', 'Reading page'],
    ['/settings/writing', 'Writing page'],
    ['/settings/notifications', 'Notifications page'],
    ['/settings/calendar', 'Calendar page'],
    ['/settings/contacts', 'Contacts page'],
    ['/settings/security', 'Security page'],
    ['/settings/accounts/acct-1', 'Account page acct-1'],
    ['/settings/accounts/acct-1/junk', 'Account acct-1 junk'],
  ])('opens %s', (path, heading) => {
    renderAt(path)
    expect(screen.getByRole('heading', { name: heading })).toBeInTheDocument()
    expect(where()).toBe(path)
  })

  it('marks the open account in the list', () => {
    renderAt('/settings/accounts/acct-2/filters')
    expect(screen.getByRole('link', { name: 'bob@example.org' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'alice@example.com' })).not.toHaveAttribute('aria-current')
  })

  it('opens a page from the list', () => {
    renderAt('/settings/general')
    fireEvent.click(screen.getByRole('link', { name: 'Security and devices' }))
    expect(screen.getByRole('heading', { name: 'Security page' })).toBeInTheDocument()
  })

  it('links back to the mail', () => {
    renderAt('/settings/general')
    fireEvent.click(screen.getByRole('link', { name: 'Back to Mail' }))
    expect(screen.getByText('Mailbox root')).toBeInTheDocument()
  })

  describe('the addresses Settings had before', () => {
    it.each([
      ['/settings/appearance', '/settings/general', 'General page'],
      ['/settings/actions', '/settings/reading', 'Reading page'],
      ['/settings/signatures', '/settings/writing#setting-signatures', 'Writing page'],
      ['/settings/trusted-senders', '/settings/reading#setting-trustedSenders', 'Reading page'],
    ])('%s goes to %s', (from, to, heading) => {
      renderAt(from)
      expect(where()).toBe(to)
      expect(screen.getByRole('heading', { name: heading })).toBeInTheDocument()
    })

    it.each([
      ['/settings/accounts', '/settings/accounts/acct-2', 'Account page acct-2'],
      ['/settings/auto-reply', '/settings/accounts/acct-2/auto-reply', 'Account acct-2 auto-reply'],
      ['/settings/filters', '/settings/accounts/acct-2/filters', 'Account acct-2 filters'],
      ['/settings/junk', '/settings/accounts/acct-2/junk', 'Account acct-2 junk'],
      ['/settings/folders', '/settings/accounts/acct-2/folders', 'Account acct-2 folders'],
    ])('%s goes to the account in use: %s', (from, to, heading) => {
      renderAt(from)
      expect(where()).toBe(to)
      expect(screen.getByRole('heading', { name: heading })).toBeInTheDocument()
    })

    it('goes to the account signed in with while none is picked', () => {
      session(null)
      accounts([BOB, ALICE])
      renderAt('/settings/filters')
      expect(where()).toBe('/settings/accounts/acct-1/filters')
    })

    it("keeps the address's ? part, for a provider's sign-in coming back", () => {
      renderAt('/settings/accounts?done=add')
      expect(where()).toBe('/settings/accounts/acct-2?done=add')
    })

    it('waits for the accounts before going on, and says so if they fail', () => {
      accounts(null, new Error('down'))
      renderAt('/settings/junk')
      expect(where()).toBe('/settings/junk')
      expect(screen.getByRole('alert')).toHaveTextContent('down')
    })
  })

  describe('an address that leads nowhere', () => {
    it('an unknown page opens General', () => {
      renderAt('/settings/nothing-here')
      expect(where()).toBe('/settings/general')
    })

    it('an unknown account opens General', () => {
      renderAt('/settings/accounts/acct-9')
      expect(where()).toBe('/settings/general')
    })

    it("an unknown page of an account opens the account's page", () => {
      renderAt('/settings/accounts/acct-1/nothing-here')
      expect(where()).toBe('/settings/accounts/acct-1')
    })
  })

  describe('Assistants', () => {
    it('is neither listed nor opened when the operator has them off', () => {
      renderAt('/settings/assistants')
      expect(where()).toBe('/settings/general')
      expect(screen.queryByRole('link', { name: 'Assistants' })).not.toBeInTheDocument()
    })

    it('is listed when they are on', () => {
      assistants('on')
      renderAt('/settings/general')
      expect(screen.getByRole('link', { name: 'Assistants' })).toHaveAttribute('href', '/settings/assistants')
    })

    it('opened directly, shows while the answer is pending', () => {
      assistants('pending')
      renderAt('/settings/assistants')
      expect(screen.getByRole('heading', { name: 'Assistants page' })).toBeInTheDocument()
    })
  })

  describe('Escape', () => {
    let opened: HTMLElement | null = null

    afterEach(() => {
      opened?.remove()
      opened = null
    })

    it('with nothing open, goes back to the mail', () => {
      renderAt('/settings/reading')
      fireEvent.keyDown(document.body, { key: 'Escape' })
      expect(screen.getByText('Mailbox root')).toBeInTheDocument()
    })

    it('in a field stays: the field has its own use for it', () => {
      renderAt('/settings/reading')
      fireEvent.keyDown(screen.getByRole('searchbox', { name: 'Find a setting' }), { key: 'Escape' })
      expect(where()).toBe('/settings/reading')
    })

    it.each(['dialog', 'alertdialog', 'menu', 'listbox'])('with a %s open stays: the Escape closes it', (role) => {
      renderAt('/settings/reading')
      opened = document.createElement('div')
      opened.setAttribute('role', role)
      document.body.append(opened)

      fireEvent.keyDown(document.body, { key: 'Escape' })
      expect(where()).toBe('/settings/reading')
    })

    it('with a modifier, or once something used it, stays', () => {
      renderAt('/settings/reading')
      fireEvent.keyDown(document.body, { key: 'Escape', shiftKey: true })
      const used = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
      used.preventDefault()
      act(() => {
        document.body.dispatchEvent(used)
      })
      expect(where()).toBe('/settings/reading')
    })
  })
})

describe('SettingsView on a phone', () => {
  beforeEach(() => {
    vi.mocked(useLayoutMode).mockReturnValue('phone')
  })

  it('shows /settings as the list, with Back to the mail', () => {
    renderAt('/settings')

    const nav = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(within(nav).getByRole('link', { name: 'General' })).toHaveAttribute('href', '/settings/general')
    expect(within(nav).getByRole('link', { name: 'alice@example.com' })).toHaveAttribute('href', '/settings/accounts/acct-1')
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible()
    expect(screen.getByRole('link', { name: 'Back to Mail' })).toHaveAttribute('href', '/')
    // No page opens on its own: the list is the screen.
    expect(screen.queryByRole('heading', { name: 'General page' })).not.toBeInTheDocument()
  })

  it('opens a page on its own, with Back naming the list and a heading for screen readers', () => {
    renderAt('/settings')
    fireEvent.click(screen.getByRole('link', { name: 'Reading' }))

    expect(screen.getByRole('heading', { name: 'Reading page' })).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Settings sections' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: 'Reading' })).toHaveClass('sr-only')

    fireEvent.click(screen.getByRole('link', { name: 'Settings' }))
    expect(screen.getByRole('navigation', { name: 'Settings sections' })).toBeInTheDocument()
  })

  it("goes back from an account's own page to the account, by its address", () => {
    renderAt('/settings/accounts/acct-1/auto-reply')

    expect(screen.getByRole('heading', { level: 1, name: 'Auto-reply' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'alice@example.com' })).toHaveAttribute('href', '/settings/accounts/acct-1')
  })

  it("goes back from an account's page to the list", () => {
    renderAt('/settings/accounts/acct-1')

    expect(screen.getByRole('heading', { level: 1, name: 'alice@example.com' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings')
  })

  it('an unknown page opens the list', () => {
    renderAt('/settings/nothing-here')
    expect(where()).toBe('/settings')
  })
})
