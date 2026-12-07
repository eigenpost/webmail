/** Import mail: starting an import each way through the wizard, what the form refuses, the running job, Stop, and the passwords to set. */
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, listDomains, listImports, probeImport, startImport, stopImport } from '@eigenpost/api'
import type { ImportJob, ImportMailbox } from '@eigenpost/api/types'
import { domain, pageLocation, renderPage } from '@/test-render'
import { ImportSection } from '@/sections/import-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const PATH = '/domains/example.org/import'
const ROUTE = { route: '/domains/:domain/import' }

function mailbox(address: string, rest: Partial<ImportMailbox> = {}): ImportMailbox {
  return {
    address,
    state: 'waiting',
    folders: 0,
    foldersDone: 0,
    messages: 0,
    copied: 0,
    skipped: 0,
    contacts: null,
    filters: null,
    filtersRefused: [],
    password: null,
    error: null,
    ...rest,
  }
}

function job(rest: Partial<ImportJob> = {}): ImportJob {
  return {
    id: 'j1',
    domain: 'example.org',
    state: 'running',
    startedAt: '2026-12-01T20:00:00Z',
    finishedAt: null,
    mailboxes: [
      mailbox('alice@example.org', { state: 'copying', folders: 6, foldersDone: 2, messages: 1200, copied: 300, skipped: 0, password: 'kept' }),
      mailbox('bob@example.org'),
    ],
    resetPasswords: [],
    ...rest,
  }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

function fill(label: string | RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

/** The wizard's dialog, opened from the empty page's Import mail. */
async function openWizard() {
  await userEvent.click(await screen.findByRole('button', { name: 'Import mail' }))
  return screen.findByRole('dialog', { name: 'Import mail into example.org' })
}

async function next(user: ReturnType<typeof setup>) {
  await user.click(screen.getByRole('button', { name: 'Next' }))
}

/** Through the old server's step: the host typed, the server asked on Next. */
async function pastSource(user: ReturnType<typeof setup>, host = 'mail.example.net') {
  fill('Host', host)
  await next(user)
  await screen.findByRole('heading', { name: 'Sign-in' })
}

/** Through the sign-in step as the administrator. */
async function pastSignIn(user: ReturnType<typeof setup>) {
  fill('Administrator', 'admin@example.net')
  fill('Password', 'secret')
  await next(user)
  await screen.findByRole('heading', { name: 'Mailboxes' })
}

/** Through the mailboxes and past the optional contacts and filters, to the review. */
async function toReview(user: ReturnType<typeof setup>, list = 'alice') {
  fill('Addresses, one per line', list)
  await next(user)
  await screen.findByRole('heading', { name: 'Contacts and filters' })
  await user.click(screen.getByRole('button', { name: 'Skip' }))
  await screen.findByRole('heading', { name: 'Review and start' })
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(listImports).mockResolvedValue([])
  vi.mocked(probeImport).mockResolvedValue({ server: 'stalwart', sieve: true, contacts: null })
})

afterEach(() => {
  vi.useRealTimers()
})

describe('Import mail: starting', () => {
  it('starts with the administrator login, the pasted list completed with the domain', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    vi.mocked(probeImport).mockResolvedValue({ server: 'unknown', sieve: false, contacts: null })
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    // A source the server can't tell apart: the type is asked for in words, nothing chosen for the person.
    expect(screen.getByRole('radio', { name: 'Stalwart' })).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Next' })).toHaveAttribute('aria-disabled', 'true')
    await user.click(await screen.findByRole('radio', { name: 'Dovecot' }))
    fill('Administrator', 'admin@example.net')
    fill('Password', 'secret')
    await next(user)
    fill('Addresses, one per line', 'alice\nbob@example.org, carol@example.org\nalice@example.org')
    expect(screen.getByText('3 mailboxes')).toBeInTheDocument()
    await next(user)
    fill(/Contacts/, 'https://mail.example.net/dav/card')
    await next(user)
    await user.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() =>
      expect(startImport).toHaveBeenCalledWith({
        source: { host: 'mail.example.net', port: 993, tls: 'tls' },
        login: {
          kind: 'master',
          user: 'admin@example.net',
          password: 'secret',
          form: 'target*master',
          mailboxes: ['alice@example.org', 'bob@example.org', 'carol@example.org'],
        },
        domain: 'example.org',
        contacts: 'https://mail.example.net/dav/card',
      }),
    )
    expect(listImports).toHaveBeenCalledTimes(2)
  })

  it('signs in the way a recognised server reads, filling the contacts address it publishes', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    vi.mocked(probeImport).mockResolvedValue({ server: 'stalwart', sieve: true, contacts: 'https://mail.example.net/dav/card' })
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    expect(screen.getByText('Stalwart')).toBeInTheDocument()
    expect(screen.queryByRole('radio', { name: 'Dovecot' })).not.toBeInTheDocument()
    await pastSignIn(user)
    fill('Addresses, one per line', 'alice')
    await next(user)
    expect(screen.getByLabelText(/Contacts/)).toHaveValue('https://mail.example.net/dav/card')
    await next(user)
    await user.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() => expect(startImport).toHaveBeenCalled())
    const body = vi.mocked(startImport).mock.calls[0]![0]
    expect(body.login).toMatchObject({ kind: 'master', form: 'auto' })
    expect(body.contacts).toBe('https://mail.example.net/dav/card')
  })

  it('starts with one password per mailbox, without contacts when none is given', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await user.click(screen.getByRole('radio', { name: 'One password per mailbox' }))
    await next(user)
    fill('Mailbox 1', 'alice')
    fill('Password for mailbox 1', 'one')
    await user.click(screen.getByRole('button', { name: 'Add mailbox' }))
    fill('Mailbox 2', 'Bob')
    fill('Password for mailbox 2', 'two')
    await next(user)
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    await user.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() =>
      expect(startImport).toHaveBeenCalledWith({
        source: { host: 'mail.example.net', port: 993, tls: 'tls' },
        login: { kind: 'per_mailbox', passwords: { 'alice@example.org': 'one', 'bob@example.org': 'two' } },
        domain: 'example.org',
      }),
    )
  })

  it('drops a skipped step’s contacts address from the request and the review', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    vi.mocked(probeImport).mockResolvedValue({ server: 'stalwart', sieve: true, contacts: 'https://mail.example.net/dav/card' })
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    await toReview(user)
    expect(screen.queryByText('https://mail.example.net/dav/card')).not.toBeInTheDocument()
    expect(screen.getByText('Contacts address', { selector: 'dt' }).nextElementSibling).toHaveTextContent('Skipped')
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(startImport).toHaveBeenCalled())
    expect(vi.mocked(startImport).mock.calls[0]![0]).not.toHaveProperty('contacts')
  })

  it('sends the source’s ManageSieve only when opened and given a host', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    fill('Addresses, one per line', 'alice')
    await next(user)
    await user.click(await screen.findByRole('button', { name: /Filters \(ManageSieve\)/ }))
    const sieve = screen.getByRole('group', { name: 'Filters (ManageSieve)' })
    expect(within(sieve).getByLabelText('Port')).toHaveValue('4190')
    fireEvent.change(within(sieve).getByLabelText('Host'), { target: { value: 'sieve.example.net' } })
    await next(user)
    await user.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() => expect(startImport).toHaveBeenCalled())
    expect(vi.mocked(startImport).mock.calls[0]![0].source).toEqual({
      host: 'mail.example.net',
      port: 993,
      tls: 'tls',
      sieve: { host: 'sieve.example.net', port: 4190, tls: 'starttls' },
    })
  })

  it('takes no contacts address for a source of type Other, and sends none', async () => {
    const user = setup()
    vi.mocked(startImport).mockResolvedValue(job())
    vi.mocked(probeImport).mockResolvedValue({ server: 'unknown', sieve: false, contacts: null })
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await user.click(await screen.findByRole('radio', { name: 'Other' }))
    fill('Administrator', 'admin@example.net')
    fill('Password', 'secret')
    await next(user)
    fill('Addresses, one per line', 'alice')
    await next(user)
    expect(screen.getByLabelText(/Contacts/)).toBeDisabled()
    expect(screen.getByText('Not with this server type')).toBeInTheDocument()
    await next(user)
    await user.click(await screen.findByRole('button', { name: 'Start' }))
    await waitFor(() => expect(startImport).toHaveBeenCalled())
    const body = vi.mocked(startImport).mock.calls[0]![0]
    expect(body.login).toMatchObject({ kind: 'master', form: 'authzid' })
    expect(body).not.toHaveProperty('contacts')
  })
})

describe('Import mail: what the form refuses', () => {
  it('refuses addresses at another domain, naming them', async () => {
    const user = setup()
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    fill('Addresses, one per line', 'alice, bob@example.net')
    await next(user)
    expect(await screen.findByText('Not at example.org: bob@example.net')).toBeInTheDocument()
    expect(screen.getByLabelText('Addresses, one per line')).toHaveAttribute('aria-invalid', 'true')
    expect(startImport).not.toHaveBeenCalled()
  })

  it('asks for the password, an empty list and a missing host each in place', async () => {
    const user = setup()
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await next(user)
    expect(await screen.findByText('Enter the host and port')).toBeInTheDocument()
    await pastSource(user)
    fill('Administrator', 'admin@example.net')
    await next(user)
    expect(await screen.findByText('Enter the password')).toBeInTheDocument()
    fill('Password', 'secret')
    await next(user)
    await screen.findByRole('heading', { name: 'Mailboxes' })
    await next(user)
    expect(await screen.findByText('Enter at least one mailbox')).toBeInTheDocument()
    expect(startImport).not.toHaveBeenCalled()
  })

  it('refuses a mailbox listed twice or without a password', async () => {
    const user = setup()
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await user.click(screen.getByRole('radio', { name: 'One password per mailbox' }))
    await next(user)
    fill('Mailbox 1', 'alice')
    await next(user)
    expect(await screen.findByText('Enter the password for alice@example.org')).toBeInTheDocument()
    fill('Password for mailbox 1', 'one')
    await user.click(screen.getByRole('button', { name: 'Add mailbox' }))
    fill('Mailbox 2', 'alice')
    fill('Password for mailbox 2', 'two')
    await next(user)
    expect(await screen.findByText('alice@example.org is listed twice')).toBeInTheDocument()
    expect(startImport).not.toHaveBeenCalled()
  })

  it('shows the server’s refusal beside the field it names', async () => {
    const user = setup()
    vi.mocked(startImport).mockRejectedValue(
      new ApiError({ status: 400, code: 'invalid_request', message: 'Not a domain this server serves', field: 'domain' }),
    )
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    await toReview(user)
    await user.click(screen.getByRole('button', { name: 'Start' }))
    expect(await screen.findByText('Not a domain this server serves')).toBeInTheDocument()

    vi.mocked(startImport).mockRejectedValue(new ApiError({ status: 400, code: 'invalid_request', message: 'Bad user', field: 'login.user' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    expect(await screen.findByText('Bad user')).toBeInTheDocument()
    expect(screen.getByLabelText('Administrator')).toHaveAccessibleDescription('Bad user')
  })

  it('opens the ManageSieve fields to show the server’s refusal of them', async () => {
    const user = setup()
    vi.mocked(startImport).mockRejectedValue(
      new ApiError({ status: 400, code: 'invalid_request', message: 'Bad sieve host', field: 'source.sieve.host' }),
    )
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    await toReview(user)
    await user.click(screen.getByRole('button', { name: 'Start' }))
    const sieve = await screen.findByRole('group', { name: 'Filters (ManageSieve)' })
    expect(within(sieve).getByLabelText('Host')).toHaveAccessibleDescription('Bad sieve host')
  })

  it('shows the running job when another import started meanwhile, forgetting the password', async () => {
    const user = setup()
    vi.mocked(startImport).mockRejectedValue(new ApiError({ status: 409, code: 'import_running', message: 'An import is running' }))
    renderPage(<ImportSection />, PATH, ROUTE)
    await openWizard()
    await pastSource(user)
    await pastSignIn(user)
    await toReview(user)
    vi.mocked(listImports).mockResolvedValue([job()])
    await user.click(screen.getByRole('button', { name: 'Start' }))
    expect(await screen.findByRole('table', { name: 'Mailboxes' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'New import' })).toHaveAttribute('aria-disabled', 'true')
  })
})

describe('Import mail: the job', () => {
  it('shows each mailbox’s progress, state and password', async () => {
    vi.mocked(listImports).mockResolvedValue([job()])
    renderPage(<ImportSection />, PATH, ROUTE)
    const table = await screen.findByRole('table', { name: 'Mailboxes' })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('alice@example.org')
    expect(within(rows[0]!).getByText('Copying')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('2 of 6')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('300 of 1,200')).toBeInTheDocument()
    expect(within(rows[0]!).getByRole('progressbar', { name: 'Messages copied for alice@example.org' })).toHaveAttribute('aria-valuenow', '300')
    expect(within(rows[0]!).getByText('Kept')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('Waiting')).toBeInTheDocument()
    expect(screen.getByText('0 of 2 mailboxes')).toBeInTheDocument()
    expect(screen.getByText('Running')).toBeInTheDocument()
  })

  it('puts every error in words', async () => {
    const errors = ['source_sign_in_failed', 'source_unavailable', 'bundled_unavailable', 'password_changed', 'no_password', 'rejected', 'internal_error'] as const
    vi.mocked(listImports).mockResolvedValue([
      job({
        state: 'finished',
        finishedAt: '2026-12-01T21:00:00Z',
        mailboxes: errors.map((error, index) => mailbox(`user${index}@example.org`, { state: 'failed', error })),
      }),
    ])
    renderPage(<ImportSection />, PATH, ROUTE)
    const table = await screen.findByRole('table', { name: 'Mailboxes' })
    for (const text of [
      'The other server refused the sign-in',
      "The other server didn't answer",
      "This mail server didn't answer",
      'Password changed since the last import',
      "Mailbox already here; its password isn't known",
      'This mail server refused a message or folder',
      'Failed on the server',
    ]) {
      expect(within(table).getByText(text)).toBeInTheDocument()
    }
    expect(screen.getByText(/7 failed/)).toBeInTheDocument()
  })

  it('shows each mailbox’s filters: the count, the ones refused, or that they failed', async () => {
    vi.mocked(listImports).mockResolvedValue([
      job({
        state: 'finished',
        finishedAt: '2026-12-01T21:00:00Z',
        mailboxes: [
          mailbox('alice@example.org', { state: 'done', filters: 3, filtersRefused: ['vacation', 'spam'] }),
          mailbox('bob@example.org', { state: 'done', error: 'filters_failed' }),
          mailbox('carol@example.org', { state: 'done' }),
        ],
      }),
    ])
    renderPage(<ImportSection />, PATH, ROUTE)
    const table = await screen.findByRole('table', { name: 'Mailboxes' })
    expect(within(table).getByRole('columnheader', { name: 'Filters' })).toBeInTheDocument()
    const rows = within(table).getAllByRole('row').slice(1)
    expect(within(rows[0]!).getByText('3')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('Refused: vacation, spam')).toBeInTheDocument()
    // Done all the same: the mail is in.
    expect(within(rows[1]!).getByText('Done')).toBeInTheDocument()
    expect(within(rows[1]!).getByText("Mail is in; filters weren't copied. The next run tries again.")).toBeInTheDocument()
    expect(screen.queryByText(/failed/)).not.toBeInTheDocument()
  })

  it('stops the running job only after asking', async () => {
    const user = setup()
    vi.mocked(listImports).mockResolvedValue([job()])
    vi.mocked(stopImport).mockResolvedValue(undefined)
    renderPage(<ImportSection />, PATH, ROUTE)
    await user.click(await screen.findByRole('button', { name: 'Stop…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Stop the import into example.org?' })
    expect(stopImport).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(stopImport).toHaveBeenCalledWith('j1'))
    await waitFor(() => expect(listImports).toHaveBeenCalledTimes(2))
  })

  it('asks again every five seconds while the job runs, and stops once it has ended', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(listImports).mockResolvedValue([job()])
    renderPage(<ImportSection />, PATH, ROUTE)
    await screen.findByRole('table', { name: 'Mailboxes' })
    expect(listImports).toHaveBeenCalledTimes(1)
    vi.mocked(listImports).mockResolvedValue([job({ state: 'finished', finishedAt: '2026-12-01T21:00:00Z' })])
    await vi.advanceTimersByTimeAsync(5000)
    await waitFor(() => expect(screen.getByText('Finished')).toBeInTheDocument())
    expect(listImports).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(15000)
    expect(listImports).toHaveBeenCalledTimes(2)
  })

  it('lists the mailboxes whose password was reset once done, each to its panel', async () => {
    const user = setup()
    vi.mocked(listImports).mockResolvedValue([
      job({
        state: 'finished',
        finishedAt: '2026-12-01T21:00:00Z',
        mailboxes: [
          mailbox('alice@example.org', { state: 'done', password: 'kept' }),
          mailbox('bob@example.org', { state: 'done', password: 'reset' }),
        ],
        resetPasswords: ['bob@example.org'],
      }),
    ])
    renderPage(<ImportSection />, PATH, ROUTE)
    const section = (await screen.findByRole('heading', { name: /Passwords to set/ })).closest('section')!
    const link = within(section).getByRole('link', { name: 'bob@example.org' })
    expect(within(section).queryByText('alice@example.org')).not.toBeInTheDocument()
    await user.click(link)
    expect(pageLocation().pathname).toBe('/domains/example.org/mailboxes')
    expect(pageLocation().searchParams.get('mailbox')).toBe('bob@example.org')
  })

  it('keeps the reset list back while the job runs', async () => {
    vi.mocked(listImports).mockResolvedValue([job({ resetPasswords: ['bob@example.org'] })])
    renderPage(<ImportSection />, PATH, ROUTE)
    await screen.findByRole('table', { name: 'Mailboxes' })
    expect(screen.queryByRole('heading', { name: /Passwords to set/ })).not.toBeInTheDocument()
  })
})
