import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'
import { LoginScreen } from '@/components/login-screen'
import { TwoFactorChallenge } from '@/components/two-factor-challenge'
import { ApiError } from '@/lib/api'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    completeTwoFactorLogin: vi.fn(),
    getSession: vi.fn(),
  }
})

import { useSession } from '@/hooks/use-session'
import { completeTwoFactorLogin, getSession } from '@/lib/api'

const mockedUseSession = vi.mocked(useSession)
const mockedCompleteTwoFactorLogin = vi.mocked(completeTwoFactorLogin)
const mockedGetSession = vi.mocked(getSession)

function stubSession(overrides: Partial<SessionContextValue> = {}) {
  const value: SessionContextValue = {
    session: { status: 'two-factor-pending', pendingLoginToken: 'token-1' },
    activeAccountId: null,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
  mockedUseSession.mockReturnValue(value)
  return value
}

function renderChallenge() {
  return render(
    <MemoryRouter initialEntries={['/login']}>
      <TwoFactorChallenge pendingLoginToken="token-1" />
    </MemoryRouter>,
  )
}

describe('TwoFactorChallenge', () => {
  beforeEach(() => {
    mockedCompleteTwoFactorLogin.mockReset()
    mockedGetSession.mockReset()
  })

  it('submits a code and calls completeTwoFactorLogin with the pending token', async () => {
    stubSession()
    mockedCompleteTwoFactorLogin.mockResolvedValueOnce({ status: 'ok', userId: 'user-1', accessToken: 'token-abc', accessTokenExpiresAt: '2026-07-28T10:20:00Z' })
    mockedGetSession.mockResolvedValueOnce({
      userId: 'user-1',
      isAdministrator: false,
      twoFactorEnabled: true,
      accessToken: 'token-abc',
      accessTokenExpiresAt: '2026-07-28T10:20:00Z',
    })

    renderChallenge()
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '123456' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    await waitFor(() =>
      expect(mockedCompleteTwoFactorLogin).toHaveBeenCalledWith({
        pendingLoginToken: 'token-1',
        code: '123456',
      }),
    )
  })

  it('shows a generic rejection message on failure', async () => {
    stubSession()
    mockedCompleteTwoFactorLogin.mockRejectedValueOnce(
      new ApiError({ status: 401, code: 'invalid_credentials', message: 'nope' }),
    )

    renderChallenge()
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '000000' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/wasn't accepted/i)
  })

  it('completes login on success', async () => {
    const setAuthenticated = vi.fn()
    stubSession({ setAuthenticated })
    mockedCompleteTwoFactorLogin.mockResolvedValueOnce({ status: 'ok', userId: 'user-1', accessToken: 'token-abc', accessTokenExpiresAt: '2026-07-28T10:20:00Z' })
    mockedGetSession.mockResolvedValueOnce({
      userId: 'user-1',
      isAdministrator: true,
      twoFactorEnabled: true,
      accessToken: 'token-abc',
      accessTokenExpiresAt: '2026-07-28T10:20:00Z',
    })

    renderChallenge()
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '123456' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    await waitFor(() => expect(setAuthenticated).toHaveBeenCalledWith('user-1', true, true))
  })

  it('returns to the password step with the retry message on 429 too_many_attempts', async () => {
    const setUnauthenticated = vi.fn()
    stubSession({ setUnauthenticated })
    mockedCompleteTwoFactorLogin.mockRejectedValueOnce(
      new ApiError({ status: 429, code: 'too_many_attempts', message: 'slow down', retryAfterSeconds: 120 }),
    )

    // A new element each time, so the rerender reads the session again.
    const screenAtLogin = () => (
      <MemoryRouter initialEntries={['/login']}>
        <LoginScreen />
      </MemoryRouter>
    )
    const { rerender } = render(screenAtLogin())
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '123456' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    // The server cancelled the pending sign-in: the session goes back to the first step.
    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalledTimes(1))
    stubSession({ session: { status: 'unauthenticated' } })
    rerender(screenAtLogin())

    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent(/^Too many attempts\. Try again in 2 minutes\.$/)
  })

  it('says "1 minute" at the password step when the 2FA 429 has no Retry-After', async () => {
    const setUnauthenticated = vi.fn()
    stubSession({ setUnauthenticated })
    mockedCompleteTwoFactorLogin.mockRejectedValueOnce(
      new ApiError({ status: 429, code: 'too_many_attempts', message: 'slow down' }),
    )

    // A new element each time, so the rerender reads the session again.
    const screenAtLogin = () => (
      <MemoryRouter initialEntries={['/login']}>
        <LoginScreen />
      </MemoryRouter>
    )
    const { rerender } = render(screenAtLogin())
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '123456' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    await waitFor(() => expect(setUnauthenticated).toHaveBeenCalledTimes(1))
    stubSession({ session: { status: 'unauthenticated' } })
    rerender(screenAtLogin())

    expect(screen.getByRole('alert')).toHaveTextContent(/^Too many attempts\. Try again in 1 minute\.$/)
  })

  it('drops the retry message once a new second step starts', async () => {
    stubSession()
    mockedCompleteTwoFactorLogin.mockRejectedValueOnce(
      new ApiError({ status: 429, code: 'too_many_attempts', message: 'slow down', retryAfterSeconds: 120 }),
    )

    const screenAtLogin = () => (
      <MemoryRouter initialEntries={['/login']}>
        <LoginScreen />
      </MemoryRouter>
    )
    const { rerender } = render(screenAtLogin())
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '123456' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))
    await waitFor(() => expect(mockedCompleteTwoFactorLogin).toHaveBeenCalledTimes(1))

    stubSession({ session: { status: 'unauthenticated' } })
    rerender(screenAtLogin())
    expect(await screen.findByRole('alert')).toHaveTextContent(/too many attempts/i)

    // Signed in again (a new pending token), then Start over.
    stubSession({ session: { status: 'two-factor-pending', pendingLoginToken: 'token-2' } })
    rerender(screenAtLogin())
    stubSession({ session: { status: 'unauthenticated' } })
    rerender(screenAtLogin())

    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('keeps a wrong code on the code step without cancelling the sign-in', async () => {
    const setUnauthenticated = vi.fn()
    stubSession({ setUnauthenticated })
    mockedCompleteTwoFactorLogin.mockRejectedValueOnce(
      new ApiError({ status: 401, code: 'invalid_credentials', message: 'nope' }),
    )

    renderChallenge()
    fireEvent.change(screen.getByLabelText(/verification or recovery code/i), {
      target: { value: '000000' },
    })
    fireEvent.click(screen.getByRole('button', { name: /verify/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/wasn't accepted/i)
    expect(setUnauthenticated).not.toHaveBeenCalled()
  })
})
