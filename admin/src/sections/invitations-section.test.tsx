import { render as rtlRender, screen, fireEvent, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@imapio/ui/components/notice-host'
import { ApiError, cancelInvitation, createInvitation, listInvitations, resendInvitation } from '@imapio/api'
import { InvitationsSection } from '@/sections/invitations-section'

vi.mock('@imapio/api', async () => {
  const actual = await vi.importActual<typeof import('@imapio/api')>('@imapio/api')
  return {
    ...actual,
    cancelInvitation: vi.fn(),
    createInvitation: vi.fn(),
    listInvitations: vi.fn(),
    resendInvitation: vi.fn(),
  }
})

function render(ui: ReactElement) {
  return rtlRender(
    <MemoryRouter>
      <NotifyProvider>{ui}</NotifyProvider>
    </MemoryRouter>,
  )
}

function error(status: number, code: ConstructorParameters<typeof ApiError>[0]['code'], message = 'failed') {
  return new ApiError({ status, code, message })
}

function fill(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('Invitations', () => {
  const pending = {
    id: 'i1',
    address: 'carol@example.org',
    recoveryAddress: 'carol@example.net',
    createdAt: '2026-11-08T10:00:00Z',
    expiresAt: '2026-11-15T10:00:00Z',
    state: 'pending' as const,
  }

  function send() {
    fill('New mailbox', 'dave')
    fill('Their current email', 'dave@example.net')
    fireEvent.click(screen.getByRole('button', { name: 'Send invitation' }))
  }

  it('sends one and lists it', async () => {
    vi.mocked(listInvitations)
      .mockResolvedValueOnce({ invitations: [], domains: ['example.org'] })
      .mockResolvedValue({ invitations: [pending], domains: ['example.org'] })
    vi.mocked(createInvitation).mockResolvedValue(pending)
    render(<InvitationsSection />)
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Domain' })).toHaveTextContent('example.org'))
    send()
    expect(await screen.findByText('carol@example.org')).toBeInTheDocument()
    expect(createInvitation).toHaveBeenCalledWith('dave@example.org', 'dave@example.net')
  })

  it('resends and cancels', async () => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [pending], domains: ['example.org'] })
    vi.mocked(resendInvitation).mockResolvedValue(undefined)
    vi.mocked(cancelInvitation).mockResolvedValue(undefined)
    render(<InvitationsSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Resend' }))
    await waitFor(() => expect(resendInvitation).toHaveBeenCalledWith('i1'))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(cancelInvitation).toHaveBeenCalledWith('i1'))
  })

  it('stays, unusable, when not set up', async () => {
    vi.mocked(listInvitations).mockRejectedValue(error(404, 'unsupported'))
    render(<InvitationsSection />)
    expect(await screen.findByText("Invitations aren't set up on this server.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send invitation' })).toBeDisabled()
  })

  function submitForm() {
    const form = screen.getByRole('button', { name: 'Send invitation' }).closest('form')
    if (form === null) throw new Error('no form')
    fireEvent.submit(form)
  }

  function domainSelect() {
    return screen.getByRole('combobox', { name: 'Domain' })
  }

  it('lists the domains and sends name@domain for the one picked', async () => {
    const user = userEvent.setup()
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.net', 'example.org'] })
    vi.mocked(createInvitation).mockResolvedValue(pending)
    render(<InvitationsSection />)
    await waitFor(() => expect(domainSelect()).toBeEnabled())
    await user.click(domainSelect())
    const options = await screen.findAllByRole('option')
    expect(options.map((option) => option.textContent)).toEqual(['example.net', 'example.org'])
    await user.click(screen.getByRole('option', { name: 'example.org' }))
    await waitFor(() => expect(domainSelect()).toHaveTextContent('example.org'))

    fill('New mailbox', 'alice')
    expect(screen.getByText('alice@example.org')).toBeInTheDocument()
    fill('Their current email', 'alice@example.net')
    submitForm()
    await waitFor(() => expect(createInvitation).toHaveBeenCalledWith('alice@example.org', 'alice@example.net'))
  })

  it('preselects the only domain and previews the address', async () => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.org'] })
    render(<InvitationsSection />)
    await waitFor(() => expect(domainSelect()).toHaveTextContent('example.org'))
    fill('New mailbox', 'bob')
    expect(screen.getByText('bob@example.org')).toBeInTheDocument()
  })

  it.each([
    ['a space', 'al ice'],
    ['an @', 'alice@example.org'],
    ['a leading dot', '.alice'],
    ['a trailing dot', 'alice.'],
    ['a double dot', 'al..ice'],
    ['nothing', ''],
  ])('refuses a user name with %s without asking the server', async (_, name) => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.org'] })
    render(<InvitationsSection />)
    await waitFor(() => expect(domainSelect()).toHaveTextContent('example.org'))
    fill('New mailbox', name)
    fill('Their current email', 'alice@example.net')
    submitForm()
    expect(await screen.findByRole('alert')).toHaveTextContent('Not a valid user name.')
    expect(screen.getByLabelText('New mailbox')).toHaveAttribute('aria-invalid', 'true')
    expect(createInvitation).not.toHaveBeenCalled()
  })

  it('refuses to send with several domains and none chosen', async () => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.net', 'example.org'] })
    render(<InvitationsSection />)
    await waitFor(() => expect(domainSelect()).toBeEnabled())
    expect(domainSelect()).toHaveTextContent('Domain')
    fill('New mailbox', 'alice')
    expect(screen.queryByText(/^alice@/)).not.toBeInTheDocument()
    fill('Their current email', 'alice@example.net')
    submitForm()
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose a domain.')
    expect(createInvitation).not.toHaveBeenCalled()
  })

  it('shows the not-set-up notice and disables the form when no domain is listed', async () => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: [] })
    render(<InvitationsSection />)
    expect(await screen.findByText("Invitations aren't set up on this server.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send invitation' })).toBeDisabled()
    expect(screen.getByLabelText('New mailbox')).toBeDisabled()
    expect(screen.getByLabelText('Their current email')).toBeDisabled()
  })

  it.each([
    ['address_taken', 'That address is taken.'],
    ['domain_not_allowed', 'That domain is not allowed.'],
  ] as const)('shows %s on the address row', async (code, message) => {
    vi.mocked(listInvitations).mockResolvedValue({ invitations: [], domains: ['example.org'] })
    vi.mocked(createInvitation).mockRejectedValue(error(422, code, message))
    render(<InvitationsSection />)
    await waitFor(() => expect(domainSelect()).toHaveTextContent('example.org'))
    fill('New mailbox', 'alice')
    fill('Their current email', 'alice@example.net')
    submitForm()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(message)
    expect(screen.getByLabelText('New mailbox')).toHaveAttribute('aria-describedby', alert.id)
    expect(screen.getByLabelText('Their current email')).not.toHaveAttribute('aria-invalid', 'true')
  })
})
