/**
 * Setup in the browser, every screen: the code, the mail server (bundled, found by domain, or by its
 * addresses, the unreachable one named and focused), the first administrator, who may sign in, the
 * admin app's addresses and their records, the brand, two-factor and Finish, then Ready. Someone else
 * finishing first sends this one to sign in.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  enrollTwoFactor,
  enterSetupCode,
  finishSetup,
  createBrand,
  listBrands,
  getSession,
  getSettings,
  getSetup,
  listAccounts,
  putSetting,
  setBrandAssignments,
  setupAdministrator,
  setupServer,
  verifyAction,
  verifyTwoFactor,
} from '@imapio/api'
import type { OperatorSettings, SetupState } from '@imapio/api/types'
import { currentUrl, openOn, renderApp } from '@/test-render'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))
// jsdom has no canvas to draw the QR code on.
vi.mock('qrcode', () => ({ default: { toDataURL: async () => 'data:image/png;base64,' } }))

const CODE = 'ABCD-EFGH-JKLM-NPQR-STUV-WXYZ'
const ADDRESSES = { ipv4: '198.51.100.20', ipv6: null }

function settings(rest: Partial<OperatorSettings> = {}): OperatorSettings {
  return {
    signIn: { value: { allow: [], block: ['spam.example.com'] }, source: 'default', fileSet: false },
    addAccount: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    assistants: { value: { enabled: true, allow: [], block: [] }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [] }, source: 'default', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'file', fileSet: true },
    systemMail: { value: { address: '', smtp: { host: '', port: 587, tls: 'starttls' }, username: '', passwordSet: false }, source: 'default', fileSet: false },
    adminHosts: { value: { hosts: [] }, source: 'default', fileSet: false },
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
    renderApp('/mailboxes')
    expect(await heading()).toHaveTextContent('Set up')
    const field = screen.getByLabelText('Setup code')
    expect(field).toHaveAccessibleDescription("In the install's output or the server log")
    const steps = within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')
    expect(steps).toHaveLength(6)
    for (const step of steps) {
      expect(step).not.toHaveAttribute('aria-current')
      expect(step.textContent).not.toMatch(/done/)
    }
    expect(screen.queryByRole('navigation', { name: 'Administration' })).not.toBeInTheDocument()
  })

  it('takes the code from the setup link and takes it out of the address', async () => {
    needsSetup('code')
    renderApp(`/?code=${CODE.toLowerCase().replaceAll('-', '')}`)
    expect(await screen.findByLabelText('Setup code')).toHaveValue(CODE)
    await waitFor(() => expect(currentUrl().searchParams.has('code')).toBe(false))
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
    renderApp(`/?code=${CODE}`)
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong setup code.')
    expect(screen.getByLabelText('Setup code')).toHaveFocus()
  })

  it('sends to sign-in when someone else finished setup first', async () => {
    const user = setup()
    needsSetup('code')
    vi.mocked(enterSetupCode).mockRejectedValue(new ApiError({ status: 409, code: 'setup_done', message: 'done' }))
    renderApp(`/?code=${CODE}`)
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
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
    await user.click(await screen.findByRole('button', { name: 'Server addresses' }))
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
    expect(await screen.findByRole('heading', { level: 1, name: 'Who may sign in' })).toBeInTheDocument()
    // The administrator's own domain is allowed to start with; the blocked entries already set stay.
    expect(await screen.findByRole('list', { name: 'Allow' })).toHaveTextContent('example.org')
    expect(screen.getByRole('list', { name: 'Block' })).toHaveTextContent('spam.example.com')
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

describe('Setup: who may sign in', () => {
  it('saves the allow list, starting with the administrator’s domain', async () => {
    const user = setup()
    needsSetup('signin')
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('signIn', { allow: ['example.org'], block: ['spam.example.com'] }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Admin app addresses' })).toBeInTheDocument()
  })
})

describe('Setup: the admin app’s addresses', () => {
  it('suggests admin.<domain>, keeps the host in use, and shows its records from the server’s public address', async () => {
    const user = setup()
    openOn('https://203.0.113.5/')
    needsSetup('hosts', { bundled: false })
    renderApp('/')
    const list = await screen.findByRole('list', { name: 'Hosts' })
    expect(list).toHaveTextContent('admin.example.org')
    expect(list).toHaveTextContent('203.0.113.5This page')
    const records = screen.getByRole('region', { name: 'DNS records' })
    expect(within(records).getAllByRole('listitem')).toHaveLength(1)
    expect(records).toHaveTextContent('A')
    expect(records).toHaveTextContent('admin.example.org')
    expect(records).toHaveTextContent('198.51.100.20')
    // A name no public record can point here gets none, and nothing points at localhost.
    await user.type(screen.getByRole('textbox', { name: 'Hosts' }), 'admin.localhost{Enter}')
    expect(within(records).getAllByRole('listitem')).toHaveLength(1)
    expect(records).not.toHaveTextContent('localhost')
    expect(records).not.toHaveTextContent('CNAME')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('adminHosts', { hosts: ['admin.example.org', '203.0.113.5', 'admin.localhost'] }))
  })

  it('beside the bundled server, never adds the mail host setup runs on', async () => {
    openOn('https://mail.example.org/')
    needsSetup('hosts')
    renderApp('/')
    const list = await screen.findByRole('list', { name: 'Hosts' })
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

describe('Setup: the brand', () => {
  it('saves a name without an accent, which is optional', async () => {
    const user = setup()
    needsSetup('brand')
    vi.mocked(listBrands).mockResolvedValue([])
    vi.mocked(createBrand).mockResolvedValue({ id: 'b1', name: 'Example', accent: null, accentDark: null, radius: null, logoUrl: null, logoDarkUrl: null, iconUrl: null, faviconUrl: null, language: null, hosts: [], domains: [], users: [] })
    vi.mocked(setBrandAssignments).mockResolvedValue({ id: 'b1', name: 'Example', accent: null, accentDark: null, radius: null, logoUrl: null, logoDarkUrl: null, iconUrl: null, faviconUrl: null, language: null, hosts: [], domains: ['example.org'], users: [] })
    renderApp('/')
    await user.type(await screen.findByLabelText('Name'), 'Example')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(createBrand).toHaveBeenCalledWith({ name: 'Example', accent: '' }, {}))
    await waitFor(() => expect(setBrandAssignments).toHaveBeenCalledWith('b1', { hosts: [], domains: ['example.org'], users: [] }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Two-factor' })).toBeInTheDocument()
  })

  it('can be skipped', async () => {
    const user = setup()
    needsSetup('brand')
    vi.mocked(listBrands).mockResolvedValue([])
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Two-factor' })).toBeInTheDocument()
    expect(createBrand).not.toHaveBeenCalled()
  })

  it('shows a load error rather than starting empty over a brand it couldn’t read', async () => {
    needsSetup('brand')
    vi.mocked(listBrands).mockRejectedValue(new ApiError({ status: 500, code: 'internal_error', message: 'internal' }))
    renderApp('/')
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
  })
})

describe('Setup: finishing', () => {
  const HOSTS = settings({ adminHosts: { value: { hosts: ['admin.example.org'] }, source: 'dashboard', fileSet: false } })

  it('asks before finishing when no admin address reaches this server yet', async () => {
    const user = setup()
    needsSetup('done')
    vi.mocked(getSettings).mockResolvedValue(HOSTS)
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))))
    vi.mocked(finishSetup).mockResolvedValue(undefined)
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Finish setup?' })
    expect(dialog).toHaveTextContent('Not reachable yet: admin.example.org')
    expect(finishSetup).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Finish' }))
    await waitFor(() => expect(finishSetup).toHaveBeenCalled())
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
  })

  it('ends on Ready: the admin addresses as links, the webmail, the mail server and two-factor', async () => {
    const user = setup()
    needsSetup('done')
    vi.mocked(getSettings).mockResolvedValue(HOSTS)
    vi.mocked(finishSetup).mockResolvedValue(undefined)
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'admin.example.org' })).toHaveAttribute('href', 'http://admin.example.org:3000/')
    expect(screen.getByRole('link', { name: 'https://mail.example.org' })).toBeInTheDocument()
    expect(screen.getByText('Mail server on this machine')).toBeInTheDocument()
    const twoFactor = screen.getByText('Two-factor').closest('div')!
    expect(twoFactor).toHaveTextContent('Off')
    // Every step is done.
    for (const step of within(screen.getByRole('list', { name: 'Setup steps' })).getAllByRole('listitem')) {
      expect(step.textContent).toMatch(/, done$/)
    }
    expect(screen.getByRole('button', { name: 'Open admin app' })).toBeInTheDocument()
  })

  it('sends to sign-in when someone else finished first', async () => {
    const user = setup()
    needsSetup('done')
    vi.mocked(getSettings).mockResolvedValue(HOSTS)
    vi.mocked(finishSetup).mockRejectedValue(new ApiError({ status: 409, code: 'setup_done', message: 'done' }))
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/login'))
  })

  it('turns two-factor on: the password again after a reload, the app’s code, then the recovery codes to keep', async () => {
    const user = setup()
    needsSetup('done')
    vi.mocked(getSettings).mockResolvedValue(HOSTS)
    vi.mocked(verifyAction).mockRejectedValueOnce(new ApiError({ status: 401, code: 'invalid_password', message: 'wrong' })).mockResolvedValue('grant')
    vi.mocked(enrollTwoFactor).mockResolvedValue({ provisioningUri: 'otpauth://totp/Imapio:alice@example.org?secret=JBSWY3DPEHPK3PXP&issuer=Imapio' })
    vi.mocked(verifyTwoFactor).mockResolvedValue({ recoveryCodes: ['aaaa-1111', 'bbbb-2222'] })
    vi.mocked(finishSetup).mockResolvedValue(undefined)
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Set up' }))

    const password = await screen.findByLabelText('Password')
    await user.type(password, 'wrong{Enter}')
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong password')
    await user.clear(password)
    await user.type(password, 'correct horse{Enter}')
    await waitFor(() => expect(verifyAction).toHaveBeenLastCalledWith('two_factor_on', 'password', 'correct horse'))

    expect(await screen.findByText('JBSWY3DPEHPK3PXP')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Code from the app'), '123456')
    await user.click(screen.getByRole('button', { name: 'Turn on' }))
    await waitFor(() => expect(verifyTwoFactor).toHaveBeenCalledWith('123456'))

    expect(await screen.findByText('aaaa-1111')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copy recovery codes' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Download recovery codes' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Finish' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Ready' })).toBeInTheDocument()
    expect(screen.getByText('Two-factor').closest('div')!).toHaveTextContent('On')
  })
})
