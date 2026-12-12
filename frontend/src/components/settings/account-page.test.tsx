/** One account's page in Settings: a summary of its mail, its signatures, and the account itself. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { AccountListItem, FiltersResponse, Folder, Rule } from '@eigenpost/api/types'
import { AccountPage, AccountSubPage } from '@/components/settings/account-page'
import { notifyFoldersKey, type Preferences } from '@/lib/preferences'
import type { UseFoldersResult } from '@/hooks/use-folders'
import type { SessionContextValue } from '@/context/session-context'
import { renderWithPreferences } from '@/test-utils/settings'

vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/hooks/use-folders', () => ({ useFolders: vi.fn() }))
// No provider is set up here, so no "Use Google sign-in" row and no request for the options.
vi.mock('@eigenpost/session/use-sign-in-providers', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/session/use-sign-in-providers')>('@eigenpost/session/use-sign-in-providers')
  return {
    ...actual,
    useSignInProviders: () => ({ forgotPassword: false, providers: [], signIn: [], addAccount: [], turnstile: null, passkeys: false }),
  }
})
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    getAutoReply: vi.fn(),
    getFilters: vi.fn(),
    getJunkSettings: vi.fn(),
    getPasswordStatus: vi.fn(),
    listSignatures: vi.fn(),
    setSignatureDefaults: vi.fn(),
    removeAccount: vi.fn(),
  }
})

import { useSession } from '@/hooks/use-session'
import { useFolders } from '@/hooks/use-folders'
import {
  ApiError,
  getAutoReply,
  getFilters,
  getJunkSettings,
  getPasswordStatus,
  listSignatures,
  removeAccount,
  setSignatureDefaults,
} from '@/lib/api'

const ALICE: AccountListItem = { id: 'acct-1', imapUsername: 'alice', address: 'alice@example.com', isPrimary: true, credentialStatus: 'ok' }
const BOB: AccountListItem = { id: 'acct-2', imapUsername: 'bob', address: 'bob@example.org', isPrimary: false, credentialStatus: 'ok' }

const setActiveAccountId = vi.fn()

function session(activeAccountId: string | null) {
  const value: SessionContextValue = {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId,
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
  vi.mocked(useSession).mockReturnValue(value)
}

function rule(id: string): Rule {
  return { id, name: id, on: true, match: 'all', conditions: [], actions: [] }
}

function filters(count: number): FiltersResponse {
  return {
    rules: Array.from({ length: count }, (_, i) => rule(`r${i}`)),
    extensions: { mailbox: true, imap4flags: true, copy: true },
    active: true,
    otherActive: null,
  }
}

function folders(): UseFoldersResult {
  return {
    data: [{ name: 'INBOX', delimiter: '/', attributes: [], uidValidity: 1, exists: 5, unseen: 0, uidNext: 6 }],
    specialFolders: { trash: null, archive: null },
    subscriptionKnown: true,
    error: null,
    loading: false,
    refetch: vi.fn(),
    setFolderCounts: vi.fn(),
  }
}

/** The page for `account`, with `accounts` as the whole list. */
function renderPage(account: AccountListItem, accounts: AccountListItem[] = [ALICE, BOB], onChanged = vi.fn()) {
  renderWithPreferences(<AccountPage account={account} accounts={accounts} onChanged={onChanged} />, {}, { at: `/settings/accounts/${account.id}` })
  return onChanged
}

/** The rows of the page's group headed `title`, by the text each shows. */
function rowsOf(title: string): string[] {
  const group = screen.getByRole('region', { name: title })
  const list = group.lastElementChild
  if (list === null) throw new Error(`no rows under ${title}`)
  return Array.from(list.children).map((row) => row.textContent ?? '')
}

/** The bottom message: the notice with a Dismiss button. */
async function bottomMessage(): Promise<HTMLElement> {
  return waitFor(() => {
    const found = screen
      .queryAllByRole('alert')
      .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
    if (found === undefined) throw new Error('no bottom message')
    return found
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  session('acct-1')
  vi.mocked(useFolders).mockReturnValue(folders())
  vi.mocked(getAutoReply).mockResolvedValue({
    available: true,
    dates: true,
    on: false,
    ended: false,
    scheduled: false,
    subject: '',
    body: '',
    days: 7,
  })
  vi.mocked(getFilters).mockResolvedValue(filters(3))
  vi.mocked(getJunkSettings).mockResolvedValue({ filter: 'normal', keepRefused: false, keepRejects: false })
  vi.mocked(getPasswordStatus).mockResolvedValue({ supported: true, changedAt: null })
  vi.mocked(listSignatures).mockResolvedValue([])
})

describe('AccountPage: the account in use', () => {
  it('tags the account in use and offers no switch to it', async () => {
    renderPage(ALICE)

    expect(screen.getByRole('heading', { level: 2, name: 'alice@example.com' })).toBeInTheDocument()
    expect(screen.getByText('In use')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Use this account' })).not.toBeInTheDocument()
    await screen.findByText('Normal')
  })

  it('offers "Use this account" on another one, which switches to it', async () => {
    renderPage(BOB)

    expect(screen.queryByText('In use')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Use this account' }))
    expect(setActiveAccountId).toHaveBeenCalledWith('acct-2')
    await screen.findByText('Normal')
  })

  it('takes the account signed in with as in use until one is picked', async () => {
    session(null)
    renderPage(ALICE, [BOB, ALICE])
    expect(screen.getByText('In use')).toBeInTheDocument()
    await screen.findByText('Normal')
  })

  it('does not take the account signed in with as in use once another is picked', async () => {
    session('acct-2')
    renderPage(ALICE)
    expect(screen.getByRole('button', { name: 'Use this account' })).toBeInTheDocument()
    await screen.findByText('Normal')
  })
})

describe('AccountPage: the mail summary', () => {
  it("shows each thing's state now, each row opening its own page", async () => {
    renderPage(BOB)

    await screen.findByText('Normal')
    expect(screen.getByRole('link', { name: /^Auto-reply/ })).toHaveAccessibleName('Auto-reply, Off')
    expect(screen.getByRole('link', { name: /^Auto-reply/ })).toHaveAttribute('href', '/settings/accounts/acct-2/auto-reply')
    const filtersRow = await screen.findByRole('link', { name: /^Filters, 3$/ })
    expect(filtersRow).toHaveAttribute('href', '/settings/accounts/acct-2/filters')
    expect(screen.getByRole('link', { name: /^Junk/ })).toHaveAccessibleName('Junk, Normal')
    expect(screen.getByRole('link', { name: /^Junk/ })).toHaveAttribute('href', '/settings/accounts/acct-2/junk')
    expect(screen.getByRole('link', { name: /^Folders, 1$/ })).toHaveAttribute('href', '/settings/accounts/acct-2/folders')
    expect(screen.getByRole('link', { name: /^Folders that notify/ })).toHaveAttribute('href', '/settings/accounts/acct-2/notifications')
    expect(getJunkSettings).toHaveBeenCalledWith('acct-2')
  })

  it("folds what the server can't do into one line naming all three, after the rows that work", async () => {
    vi.mocked(getAutoReply).mockResolvedValue({ available: false })
    vi.mocked(getFilters).mockRejectedValue(new ApiError({ status: 409, code: 'sieve_unsupported', message: 'no sieve' }))
    vi.mocked(getJunkSettings).mockRejectedValue(new ApiError({ status: 409, code: 'needs_bundled_server', message: 'not bundled' }))
    renderPage(BOB)

    const line = await screen.findByText('Auto-reply, Filters, and Junk')
    await waitFor(() => expect(rowsOf('Mail')).toHaveLength(3))
    expect(screen.getAllByText('Not available on this server')).toHaveLength(1)
    const rows = rowsOf('Mail')
    expect(rows[0]).toMatch(/^Folders/)
    expect(rows[1]).toMatch(/^Folders that notify/)
    expect(rows[2]).toBe('Auto-reply, Filters, and JunkNot available on this server')
    expect(line.closest('a')).toBeNull()
    expect(screen.queryByRole('link', { name: /^Auto-reply/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /^Junk/ })).not.toBeInTheDocument()
  })

  it("says so on a row whose server can't be reached, and leaves the rest usable", async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getJunkSettings).mockRejectedValue(new Error('down'))
    renderPage(BOB)

    const junk = await screen.findByRole('link', { name: /^Junk, / })
    expect(junk).toHaveAccessibleName("Junk, Can't reach the server")
    expect(junk).toHaveAttribute('href', '/settings/accounts/acct-2/junk')
    expect(await screen.findByRole('link', { name: /^Filters, 3$/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled()
  })
})

describe('AccountPage: Password', () => {
  it('shows when it last changed and leads to Security and devices', async () => {
    renderPage(ALICE)

    const row = await screen.findByRole('link', { name: /^Password/ })
    expect(row).toHaveTextContent('Last changed: Never')
    expect(row).toHaveAttribute('href', '/settings/security#setting-password')
  })

  it('names a date once it has changed', async () => {
    vi.mocked(getPasswordStatus).mockResolvedValue({ supported: true, changedAt: '2026-11-02T09:30:00Z' })
    renderPage(ALICE)

    const row = await screen.findByRole('link', { name: /^Password/ })
    expect(row).toHaveTextContent(/Last changed: /)
    expect(row).not.toHaveTextContent('Never')
  })

  it('on another account, says why it is not changed here and leads nowhere', async () => {
    renderPage(BOB)

    expect(screen.getByText('Change password is only for the account you sign in with.')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /^Password/ })).not.toBeInTheDocument()
    expect(getPasswordStatus).not.toHaveBeenCalled()
    await screen.findByText('Normal')
  })
})

describe('AccountPage: needs update', () => {
  it('says signing in no longer works, and opens the connection details', async () => {
    renderPage({ ...BOB, credentialStatus: 'needs_update' })

    expect(screen.getByText('Signing in to this account no longer works.')).toBeInTheDocument()
    fireEvent.click(screen.getAllByRole('button', { name: 'Connection details' })[0])
    expect(await screen.findByRole('heading', { name: /connection details/i })).toBeInTheDocument()
  })
})

describe('AccountPage: Remove', () => {
  it('is unavailable, with the reason, for the account signed in with', async () => {
    renderPage(ALICE)

    expect(screen.getByRole('button', { name: 'Remove' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getAllByText("The account you sign in with can't be removed.").length).toBeGreaterThan(0)
    await screen.findByText('Normal')
  })

  it('asks first: "Remove <address>?", and Cancel removes nothing', async () => {
    renderPage(BOB)
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))

    const dialog = await screen.findByRole('alertdialog', { name: 'Remove bob@example.org?' })
    expect(dialog).toHaveAccessibleDescription('Its mail stays on the server.')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(removeAccount).not.toHaveBeenCalled()
  })

  it('removes it, switches to the account signed in with if it was in use, and opens that one', async () => {
    session('acct-2')
    vi.mocked(removeAccount).mockResolvedValueOnce(undefined)
    const onChanged = renderPage(BOB)

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    await waitFor(() => expect(removeAccount).toHaveBeenCalledWith('acct-2'))
    await waitFor(() => expect(setActiveAccountId).toHaveBeenCalledWith('acct-1'))
    expect(onChanged).toHaveBeenCalled()
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-1'))
  })

  it('reports a failed removal in the bottom message and stays', async () => {
    vi.mocked(removeAccount).mockRejectedValueOnce(new ApiError({ status: 500, code: 'invalid_request', message: 'boom' }))
    renderPage(BOB)

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))

    expect(await bottomMessage()).toHaveTextContent('boom')
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled()
    expect(screen.getByTestId('location')).toHaveTextContent('/settings/accounts/acct-2')
  })
})

describe('AccountPage: default signatures', () => {
  const signatures = [
    { id: 's-full', name: 'Full', html: '<p>Alice Example</p>', updatedAt: '2026-10-27T10:00:00Z' },
    { id: 's-short', name: 'Short', html: '<p>A.</p>', updatedAt: '2026-10-27T10:00:00Z' },
  ]

  beforeEach(() => {
    vi.mocked(listSignatures).mockResolvedValue(signatures)
  })

  it('shows each default, None when unset, and links to the signatures', async () => {
    renderPage({ ...ALICE, newSignatureId: 's-full', replySignatureId: null })

    await waitFor(() => expect(screen.getByRole('combobox', { name: 'New messages' })).toHaveTextContent('Full'))
    expect(screen.getByRole('combobox', { name: 'Replies and forwards' })).toHaveTextContent('None')
    expect(screen.getByRole('link', { name: 'Edit signatures' })).toHaveAttribute('href', '/settings/writing#setting-signatures')
  })

  it('choosing a default saves both, keeping the other one', async () => {
    const user = userEvent.setup()
    vi.mocked(setSignatureDefaults).mockResolvedValue({ ...ALICE, newSignatureId: 's-full', replySignatureId: 's-short' })
    const onChanged = renderPage({ ...ALICE, newSignatureId: 's-full', replySignatureId: null })

    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Replies and forwards' })).toBeEnabled())
    await user.click(screen.getByRole('combobox', { name: 'Replies and forwards' }))
    await user.click(await screen.findByRole('option', { name: 'Short' }))

    await waitFor(() => expect(setSignatureDefaults).toHaveBeenCalledWith('acct-1', { newSignatureId: 's-full', replySignatureId: 's-short' }))
    expect(onChanged).toHaveBeenCalled()
  })

  it('a failed save puts the choice back and says so', async () => {
    const user = userEvent.setup()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(setSignatureDefaults).mockRejectedValue(new ApiError({ status: 500, code: undefined, message: 'Internal error' }))
    renderPage({ ...ALICE, newSignatureId: 's-full', replySignatureId: null })

    await waitFor(() => expect(screen.getByRole('combobox', { name: 'New messages' })).toBeEnabled())
    await user.click(screen.getByRole('combobox', { name: 'New messages' }))
    await user.click(await screen.findByRole('option', { name: 'Short' }))

    expect(await bottomMessage()).toHaveTextContent('Signature not saved')
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'New messages' })).toHaveTextContent('Full'))
  })
})

describe('AccountSubPage: folders that notify', () => {
  function folder(name: string, attributes: string[] = []): Folder {
    return { name, delimiter: '/', attributes, uidValidity: 1, exists: 0, unseen: 0, uidNext: 1 }
  }

  const FOLDERS = [
    folder('INBOX'),
    folder('Work'),
    folder('Spam'),
    folder('Trash'),
    folder('Sent'),
    folder('Drafts'),
    folder('[Gmail]', ['\\Noselect']),
    folder('[Gmail]/All Mail', ['\\All']),
    folder('[Gmail]/Starred', ['\\Flagged']),
    folder('[Gmail]/Important', ['\\Important']),
    folder('Archive'),
  ]

  function withFolders(data: Folder[] | null, error: Error | null = null, refetch = vi.fn()) {
    vi.mocked(useFolders).mockReturnValue({ ...folders(), data, error, refetch })
    return refetch
  }

  function renderSubPage(preferences: Preferences = { notifications: true }) {
    return renderWithPreferences(<AccountSubPage account={ALICE} page="notifications" backShown />, preferences, {
      at: '/settings/accounts/acct-1/notifications',
    })
  }

  const boxes = () => within(screen.getByRole('list', { name: 'Folders that notify' })).getAllByRole('checkbox')

  it('lists only the folders that can notify, Inbox ticked, with the way back to the account', () => {
    withFolders(FOLDERS)
    renderSubPage()

    expect(screen.getByRole('link', { name: 'alice@example.com' })).toHaveAttribute('href', '/settings/accounts/acct-1')
    expect(boxes().map((box) => box.closest('label')?.textContent)).toEqual(['Inbox', 'Archive', 'Work'])
    expect(screen.getByRole('checkbox', { name: 'Inbox' })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: 'Work' })).not.toBeChecked()
  })

  it('ticking a folder saves the Inbox with it', () => {
    withFolders(FOLDERS)
    const value = renderSubPage()
    fireEvent.click(screen.getByRole('checkbox', { name: 'Work' }))
    expect(value.setNotifyFolders).toHaveBeenCalledWith('acct-1', ['INBOX', 'Work'])
  })

  it('unticking down to the Inbox alone saves null; unticking the Inbox saves the rest', () => {
    withFolders(FOLDERS)
    const value = renderSubPage({ notifications: true, [notifyFoldersKey('acct-1')]: ['INBOX', 'Work'] })
    fireEvent.click(screen.getByRole('checkbox', { name: 'Work' }))
    expect(value.setNotifyFolders).toHaveBeenLastCalledWith('acct-1', null)
    fireEvent.click(screen.getByRole('checkbox', { name: 'Inbox' }))
    expect(value.setNotifyFolders).toHaveBeenLastCalledWith('acct-1', ['Work'])
  })

  it('disables more folders at 100', () => {
    const many = Array.from({ length: 101 }, (_, i) => folder(`F${String(i).padStart(3, '0')}`))
    withFolders(many)
    renderSubPage({ notifications: true, [notifyFoldersKey('acct-1')]: many.slice(0, 100).map((f) => f.name) })
    const all = boxes()
    expect(all.filter((box) => box.getAttribute('aria-disabled') === 'true')).toEqual([all[100]])
    expect(all[100]).not.toBeChecked()
  })

  it('with notifications off, says so and links to them, every folder disabled', () => {
    withFolders(FOLDERS)
    renderSubPage({})
    expect(screen.getByRole('link', { name: 'Notifications' })).toHaveAttribute('href', '/settings/notifications#setting-notifyNewMail')
    expect(boxes().every((box) => box.getAttribute('aria-disabled') === 'true')).toBe(true)
  })

  it("says when folders couldn't load, and Retry fetches them again", () => {
    const refetch = withFolders(null, new Error('down'))
    renderSubPage()
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent("Couldn't load folders")
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(refetch).toHaveBeenCalledTimes(1)
  })
})
