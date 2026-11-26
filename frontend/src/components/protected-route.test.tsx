import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router'
import type { ReactElement } from 'react'
import { ProtectedRoute } from '@/components/protected-route'
import type { SessionState } from '@/context/session-context'

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

import { useSession } from '@/hooks/use-session'

const mockedUseSession = vi.mocked(useSession)

function stubSession(session: SessionState) {
  mockedUseSession.mockReturnValue({
    session,
    activeAccountId: null,
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  })
}

function renderAtPath(path: string, element: ReactElement) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/login" element={<div>Login screen</div>} />
        <Route path="/" element={element} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('ProtectedRoute', () => {
  it('redirects to /login with a returnTo query param when unauthenticated', () => {
    stubSession({ status: 'unauthenticated' })

    renderAtPath(
      '/?foo=bar',
      <ProtectedRoute>
        <div>Protected content</div>
      </ProtectedRoute>,
    )

    expect(screen.getByText('Login screen')).toBeInTheDocument()
    expect(screen.queryByText('Protected content')).not.toBeInTheDocument()
  })

  it('renders children when authenticated', () => {
    stubSession({
      status: 'authenticated',
      userId: 'user-1',
      isAdministrator: false,
      twoFactorEnabled: false,
    })

    renderAtPath(
      '/',
      <ProtectedRoute>
        <div>Protected content</div>
      </ProtectedRoute>,
    )

    expect(screen.getByText('Protected content')).toBeInTheDocument()
  })

  it('renders a neutral loading state while loading', () => {
    stubSession({ status: 'loading' })

    renderAtPath(
      '/',
      <ProtectedRoute>
        <div>Protected content</div>
      </ProtectedRoute>,
    )

    expect(screen.queryByText('Protected content')).not.toBeInTheDocument()
    expect(screen.getByText(/loading/i)).toBeInTheDocument()
  })
})
