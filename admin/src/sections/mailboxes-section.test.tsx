import { screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  addSystemMailbox,
  ApiError,
  cancelInvitation,
  createSendKey,
  deleteMailbox,
  getMailbox,
  inviteMailbox,
  listDomains,
  listInvitations,
  listMailboxes,
  listMailboxSignIns,
  listSuppressed,
  patchMailbox,
  listSendKeys,
  removeSuppressed,
  resendInvitation,
  sendSetPasswordLink,
  setMailboxDisabled,
  setMailboxPassword,
  setMailboxSystem,
} from '@eigenpost/api'
import type { AdminMailbox, AdminMailboxDetail } from '@eigenpost/api/types'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { MailboxPage } from '@/sections/mailbox-page'
import { pageLocation, renderPage } from '@/test-render'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function render() {
  return renderAt('/domains/example.org/mailboxes')
}

const pending = {
  id: 'i1',
  address: 'carol@example.org',
  recoveryAddress: 'carol@example.net',
  createdAt: '2026-11-08T10:00:00Z',
  expiresAt: '2026-11-15T10:00:00Z',
  state: 'pending' as const,
}

function fill(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(listDomains).mockResolvedValue([{ domain: 'example.org', ready: true, checkedAt: null, mailboxes: 0, disabled: false, catchAll: null, checking: false, signInAt: '' }])
  vi.mocked(listMailboxes).mockResolvedValue([])
  vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.org'] })
})

async function openNewMailbox() {
  fireEvent.click(await screen.findByRole('button', { name: 'New mailbox' }))
  return screen.findByRole('dialog')
}

describe('Mailboxes: invitations', () => {
  it('invites name@domain from the New mailbox dialog', async () => {
    vi.mocked(inviteMailbox).mockResolvedValue(pending)
    render()
    const dialog = await openNewMailbox()
    fill('Address', 'dave')
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Invitation' }))
    fill('Their current email', 'dave@example.net')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Send invitation' }))
    await waitFor(() => expect(inviteMailbox).toHaveBeenCalledWith('dave@example.org', 'dave@example.net'))
  })

  it.each([
    ['a space', 'al ice'],
    ['an @', 'alice@example.org'],
    ['a leading dot', '.alice'],
    ['a double dot', 'al..ice'],
  ])('refuses a user name with %s without asking the server', async (_, name) => {
    render()
    const dialog = await openNewMailbox()
    fill('Address', name)
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Invitation' }))
    fill('Their current email', 'alice@example.net')
    fireEvent.submit(within(dialog).getByRole('button', { name: 'Send invitation' }).closest('[role=dialog]')!.querySelector('form')!)
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Not a valid user name.')
    expect(inviteMailbox).not.toHaveBeenCalled()
  })

  it('offers invitations disabled, with the reason, where they are not set up', async () => {
    vi.mocked(listInvitations).mockRejectedValue(new ApiError({ status: 404, code: 'unsupported', message: 'unsupported' }))
    render()
    const dialog = await openNewMailbox()
    expect(within(dialog).getByRole('radio', { name: 'Invitation' })).toHaveAttribute('aria-disabled', 'true')
    expect(within(dialog).getByText("Invitations aren't set up on this server.")).toBeInTheDocument()
  })

  it('lists a waiting invitation as Invited, to resend and withdraw', async () => {
    const user = userEvent.setup()
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [pending], domains: ['example.org'] })
    vi.mocked(resendInvitation).mockResolvedValue(undefined)
    vi.mocked(cancelInvitation).mockResolvedValue(undefined)
    render()
    expect(await screen.findByText('carol@example.org')).toBeInTheDocument()
    expect(screen.getByText('Invited')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Actions for carol@example.org' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Resend' }))
    await waitFor(() => expect(resendInvitation).toHaveBeenCalledWith('i1'))

    await user.click(screen.getByRole('button', { name: 'Actions for carol@example.org' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Withdraw…' }))
    await user.click(await screen.findByRole('button', { name: 'Withdraw' }))
    await waitFor(() => expect(cancelInvitation).toHaveBeenCalledWith('i1'))
  })
})

function mailbox(address: string, rest: Partial<AdminMailbox> = {}): AdminMailbox {
  return { address, addresses: [], disabled: false, system: false, ...rest }
}

function detail(address: string, rest: Partial<AdminMailboxDetail> = {}): AdminMailboxDetail {
  return { address, addresses: [], disabled: false, system: false, setPasswordLinks: true, name: '', storageUsed: 250e6, storageLimit: 1e9, sendLimit: 0, newRecipientLimit: 0, ...rest }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function renderAt(path: string) {
  return renderPage(<MailboxesSection />, path, { route: '/domains/:domain/mailboxes' })
}

function table() {
  return screen.findByRole('table', { name: 'Mailboxes' })
}

describe('Mailboxes: the list', () => {
  it('searches by address and by extra address', async () => {
    const user = setup()
    vi.mocked(listMailboxes).mockResolvedValue([
      mailbox('alice@example.org', { addresses: ['hello@example.org'] }),
      mailbox('bob@example.org'),
    ])
    renderAt('/domains/example.org/mailboxes')
    const list = await table()
    await user.type(screen.getByRole('searchbox', { name: 'Search mailboxes' }), 'hello')
    expect(within(list).getByRole('link', { name: 'alice@example.org' })).toBeInTheDocument()
    expect(within(list).queryByRole('link', { name: 'bob@example.org' })).not.toBeInTheDocument()
  })

  it('shows pages of 50', async () => {
    const user = setup()
    vi.mocked(listMailboxes).mockResolvedValue(Array.from({ length: 120 }, (_, i) => mailbox(`user${String(i).padStart(3, '0')}@example.org`)))
    renderAt('/domains/example.org/mailboxes')
    const list = await table()
    expect(within(list).getAllByRole('checkbox', { name: /^Select user/ })).toHaveLength(50)
    expect(screen.getByText('1–50 of 120')).toBeInTheDocument()
    // Scoped to the pager: a role query over the whole page weighs up every row's buttons.
    const pages = within(screen.getByRole('navigation', { name: 'Pages' }))
    expect(pages.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    await user.click(pages.getByRole('button', { name: 'Next page' }))
    expect(screen.getByText('51–100 of 120')).toBeInTheDocument()
    expect(within(list).getByRole('link', { name: 'user050@example.org' })).toBeInTheDocument()
  })

  it('turns ticked mailboxes off together, after asking', async () => {
    const user = setup()
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org'), mailbox('bob@example.org'), mailbox('carol@example.org')])
    vi.mocked(setMailboxDisabled).mockResolvedValue(undefined)
    renderAt('/domains/example.org/mailboxes')
    await table()
    await user.click(screen.getByRole('checkbox', { name: 'Select alice@example.org' }))
    await user.click(screen.getByRole('checkbox', { name: 'Select bob@example.org' }))
    const bar = screen.getByRole('toolbar', { name: 'Selected rows' })
    expect(within(bar).getByText('2 selected')).toBeInTheDocument()
    await user.click(within(bar).getByRole('button', { name: 'Suspend…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Suspend 2 mailboxes?' })
    expect(setMailboxDisabled).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Suspend' }))
    await waitFor(() => expect(setMailboxDisabled).toHaveBeenCalledTimes(2))
    expect(setMailboxDisabled).toHaveBeenCalledWith('alice@example.org', true)
    expect(setMailboxDisabled).toHaveBeenCalledWith('bob@example.org', true)
  })

  it('shows only invitations under Invited', async () => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org')])
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [pending], domains: ['example.org'] })
    renderAt('/domains/example.org/mailboxes?show=invited')
    const list = await table()
    expect(within(list).getByText('carol@example.org')).toBeInTheDocument()
    expect(within(list).queryByText('alice@example.org')).not.toBeInTheDocument()
    expect(screen.getByRole('radio', { name: 'Invited (1)' })).toHaveAttribute('aria-checked', 'true')
  })
})

describe('Mailboxes: a system mailbox from New mailbox', () => {
  it('creates it with no password and opens its Access tab', async () => {
    vi.mocked(addSystemMailbox).mockResolvedValue(mailbox('alerts@example.org', { system: true }))
    render()
    const dialog = await openNewMailbox()
    fill('Address', 'alerts')
    fireEvent.click(within(dialog).getByRole('radio', { name: 'System mailbox' }))
    expect(within(dialog).queryByLabelText('Password')).not.toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add mailbox' }))
    await waitFor(() => expect(addSystemMailbox).toHaveBeenCalledWith('alerts@example.org'))
    await waitFor(() => expect(pageLocation().pathname).toBe('/domains/example.org/mailboxes/alerts%40example.org/access'))
  })
})

describe('Mailboxes: a mailbox from the list', () => {
  beforeEach(() => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org'), mailbox('bob@example.org')])
  })

  it('sends a link from before the mailbox page, ?mailbox=, to the page', async () => {
    renderAt('/domains/example.org/mailboxes?mailbox=bob%40example.org')
    await waitFor(() => expect(pageLocation().pathname).toBe('/domains/example.org/mailboxes/bob%40example.org'))
  })

  it('resets a password from the row menu', async () => {
    const user = setup()
    vi.mocked(setMailboxPassword).mockResolvedValue(undefined)
    renderAt('/domains/example.org/mailboxes')
    await user.click(within(await table()).getByRole('button', { name: 'Actions for bob@example.org' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Reset password…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Reset password for bob@example.org' })
    await user.type(within(dialog).getByLabelText('New password'), 'correct horse battery')
    await user.click(within(dialog).getByRole('button', { name: 'Reset password' }))
    await waitFor(() => expect(setMailboxPassword).toHaveBeenCalledWith('bob@example.org', 'correct horse battery'))
  })
})

function renderMailbox(tab: string) {
  return renderPage(<MailboxPage />, `/domains/example.org/mailboxes/bob%40example.org/${tab}`, { route: '/domains/:domain/mailboxes/:address/:tab?' })
}

describe('Mailbox page', () => {
  beforeEach(() => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org'), mailbox('bob@example.org')])
    vi.mocked(getMailbox).mockImplementation(async (address) => detail(address, { name: 'Bob', addresses: ['hello@example.org'] }))
    vi.mocked(listMailboxSignIns).mockResolvedValue([])
    vi.mocked(listSuppressed).mockResolvedValue([])
  })

  it('saves the limits it changed', async () => {
    const user = setup()
    vi.mocked(patchMailbox).mockImplementation(async (address, limits) => detail(address, limits))
    renderMailbox('delivery')
    const storage = await screen.findByLabelText('Storage limit')
    await user.clear(storage)
    await user.type(storage, '2')
    await user.type(screen.getByLabelText('Messages per day'), '200')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(patchMailbox).toHaveBeenCalledWith('bob@example.org', { storageLimit: 2e9, sendLimit: 200 }))
  })

  it('carries the actions: turn off, confirmed', async () => {
    const user = setup()
    vi.mocked(setMailboxDisabled).mockResolvedValue(undefined)
    renderMailbox('addresses')
    await screen.findByText('hello@example.org')
    await user.click(screen.getByRole('button', { name: 'Actions for bob@example.org' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Suspend…' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Suspend bob@example.org?' })
    await user.click(within(confirm).getByRole('button', { name: 'Suspend' }))
    await waitFor(() => expect(setMailboxDisabled).toHaveBeenCalledWith('bob@example.org', true))
  })

  it('makes a system mailbox only once the address is typed', async () => {
    const user = setup()
    vi.mocked(setMailboxSystem).mockResolvedValue(undefined)
    renderMailbox('access')
    await user.click(await screen.findByRole('button', { name: 'Make system mailbox…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Make bob@example.org a system mailbox?' })
    const confirm = within(dialog).getByRole('button', { name: 'Make system mailbox' })
    expect(confirm).toBeDisabled()
    await user.type(within(dialog).getByLabelText('Type the address to confirm'), 'bob@example.org')
    await user.click(confirm)
    await waitFor(() => expect(setMailboxSystem).toHaveBeenCalledWith('bob@example.org', true))
  })

  it('allows the password again on a system mailbox, confirmed, and has no reset there', async () => {
    const user = setup()
    vi.mocked(getMailbox).mockImplementation(async (address) => detail(address, { system: true, setPasswordLinks: false }))
    vi.mocked(listSendKeys).mockResolvedValue([])
    vi.mocked(setMailboxSystem).mockResolvedValue(undefined)
    renderMailbox('access')
    const allow = await screen.findByRole('button', { name: 'Allow password sign-in…' })
    for (const reset of screen.getAllByRole('button', { name: /Reset password/ })) {
      expect(reset).toHaveAttribute('aria-disabled', 'true')
      expect(reset).toHaveAttribute('aria-description', 'A system mailbox has no password.')
    }
    await user.click(allow)
    const confirm = await screen.findByRole('alertdialog', { name: 'Let bob@example.org sign in with its password?' })
    await user.click(within(confirm).getByRole('button', { name: 'Allow password' }))
    await waitFor(() => expect(setMailboxSystem).toHaveBeenCalledWith('bob@example.org', false))
  })

  it('shows a new send key once, then never again', async () => {
    const user = setup()
    vi.mocked(getMailbox).mockImplementation(async (address) => detail(address, { system: true, setPasswordLinks: false }))
    vi.mocked(listSendKeys).mockResolvedValue([])
    vi.mocked(createSendKey).mockResolvedValue({ id: 'k1', name: 'website', createdAt: '2026-12-09T10:00:00Z', lastUsedAt: null, key: 'epsk_test_key' })
    renderMailbox('access')
    await user.type(await screen.findByRole('combobox', { name: /New send key/ }), 'website{Enter}')
    await waitFor(() => expect(createSendKey).toHaveBeenCalledWith('bob@example.org', 'website'))
    const dialog = await screen.findByRole('dialog', { name: 'website' })
    expect(within(dialog).getByLabelText('Key')).toHaveValue('epsk_test_key')
    expect(within(dialog).getByText("Copy it now. It won't be shown again.")).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByDisplayValue('epsk_test_key')).not.toBeInTheDocument())
  })

  it('mails a set-password link to the address given', async () => {
    const user = setup()
    vi.mocked(sendSetPasswordLink).mockResolvedValue(undefined)
    renderMailbox('access')
    await user.click(await screen.findByRole('button', { name: 'Send set-password link…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Set-password link for bob@example.org' })
    await user.type(within(dialog).getByLabelText('Send to'), 'bob@example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Send link' }))
    await waitFor(() => expect(sendSetPasswordLink).toHaveBeenCalledWith('bob@example.org', 'bob@example.net'))
  })

  it('carries the actions: delete with the address typed, back to the list', async () => {
    const user = setup()
    vi.mocked(deleteMailbox).mockResolvedValue(undefined)
    renderMailbox('addresses')
    await screen.findByText('hello@example.org')
    await user.click(screen.getByRole('button', { name: 'Actions for bob@example.org' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Delete bob@example.org?' })
    const confirm = within(dialog).getByRole('button', { name: 'Delete mailbox' })
    expect(confirm).toBeDisabled()
    await user.type(within(dialog).getByLabelText('Type the address to confirm'), 'bob@example.org')
    await user.click(confirm)
    await waitFor(() => expect(deleteMailbox).toHaveBeenCalledWith('bob@example.org', 'bob@example.org'))
    await waitFor(() => expect(pageLocation().pathname).toBe('/domains/example.org/mailboxes'))
  })
})

describe('Mailbox page: suppressed addresses', () => {
  let offline: ReturnType<typeof vi.spyOn> | null = null

  beforeEach(() => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('bob@example.org')])
    vi.mocked(getMailbox).mockImplementation(async (address) => detail(address))
    vi.mocked(listMailboxSignIns).mockResolvedValue([])
    vi.mocked(listSuppressed).mockResolvedValue([
      { address: 'carol@example.net', reason: '550 5.1.1 user unknown', at: '2026-11-30T09:00:00Z', manual: false },
      { address: 'dave@example.net', reason: '', at: '2026-11-29T09:00:00Z', manual: true },
    ])
  })

  afterEach(() => {
    offline?.mockRestore()
    offline = null
  })

  async function panel() {
    renderMailbox('delivery')
    await screen.findByText('carol@example.net')
  }

  it('lists each address with why it was suppressed', async () => {
    await panel()
    expect(listSuppressed).toHaveBeenCalledWith('bob@example.org')
    expect(screen.getByText(/^Unknown user ·/)).toBeInTheDocument()
    expect(screen.getByText('550 5.1.1 user unknown')).toBeInTheDocument()
    expect(screen.getByText(/^Added by hand ·/)).toBeInTheDocument()
  })

  it('removes an address and lists again', async () => {
    const user = setup()
    vi.mocked(removeSuppressed).mockResolvedValue(undefined)
    await panel()
    await user.click(screen.getByRole('button', { name: 'Remove carol@example.net' }))
    await waitFor(() => expect(removeSuppressed).toHaveBeenCalledWith('bob@example.org', 'carol@example.net'))
    await waitFor(() => expect(listSuppressed).toHaveBeenCalledTimes(2))
  })

  it('holds Remove while offline, the list described by why', async () => {
    offline = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    await panel()
    const remove = screen.getByRole('button', { name: 'Remove carol@example.net' })
    expect(remove).toBeDisabled()
    expect(remove.closest('section')).toHaveAccessibleDescription('Offline')
  })
})
