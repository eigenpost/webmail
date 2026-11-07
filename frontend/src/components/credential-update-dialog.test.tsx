import { render as rtlRender, screen, fireEvent, waitFor, type RenderOptions } from '@testing-library/react'
import { useState, type ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@/components/notice-host'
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

function fillImapFields() {
  fireEvent.change(screen.getByLabelText('Host'), { target: { value: 'mail.example.org' } })
  fireEvent.change(screen.getByLabelText('Port'), { target: { value: '993' } })
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'alice@example.org' } })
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
        imapUsername="alice@example.org"
        onUpdated={onUpdated}
      />,
    )
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(updateAccountCredentials).toHaveBeenCalledTimes(1))
    expect(updateAccountCredentials).toHaveBeenCalledWith('acct-2', {
      imap: {
        host: 'mail.example.org',
        port: 993,
        tlsMode: 'tls',
        username: 'alice@example.org',
        secret: 'correct-new-password',
      },
      smtp: null,
      sieve: null,
    })
    await waitFor(() => expect(onUpdated).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
  })

  it('reports "Credentials updated" in the bottom message once the dialog has closed', async () => {
    vi.mocked(updateAccountCredentials).mockResolvedValueOnce(undefined)

    /** As account-settings-section.tsx mounts it: `onOpenChange` drives `open`. */
    function Host() {
      const [open, setOpen] = useState(true)
      return (
        <CredentialUpdateDialog open={open} onOpenChange={setOpen} accountId="acct-2" imapUsername="alice@example.org" />
      )
    }
    render(<Host />)
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await expectBottomMessage('status', 'success', 'Credentials updated')
  })

  it('shows an error and leaves the dialog open (account stays flagged) when the corrected credentials still fail', async () => {
    vi.mocked(updateAccountCredentials).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_account', message: 'could not connect to mail.example.org' }),
    )
    const onOpenChange = vi.fn()
    const onUpdated = vi.fn()

    render(
      <CredentialUpdateDialog
        open
        onOpenChange={onOpenChange}
        accountId="acct-2"
        imapUsername="alice@example.org"
        onUpdated={onUpdated}
      />,
    )
    fillImapFields()
    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('could not connect to mail.example.org'))
    expect(onUpdated).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(document.querySelector('[data-slot="notice"]')).toBeNull()
  })

  it('reveals SMTP fields when the SMTP checkbox is checked and includes them in the request', async () => {
    vi.mocked(updateAccountCredentials).mockResolvedValueOnce(undefined)

    render(
      <CredentialUpdateDialog
        open
        onOpenChange={vi.fn()}
        accountId="acct-2"
        imapUsername="alice@example.org"
        onUpdated={vi.fn()}
      />,
    )
    fillImapFields()

    fireEvent.click(screen.getByLabelText(/smtp \(optional\)/i))
    const smtpHostInputs = screen.getAllByLabelText('Host')
    expect(smtpHostInputs).toHaveLength(2)
    fireEvent.change(smtpHostInputs[1], { target: { value: 'smtp.example.org' } })
    fireEvent.change(screen.getAllByLabelText('Port')[1], { target: { value: '587' } })
    fireEvent.change(screen.getAllByLabelText('Username')[1], { target: { value: 'alice@example.org' } })
    fireEvent.change(screen.getAllByLabelText('Password')[1], { target: { value: 'correct-new-password' } })

    fireEvent.click(screen.getByRole('button', { name: /update credentials/i }))

    await waitFor(() => expect(updateAccountCredentials).toHaveBeenCalledTimes(1))
    expect(updateAccountCredentials).toHaveBeenCalledWith(
      'acct-2',
      expect.objectContaining({
        smtp: {
          host: 'smtp.example.org',
          port: 587,
          tlsMode: 'tls',
          username: 'alice@example.org',
          secret: 'correct-new-password',
        },
      }),
    )
  })
})
