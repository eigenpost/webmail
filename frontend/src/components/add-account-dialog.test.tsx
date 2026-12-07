import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AddAccountDialog } from '@/components/add-account-dialog'
import { ApiError } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    addAccount: vi.fn(),
    addAccountByEmail: vi.fn(),
    // No providers set up here.
    getAuthOptions: () => Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [] }),
  }
})

import { addAccount, addAccountByEmail } from '@/lib/api'

type User = ReturnType<typeof userEvent.setup>

const created = {
  id: 'acct-2',
  imapUsername: 'alice@example.com',
  isPrimary: false,
  credentialStatus: 'ok' as const,
}

/** The fieldsets stay mounted while Advanced is collapsed, so look them up with hidden. */
function server(name: 'Incoming server' | 'Outgoing server') {
  return within(screen.getByRole('group', { name, hidden: true }))
}

function advancedToggle() {
  return screen.getByRole('button', { name: 'Advanced' })
}

/** Puts `text` in an empty field in one go: the keystrokes are not what these tests check. */
async function fill(user: User, field: HTMLElement, text: string) {
  await user.click(field)
  await user.paste(text)
}

async function fillCredentials(user: User) {
  await fill(user, screen.getByLabelText('Email'), 'alice@example.com')
  await fill(user, screen.getByLabelText('Password'), 'hunter2')
}

async function chooseSecurity(user: User, name: 'Incoming server' | 'Outgoing server', mode: string) {
  await user.click(server(name).getByRole('combobox', { name: 'Security' }))
  await user.click(await screen.findByRole('option', { name: mode }))
}

function renderDialog(props: { onOpenChange?: (open: boolean) => void; onAdded?: () => void } = {}) {
  const onOpenChange = props.onOpenChange ?? vi.fn()
  const onAdded = props.onAdded ?? vi.fn()
  const view = render(<AddAccountDialog open onOpenChange={onOpenChange} onAdded={onAdded} />)
  return { ...view, onOpenChange, onAdded }
}

describe('AddAccountDialog', () => {
  beforeEach(() => {
    vi.mocked(addAccount).mockReset()
    vi.mocked(addAccountByEmail).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows Email, Password, a collapsed Advanced, Cancel and Add', () => {
    renderDialog()

    expect(screen.getByLabelText('Email')).toBeVisible()
    expect(screen.getByLabelText('Password')).toBeVisible()
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Add' })).toBeVisible()

    expect(screen.queryByRole('group', { name: 'Incoming server' })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Outgoing server' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Username')).not.toBeVisible()
  })

  it('sends {email, password} when Advanced is empty, calls onAdded and closes', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccountByEmail).mockResolvedValueOnce(created)
    const { onAdded, onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(addAccountByEmail).toHaveBeenCalledTimes(1))
    expect(addAccountByEmail).toHaveBeenCalledWith({ email: 'alice@example.com', password: 'hunter2' })
    expect(addAccount).not.toHaveBeenCalled()
    await waitFor(() => expect(onAdded).toHaveBeenCalledWith(created))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('sends the full shape with the email as username and no smtp when only the incoming host is set', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccount).mockResolvedValueOnce(created)
    const { onAdded, onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith({
      imap: { host: 'imap.example.com', port: 993, tlsMode: 'tls', username: 'alice@example.com', secret: 'hunter2' },
      smtp: null,
    })
    expect(addAccountByEmail).not.toHaveBeenCalled()
    await waitFor(() => expect(onAdded).toHaveBeenCalledWith(created))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('includes the outgoing server with the Username field and the same password', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccount).mockResolvedValueOnce(created)
    renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await fill(user, server('Incoming server').getByLabelText('Port'), '1993')
    await fill(user, server('Outgoing server').getByLabelText('Host'), 'smtp.example.com')
    await fill(user, screen.getByLabelText('Username'), 'alice')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith({
      imap: { host: 'imap.example.com', port: 1993, tlsMode: 'tls', username: 'alice', secret: 'hunter2' },
      smtp: { host: 'smtp.example.com', port: 465, tlsMode: 'tls', username: 'alice', secret: 'hunter2' },
    })
  })

  it('defaults empty ports from STARTTLS to 143 incoming and 587 outgoing', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccount).mockResolvedValueOnce(created)
    renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await chooseSecurity(user, 'Incoming server', 'STARTTLS')
    await fill(user, server('Outgoing server').getByLabelText('Host'), 'smtp.example.com')
    await chooseSecurity(user, 'Outgoing server', 'STARTTLS')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith({
      imap: { host: 'imap.example.com', port: 143, tlsMode: 'starttls', username: 'alice@example.com', secret: 'hunter2' },
      smtp: { host: 'smtp.example.com', port: 587, tlsMode: 'starttls', username: 'alice@example.com', secret: 'hunter2' },
    })
  })

  it('keeps Advanced values across collapsing and expanding, and sends them', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccount).mockResolvedValueOnce(created)
    renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await fill(user, screen.getByLabelText('Username'), 'alice')

    await user.click(advancedToggle())
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'false')
    await user.click(advancedToggle())

    expect(server('Incoming server').getByLabelText('Host')).toHaveValue('imap.example.com')
    expect(screen.getByLabelText('Username')).toHaveValue('alice')

    await user.click(advancedToggle())
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(addAccount).toHaveBeenCalledTimes(1))
    expect(addAccount).toHaveBeenCalledWith(
      expect.objectContaining({ imap: expect.objectContaining({ host: 'imap.example.com', username: 'alice' }) }),
    )
  })

  it('reopens Advanced and sends nothing when Username is filled without an incoming host', async () => {
    const user = userEvent.setup()
    renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, screen.getByLabelText('Username'), 'alice')
    await user.click(advancedToggle())
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'false')

    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(advancedToggle()).toHaveAttribute('aria-expanded', 'true'))
    expect(addAccount).not.toHaveBeenCalled()
    expect(addAccountByEmail).not.toHaveBeenCalled()
  })

  it('opens Advanced with its message on 422 discovery_failed', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccountByEmail).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'discovery_failed', message: 'no servers found' }),
    )
    const { onAdded, onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent("Couldn't find this mailbox's servers."))
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'true')
    expect(server('Incoming server').getByLabelText('Host')).toBeVisible()
    expect(onAdded).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })

  it('shows "This mailbox can\'t be added." on 403 account_not_allowed', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccountByEmail).mockRejectedValueOnce(
      new ApiError({ status: 403, code: 'account_not_allowed', message: 'not allowed' }),
    )
    const { onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent("This mailbox can't be added."))
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'false')
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })

  it('shows the server message and stays open on 422 invalid_account', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccount).mockRejectedValueOnce(
      new ApiError({ status: 422, code: 'invalid_account', message: 'could not connect to imap.example.com' }),
    )
    const { onAdded, onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent('could not connect to imap.example.com'),
    )
    expect(onAdded).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(server('Incoming server').getByLabelText('Host')).toHaveValue('imap.example.com')
  })

  it('shows "Server unreachable" on 502 imap_unavailable', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccountByEmail).mockRejectedValueOnce(
      new ApiError({ status: 502, code: 'imap_unavailable', message: 'upstream down' }),
    )
    const { onOpenChange } = renderDialog()

    await fillCredentials(user)
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Server unreachable'))
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })

  it('resets the form when closed', async () => {
    const user = userEvent.setup()
    vi.mocked(addAccountByEmail).mockRejectedValueOnce(
      new ApiError({ status: 403, code: 'account_not_allowed', message: 'not allowed' }),
    )
    const onOpenChange = vi.fn()
    const { rerender } = render(<AddAccountDialog open onOpenChange={onOpenChange} />)

    await fillCredentials(user)
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await screen.findByRole('alert')
    await user.click(advancedToggle())
    await fill(user, server('Incoming server').getByLabelText('Host'), 'imap.example.com')
    await fill(user, screen.getByLabelText('Username'), 'alice')

    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(onOpenChange).toHaveBeenCalledWith(false)
    rerender(<AddAccountDialog open={false} onOpenChange={onOpenChange} />)
    rerender(<AddAccountDialog open onOpenChange={onOpenChange} />)

    expect(await screen.findByLabelText('Email')).toHaveValue('')
    expect(screen.getByLabelText('Password')).toHaveValue('')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(advancedToggle()).toHaveAttribute('aria-expanded', 'false')
    expect(server('Incoming server').getByLabelText('Host')).toHaveValue('')
    expect(screen.getByLabelText('Username')).toHaveValue('')
  })
})
