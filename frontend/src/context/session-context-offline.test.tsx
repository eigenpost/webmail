/** Opening signed in with no answer from Eigenpost, from the last check's record. */
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SessionProvider } from '@/context/session-context'
import { useSession } from '@/hooks/use-session'

// The shared session asks the client directly.
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return { ...actual, getSession: vi.fn() }
})

import { ApiError, getSession, setAccessToken } from '@/lib/api'

const RECORD_KEY = 'imapio-offline-session'
const record = { userId: 'u1', isAdministrator: true, twoFactorEnabled: false, lastAnswerAt: '2026-11-20T10:00:00.000Z' }
const answer = {
  userId: 'u1',
  isAdministrator: true,
  twoFactorEnabled: false,
  accessToken: 'token-1',
  accessTokenExpiresAt: '2026-11-20T11:00:00Z',
}

function Probe() {
  const { session } = useSession()
  const text =
    session.status === 'authenticated'
      ? `authenticated ${session.userId} admin=${String(session.isAdministrator)}${session.offline ? ' offline' : ''}`
      : session.status
  return <p data-testid="session">{text}</p>
}

function renderSession() {
  render(
    <SessionProvider>
      <Probe />
    </SessionProvider>,
  )
}

const shown = () => screen.getByTestId('session')

beforeEach(() => {
  vi.mocked(getSession).mockReset()
  setAccessToken(null)
  localStorage.clear()
})

afterEach(() => {
  setAccessToken(null)
  localStorage.clear()
})

describe('SessionProvider offline', () => {
  it('opens signed in and offline from the record when Eigenpost gives no answer', async () => {
    localStorage.setItem(RECORD_KEY, JSON.stringify(record))
    vi.mocked(getSession).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    renderSession()
    expect(await screen.findByText('authenticated u1 admin=true offline')).toBeInTheDocument()
  })

  it('is unreachable with no record', async () => {
    vi.mocked(getSession).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    renderSession()
    expect(await screen.findByText('unreachable')).toBeInTheDocument()
  })

  it('is unreachable on a server error even with a record', async () => {
    localStorage.setItem(RECORD_KEY, JSON.stringify(record))
    vi.mocked(getSession).mockRejectedValueOnce(new ApiError({ status: 502, code: undefined, message: 'bad gateway' }))
    renderSession()
    expect(await screen.findByText('unreachable')).toBeInTheDocument()
  })

  it("checks again on the browser's online event and leaves offline", async () => {
    localStorage.setItem(RECORD_KEY, JSON.stringify(record))
    vi.mocked(getSession).mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(answer)
    renderSession()
    await screen.findByText('authenticated u1 admin=true offline')
    await act(async () => {})
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    expect(await screen.findByText('authenticated u1 admin=true')).toBeInTheDocument()
    expect(getSession).toHaveBeenCalledTimes(2)
  })

  it('stays offline when the recheck gets a server error', async () => {
    localStorage.setItem(RECORD_KEY, JSON.stringify(record))
    vi.mocked(getSession)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError({ status: 503, code: undefined, message: 'unavailable' }))
    renderSession()
    await screen.findByText('authenticated u1 admin=true offline')
    await act(async () => {})
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    await vi.waitFor(() => expect(getSession).toHaveBeenCalledTimes(2))
    // Let the rejected recheck settle.
    await act(async () => {})
    expect(shown()).toHaveTextContent('authenticated u1 admin=true offline')
  })

  it('a 401 on the recheck ends the session and removes the record', async () => {
    localStorage.setItem(RECORD_KEY, JSON.stringify(record))
    vi.mocked(getSession)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockRejectedValueOnce(new ApiError({ status: 401, code: 'unauthenticated', message: 'no session' }))
    renderSession()
    await screen.findByText('authenticated u1 admin=true offline')
    // The provider listens for `online` from an effect after that render; let it run first, or the
    // event can fire before anyone listens.
    await act(async () => {})
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    expect(await screen.findByText('unauthenticated')).toBeInTheDocument()
    expect(localStorage.getItem(RECORD_KEY)).toBeNull()
  })
})
