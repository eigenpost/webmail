import { render as rtlRender, screen, fireEvent, waitFor, type RenderOptions, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { AccountSettingsSection } from '@/components/account-settings-section'
import { NotifyProvider } from '@/components/notice-host'
import { ApiError } from '@/lib/api'
import type { UseAccountsResult } from '@/hooks/use-accounts'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-accounts', () => ({
  useAccounts: vi.fn(),
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    removeAccount: vi.fn(),
    updateAccountCredentials: vi.fn(),
    // No signatures unless a test gives some: the default selects stay hidden.
    listSignatures: vi.fn(() => Promise.resolve([])),
    setSignatureDefaults: vi.fn(),
  }
})

import { useAccounts } from '@/hooks/use-accounts'
import { useSession } from '@/hooks/use-session'
import { listSignatures, removeAccount, setSignatureDefaults } from '@/lib/api'

const mockedUseAccounts = vi.mocked(useAccounts)
const mockedUseSession = vi.mocked(useSession)

function makeAccountsResult(overrides: Partial<UseAccountsResult>): UseAccountsResult {
  return {
    data: [],
    error: null,
    loading: false,
    refetch: vi.fn(),
    ...overrides,
  }
}

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

/** Every render sits inside the app-level provider, as in the app. */
function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

/** The bottom message: the notice with a Dismiss button. */
function findBottomMessage(role: 'status' | 'alert') {
  return screen
    .queryAllByRole(role)
    .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
}

async function expectBottomMessage(role: 'status' | 'alert', tone: string, text: string) {
  const notice = await waitFor(() => {
    const found = findBottomMessage(role)
    if (found === undefined) throw new Error(`no bottom message with role ${role}`)
    return found
  })
  expect(notice).toHaveAttribute('data-tone', tone)
  expect(notice.textContent).toBe(text)
}

/** Settings → Accounts, with `expanded`'s row open (`/settings/accounts/:id`). */
function renderSection(expanded?: string) {
  return render(
    <MemoryRouter initialEntries={[expanded ? `/settings/accounts/${expanded}` : '/settings/accounts']}>
      <Routes>
        <Route path="/settings/:section" element={<AccountSettingsSection />} />
        <Route path="/settings/accounts/:accountId" element={<AccountSettingsSection />} />
      </Routes>
    </MemoryRouter>,
  )
}

const twoAccounts = [
  { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' as const },
  { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'ok' as const },
]

describe('AccountSettingsSection', () => {
  beforeEach(() => {
    vi.mocked(removeAccount).mockReset()
  })

  it('renders with primary and active indicators', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'ok' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection()

    expect(screen.getByText('alice@example.com')).toBeInTheDocument()
    expect(screen.getByText('alice@example.org')).toBeInTheDocument()
    expect(screen.getByText('primary')).toBeInTheDocument()
    expect(screen.getByText('active')).toBeInTheDocument()
  })

  it('switches the active account from an expanded non-active row', () => {
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))

    renderSection()
    fireEvent.click(screen.getByText('alice@example.org'))
    fireEvent.click(screen.getByRole('button', { name: 'Switch to' }))

    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
  })

  it('offers Switch to only when not already active', () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-1')

    expect(screen.queryByRole('button', { name: 'Switch to' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Connection details' })).toBeInTheDocument()
  })

  it('offers no removal for the primary account', () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-1')

    expect(screen.queryByRole('button', { name: 'Remove' })).not.toBeInTheDocument()
  })

  it('removes a non-primary account and switches away if it was active', async () => {
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const setActiveAccountId = vi.fn()
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-2', setActiveAccountId }))

    renderSection('acct-2')
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await waitFor(() => expect(removeAccount).toHaveBeenCalledWith('acct-2'))
    await waitFor(() => expect(setActiveAccountId).toHaveBeenCalledWith('acct-1'))
  })

  it('Remove asks first (specs/023): "Remove <address>?", and Cancel removes nothing', async () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-2')
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))

    const dialog = await screen.findByRole('alertdialog', { name: 'Remove alice@example.org?' })
    expect(dialog).toHaveAccessibleDescription('Its mail stays on the server.')
    expect(removeAccount).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(removeAccount).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled()
  })

  it('reports a failed removal in the bottom message and stays put', async () => {
    vi.mocked(removeAccount).mockRejectedValueOnce(
      new ApiError({ status: 500, code: 'invalid_request', message: 'boom' }),
    )
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-2')
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await expectBottomMessage('alert', 'danger', 'boom')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled()
  })

  it('falls back to "Could not remove this account" without a server message', async () => {
    vi.mocked(removeAccount).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-2')
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await expectBottomMessage('alert', 'danger', 'Could not remove this account')
  })

  it('opens the update-credentials dialog', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [{ id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'needs_update' }],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-1')
    fireEvent.click(screen.getByRole('button', { name: 'Connection details' }))

    expect(screen.getByRole('heading', { name: /connection details/i })).toBeInTheDocument()
  })

  it('flags an account with credentialStatus needs_update distinctly', () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({
        data: [
          { id: 'acct-1', imapUsername: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' },
          { id: 'acct-2', imapUsername: 'alice@example.org', isPrimary: false, credentialStatus: 'needs_update' },
        ],
      }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection()

    expect(screen.getByText('needs update')).toBeInTheDocument()
  })

  it("expands the row named in the URL", () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-2')

    expect(screen.getByRole('button', { name: /alice@example\.org/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: /alice@example\.com/ })).toHaveAttribute('aria-expanded', 'false')
  })

  it('opens the add-account dialog', () => {
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: [] }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: null }))

    renderSection()
    fireEvent.click(screen.getByRole('button', { name: /add account/i }))

    expect(screen.getByRole('heading', { name: 'Add account' })).toBeInTheDocument()
  })
})

/** Shows where the router ended up. */
function Location() {
  return <output data-testid="location">{useLocation().pathname}</output>
}

function renderWithLocation(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/settings/:section" element={<AccountSettingsSection />} />
        <Route path="/settings/accounts/:accountId" element={<AccountSettingsSection />} />
      </Routes>
      <Location />
    </MemoryRouter>,
  )
}

describe('AccountSettingsSection rows in the URL (specs/020 R10)', () => {
  beforeEach(() => {
    vi.mocked(removeAccount).mockReset()
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts }))
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))
  })

  it('shows every row collapsed with no account in the URL', () => {
    renderWithLocation('/settings/accounts')

    for (const row of screen.getAllByRole('button', { name: /alice@example/ })) {
      expect(row).toHaveAttribute('aria-expanded', 'false')
    }
    expect(screen.queryByRole('button', { name: 'Connection details' })).not.toBeInTheDocument()
  })

  it('expands a row at its URL and collapses it back', () => {
    renderWithLocation('/settings/accounts')
    const row = screen.getByRole('button', { name: /alice@example\.org/ })

    fireEvent.click(row)
    expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-2')
    expect(row).toHaveAttribute('aria-expanded', 'true')
    expect(row).toHaveAttribute('aria-controls', 'account-acct-2-actions')
    expect(screen.getByRole('button', { name: 'Switch to' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Connection details' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove' })).toBeInTheDocument()

    fireEvent.click(row)
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/settings\/accounts$/)
    expect(row).toHaveAttribute('aria-expanded', 'false')
  })

  it('moves the expansion from one row to another', () => {
    renderWithLocation('/settings/accounts/acct-1')

    fireEvent.click(screen.getByRole('button', { name: /alice@example\.org/ }))

    expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-2')
    expect(screen.getByRole('button', { name: /alice@example\.com/ })).toHaveAttribute('aria-expanded', 'false')
  })

  it('expands nothing for an unknown account in the URL', () => {
    renderWithLocation('/settings/accounts/acct-9')

    for (const row of screen.getAllByRole('button', { name: /alice@example/ })) {
      expect(row).toHaveAttribute('aria-expanded', 'false')
    }
  })

  it('collapses after removing an account', async () => {
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const refetch = vi.fn()
    mockedUseAccounts.mockReturnValue(makeAccountsResult({ data: twoAccounts, refetch }))
    renderWithLocation('/settings/accounts/acct-2')

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent(/^\/settings\/accounts$/))
    expect(refetch).toHaveBeenCalled()
  })

  it('keeps the active account when removing another one', async () => {
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const setActiveAccountId = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1', setActiveAccountId }))
    renderWithLocation('/settings/accounts/acct-2')

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await waitFor(() => expect(removeAccount).toHaveBeenCalledWith('acct-2'))
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent(/^\/settings\/accounts$/))
    expect(setActiveAccountId).not.toHaveBeenCalled()
  })
})

describe('AccountSettingsSection signature defaults (spec 021)', () => {
  const signatures = [
    { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' },
    { id: 's-short', name: 'Short', html: '<p>A.</p>', updatedAt: '2026-10-27T10:00:00Z' },
  ]

  beforeEach(() => {
    vi.mocked(listSignatures).mockResolvedValue(signatures)
    vi.mocked(setSignatureDefaults).mockReset()
  })

  it('shows each default, None when unset', async () => {
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({ data: [{ ...twoAccounts[0], newSignatureId: 's-full', replySignatureId: null }] }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))

    renderSection('acct-1')

    expect(await screen.findByRole('combobox', { name: 'New messages' })).toHaveTextContent('Full')
    expect(screen.getByRole('combobox', { name: 'Replies and forwards' })).toHaveTextContent('None')
  })

  it('choosing a default saves both, keeping the other one', async () => {
    const user = userEvent.setup()
    const refetch = vi.fn()
    vi.mocked(setSignatureDefaults).mockResolvedValue({ ...twoAccounts[0], newSignatureId: 's-full', replySignatureId: 's-short' })
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({ data: [{ ...twoAccounts[0], newSignatureId: 's-full', replySignatureId: null }], refetch }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))
    renderSection('acct-1')

    await user.click(await screen.findByRole('combobox', { name: 'Replies and forwards' }))
    await user.click(await screen.findByRole('option', { name: 'Short' }))

    await waitFor(() =>
      expect(setSignatureDefaults).toHaveBeenCalledWith('acct-1', { newSignatureId: 's-full', replySignatureId: 's-short' }),
    )
    expect(refetch).toHaveBeenCalled()
  })

  it('None clears a default', async () => {
    const user = userEvent.setup()
    vi.mocked(setSignatureDefaults).mockResolvedValue({ ...twoAccounts[0], newSignatureId: null, replySignatureId: 's-short' })
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({ data: [{ ...twoAccounts[0], newSignatureId: 's-full', replySignatureId: 's-short' }] }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))
    renderSection('acct-1')

    await user.click(await screen.findByRole('combobox', { name: 'New messages' }))
    await user.click(await screen.findByRole('option', { name: 'None' }))

    await waitFor(() =>
      expect(setSignatureDefaults).toHaveBeenCalledWith('acct-1', { newSignatureId: null, replySignatureId: 's-short' }),
    )
  })

  it('a failed save puts the choice back and says so', async () => {
    const user = userEvent.setup()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(setSignatureDefaults).mockRejectedValue(new ApiError({ status: 500, code: undefined, message: 'Internal error' }))
    mockedUseAccounts.mockReturnValue(
      makeAccountsResult({ data: [{ ...twoAccounts[0], newSignatureId: 's-full', replySignatureId: null }] }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({ activeAccountId: 'acct-1' }))
    renderSection('acct-1')

    await user.click(await screen.findByRole('combobox', { name: 'New messages' }))
    await user.click(await screen.findByRole('option', { name: 'Short' }))

    await expectBottomMessage('alert', 'danger', 'Signature not saved')
    expect(screen.getByRole('combobox', { name: 'New messages' })).toHaveTextContent('Full')
  })
})
