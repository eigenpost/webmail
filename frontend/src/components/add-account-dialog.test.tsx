import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { ApiError } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    addAccount: vi.fn(),
  }
})

import { addAccount } from '@/lib/api'

function fillImapFields() {
  fireEvent.change(screen.getByLabelText('Host'), { target: { value: 'mail.hobby.example' } })
  fireEvent.change(screen.getByLabelText('Port'), { target: { value: '993' } })
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'alice@hobby.example' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
}

describe('AddAccountDialog', () => {
  beforeEach(() => {
    vi.mocked(addAccount).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('submits IMAP connection details and calls onAdded, then closes', async () => {
    const created = { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' as const }
    vi.mocked(addAccount).mockResolvedValueOnce(created)
    const onOpenChange = vi.fn()
    const onAdded = vi.fn()

    render(<AddAccountDialog open onOpenChange={onOpenChange} onAdded={onAdded} />)
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /add account/i }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith({
      imap: { host: 'mail.hobby.example', port: 993, tlsMode: 'tls', username: 'alice@hobby.example', secret: 'hunter2' },
      smtp: null,
      sieve: null,
    })
    await waitFor(() => expect(onAdded).toHaveBeenCalledWith(created))
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
  })

  it('shows an error and does not close on a 422 invalid_account response', async () => {
    vi.mocked(addAccount).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_account', message: 'could not connect to mail.hobby.example' }),
    )
    const onOpenChange = vi.fn()
    const onAdded = vi.fn()

    render(<AddAccountDialog open onOpenChange={onOpenChange} onAdded={onAdded} />)
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /add account/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('could not connect to mail.hobby.example'))
    expect(onAdded).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })

  it('reveals SMTP fields when the SMTP checkbox is checked and includes them in the request', async () => {
    const created = { id: 'acct-2', imapUsername: 'alice@hobby.example', isPrimary: false, credentialStatus: 'ok' as const }
    vi.mocked(addAccount).mockResolvedValueOnce(created)

    render(<AddAccountDialog open onOpenChange={vi.fn()} onAdded={vi.fn()} />)
    fillImapFields()

    fireEvent.click(screen.getByLabelText(/smtp \(optional\)/i))
    const smtpHostInputs = screen.getAllByLabelText('Host')
    expect(smtpHostInputs).toHaveLength(2)
    fireEvent.change(smtpHostInputs[1], { target: { value: 'smtp.hobby.example' } })
    fireEvent.change(screen.getAllByLabelText('Port')[1], { target: { value: '587' } })
    fireEvent.change(screen.getAllByLabelText('Username')[1], { target: { value: 'alice@hobby.example' } })
    fireEvent.change(screen.getAllByLabelText('Password')[1], { target: { value: 'hunter2' } })

    fireEvent.click(screen.getByRole('button', { name: /add account/i }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith(
      expect.objectContaining({
        smtp: { host: 'smtp.hobby.example', port: 587, tlsMode: 'tls', username: 'alice@hobby.example', secret: 'hunter2' },
      }),
    )
  })
})
