/**
 * Setup in the browser, every screen: the code (from the link without showing it, or typed), the mail
 * server (bundled, found by domain, or by its addresses, the unreachable one named and focused), the
 * first administrator, who may sign in, the admin app's addresses and their records, then Ready, which
 * opens the admin app signed in at its address. Someone else finishing first sends this one to sign in.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, enterSetupCode, getSession, getSettings, getSetup, handoff, listAccounts, putSetting, setupAdministrator, setupServer } from '@eigenpost/api'
import type { AccessSetting, OperatorSettings, SetupState } from '@eigenpost/api/types'
import { access, currentUrl, externalAccounts, openOn, renderApp } from '@/test-render'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const CODE = 'ABCD-EFGH-JKLM-NPQR-STUV-WXYZ'
const ADDRESSES = { ipv4: '198.51.100.20', ipv6: null }

function settings(rest: Partial<OperatorSettings> = {}): OperatorSettings {
  return {
    signIn: { value: { allow: [], block: ['spam.example.com'] }, source: 'default', fileSet: false },
    addAccount: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    assistants: { value: { enabled: true }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [] }, source: 'default', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'file', fileSet: true },
    systemMail: { value: { address: '', name: '', mailbox: '', smtp: { host: '', port: 587, tls: 'starttls' }, username: '', passwordSet: false, invitations: { address: '', mailbox: '', username: '', passwordSet: false } }, source: 'default', fileSet: false },
    adminHosts: { value: { hosts: [] }, source: 'default', fileSet: false },
    externalAccounts: externalAccounts(),
    access: access(),
    ...rest,
  }
}

/** Setup needed, resuming at `step`; signed in as the administrator for the steps after that one. */
function needsSetup(step: SetupState['step'], rest: Partial<SetupState> = {}) {
  vi.mocked(getSetup).mockResolvedValue({ needed: true, step, bundled: true, publicAddresses: ADDRESSES, passwordMinLength: null, ...rest })
  const signedIn = !['code', 'server', 'administrator'].includes(step)
  if (signedIn) {
    vi.mocked(getSession).mockResolvedValue({ userId: 'u1', isAdministrator: true, twoFactorEnabled: false, accessToken: 't', accessTokenExpiresAt: '2099-01-01T00:00:00Z' })
  } else {
    vi.mocked(getSession).mockRejectedValue(new ApiError({ status: 401, code: 'unauthenticated', message: 'signed out' }))
  }
}

// Dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: 'alice@example.org', address: 'alice@example.org', isPrimary: true, credentialStatus: 'ok' }])
  vi.mocked(getSettings).mockResolvedValue(settings())
  vi.mocked(putSetting).mockImplementation(async (_key, value: unknown) => ({ value, source: 'dashboard' }) as never)
  // Whether an admin host reaches this server is asked of the host itself.
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null)))
})

afterEach(() => {
  vi.unstubAllGlobals()
  openOn('http://localhost:3000/')
})

function heading() {
  return screen.findByRole('heading', { level: 1 })
}

describe('Setup: the code', () => {
  it('asks for the code and nothing else, saying where it is, every step ahead shown not done', async () => {
    needsSetup('code')
    renderApp('/users')
    expect(await heading()).toHaveTextContent('Set up')
    const field = screen.getByLabelText('Setup code')
    expect(field).toHaveAccessibleDescription("In the install's output or the server log")
    const steps = within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')
    expect(steps).toHaveLength(4)
    for (const step of steps) {
      expect(step).not.toHaveAttribute('aria-current')
      expect(step.textContent).not.toMatch(/done/)
    }
    expect(screen.queryByRole('navigation', { name: 'Administration' })).not.toBeInTheDocument()
  })

  it('enters the code from the setup link without showing it, and takes it out of the address', async () => {
    needsSetup('code')
    vi.mocked(enterSetupCode).mockResolvedValue(undefined)
    renderApp(`/?code=${CODE}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'Mail server' })).toBeInTheDocument()
    expect(enterSetupCode).toHaveBeenCalledTimes(1)
    expect(enterSetupCode).toHaveBeenCalledWith(CODE)
    expect(screen.queryByLabelText('Setup code')).not.toBeInTheDocument()
    await waitFor(() => expect(currentUrl().searchParams.has('code')).toBe(false))
  })

  it('shows the code screen only when the link’s code is wrong, saying so', async () => {
    needsSetup('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    renderApp(`/?code=${CODE.toLowerCase().replaceAll('-', '')}`)
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong setup code.')
    expect(screen.getByLabelText('Setup code')).toHaveValue(CODE)
  })

  it('takes the code typed in any case, with or without dashes, and shows it in groups', async () => {
    const user = setup()
    needsSetup('code')
    vi.mocked(enterSetupCode).mockResolvedValue(undefined)
    renderApp('/')
    const field = await screen.findByLabelText('Setup code')
    await user.type(field, 'abcd efgh-jklmnpqr stuvwxyz')
    expect(field).toHaveValue(CODE)
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(enterSetupCode).toHaveBeenCalledWith(CODE))
    expect(await screen.findByRole('heading', { level: 1, name: 'Mail server' })).toBeInTheDocument()
  })

  it('refuses a short code without asking, focus on the field', async () => {
    const user = setup()
    needsSetup('code')
    renderApp('/')
    const field = await screen.findByLabelText('Setup code')
    await user.type(field, 'ABCD-EFGH')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(screen.getByRole('alert')).toHaveTextContent('The code has 24 letters and digits.')
    expect(field).toHaveFocus()
    expect(enterSetupCode).not.toHaveBeenCalled()
  })

  it('says a wrong code is wrong, focus back on the field', async () => {
    const user = setup()
    needsSetup('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    renderApp('/')
    await user.type(await screen.findByLabelText('Setup code'), CODE)
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong setup code.')
    expect(screen.getByLabelText('Setup code')).toHaveFocus()
  })

  it('sends to sign-in when someone else finished setup first', async () => {
    needsSetup('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 409, code: 'setup_done', message: 'done' }))
    renderApp(`/?code=${CODE}`)
    await waitFor(() => expect(currentUrl().pathname).toBe('/login'))
  })
})

describe('Setup: the mail server', () => {
  it('takes the bundled server with one click', async () => {
    const user = setup()
    needsSetup('server')
    vi.mocked(setupServer).mockResolvedValue({ imap: { host: 'mail.example.org', port: 993, tls: 'tls' }, smtp: { host: 'mail.example.org', port: 465, tls: 'tls' }, sieve: null })
    renderApp('/')
    expect(await screen.findByText('Mail server on this machine')).toBeInTheDocument()
    expect(screen.getByText('Found')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(setupServer).toHaveBeenCalledWith({ kind: 'bundled' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'First administrator' })).toBeInTheDocument()
  })

  it('finds an existing server by its domain, showing what was reached before going on', async () => {
    const user = setup()
    needsSetup('server', { bundled: false })
    vi.mocked(setupServer).mockResolvedValue({
      imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
      smtp: { host: 'smtp.example.net', port: 587, tls: 'starttls' },
      sieve: null,
    })
    renderApp('/')
    await user.type(await screen.findByLabelText('Mail domain'), 'Example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    await waitFor(() => expect(setupServer).toHaveBeenCalledWith({ kind: 'existing', domain: 'example.net' }))
    const reached = await screen.findByRole('list', { name: 'Reached' })
    expect(reached).toHaveTextContent('imap.example.net:993')
    expect(reached).toHaveTextContent('smtp.example.net:587· STARTTLS')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in as administrator' })).toBeInTheDocument()
  })

  it('names the server that can’t be reached and puts focus on the field to fix', async () => {
    const user = setup()
    needsSetup('server', { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 422, code: 'mail_server_unreachable', message: 'unreachable', which: 'imap' }))
    renderApp('/')
    const domain = await screen.findByLabelText('Mail domain')
    await user.type(domain, 'example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    expect(await screen.findByText("The IMAP server can't be reached.")).toBeInTheDocument()
    expect(domain).toHaveFocus()
    expect(domain).toHaveAttribute('aria-invalid', 'true')
    expect(domain).toHaveAccessibleDescription("The IMAP server can't be reached.")
  })

  it('by its addresses, marks the unreachable server’s fields and focuses its host', async () => {
    const user = setup()
    needsSetup('server', { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 422, code: 'mail_server_unreachable', message: 'unreachable', which: 'smtp' }))
    renderApp('/')
    await user.click(await screen.findByRole('radio', { name: 'Server addresses' }))
    const imap = screen.getByRole('group', { name: 'IMAP' })
    const smtp = screen.getByRole('group', { name: 'SMTP' })
    await user.type(within(imap).getByLabelText('Host'), 'imap.example.net')
    await user.type(within(smtp).getByLabelText('Host'), 'smtp.example.net')
    await user.click(screen.getByRole('button', { name: 'Test' }))
    await waitFor(() =>
      expect(setupServer).toHaveBeenCalledWith({
        kind: 'existing',
        imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
        smtp: { host: 'smtp.example.net', port: 465, tls: 'tls' },
      }),
    )
    const smtpHost = within(smtp).getByLabelText('Host')
    await waitFor(() => expect(smtpHost).toHaveFocus())
    expect(smtpHost).toHaveAttribute('aria-invalid', 'true')
    expect(smtpHost).toHaveAccessibleDescription("The SMTP server can't be reached.")
    expect(within(imap).getByLabelText('Host')).not.toHaveAttribute('aria-invalid')
  })

  it('says when no server is found for a domain', async () => {
    const user = setup()
    needsSetup('server', { bundled: false })
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 404, code: 'not_found', message: 'not found' }))
    renderApp('/')
    await user.type(await screen.findByLabelText('Mail domain'), 'example.net')
    await user.click(screen.getByRole('button', { name: 'Find' }))
    expect(await screen.findByText('No mail server found')).toBeInTheDocument()
    expect(currentUrl().pathname).toBe('/')
  })

  it('asks for the code again when it has run out', async () => {
    const user = setup()
    needsSetup('server')
    vi.mocked(setupServer).mockRejectedValue(new ApiError({ status: 403, code: 'setup_code_invalid', message: 'invalid' }))
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(await screen.findByText('Enter the setup code again.')).toBeInTheDocument()
    expect(screen.getByLabelText('Setup code')).toBeInTheDocument()
  })
})

describe('Setup: the first administrator', () => {
  it('says the shortest password the server takes, and catches a shorter one before sending, focus on it', async () => {
    const user = setup()
    needsSetup('administrator', { passwordMinLength: 10 })
    renderApp('/')
    await user.type(await screen.findByLabelText('Address'), 'alice@example.org')
    const password = screen.getByLabelText(/^Password/)
    expect(password).toHaveAccessibleName('Passwordat least 10 characters')
    await user.type(password, 'short')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use at least 10 characters.')
    expect(password).toHaveFocus()
    expect(setupAdministrator).not.toHaveBeenCalled()
  })

  it('creates the administrator on the bundled server and signs in, on to who may sign in', async () => {
    const user = setup()
    needsSetup('administrator', { passwordMinLength: 8 })
    vi.mocked(setupAdministrator).mockResolvedValue({ status: 'ok', userId: 'u1', accessToken: 't', accessTokenExpiresAt: '2099-01-01T00:00:00Z' })
    renderApp('/')
    await user.type(await screen.findByLabelText('Address'), 'Alice@Example.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    await waitFor(() => expect(setupAdministrator).toHaveBeenCalledWith('alice@example.org', 'correct horse'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Purpose' })).toBeInTheDocument()
    // Nothing chosen yet starts on the narrower answer.
    expect(await screen.findByRole('radio', { name: /Mail for your organization/ })).toBeChecked()
  })

  it('catches passwords that differ, focus on the repeat', async () => {
    const user = setup()
    needsSetup('administrator')
    renderApp('/')
    await user.type(await screen.findByLabelText('Address'), 'alice@example.org')
    await user.type(screen.getByLabelText(/^Password/), 'correct horse')
    await user.type(screen.getByLabelText('Repeat password'), 'correct hose')
    await user.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(screen.getByLabelText('Repeat password')).toHaveFocus()
    expect(setupAdministrator).not.toHaveBeenCalled()
  })
})

describe('Setup: what the server is for', () => {
  const ruleFor = (match: string) => (vi.mocked(putSetting).mock.calls[0]?.[1] as AccessSetting).rules.find((rule) => rule.match === match)

  it('lets the organization sign in, and no one else', async () => {
    const user = setup()
    needsSetup('signin')
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('access', expect.anything()))
    expect(ruleFor('own')?.signIn).toBe(true)
    expect(ruleFor('*')?.signIn).toBe(false)
    expect(await screen.findByRole('heading', { level: 1, name: 'Admin app addresses' })).toBeInTheDocument()
  })

  it('lets anyone sign in for a webmail of any mail account', async () => {
    const user = setup()
    needsSetup('signin')
    renderApp('/')
    await user.click(await screen.findByRole('radio', { name: /A webmail for any mail account/ }))
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('access', expect.anything()))
    expect(ruleFor('*')?.signIn).toBe(true)
  })

  it('names the administrator’s domain before someone else’s mail server', async () => {
    const user = setup()
    needsSetup('signin', { bundled: false })
    vi.mocked(getSettings).mockResolvedValue(settings({ access: { ...access(), value: { ...access().value, rules: access().value.rules.filter((rule) => rule.match !== 'own') } } }))
    renderApp('/')
    await user.click(await screen.findByRole('radio', { name: /Mail at example\.org/ }))
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('access', expect.anything()))
    expect(ruleFor('example.org')?.signIn).toBe(true)
    expect(ruleFor('*')?.signIn).toBe(false)
  })
})

describe('Setup: the admin app’s addresses', () => {
  it('suggests admin.<domain>, keeps the host in use, and shows its records from the server’s public address', async () => {
    const user = setup()
    openOn('https://203.0.113.5/')
    needsSetup('hosts', { bundled: false })
    renderApp('/')
    const list = await screen.findByRole('region', { name: 'Admin app addresses' })
    expect(list).toHaveTextContent('admin.example.org')
    expect(list).toHaveTextContent('203.0.113.5This page')
    const records = screen.getByRole('region', { name: 'DNS records' })
    expect(within(records).getAllByRole('listitem')).toHaveLength(1)
    expect(records).toHaveTextContent('A')
    expect(records).toHaveTextContent('admin.example.org')
    expect(records).toHaveTextContent('198.51.100.20')
    // A name no public record can point here gets none, and nothing points at localhost.
    await user.type(screen.getByRole('combobox', { name: 'Admin app addresses' }), 'admin.localhost{Enter}')
    expect(within(records).getAllByRole('listitem')).toHaveLength(1)
    expect(records).not.toHaveTextContent('localhost')
    expect(records).not.toHaveTextContent('CNAME')
    // Public DNS has no say in such a name: only whether it reaches this server.
    const status = screen.getByRole('region', { name: 'Reaches this server' })
    const local = within(status).getByText('admin.localhost').closest('li')!
    await waitFor(() => expect(local).toHaveTextContent('Reachable'))
    expect(local).not.toHaveTextContent('Checking…')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('adminHosts', { hosts: ['admin.example.org', '203.0.113.5', 'admin.localhost'] }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
  })

  it('beside the bundled server, never adds the mail host setup runs on', async () => {
    openOn('https://mail.example.org/')
    needsSetup('hosts')
    renderApp('/')
    const list = await screen.findByRole('region', { name: 'Admin app addresses' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(1)
    expect(list).toHaveTextContent('admin.example.org')
  })

  it('asks before leaving out the host in use', async () => {
    const user = setup()
    openOn('https://203.0.113.5/')
    needsSetup('hosts', { bundled: false })
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Remove 203.0.113.5' }))
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Leave out 203.0.113.5?' })
    expect(putSetting).not.toHaveBeenCalledWith('adminHosts', expect.anything())
    await user.click(within(dialog).getByRole('button', { name: 'Leave out' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('adminHosts', { hosts: ['admin.example.org'] }))
  })
})

describe('Setup: ready', () => {
  it('lists the admin addresses and the mail server, every step done, and opens the admin app signed in at the first that answers', async () => {
    const user = setup()
    openOn('https://203.0.113.5/')
    needsSetup('hosts', { bundled: false })
    vi.mocked(getSettings).mockResolvedValue(
      settings({ mailServers: { value: { default: { imap: { host: 'imap.example.net', port: 993, tls: 'tls' }, smtp: { host: 'smtp.example.net', port: 465, tls: 'tls' }, sieve: null }, domains: [] }, source: 'dashboard', fileSet: false } }),
    )
    // admin.example.org doesn't answer yet; the page's own address does.
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => (String(url).includes('admin.example.org') ? Promise.reject(new TypeError('Failed to fetch')) : new Response(null))),
    )
    vi.mocked(handoff).mockResolvedValue({ url: 'https://panel.example.org/api/v1/auth/handoff?token=t' })
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Remove 203.0.113.5' }))
    await user.type(screen.getByRole('combobox', { name: 'Admin app addresses' }), 'panel.example.org{Enter}')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Leave out' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'admin.example.org' })).toHaveAttribute('href', 'https://admin.example.org/')
    expect(screen.getByRole('link', { name: 'panel.example.org' })).toHaveAttribute('href', 'https://panel.example.org/')
    expect(await screen.findByText('imap.example.net')).toBeInTheDocument()
    expect(screen.queryByText('Two-factor')).not.toBeInTheDocument()
    for (const step of within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')) {
      expect(step.textContent).toMatch(/, done$/)
    }
    await waitFor(() => expect(screen.getByText('panel.example.org').closest('li')!).toHaveTextContent('Reachable'))
    await user.click(screen.getByRole('button', { name: 'Open admin app' }))
    await waitFor(() => expect(handoff).toHaveBeenCalledWith('panel.example.org'))
  })
})
