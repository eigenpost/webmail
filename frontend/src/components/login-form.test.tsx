import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { LoginForm } from '@/components/login-form'
import { ApiError } from '@/lib/api'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    login: vi.fn(),
    getSession: vi.fn(),
  }
})

import { useSession } from '@/hooks/use-session'
import { getSession, login } from '@/lib/api'

const mockedUseSession = vi.mocked(useSession)
const mockedLogin = vi.mocked(login)
const mockedGetSession = vi.mocked(getSession)

function stubSession(overrides: Partial<SessionContextValue> = {}) {
  const value: SessionContextValue = {
    session: { status: 'unauthenticated' },
    activeAccountId: null,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
  mockedUseSession.mockReturnValue(value)
  return value
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <LoginForm />
    </MemoryRouter>,
  )
}

function fillConnectionDetails() {
  fireEvent.change(screen.getByLabelText('Email address'), { target: { value: 'alice@example.com' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
  // Host/port/security are real, required fields, just tucked behind the closed-by-
  // default "Advanced" disclosure — see login-form.tsx's module doc comment.
  fireEvent.click(screen.getByRole('button', { name: /advanced/i }))
  fireEvent.change(screen.getByLabelText('Mail server host'), { target: { value: 'imap.example.com' } })
  fireEvent.change(screen.getByLabelText('Port'), { target: { value: '993' } })
}

describe('LoginForm', () => {
  beforeEach(() => {
    mockedLogin.mockReset()
    mockedGetSession.mockReset()
  })

  it('submits the connection-details form and calls login with the expected shape', async () => {
    stubSession()
    mockedLogin.mockResolvedValueOnce({ status: 'ok', userId: 'user-1', accessToken: 'token-abc', accessTokenExpiresAt: '2026-07-28T10:20:00Z' })
    mockedGetSession.mockResolvedValueOnce({
      userId: 'user-1',
      isAdministrator: false,
      twoFactorEnabled: false,
      accessToken: 'token-abc',
      accessTokenExpiresAt: '2026-07-28T10:20:00Z',
    })

    renderAt('/login')
    fillConnectionDetails()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() =>
      expect(mockedLogin).toHaveBeenCalledWith({
        imapHost: 'imap.example.com',
        imapPort: 993,
        imapTlsMode: 'tls',
        imapUsername: 'alice@example.com',
        imapPassword: 'hunter2',
      }),
    )
  })

  it('shows the generic rejection message on invalid_credentials', async () => {
    stubSession()
    mockedLogin.mockRejectedValueOnce(
      new ApiError({ status: 401, code: 'invalid_credentials', message: 'nope' }),
    )

    renderAt('/login')
    fillConnectionDetails()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/couldn't sign you in/i)
    // Never reveals which field was wrong.
    expect(screen.queryByText(/password/i, { selector: '[role="alert"] *' })).not.toBeInTheDocument()
  })

  it('shows a distinct message on imap_unavailable', async () => {
    stubSession()
    mockedLogin.mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' }),
    )

    renderAt('/login')
    fillConnectionDetails()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/could not be reached/i)
  })

  it('transitions to the two-factor step on two_factor_required', async () => {
    const setTwoFactorPending = vi.fn()
    stubSession({ setTwoFactorPending })
    mockedLogin.mockResolvedValueOnce({ status: 'two_factor_required', pendingLoginToken: 'token-1' })

    renderAt('/login')
    fillConnectionDetails()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => expect(setTwoFactorPending).toHaveBeenCalledWith('token-1'))
    expect(mockedGetSession).not.toHaveBeenCalled()
  })

  it('reads the returnTo query param and navigates there after a successful login', async () => {
    const setAuthenticated = vi.fn()
    stubSession({ setAuthenticated })
    mockedLogin.mockResolvedValueOnce({ status: 'ok', userId: 'user-1', accessToken: 'token-abc', accessTokenExpiresAt: '2026-07-28T10:20:00Z' })
    mockedGetSession.mockResolvedValueOnce({
      userId: 'user-1',
      isAdministrator: false,
      twoFactorEnabled: false,
      accessToken: 'token-abc',
      accessTokenExpiresAt: '2026-07-28T10:20:00Z',
    })

    render(
      <MemoryRouter initialEntries={['/login?returnTo=%2Fsome%2Fpath']}>
        <Routes>
          <Route path="/login" element={<LoginForm />} />
          <Route path="/some/path" element={<div>Original destination</div>} />
        </Routes>
      </MemoryRouter>,
    )
    fillConnectionDetails()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => expect(setAuthenticated).toHaveBeenCalledWith('user-1', false, false))
    expect(await screen.findByText('Original destination')).toBeInTheDocument()
  })
})
