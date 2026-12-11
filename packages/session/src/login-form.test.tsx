import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import { LoginForm } from './login-form'
import { ApiError } from '@eigenpost/api'
import { brand } from './brand'
import type { SessionContextValue } from './session-context'

vi.mock('./use-session', () => ({
  useSession: vi.fn(),
}))
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    login: vi.fn(),
    getSession: vi.fn(),
    // No providers set up here.
    getAuthOptions: () => Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [] }),
  }
})

import { useSession } from './use-session'
import { getSession, login } from '@eigenpost/api'

const mockedUseSession = vi.mocked(useSession)
const mockedLogin = vi.mocked(login)
const mockedGetSession = vi.mocked(getSession)

function stubSession(overrides: Partial<SessionContextValue> = {}) {
  const value: SessionContextValue = {
    session: { status: 'unauthenticated' },
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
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

function fillCredentials() {
  fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'alice@example.com' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
}

function submitWith(error: ApiError) {
  stubSession()
  mockedLogin.mockRejectedValueOnce(error)
  renderAt('/login')
  fillCredentials()
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
}

function tooManyAttempts(retryAfterSeconds: number | undefined) {
  return new ApiError({ status: 429, code: 'too_many_attempts', message: 'slow down', retryAfterSeconds })
}

describe('LoginForm', () => {
  beforeEach(() => {
    mockedLogin.mockReset()
    mockedGetSession.mockReset()
  })

  // The client's brand above the card, and nothing else to choose.
  it("shows the brand's name and no theme control", () => {
    stubSession()
    renderAt('/login')

    // Without a brand the name is Eigenpost's wordmark, an image named after it.
    expect(screen.getByRole('img', { name: brand.name })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Theme/ })).not.toBeInTheDocument()
  })

  it("shows the brand's logo when one is set", () => {
    window.eigenpostBrand = { name: brand.name, logoUrl: 'https://example.com/logo.svg', light: null, dark: null }
    try {
      stubSession()
      renderAt('/login')

      expect(screen.getByRole('img', { name: brand.name })).toHaveAttribute('src', 'https://example.com/logo.svg')
    } finally {
      window.eigenpostBrand = null
    }
  })

  it('has exactly two fields, Email and Password, and no server fields', () => {
    stubSession()
    const { container } = renderAt('/login')

    expect(container.querySelectorAll('input, select, textarea')).toHaveLength(2)
    expect(screen.getByLabelText('Email')).toHaveAttribute('type', 'email')
    expect(screen.getByLabelText('Password')).toHaveAttribute('type', 'password')
    expect(screen.queryByLabelText(/host|port|security|server|username/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /advanced/i })).not.toBeInTheDocument()
  })

  it('submits the form and calls login with only email and password', async () => {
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
    fillCredentials()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() =>
      expect(mockedLogin).toHaveBeenCalledWith({ email: 'alice@example.com', password: 'hunter2' }),
    )
  })

  it('shows one generic message on invalid_credentials', async () => {
    submitWith(new ApiError({ status: 401, code: 'invalid_credentials', message: 'nope' }))

    // The same text whether the password, the address or its servers were the problem.
    expect(await screen.findByRole('alert')).toHaveTextContent(/^Wrong email or password\.$/)
  })

  it('says when to retry on 429 too_many_attempts, from Retry-After', async () => {
    submitWith(tooManyAttempts(120))

    expect(await screen.findByRole('alert')).toHaveTextContent(/^Too many attempts\. Try again in 2 minutes\.$/)
  })

  it('says "1 minute" when Retry-After is 60 seconds', async () => {
    submitWith(tooManyAttempts(60))

    expect(await screen.findByRole('alert')).toHaveTextContent(/^Too many attempts\. Try again in 1 minute\.$/)
  })

  it('says "1 minute" when the 429 has no Retry-After', async () => {
    submitWith(tooManyAttempts(undefined))

    expect(await screen.findByRole('alert')).toHaveTextContent(/^Too many attempts\. Try again in 1 minute\.$/)
  })

  it('shows a distinct message on imap_unavailable', async () => {
    stubSession()
    mockedLogin.mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'unreachable' }),
    )

    renderAt('/login')
    fillCredentials()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/^Server unreachable$/)
  })

  it('transitions to the two-factor step on two_factor_required', async () => {
    const setTwoFactorPending = vi.fn()
    stubSession({ setTwoFactorPending })
    mockedLogin.mockResolvedValueOnce({ status: 'two_factor_required', pendingLoginToken: 'token-1' })

    renderAt('/login')
    fillCredentials()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => expect(setTwoFactorPending).toHaveBeenCalledWith('token-1', { factors: undefined, passkey: undefined }))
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
    fillCredentials()
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => expect(setAuthenticated).toHaveBeenCalledWith('user-1', false, false, false))
    expect(await screen.findByText('Original destination')).toBeInTheDocument()
  })
})
