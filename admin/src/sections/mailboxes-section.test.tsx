import { render as rtlRender, screen, fireEvent, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@imapio/ui/components/notice-host'
import { TooltipProvider } from '@imapio/ui/components/tooltip'
import { ApiError, cancelInvitation, inviteMailbox, listDomains, listInvitations, listMailboxes, resendInvitation } from '@imapio/api'
import { DomainsProvider } from '@/scope'
import { MailboxesSection } from '@/sections/mailboxes-section'

vi.mock('@imapio/api', async () => {
  const actual = await vi.importActual<typeof import('@imapio/api')>('@imapio/api')
  return {
    ...actual,
    cancelInvitation: vi.fn(),
    inviteMailbox: vi.fn(),
    listDomains: vi.fn(),
    listInvitations: vi.fn(),
    listMailboxes: vi.fn(),
    resendInvitation: vi.fn(),
  }
})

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
