import { render as rtlRender, screen, fireEvent, waitFor, type RenderOptions } from '@testing-library/react'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@/components/notice-host'
import { TwoFactorSettings } from '@/components/two-factor-settings'
import { ApiError } from '@/lib/api'
import type { SessionContextValue } from '@/context/session-context'

vi.mock('qrcode', () => ({
  default: {
    toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,fake-qr'),
  },
}))

vi.mock('@/hooks/use-session', () => ({
  useSession: vi.fn(),
}))

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    enrollTwoFactor: vi.fn(),
    verifyTwoFactor: vi.fn(),
    disableTwoFactor: vi.fn(),
    regenerateRecoveryCodes: vi.fn(),
  }
})

import { useSession } from '@/hooks/use-session'
import { disableTwoFactor, enrollTwoFactor, regenerateRecoveryCodes, verifyTwoFactor } from '@/lib/api'

const mockedUseSession = vi.mocked(useSession)

/** Every render sits inside the app-level provider, as in the app. */
function render(ui: ReactElement, options?: RenderOptions) {
  return rtlRender(ui, { wrapper: NotifyProvider, ...options })
}

/** The bottom message: the notice with a Dismiss button. */
function findBottomMessage(role: 'status' | 'alert') {
  return screen
    .queryAllByRole(role)
    .find((element) => element.getAttribute('data-slot') === 'notice' && element.querySelector('[aria-label="Dismiss"]'))
}

async function expectBottomMessage(role: 'status' | 'alert', tone: string, text: string) {
  const notice = await waitFor(() => {
    const found = findBottomMessage(role)
    if (found === undefined) throw new Error(`no bottom message with role ${role}`)
    return found
  })
  expect(notice).toHaveAttribute('data-tone', tone)
  expect(notice.textContent).toBe(text)
}

const activeSession = {
  session: { status: 'authenticated' as const, userId: 'user-1', isAdministrator: false, twoFactorEnabled: true },
}

function makeSessionResult(overrides: Partial<SessionContextValue>): SessionContextValue {
  return {
    session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: false },
    activeAccountId: 'acct-1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
    ...overrides,
  }
}

/** Turning two-factor on takes the password. */
function startEnrolment() {
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'testpass' } })
  fireEvent.click(screen.getByRole('button', { name: /enable two-factor authentication/i }))
}

/** Changes while two-factor is on take a code. */
function enterProofCode() {
  fireEvent.change(screen.getByLabelText('Authenticator or recovery code'), { target: { value: '123456' } })
}

describe('TwoFactorSettings', () => {
  beforeEach(() => {
    vi.mocked(enrollTwoFactor).mockReset()
    vi.mocked(verifyTwoFactor).mockReset()
    vi.mocked(disableTwoFactor).mockReset()
    vi.mocked(regenerateRecoveryCodes).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders inline (no trigger/panel to open) starting from the inactive state', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)

    expect(screen.getByRole('heading', { name: 'Two-factor authentication' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /enable two-factor authentication/i })).toBeInTheDocument()
  })

  // R14: the heading is the tab's name, and the copy says "sign in".
  it('is headed Security, with two-factor authentication under it', () => {
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)

    expect(screen.getByRole('heading', { level: 2, name: 'Security' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 3, name: 'Two-factor authentication' })).toBeInTheDocument()
    expect(screen.getByText('A second step when you sign in, from an authenticator app.')).toBeInTheDocument()
    expect(screen.queryByText(/login|log in/i)).not.toBeInTheDocument()
    expect(screen.queryByText('Two-factor authentication is currently off.')).not.toBeInTheDocument()
  })

  it('renders the QR code and text fallback after starting enrollment', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)
    startEnrolment()

    await waitFor(() => expect(screen.getByRole('img', { name: /qr code/i })).toBeInTheDocument())
    expect(screen.getByDisplayValue(provisioningUri)).toBeInTheDocument()
  })

  it('rejects a wrong verify code without activating', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    vi.mocked(verifyTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_code', message: 'wrong code' }),
    )
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ setTwoFactorEnabled }))

    render(<TwoFactorSettings />)
    startEnrolment()
    await waitFor(() => expect(screen.getByLabelText('Verification code')).toBeInTheDocument())

    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '000000' } })
    fireEvent.click(screen.getByRole('button', { name: /verify and enable/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/wasn't accepted/i))
    expect(findBottomMessage('alert')).toBeUndefined()
    expect(setTwoFactorEnabled).not.toHaveBeenCalled()
    // Still shows the verify form, not the "active" state.
    expect(screen.getByLabelText('Verification code')).toBeInTheDocument()
  })

  it('displays recovery codes exactly once after a successful verify, never on a fresh mount', async () => {
    const provisioningUri = 'otpauth://totp/Imapio:alice@example.com?secret=ABC&issuer=Imapio'
    vi.mocked(enrollTwoFactor).mockResolvedValueOnce({ provisioningUri })
    vi.mocked(verifyTwoFactor).mockResolvedValueOnce({ recoveryCodes: ['ABCD-1234', 'EFGH-5678'] })
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ setTwoFactorEnabled }))

    const { unmount } = render(<TwoFactorSettings />)
    startEnrolment()
    await waitFor(() => expect(screen.getByLabelText('Verification code')).toBeInTheDocument())

    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: /verify and enable/i }))

    await waitFor(() => expect(screen.getByText('ABCD-1234')).toBeInTheDocument())
    expect(screen.getByText('EFGH-5678')).toBeInTheDocument()
    expect(setTwoFactorEnabled).toHaveBeenCalledWith(true)

    // SC-009: leaving and returning (a fresh mount, e.g. navigating away from
    // /settings and back) must not re-show the same codes — there is no code path
    // that requests them again, and local component state is gone with the mount.
    unmount()
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true },
      }),
    )
    render(<TwoFactorSettings />)
    expect(screen.queryByText('ABCD-1234')).not.toBeInTheDocument()
  })

  it('shows regenerated recovery codes once when already active', async () => {
    vi.mocked(regenerateRecoveryCodes).mockResolvedValueOnce({ recoveryCodes: ['WXYZ-9999'] })
    mockedUseSession.mockReturnValue(makeSessionResult({ session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true } }))

    render(<TwoFactorSettings />)
    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /regenerate recovery codes/i }))

    await waitFor(() => expect(screen.getByText('WXYZ-9999')).toBeInTheDocument())
  })

  it('disable clears the enrolled state', async () => {
    vi.mocked(disableTwoFactor).mockResolvedValueOnce(undefined)
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(
      makeSessionResult({
        session: { status: 'authenticated', userId: 'user-1', isAdministrator: false, twoFactorEnabled: true },
        setTwoFactorEnabled,
      }),
    )

    render(<TwoFactorSettings />)
    expect(screen.getByRole('button', { name: /disable two-factor authentication/i })).toBeInTheDocument()

    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(setTwoFactorEnabled).toHaveBeenCalledWith(false))
    expect(screen.getByRole('button', { name: /enable two-factor authentication/i })).toBeInTheDocument()
  })

  it('reports a failure to start enrolment in the bottom message', async () => {
    vi.mocked(enrollTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'enrolment unavailable' }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)
    startEnrolment()

    await expectBottomMessage('alert', 'danger', 'enrolment unavailable')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getByRole('button', { name: /enable two-factor authentication/i })).toBeInTheDocument()
  })

  it('falls back to "Could not start two-factor enrollment" without a server message', async () => {
    vi.mocked(enrollTwoFactor).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)
    startEnrolment()

    await expectBottomMessage('alert', 'danger', 'Could not start two-factor enrollment')
  })

  it('reports a failed disable in the bottom message and stays on', async () => {
    vi.mocked(disableTwoFactor).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    mockedUseSession.mockReturnValue(makeSessionResult(activeSession))

    render(<TwoFactorSettings />)
    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await expectBottomMessage('alert', 'danger', 'Could not disable two-factor authentication')
    expect(screen.getByText('Two-factor authentication is on.')).toBeInTheDocument()
  })

  it('reports a failed regenerate in the bottom message with the server message', async () => {
    vi.mocked(regenerateRecoveryCodes).mockRejectedValueOnce(
      new ApiError({ status: 401, code: 'reauth_required', message: 'session expired' }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult(activeSession))

    render(<TwoFactorSettings />)
    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /regenerate recovery codes/i }))

    await expectBottomMessage('alert', 'danger', 'session expired')
  })

  it('falls back to "Could not regenerate recovery codes" without a server message', async () => {
    vi.mocked(regenerateRecoveryCodes).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    mockedUseSession.mockReturnValue(makeSessionResult(activeSession))

    render(<TwoFactorSettings />)
    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /regenerate recovery codes/i }))

    await expectBottomMessage('alert', 'danger', 'Could not regenerate recovery codes')
  })

  it('needs a code before disable or regenerate, and shows a rejected one inline', async () => {
    vi.mocked(disableTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_code', message: 'wrong code' }),
    )
    const setTwoFactorEnabled = vi.fn()
    mockedUseSession.mockReturnValue(makeSessionResult({ ...activeSession, setTwoFactorEnabled }))

    render(<TwoFactorSettings />)
    expect(screen.getByRole('button', { name: /disable two-factor authentication/i })).toBeDisabled()
    expect(screen.getByRole('button', { name: /regenerate recovery codes/i })).toBeDisabled()

    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /disable two-factor authentication/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(/wasn't accepted/i))
    expect(disableTwoFactor).toHaveBeenCalledWith('123456')
    expect(setTwoFactorEnabled).not.toHaveBeenCalled()
    expect(screen.getByText('Two-factor authentication is on.')).toBeInTheDocument()
  })

  it('shows a rejected password inline and stays off', async () => {
    vi.mocked(enrollTwoFactor).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_password', message: 'wrong password' }),
    )
    mockedUseSession.mockReturnValue(makeSessionResult({}))

    render(<TwoFactorSettings />)
    startEnrolment()

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Wrong password.'))
    expect(enrollTwoFactor).toHaveBeenCalledWith('testpass')
    expect(screen.queryByRole('img', { name: /qr code/i })).not.toBeInTheDocument()
  })

  it('keeps recovery codes inline, not in the bottom message', async () => {
    vi.mocked(regenerateRecoveryCodes).mockResolvedValueOnce({ recoveryCodes: ['WXYZ-9999'] })
    mockedUseSession.mockReturnValue(makeSessionResult(activeSession))

    render(<TwoFactorSettings />)
    enterProofCode()
    fireEvent.click(screen.getByRole('button', { name: /regenerate recovery codes/i }))

    await waitFor(() => expect(screen.getByText('WXYZ-9999')).toBeInTheDocument())
    expect(document.querySelector('[data-slot="notice"]')).toBeNull()
  })
})
