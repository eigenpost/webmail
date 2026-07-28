import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'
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
})
