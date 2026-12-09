import { render as rtlRender, screen, fireEvent, waitFor } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@eigenpost/ui/components/notice-host'
import { SecuritySettings } from '@/components/security-settings'
import { useSession } from '@/hooks/use-session'
import {
  ApiError,
  changePassword,
  disableTwoFactor,
  enrollTwoFactor,
  getPasswordStatus,
  getRecoveryAddress,
  getVerifyOptions,
  sendVerificationCode,
  setRecoveryAddress,
  verifyAction,
  verifyTwoFactor,
} from '@/lib/api'

vi.mock('@/hooks/use-session', () => ({ useSession: vi.fn() }))
vi.mock('qrcode', () => ({ default: { toDataURL: vi.fn().mockResolvedValue('data:image/png;base64,AA') } }))
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    changePassword: vi.fn(),
    disableTwoFactor: vi.fn(),
    enrollTwoFactor: vi.fn(),
    getPasswordStatus: vi.fn(),
    getRecoveryAddress: vi.fn(),
    listMySignIns: vi.fn().mockResolvedValue([]),
    // A mailbox elsewhere: Eigenpost's own two-factor row.
    listFactors: vi.fn().mockRejectedValue(new actual.ApiError({ status: 404, code: 'not_supported', message: 'not supported' })),
    listMySessions: vi.fn().mockResolvedValue([]),
    getVerifyOptions: vi.fn(),
    regenerateRecoveryCodes: vi.fn(),
    sendVerificationCode: vi.fn(),
    setRecoveryAddress: vi.fn(),
    verifyAction: vi.fn(),
    verifyTwoFactor: vi.fn(),
  }
})

function render(ui: ReactElement) {
  return rtlRender(ui, { wrapper: NotifyProvider })
}

const setTwoFactorEnabled = vi.fn()

function session(twoFactorEnabled: boolean) {
  vi.mocked(useSession).mockReturnValue({
    session: { status: 'authenticated', userId: 'u1', isAdministrator: false, twoFactorEnabled },
    activeAccountId: 'a1',
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setActiveAccountId: vi.fn(),
    adoptAccounts: vi.fn(),
    setTwoFactorEnabled,
  })
}

function apiError(status: number, code: ConstructorParameters<typeof ApiError>[0]['code'], message = 'failed') {
  return new ApiError({ status, code, message })
}

async function open(button: string, row: string) {
  const title = await screen.findByText(row)
  const item = title.closest('li')
  if (item === null) throw new Error(`no row ${row}`)
  await waitFor(() => expect(item.querySelector('button:not([disabled])')).not.toBeNull())
  const target = Array.from(item.querySelectorAll('button')).find((b) => b.textContent === button)
  if (target === undefined) throw new Error(`no button ${button}`)
  fireEvent.click(target)
}

function fill(label: string | RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

async function verifyWithPassword() {
  fill(/^Password$/, 'pw-secret')
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
}

beforeEach(() => {
  vi.clearAllMocks()
  session(false)
  vi.mocked(getPasswordStatus).mockResolvedValue({ supported: true, changedAt: null })
  vi.mocked(getRecoveryAddress).mockResolvedValue({ address: 'b***@example.net', pending: null })
  vi.mocked(getVerifyOptions).mockResolvedValue({ methods: ['password', 'email'], recoveryAddress: 'b***@example.net' })
  vi.mocked(verifyAction).mockResolvedValue('grant-1')
})

describe('SecuritySettings', () => {
  it('shows one row per setting', async () => {
    render(<SecuritySettings />)
    expect(await screen.findByText('b***@example.net')).toBeInTheDocument()
    expect(screen.getByText('Password')).toBeInTheDocument()
    expect(screen.getByText('Two-factor authentication')).toBeInTheDocument()
    expect(screen.getByText('Off')).toBeInTheDocument()
    expect(await screen.findByText('Last changed: Never')).toBeInTheDocument()
  })

  it('says when the password last changed', async () => {
    vi.mocked(getPasswordStatus).mockResolvedValue({ supported: true, changedAt: '2025-03-12T10:00:00Z' })
    render(<SecuritySettings />)
    expect(await screen.findByText(/^Last changed: .*2025$/)).toBeInTheDocument()
  })

  it('keeps unavailable rows visible, with the reason', async () => {
    vi.mocked(getPasswordStatus).mockResolvedValue({ supported: false, changedAt: null })
    vi.mocked(getRecoveryAddress).mockRejectedValue(apiError(404, 'unsupported'))
    render(<SecuritySettings />)
    expect(await screen.findByText("This mailbox's mail server can't change passwords here.")).toBeInTheDocument()
    expect(await screen.findByText("Needs outgoing mail, which isn't set up on this server.")).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /Change|Add/ }).every((b) => b.hasAttribute('disabled'))).toBe(true)
  })

  it('verifies first, then changes the password with the grant', async () => {
    vi.mocked(changePassword).mockResolvedValue(undefined)
    render(<SecuritySettings />)
    await open('Change', 'Password')
    expect(await screen.findByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(screen.queryByLabelText('New password')).not.toBeInTheDocument()

    await verifyWithPassword()
    await screen.findByLabelText('New password')
    expect(verifyAction).toHaveBeenCalledWith('change_password', 'password', 'pw-secret')
    fill('New password', 'New-pass-1')
    fill('Repeat new password', 'New-pass-1')
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))

    await waitFor(() => expect(changePassword).toHaveBeenCalledWith('grant-1', 'New-pass-1'))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(await screen.findByText('Password changed')).toBeInTheDocument()
  })

  it('shows a wrong password in the modal and stays there', async () => {
    vi.mocked(verifyAction).mockRejectedValue(apiError(422, 'invalid_password'))
    render(<SecuritySettings />)
    await open('Change', 'Password')
    await screen.findByRole('button', { name: 'Continue' })
    await verifyWithPassword()
    expect(await screen.findByText('Wrong password.')).toBeInTheDocument()
    expect(screen.queryByLabelText('New password')).not.toBeInTheDocument()
  })

  it("doesn't send different new passwords, and shows the server's reason", async () => {
    vi.mocked(changePassword).mockRejectedValue(apiError(422, 'password_rejected', 'Too short.'))
    render(<SecuritySettings />)
    await open('Change', 'Password')
    await screen.findByRole('button', { name: 'Continue' })
    await verifyWithPassword()
    await screen.findByLabelText('New password')
    fill('New password', 'one')
    fill('Repeat new password', 'two')
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))
    expect(await screen.findByText("Passwords don't match.")).toBeInTheDocument()
    expect(changePassword).not.toHaveBeenCalled()

    fill('Repeat new password', 'one')
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))
    expect(await screen.findByText('Too short.')).toBeInTheDocument()
  })

  it('goes back to verifying when the grant has run out', async () => {
    vi.mocked(changePassword).mockRejectedValue(apiError(403, 'verification_required'))
    render(<SecuritySettings />)
    await open('Change', 'Password')
    await screen.findByRole('button', { name: 'Continue' })
    await verifyWithPassword()
    await screen.findByLabelText('New password')
    fill('New password', 'New-pass-1')
    fill('Repeat new password', 'New-pass-1')
    fireEvent.click(screen.getByRole('button', { name: 'Change password' }))
    expect(await screen.findByText('That took too long. Please verify again.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
  })

  it('verifies with an emailed code', async () => {
    vi.mocked(sendVerificationCode).mockResolvedValue(undefined)
    vi.mocked(setRecoveryAddress).mockResolvedValue(undefined)
    render(<SecuritySettings />)
    await open('Change', 'Recovery address')
    fireEvent.click(await screen.findByRole('button', { name: 'Email me a code instead' }))
    expect(await screen.findByText('Code sent to b***@example.net.')).toBeInTheDocument()
    expect(sendVerificationCode).toHaveBeenCalledTimes(1)
    fill('Code from your email', ' 123456 ')
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))

    await screen.findByLabelText('Recovery address')
    expect(verifyAction).toHaveBeenCalledWith('change_recovery', 'email', '123456')
    fill('Recovery address', 'carol@example.org')
    fireEvent.click(screen.getByRole('button', { name: 'Send confirmation link' }))
    await waitFor(() => expect(setRecoveryAddress).toHaveBeenCalledWith('grant-1', 'carol@example.org'))
  })

  it('turns two-factor on inside the modal, showing only the key', async () => {
    vi.mocked(enrollTwoFactor).mockResolvedValue({ provisioningUri: 'otpauth://totp/Eigenpost:a@example.com?secret=ABC234&issuer=Eigenpost' })
    vi.mocked(verifyTwoFactor).mockResolvedValue({ recoveryCodes: ['code-1', 'code-2'] })
    render(<SecuritySettings />)
    await open('Turn on', 'Two-factor authentication')
    await screen.findByRole('button', { name: 'Continue' })
    await verifyWithPassword()

    expect(await screen.findByLabelText('Setup key')).toHaveValue('ABC234')
    expect(enrollTwoFactor).toHaveBeenCalledTimes(1)
    expect(enrollTwoFactor).toHaveBeenCalledWith('grant-1')
    fill('Code from the app', '123456')
    fireEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(await screen.findByText('code-1')).toBeInTheDocument()
    expect(setTwoFactorEnabled).toHaveBeenCalledWith(true)
  })

  it('turns two-factor off with the authenticator', async () => {
    session(true)
    vi.mocked(getVerifyOptions).mockResolvedValue({ methods: ['authenticator'], recoveryAddress: 'b***@example.net' })
    vi.mocked(disableTwoFactor).mockResolvedValue(undefined)
    render(<SecuritySettings />)
    await open('Turn off', 'Two-factor authentication')
    await screen.findByRole('button', { name: 'Continue' })
    expect(screen.queryByRole('button', { name: 'Email me a code instead' })).not.toBeInTheDocument()
    fill('Authenticator or recovery code', '654321')
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))

    await waitFor(() => expect(disableTwoFactor).toHaveBeenCalledTimes(1))
    expect(disableTwoFactor).toHaveBeenCalledWith('grant-1')
    await waitFor(() => expect(setTwoFactorEnabled).toHaveBeenCalledWith(false))
  })
})
