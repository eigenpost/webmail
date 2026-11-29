import { render as rtlRender, screen, fireEvent, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AcceptInvitationScreen } from '@/components/accept-invitation-screen'
import { ConfirmRecoveryScreen } from '@/components/confirm-recovery-screen'
import { ForgotPasswordScreen } from '@/components/forgot-password-screen'
import { InvitationsSection } from '@/components/invitations-section'
import { LoginForm } from '@/components/login-form'
import { NotifyProvider } from '@/components/notice-host'
import { ResetPasswordScreen } from '@/components/reset-password-screen'
import { useSession } from '@/hooks/use-session'
import {
  acceptInvitation,
  ApiError,
  cancelInvitation,
  confirmRecoveryAddress,
  createInvitation,
  getAuthOptions,
  getSession,
  listInvitations,
  login,
  logout,
  requestPasswordReset,
  resendInvitation,
  resetPassword,
} from '@/lib/api'

vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    acceptInvitation: vi.fn(),
    cancelInvitation: vi.fn(),
    confirmRecoveryAddress: vi.fn(),
    createInvitation: vi.fn(),
    getAuthOptions: vi.fn(),
    getSession: vi.fn(),
    listInvitations: vi.fn(),
    login: vi.fn(),
    logout: vi.fn(),
    requestPasswordReset: vi.fn(),
    resendInvitation: vi.fn(),
    resetPassword: vi.fn(),
    setAccessToken: vi.fn(),
  }
})

function Providers({ children }: { children: ReactElement }) {
  return (
    <MemoryRouter>
      <NotifyProvider>{children}</NotifyProvider>
    </MemoryRouter>
  )
}

function render(ui: ReactElement) {
  return rtlRender(<Providers>{ui}</Providers>)
}

const setUnauthenticated = vi.fn()
const setAuthenticated = vi.fn()

function session(status: 'authenticated' | 'unauthenticated') {
  vi.mocked(useSession).mockReturnValue({
    session: status === 'authenticated' ? { status, userId: 'u1', isAdministrator: true, twoFactorEnabled: false } : { status },
    activeAccountId: null,
    setAuthenticated,
    setTwoFactorPending: vi.fn(),
    setUnauthenticated,
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  })
}

function error(status: number, code: ConstructorParameters<typeof ApiError>[0]['code'], message = 'failed', signInAt?: string) {
  return new ApiError({ status, code, message, signInAt })
}

function fill(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

/** Each link screen takes its token once, per page: a unique token per test is enough. */
function openLink(path: string, token: string) {
  window.history.replaceState(null, '', `${path}#token=${token}`)
}

beforeEach(() => {
  vi.clearAllMocks()
  session('unauthenticated')
  vi.mocked(getAuthOptions).mockResolvedValue({ forgotPassword: true, providers: [] })
  vi.mocked(logout).mockResolvedValue(undefined)
})

describe('Forgot password', () => {
  it('answers the same whatever the address', async () => {
    vi.mocked(requestPasswordReset).mockResolvedValue(undefined)
    render(<ForgotPasswordScreen />)
    fill('Email', 'alice@example.com')
    fireEvent.click(screen.getByRole('button', { name: 'Send link' }))
    expect(await screen.findByText('Check your recovery email. No mail? Ask your provider.')).toBeInTheDocument()
    expect(requestPasswordReset).toHaveBeenCalledWith('alice@example.com')
  })

  it('stays, unusable, when reset is not set up', async () => {
    vi.mocked(getAuthOptions).mockResolvedValue({ forgotPassword: false, providers: [] })
    render(<ForgotPasswordScreen />)
    expect(await screen.findByText("Password reset isn't set up here. Ask your provider.")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send link' })).toBeDisabled()
  })
})

describe('Reset password', () => {
  function submit(password: string) {
    fill('New password', password)
    fill('Repeat new password', password)
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))
  }

  it('takes the token out of the address and resets', async () => {
    vi.mocked(resetPassword).mockResolvedValue(undefined)
    openLink('/reset-password', 'reset-1')
    render(<ResetPasswordScreen />)
    expect(window.location.hash).toBe('')
    submit('New-pass-1')
    expect(await screen.findByText('Password changed.')).toBeInTheDocument()
    expect(resetPassword).toHaveBeenCalledWith({ token: 'reset-1', newPassword: 'New-pass-1' })
  })

  it('asks for a code only when told to', async () => {
    vi.mocked(resetPassword).mockRejectedValueOnce(error(422, 'two_factor_required')).mockResolvedValueOnce(undefined)
    openLink('/reset-password', 'reset-2')
    render(<ResetPasswordScreen />)
    expect(screen.queryByLabelText('Authenticator or recovery code')).not.toBeInTheDocument()
    submit('New-pass-1')
    await screen.findByLabelText('Authenticator or recovery code')
    fill('Authenticator or recovery code', '123456')
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))
    await waitFor(() => expect(resetPassword).toHaveBeenLastCalledWith({ token: 'reset-2', newPassword: 'New-pass-1', code: '123456' }))
  })

  it('says when the link no longer works', async () => {
    vi.mocked(resetPassword).mockRejectedValue(error(410, 'link_invalid'))
    openLink('/reset-password', 'reset-3')
    render(<ResetPasswordScreen />)
    submit('New-pass-1')
    expect(await screen.findByText('This link has expired or was already used.')).toBeInTheDocument()
  })

  it('signs out whoever is signed in, and keeps the link', async () => {
    session('authenticated')
    openLink('/reset-password', 'reset-4')
    render(<ResetPasswordScreen />)
    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalled())
    expect(logout).toHaveBeenCalled()
    expect(screen.getByLabelText('New password')).toBeInTheDocument()
  })
})

describe('Confirm recovery address', () => {
  it('confirms once', async () => {
    vi.mocked(confirmRecoveryAddress).mockResolvedValue(undefined)
    openLink('/confirm-recovery', 'confirm-1')
    render(<ConfirmRecoveryScreen />)
    expect(await screen.findByText('Recovery address confirmed.')).toBeInTheDocument()
    expect(confirmRecoveryAddress).toHaveBeenCalledTimes(1)
    expect(confirmRecoveryAddress).toHaveBeenCalledWith('confirm-1')
  })
})

describe('Accept invitation', () => {
  function submit(password: string) {
    fill('Password', password)
    fill('Repeat password', password)
    fireEvent.click(screen.getByRole('button', { name: 'Create mailbox' }))
  }

  it('creates the mailbox and signs in', async () => {
    vi.mocked(acceptInvitation).mockResolvedValue({ status: 'ok', userId: 'u2', accessToken: 'a', accessTokenExpiresAt: '' })
    vi.mocked(getSession).mockResolvedValue({ userId: 'u2', isAdministrator: false, twoFactorEnabled: false, accessToken: 'a' } as Awaited<ReturnType<typeof getSession>>)
    openLink('/invite', 'invite-1')
    render(<AcceptInvitationScreen />)
    submit('Good-pass-1')
    await waitFor(() => expect(setAuthenticated).toHaveBeenCalledWith('u2', false, false))
    expect(acceptInvitation).toHaveBeenCalledWith('invite-1', 'Good-pass-1')
  })

  it("shows the server's reason for a weak password, keeping the form", async () => {
    vi.mocked(acceptInvitation).mockRejectedValue(error(422, 'password_rejected', 'Too weak.'))
    openLink('/invite', 'invite-2')
    render(<AcceptInvitationScreen />)
    submit('password')
    expect(await screen.findByText('Too weak.')).toBeInTheDocument()
  })

  it('says when the invitation has gone', async () => {
    vi.mocked(acceptInvitation).mockRejectedValue(error(410, 'link_invalid'))
    openLink('/invite', 'invite-3')
    render(<AcceptInvitationScreen />)
    submit('Good-pass-1')
    expect(await screen.findByText('This invitation has expired.')).toBeInTheDocument()
  })
})

describe('Signing in at the wrong address', () => {
  it('says where this mailbox signs in', async () => {
    vi.mocked(login).mockRejectedValue(error(403, 'wrong_address', 'x', 'https://mail.example.org'))
    render(<LoginForm />)
    fill('Email', 'alice@example.org')
    fill('Password', 'pw')
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    const link = await screen.findByRole('link', { name: 'mail.example.org' })
    expect(link).toHaveAttribute('href', 'https://mail.example.org')
  })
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
