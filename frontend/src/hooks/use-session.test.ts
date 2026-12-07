import { renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createElement, type ReactNode } from 'react'
import { SessionProvider } from '@/context/session-context'
import { useSession } from '@/hooks/use-session'

// The shared session asks the client directly.
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    getSession: vi.fn(),
  }
})

import { ApiError, getAccessToken, getSession, setAccessToken } from '@/lib/api'

function wrapper({ children }: { children: ReactNode }) {
  return createElement(SessionProvider, null, children)
}

describe('useSession / SessionProvider', () => {
  beforeEach(() => {
    vi.mocked(getSession).mockReset()
    setAccessToken(null)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    setAccessToken(null)
  })

  it('throws when used outside a SessionProvider', () => {
    // Suppress the expected React error-boundary console output for this case.
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    expect(() => renderHook(() => useSession())).toThrow(
      'useSession must be used within a SessionProvider',
    )
    consoleError.mockRestore()
  })

  it('bootstraps to loading, then unauthenticated on a 401 getSession response', async () => {
    vi.mocked(getSession).mockRejectedValueOnce(
      new ApiError({ status: 401, code: undefined, message: 'no active session' }),
    )

    const { result } = renderHook(() => useSession(), { wrapper })

    expect(result.current.session).toEqual({ status: 'loading' })

    await waitFor(() => expect(result.current.session.status).toBe('unauthenticated'))

    expect(result.current.session).toEqual({ status: 'unauthenticated' })
    expect(result.current.activeAccountId).toBeNull()
    expect(getAccessToken()).toBeNull()
  })

  it('bootstraps to authenticated on a 200 getSession response, exposing parsed fields', async () => {
    vi.mocked(getSession).mockResolvedValueOnce({
      userId: 'user-1',
      isAdministrator: true,
      twoFactorEnabled: false,
      accessToken: 'token-abc',
      accessTokenExpiresAt: '2026-07-28T10:20:00Z',
    })

    const { result } = renderHook(() => useSession(), { wrapper })

    await waitFor(() => expect(result.current.session.status).toBe('authenticated'))

    expect(result.current.session).toEqual({
      status: 'authenticated',
      userId: 'user-1',
      isAdministrator: true,
      twoFactorEnabled: false,
    })
    expect(getAccessToken()).toBe('token-abc')
  })
})
