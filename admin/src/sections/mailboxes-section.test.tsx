import { render as rtlRender, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@imapio/ui/components/notice-host'
import { TooltipProvider } from '@imapio/ui/components/tooltip'
import {
  ApiError,
  cancelInvitation,
  deleteMailbox,
  getMailbox,
  inviteMailbox,
  listDomains,
  listInvitations,
  listMailboxes,
  listMailboxSignIns,
  patchMailbox,
  resendInvitation,
  setMailboxDisabled,
  setMailboxPassword,
} from '@imapio/api'
import type { AdminMailbox, AdminMailboxDetail } from '@imapio/api/types'
import { DomainsProvider } from '@/scope'
import { MailboxesSection } from '@/sections/mailboxes-section'
import { pageLocation, renderPage } from '@/test-render'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function render() {
  return rtlRender(
    <MemoryRouter initialEntries={['/mailboxes?domain=example.org']}>
      <TooltipProvider>
        <NotifyProvider>
          <DomainsProvider>
            <MailboxesSection />
          </DomainsProvider>
        </NotifyProvider>
      </TooltipProvider>
    </MemoryRouter>,
  )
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
  vi.mocked(listDomains).mockResolvedValue([{ domain: 'example.org', ready: true, checkedAt: null, mailboxes: 0, disabled: false, catchAll: null }])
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
  return { address, addresses: [], disabled: false, ...rest }
}

function detail(address: string, rest: Partial<AdminMailboxDetail> = {}): AdminMailboxDetail {
  return { address, addresses: [], disabled: false, name: '', storageUsed: 250e6, storageLimit: 1e9, sendLimit: 0, newRecipientLimit: 0, ...rest }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function renderAt(path: string) {
  return renderPage(<MailboxesSection />, path)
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
    renderAt('/mailboxes?domain=example.org')
    const list = await table()
    await user.type(screen.getByRole('searchbox', { name: 'Search mailboxes' }), 'hello')
    expect(within(list).getByRole('button', { name: 'alice@example.org' })).toBeInTheDocument()
    expect(within(list).queryByRole('button', { name: 'bob@example.org' })).not.toBeInTheDocument()
  })

  it('shows pages of 50', async () => {
    const user = setup()
    vi.mocked(listMailboxes).mockResolvedValue(Array.from({ length: 120 }, (_, i) => mailbox(`user${String(i).padStart(3, '0')}@example.org`)))
    renderAt('/mailboxes?domain=example.org')
    const list = await table()
    expect(within(list).getAllByRole('checkbox', { name: /^Select user/ })).toHaveLength(50)
    expect(screen.getByText('1–50 of 120')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Next page' }))
    expect(screen.getByText('51–100 of 120')).toBeInTheDocument()
    expect(within(list).getByRole('button', { name: 'user050@example.org' })).toBeInTheDocument()
  })

  it('turns ticked mailboxes off together, after asking', async () => {
    const user = setup()
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org'), mailbox('bob@example.org'), mailbox('carol@example.org')])
    vi.mocked(setMailboxDisabled).mockResolvedValue(undefined)
    renderAt('/mailboxes?domain=example.org')
    await table()
    await user.click(screen.getByRole('checkbox', { name: 'Select alice@example.org' }))
    await user.click(screen.getByRole('checkbox', { name: 'Select bob@example.org' }))
    const bar = screen.getByRole('toolbar', { name: 'Selected rows' })
    expect(within(bar).getByText('2 selected')).toBeInTheDocument()
    await user.click(within(bar).getByRole('button', { name: 'Turn off…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Turn off 2 mailboxes?' })
    expect(setMailboxDisabled).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Turn off' }))
    await waitFor(() => expect(setMailboxDisabled).toHaveBeenCalledTimes(2))
    expect(setMailboxDisabled).toHaveBeenCalledWith('alice@example.org', true)
    expect(setMailboxDisabled).toHaveBeenCalledWith('bob@example.org', true)
  })

  it('shows only invitations under Invited', async () => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org')])
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [pending], domains: ['example.org'] })
    renderAt('/mailboxes?domain=example.org&show=invited')
    const list = await table()
    expect(within(list).getByText('carol@example.org')).toBeInTheDocument()
    expect(within(list).queryByText('alice@example.org')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Invited (1)' })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('Mailboxes: the detail panel', () => {
  beforeEach(() => {
    vi.mocked(listMailboxes).mockResolvedValue([mailbox('alice@example.org'), mailbox('bob@example.org')])
    vi.mocked(getMailbox).mockImplementation(async (address) => detail(address, { name: 'Bob', addresses: ['hello@example.org'] }))
    vi.mocked(listMailboxSignIns).mockResolvedValue([])
  })

  it('opens from the row and is kept in the address', async () => {
    const user = setup()
    renderAt('/mailboxes?domain=example.org')
    await user.click(within(await table()).getByRole('button', { name: 'bob@example.org' }))
    const sheet = await screen.findByRole('dialog', { name: 'bob@example.org' })
    expect(pageLocation().searchParams.get('mailbox')).toBe('bob@example.org')
    expect(await within(sheet).findByText('250 MB of 1 GB')).toBeInTheDocument()
    expect(within(sheet).getByText('hello@example.org')).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(pageLocation().searchParams.has('mailbox')).toBe(false))
  })

  it('opens straight from a link with ?mailbox=', async () => {
    renderAt('/mailboxes?domain=example.org&mailbox=bob%40example.org')
    expect(await screen.findByRole('dialog', { name: 'bob@example.org' })).toBeInTheDocument()
    expect(getMailbox).toHaveBeenCalledWith('bob@example.org')
  })

  it('saves the limits it changed', async () => {
    const user = setup()
    vi.mocked(patchMailbox).mockImplementation(async (address, limits) => detail(address, limits))
    renderAt('/mailboxes?domain=example.org&mailbox=bob%40example.org')
    const sheet = await screen.findByRole('dialog', { name: 'bob@example.org' })
    const storage = await within(sheet).findByLabelText('Storage limit')
    await user.clear(storage)
    await user.type(storage, '2')
    await user.type(within(sheet).getByLabelText('Messages per day'), '200')
    await user.click(within(sheet).getByRole('button', { name: 'Save limits' }))
    await waitFor(() => expect(patchMailbox).toHaveBeenCalledWith('bob@example.org', { storageLimit: 2e9, sendLimit: 200 }))
  })

  it('carries the actions: reset password', async () => {
    const user = setup()
    vi.mocked(setMailboxPassword).mockResolvedValue(undefined)
    renderAt('/mailboxes?domain=example.org&mailbox=bob%40example.org')
    const sheet = await screen.findByRole('dialog', { name: 'bob@example.org' })
    await user.click(await within(sheet).findByRole('button', { name: 'Reset password…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Reset password for bob@example.org' })
    await user.type(within(dialog).getByLabelText('New password'), 'correct horse battery')
    await user.click(within(dialog).getByRole('button', { name: 'Reset password' }))
    await waitFor(() => expect(setMailboxPassword).toHaveBeenCalledWith('bob@example.org', 'correct horse battery'))
  })

  it('carries the actions: turn off, confirmed', async () => {
    const user = setup()
    vi.mocked(setMailboxDisabled).mockResolvedValue(undefined)
    renderAt('/mailboxes?domain=example.org&mailbox=bob%40example.org')
    const sheet = await screen.findByRole('dialog', { name: 'bob@example.org' })
    await user.click(await within(sheet).findByRole('button', { name: 'Turn off…' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Turn off bob@example.org?' })
    await user.click(within(confirm).getByRole('button', { name: 'Turn off' }))
    await waitFor(() => expect(setMailboxDisabled).toHaveBeenCalledWith('bob@example.org', true))
  })

  it('carries the actions: delete with the address typed, closing the panel', async () => {
    const user = setup()
    vi.mocked(deleteMailbox).mockResolvedValue(undefined)
    renderAt('/mailboxes?domain=example.org&mailbox=bob%40example.org')
    const sheet = await screen.findByRole('dialog', { name: 'bob@example.org' })
    await user.click(await within(sheet).findByRole('button', { name: 'Delete…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Delete bob@example.org?' })
    const confirm = within(dialog).getByRole('button', { name: 'Delete mailbox' })
    expect(confirm).toBeDisabled()
    await user.type(within(dialog).getByLabelText('Type the address to confirm'), 'bob@example.org')
    await user.click(confirm)
    await waitFor(() => expect(deleteMailbox).toHaveBeenCalledWith('bob@example.org', 'bob@example.org'))
    await waitFor(() => expect(pageLocation().searchParams.has('mailbox')).toBe(false))
  })
})
