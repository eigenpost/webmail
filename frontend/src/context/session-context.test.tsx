import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ProtectedRoute } from '@eigenpost/session/protected-route'
import { SessionProvider } from '@/context/session-context'

// The shared session asks the client directly.
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    getSession: vi.fn(),
  }
})

import { ApiError, getAccessToken, getSession, setAccessToken } from '@/lib/api'

const session = {
  userId: 'alice@example.com',
  isAdministrator: false,
  twoFactorEnabled: false,
  accessToken: 'token-1',
  accessTokenExpiresAt: '2026-10-12T10:00:00Z',
}

function renderApp() {
  return render(
    <SessionProvider>
      <MemoryRouter initialEntries={['/']}>
        <Routes>
          <Route path="/login" element={<p>Sign-in page</p>} />
          <Route
            path="/"
            element={
              <ProtectedRoute>
                <p>Mailbox</p>
              </ProtectedRoute>
            }
          />
        </Routes>
      </MemoryRouter>
    </SessionProvider>,
  )
}

describe('SessionProvider start-up', () => {
  beforeEach(() => {
    vi.mocked(getSession).mockReset()
    setAccessToken(null)
  })

  afterEach(() => {
    setAccessToken(null)
  })

  it('shows a retry, not sign-in, when the server answers 502', async () => {
    vi.mocked(getSession).mockRejectedValueOnce(
      new ApiError({ status: 502, code: undefined, message: 'Request failed with status 502' }),
    )

    renderApp()

    expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.getByText("Can't reach server")).toBeInTheDocument()
    expect(screen.queryByText('Sign-in page')).not.toBeInTheDocument()
  })

  it('shows a retry when the network is down', async () => {
    vi.mocked(getSession).mockRejectedValueOnce(new TypeError('Failed to fetch'))

    renderApp()

    expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByText('Sign-in page')).not.toBeInTheDocument()
  })

  it('proceeds to the app when Retry succeeds', async () => {
    const user = userEvent.setup()
    vi.mocked(getSession)
      .mockRejectedValueOnce(new ApiError({ status: 502, code: undefined, message: 'bad gateway' }))
      .mockResolvedValueOnce(session)

    renderApp()
    await user.click(await screen.findByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('Mailbox')).toBeInTheDocument()
    expect(getSession).toHaveBeenCalledTimes(2)
    expect(getAccessToken()).toBe('token-1')
  })

  it('goes to sign-in on a 401', async () => {
    vi.mocked(getSession).mockRejectedValueOnce(
      new ApiError({ status: 401, code: 'unauthenticated', message: 'no session' }),
    )

    renderApp()

    expect(await screen.findByText('Sign-in page')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
  })
})
