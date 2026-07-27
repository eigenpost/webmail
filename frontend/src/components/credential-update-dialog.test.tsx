import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CredentialUpdateDialog } from '@/components/credential-update-dialog'
import { ApiError } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    updateAccountCredentials: vi.fn(),
  }
})

import { updateAccountCredentials } from '@/lib/api'

function fillImapFields() {
  fireEvent.change(screen.getByLabelText('Host'), { target: { value: 'mail.hobby.example' } })
  fireEvent.change(screen.getByLabelText('Port'), { target: { value: '993' } })
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'alice@hobby.example' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'correct-new-password' } })
}

describe('CredentialUpdateDialog', () => {
  beforeEach(() => {
    vi.mocked(updateAccountCredentials).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('submits corrected credentials, calls onUpdated, and closes on success', async () => {
    vi.mocked(updateAccountCredentials).mockResolvedValueOnce(undefined)
    const onOpenChange = vi.fn()
    const onUpdated = vi.fn()

    render(
      <CredentialUpdateDialog
        open
        onOpenChange={onOpenChange}
        accountId="acct-2"
        imapUsername="alice@hobby.example"
        onUpdated={onUpdated}
      />,
    )
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(updateAccountCredentials).toHaveBeenCalledTimes(1))
    expect(updateAccountCredentials).toHaveBeenCalledWith('acct-2', {
      imap: {
        host: 'mail.hobby.example',
        port: 993,
        tlsMode: 'tls',
        username: 'alice@hobby.example',
        secret: 'correct-new-password',
      },
      smtp: null,
      sieve: null,
    })
    await waitFor(() => expect(onUpdated).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
  })

  it('shows an error and leaves the dialog open (account stays flagged) when the corrected credentials still fail', async () => {
    vi.mocked(updateAccountCredentials).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_account', message: 'could not connect to mail.hobby.example' }),
    )
    const onOpenChange = vi.fn()
    const onUpdated = vi.fn()

    render(
      <CredentialUpdateDialog
        open
        onOpenChange={onOpenChange}
        accountId="acct-2"
        imapUsername="alice@hobby.example"
        onUpdated={onUpdated}
      />,
    )
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('could not connect to mail.hobby.example'))
    expect(onUpdated).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })

  it('reveals SMTP fields when the SMTP checkbox is checked and includes them in the request', async () => {
    vi.mocked(updateAccountCredentials).mockResolvedValueOnce(undefined)

    render(
      <CredentialUpdateDialog
        open
        onOpenChange={vi.fn()}
        accountId="acct-2"
        imapUsername="alice@hobby.example"
        onUpdated={vi.fn()}
      />,
    )
    fillImapFields()

    fireEvent.click(screen.getByLabelText(/smtp \(optional\)/i))
    const smtpHostInputs = screen.getAllByLabelText('Host')
    expect(smtpHostInputs).toHaveLength(2)
    fireEvent.change(smtpHostInputs[1], { target: { value: 'smtp.hobby.example' } })
    fireEvent.change(screen.getAllByLabelText('Port')[1], { target: { value: '587' } })
    fireEvent.change(screen.getAllByLabelText('Username')[1], { target: { value: 'alice@hobby.example' } })
    fireEvent.change(screen.getAllByLabelText('Password')[1], { target: { value: 'correct-new-password' } })

    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(updateAccountCredentials).toHaveBeenCalledTimes(1))
    expect(updateAccountCredentials).toHaveBeenCalledWith(
      'acct-2',
      expect.objectContaining({
        smtp: {
          host: 'smtp.hobby.example',
          port: 587,
          tlsMode: 'tls',
          username: 'alice@hobby.example',
          secret: 'correct-new-password',
        },
      }),
    )
  })
})
