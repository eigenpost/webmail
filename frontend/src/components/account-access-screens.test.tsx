import { act, render as rtlRender, screen, fireEvent, waitFor } from '@testing-library/react'
import type { ReactElement } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AcceptInvitationScreen } from '@/components/accept-invitation-screen'
import { ConfirmRecoveryScreen } from '@/components/confirm-recovery-screen'
import { ForgotPasswordScreen } from '@/components/forgot-password-screen'
import { LoginForm } from '@eigenpost/session/login-form'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { ResetPasswordScreen } from '@/components/reset-password-screen'
import { SetPasswordScreen } from '@/components/set-password-screen'
import type { SessionContextValue } from '@/context/session-context'
import { useSession } from '@/hooks/use-session'
import { useSession as useSharedSession } from '@eigenpost/session/use-session'
import {
  acceptInvitation,
  ApiError,
  checkSetPasswordLink,
  confirmRecoveryAddress,
  getAuthOptions,
  getSession,
  login,
  logout,
  requestPasswordReset,
  resetPassword,
  setPasswordFromLink,
} from '@/lib/api'

vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
// The sign-in form reads the shared session and client.
vi.mock('@eigenpost/session/use-session', () => ({ useSession: vi.fn() }))
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    acceptInvitation: vi.fn(),
    checkSetPasswordLink: vi.fn(),
    confirmRecoveryAddress: vi.fn(),
    getAuthOptions: vi.fn(),
    getSession: vi.fn(),
    login: vi.fn(),
    logout: vi.fn(),
    requestPasswordReset: vi.fn(),
    resetPassword: vi.fn(),
    setAccessToken: vi.fn(),
    setPasswordFromLink: vi.fn(),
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
  const value: SessionContextValue = {
    session: status === 'authenticated' ? { status, userId: 'u1', isAdministrator: true, twoFactorEnabled: false } : { status },
    activeAccountId: null,
    setAuthenticated,
    setTwoFactorPending: vi.fn(),
    setUnauthenticated,
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }
  vi.mocked(useSession).mockReturnValue(value)
  vi.mocked(useSharedSession).mockReturnValue(value)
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
  vi.mocked(getAuthOptions).mockResolvedValue({ forgotPassword: true, providers: [], signIn: [], addAccount: [], turnstile: null, passkeys: false })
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

  it('sends the human check token when the check is on', async () => {
    vi.mocked(getAuthOptions).mockResolvedValue({
      forgotPassword: true,
      providers: [],
      signIn: [],
      addAccount: [],
      turnstile: { siteKey: 'site-key' },
      passkeys: false,
    })
    vi.mocked(requestPasswordReset).mockResolvedValue(undefined)
    let solve: (token: string) => void = () => {}
    const turnstile = {
      render: vi.fn((_el: HTMLElement, options: { action: string; callback: (token: string) => void }) => {
        solve = options.callback
        return 'widget-1'
      }),
      reset: vi.fn(),
      remove: vi.fn(),
    }
    window.turnstile = turnstile
    try {
      render(<ForgotPasswordScreen />)
      fill('Email', 'alice@example.com')
      await waitFor(() => expect(turnstile.render).toHaveBeenCalled())
      expect(turnstile.render.mock.calls[0][1].action).toBe('forgot-password')
      act(() => solve('token-1'))
      fireEvent.click(screen.getByRole('button', { name: 'Send link' }))
      expect(await screen.findByText('Check your recovery email. No mail? Ask your provider.')).toBeInTheDocument()
      expect(requestPasswordReset).toHaveBeenCalledWith('alice@example.com', 'token-1')
    } finally {
      delete window.turnstile
    }
  })

  it('stays, unusable, when reset is not set up', async () => {
    vi.mocked(getAuthOptions).mockResolvedValue({ forgotPassword: false, providers: [], signIn: [], addAccount: [], turnstile: null, passkeys: false })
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

describe('Set password from a link', () => {
  function submit(password: string) {
    fill('New password', password)
    fill('Repeat new password', password)
    fireEvent.click(screen.getByRole('button', { name: 'Set password' }))
  }

  it('names the mailbox, sets the password and never signs in', async () => {
    vi.mocked(checkSetPasswordLink).mockResolvedValue('bob@example.org')
    vi.mocked(setPasswordFromLink).mockResolvedValue(undefined)
    openLink('/set-password', 'set-1')
    render(<SetPasswordScreen />)
    expect(window.location.hash).toBe('')
    expect(await screen.findByText('bob@example.org')).toBeInTheDocument()
    submit('New-pass-1')
    expect(await screen.findByText('Password set.')).toBeInTheDocument()
    expect(setPasswordFromLink).toHaveBeenCalledWith('set-1', 'New-pass-1')
    expect(checkSetPasswordLink).toHaveBeenCalledWith('set-1')
    expect(login).not.toHaveBeenCalled()
    expect(setAuthenticated).not.toHaveBeenCalled()
  })

  it('says when the link no longer works, before asking for a password', async () => {
    vi.mocked(checkSetPasswordLink).mockRejectedValue(error(410, 'link_invalid'))
    openLink('/set-password', 'set-2')
    render(<SetPasswordScreen />)
    expect(await screen.findByText('This link has expired or was already used.')).toBeInTheDocument()
    expect(screen.queryByLabelText('New password')).not.toBeInTheDocument()
  })

  it("shows the server's reason for a refused password, keeping the form", async () => {
    vi.mocked(checkSetPasswordLink).mockResolvedValue('bob@example.org')
    vi.mocked(setPasswordFromLink).mockRejectedValue(error(422, 'password_rejected', 'Too short.'))
    openLink('/set-password', 'set-3')
    render(<SetPasswordScreen />)
    await screen.findByText('bob@example.org')
    submit('short')
    expect(await screen.findByText('Too short.')).toBeInTheDocument()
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
