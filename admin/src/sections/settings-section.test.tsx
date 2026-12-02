/**
 * Settings: each card's source, Save once changed, Reset only for what was set here; what an empty list
 * means; the mail server dialog's Test and Find; the sender without sign-in; the admin app's addresses
 * kept on the host in use, their records and their reach; the keys.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  checkAdminHosts,
  findMailServer,
  getSettings,
  listDomains,
  listKeys,
  putSetting,
  resetSetting,
  rotateKeys,
  testMailServer,
} from '@imapio/api'
import type { MailServer, OperatorSettingKey, OperatorSettings } from '@imapio/api/types'
import { domain, externalAccounts, openOn, renderPage } from '@/test-render'
import { AccessSettingsSection, AdminAppSettingsSection, MailSettingsSection } from '@/sections/settings-section'
import { KeysSection } from '@/sections/keys-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

const SERVER: MailServer = {
  imap: { host: 'imap.example.net', port: 993, tls: 'tls' },
  smtp: { host: 'smtp.example.net', port: 465, tls: 'tls' },
  sieve: null,
}

function settings(): OperatorSettings {
  return {
    signIn: { value: { allow: ['example.org'], block: [] }, source: 'file', fileSet: true },
    addAccount: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    assistants: { value: { enabled: true, allow: [], block: [] }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [{ domain: 'example.net', server: SERVER }] }, source: 'dashboard', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'file', fileSet: true },
    systemMail: {
      value: { address: 'imapio@example.org', smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' }, username: 'imapio@example.org', passwordSet: true },
      source: 'dashboard',
      fileSet: true,
    },
    adminHosts: { value: { hosts: ['admin.example.org'] }, source: 'dashboard', fileSet: false },
    externalAccounts: externalAccounts(),
  }
}

// Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

/** Saving answers the value as set in the dashboard. */
function savesAsDashboard() {
  vi.mocked(putSetting).mockImplementation(async (_key: OperatorSettingKey, value: unknown) => ({ value, source: 'dashboard', fileSet: false }) as never)
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  openOn('https://admin.example.org/settings')
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(getSettings).mockResolvedValue(settings())
  vi.mocked(listKeys).mockResolvedValue({ keys: [{ id: 'k2', createdAt: '2026-11-30T10:00:00Z', active: true }, { id: 'k1', createdAt: '2026-01-01T10:00:00Z', active: false }], resealing: false, resealFailed: false })
  vi.mocked(checkAdminHosts).mockResolvedValue([{ host: 'admin.example.org', ok: true, addresses: ['203.0.113.10'] }])
  // Whether an admin host reaches this server is asked of the host itself.
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null)))
  savesAsDashboard()
})

afterEach(() => {
  vi.unstubAllGlobals()
  openOn('http://localhost:3000/')
})

const PAGES = { access: AccessSettingsSection, mail: MailSettingsSection, adminApp: AdminAppSettingsSection, keys: KeysSection }

/** One Settings page, or all of them one after another. */
function render({ bundled = false, page }: { bundled?: boolean; page?: keyof typeof PAGES } = {}) {
  const shown = page === undefined ? Object.values(PAGES) : [PAGES[page]]
  return renderPage(
    <>
      {shown.map((Page, index) => (
        <Page key={index} />
      ))}
    </>,
    '/settings',
    { bundled, app: { publicAddresses: { ipv4: '203.0.113.10', ipv6: null } } },
  )
}

function card(name: string) {
  return screen.findByRole('region', { name })
}

describe('Settings: the cards', () => {
  it('puts the cards on the Access, Mail and Admin app pages', async () => {
    for (const [page, title, cards] of [
      ['access', 'Access', ['Who may sign in', 'Accounts people may add', 'Assistants']],
      ['mail', 'Mail', ['Webmail address', 'Emails Imapio sends', 'Mail servers']],
      ['adminApp', 'Admin app', ['Addresses']],
    ] as const) {
      const { unmount } = render({ page })
      expect(await screen.findByRole('heading', { level: 1, name: title })).toBeInTheDocument()
      for (const name of cards) expect(await screen.findByRole('region', { name })).toBeInTheDocument()
      unmount()
    }
  })

  it('says where each value comes from', async () => {
    render()
    expect(within(await card('Who may sign in')).getByText('Set in the server file')).toBeInTheDocument()
    expect(within(await card('Accounts people may add')).getByText('Default')).toBeInTheDocument()
    expect(within(await card('Emails Imapio sends')).getByText('Set in the dashboard')).toBeInTheDocument()
  })

  it('shows an empty list as Any account, and a list with entries as Only these with them', async () => {
    render()
    const addAccount = await card('Accounts people may add')
    expect(within(addAccount).getByRole('radio', { name: 'Any account' })).toBeChecked()
    expect(within(addAccount).getByRole('button', { name: 'Add exceptions' })).toBeInTheDocument()
    const signIn = await card('Who may sign in')
    expect(within(signIn).getByRole('radio', { name: 'Only these' })).toBeChecked()
    expect(within(signIn).getByRole('list', { name: 'Addresses and domains, Who may sign in' })).toHaveTextContent('example.org')
  })

  it('enables Save only once the card changed, then saves its value', async () => {
    const user = setup()
    render()
    const unchanged = within(await card('Accounts people may add')).getByRole('button', { name: 'Save' })
    expect(unchanged).toHaveAttribute('aria-disabled', 'true')
    expect(unchanged).toHaveAccessibleDescription('No changes')
    // The file's value, unchanged, is taken over rather than saved.
    const signIn = await card('Who may sign in')
    expect(within(signIn).getByRole('button', { name: 'Set here' })).toBeInTheDocument()
    await user.type(within(signIn).getByRole('textbox', { name: 'Add to Addresses and domains, Who may sign in' }), 'example.net{Enter}')
    const save = within(signIn).getByRole('button', { name: 'Save' })
    expect(save).not.toHaveAttribute('aria-disabled')
    await user.click(save)
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('signIn', { allow: ['example.org', 'example.net'], block: [] }))
    // The card shows the saved value as set here.
    await waitFor(async () => expect(within(await card('Who may sign in')).getByText('Set in the dashboard')).toBeInTheDocument())
  })

  it('refuses an entry that is not a domain, a *.domain or an address', async () => {
    const user = setup()
    render()
    const signIn = await card('Who may sign in')
    await user.click(within(signIn).getByRole('button', { name: 'Add exceptions' }))
    await user.type(within(signIn).getByRole('textbox', { name: 'Add to Except, Who may sign in' }), 'not_a_domain{Enter}')
    expect(within(signIn).getByRole('alert')).toHaveTextContent('Use a domain, *.domain or an address.')
    expect(within(signIn).queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })

  it('offers the card’s menu disabled, with the reason, for a value not set here', async () => {
    render()
    const fromFile = within(await card('Who may sign in')).getByRole('button', { name: 'Actions for Who may sign in' })
    expect(fromFile).toHaveAttribute('aria-disabled', 'true')
    expect(fromFile).toHaveAccessibleDescription("Nothing to reset: already the server file's value")
    const asDefault = within(await card('Accounts people may add')).getByRole('button', { name: 'Actions for Accounts people may add' })
    expect(asDefault).toHaveAttribute('aria-disabled', 'true')
    expect(asDefault).toHaveAccessibleDescription('Nothing to reset: already the default')
  })

  it('names what a dashboard value resets to: the server file’s value, or the default', async () => {
    const user = setup()
    render()
    await user.click(within(await card('Emails Imapio sends')).getByRole('button', { name: 'Actions for Emails Imapio sends' }))
    expect(await screen.findByRole('menuitem', { name: "Use the server file's value" })).not.toHaveAttribute('aria-disabled')
    await user.keyboard('{Escape}')
    await user.click(within(await card('Addresses')).getByRole('button', { name: 'Actions for Addresses' }))
    expect(await screen.findByRole('menuitem', { name: 'Reset to default' })).not.toHaveAttribute('aria-disabled')
  })

  it('resets a value set here after asking, showing the file’s or the default value again', async () => {
    const user = setup()
    vi.mocked(resetSetting).mockResolvedValue(undefined)
    render()
    const sender = await card('Emails Imapio sends')
    await user.click(within(sender).getByRole('button', { name: 'Actions for Emails Imapio sends' }))
    await user.click(await screen.findByRole('menuitem', { name: "Use the server file's value" }))
    const dialog = await screen.findByRole('alertdialog', { name: "Use the server file's value for Emails Imapio sends?" })
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), systemMail: { ...settings().systemMail, source: 'file' } })
    await user.click(within(dialog).getByRole('button', { name: "Use the server file's value" }))
    await waitFor(() => expect(resetSetting).toHaveBeenCalledWith('systemMail'))
    expect(await within(await card('Emails Imapio sends')).findByText('Set in the server file')).toBeInTheDocument()
  })

  it('turns assistants off, their lists then not editable', async () => {
    const user = setup()
    render()
    const assistants = await card('Assistants')
    await user.click(within(assistants).getByRole('switch', { name: 'Let assistants connect' }))
    expect(within(assistants).getByRole('textbox', { name: 'Add to Allow, Assistants' })).toBeDisabled()
    await user.click(within(assistants).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('assistants', { enabled: false, allow: [], block: [] }))
  })
})

describe('Settings: mail servers', () => {
  it('is titled for other domains beside the bundled server', async () => {
    render({ bundled: true })
    expect(await card('Mail servers for other domains')).toBeInTheDocument()
  })

  it('finds the default servers by a domain, tested, and saves them', async () => {
    const user = setup()
    vi.mocked(findMailServer).mockResolvedValue(SERVER)
    render()
    const mail = await card('Mail servers')
    await user.click(within(mail).getByRole('button', { name: 'Set up mail servers for Any other domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for any other domain' })
    await user.type(within(dialog).getByLabelText('Find from domain'), 'example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Find' }))
    await waitFor(() => expect(findMailServer).toHaveBeenCalledWith('example.net'))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('All servers answer.')
    expect(within(within(dialog).getByRole('group', { name: 'IMAP' })).getByLabelText('Host')).toHaveValue('imap.example.net')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('mailServers', { default: SERVER, domains: [{ domain: 'example.net', server: SERVER }] }))
  })

  it('says when Find finds nothing', async () => {
    const user = setup()
    vi.mocked(findMailServer).mockRejectedValue(new ApiError({ status: 404, code: 'not_found', message: 'not found' }))
    render()
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Set up mail servers for Any other domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for any other domain' })
    await user.type(within(dialog).getByLabelText('Find from domain'), 'example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Find' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('No mail server found')
  })

  it('names the server a test could not reach on its fields, and keeps saying so until a test passes', async () => {
    const user = setup()
    vi.mocked(testMailServer).mockResolvedValue({ ok: false, which: 'smtp' })
    render()
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Edit mail servers for example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mail servers for example.net' })
    // Test comes before Save.
    const buttons = within(dialog).getAllByRole('button').map((button) => button.textContent)
    expect(buttons.indexOf('Test')).toBeLessThan(buttons.indexOf('Save'))
    await user.click(within(dialog).getByRole('button', { name: 'Test' }))
    expect(await within(dialog).findByText("The SMTP server can't be reached.")).toBeInTheDocument()
    const smtpHost = within(within(dialog).getByRole('group', { name: 'SMTP' })).getByLabelText('Host')
    expect(smtpHost).toHaveAttribute('aria-invalid', 'true')
    expect(smtpHost).toHaveAccessibleDescription("The SMTP server can't be reached.")
    await user.type(smtpHost, 'x')
    expect(within(dialog).getByText("The SMTP server can't be reached.")).toBeInTheDocument()
    vi.mocked(testMailServer).mockResolvedValue({ ok: true, which: null })
    await user.click(within(dialog).getByRole('button', { name: 'Test' }))
    expect(await within(dialog).findByText('All servers answer.')).toBeInTheDocument()
    expect(within(dialog).queryByText("The SMTP server can't be reached.")).not.toBeInTheDocument()
  })

  it('removes a domain’s servers from its row menu, after asking', async () => {
    const user = setup()
    render()
    await user.click(within(await card('Mail servers')).getByRole('button', { name: 'Actions for example.net' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove the mail servers for example.net?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('mailServers', { default: null, domains: [] }))
  })
})

describe('Settings: the sender and the webmail address', () => {
  it('sends without signing in when the server needs none', async () => {
    const user = setup()
    render()
    const sender = await card('Emails Imapio sends')
    expect(within(sender).getByText('Password saved')).toBeInTheDocument()
    await user.click(within(sender).getByRole('radio', { name: 'No sign-in' }))
    expect(within(sender).queryByLabelText('Username')).not.toBeInTheDocument()
    await user.click(within(sender).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(putSetting).toHaveBeenCalledWith('systemMail', {
        address: 'imapio@example.org',
        smtp: { host: 'smtp.example.org', port: 587, tls: 'starttls' },
        username: '',
        password: '',
      }),
    )
  })

  it('takes the file’s webmail address over as it is', async () => {
    const user = setup()
    render()
    const webmail = await card('Webmail address')
    await user.click(within(webmail).getByRole('button', { name: 'Set here' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('webmail', { url: 'https://mail.example.org' }))
  })

  it('refuses a webmail address that is not https, focusing the field', async () => {
    const user = setup()
    render()
    const webmail = await card('Webmail address')
    const field = within(webmail).getByLabelText('Address')
    await user.clear(field)
    await user.type(field, 'http://mail.example.org')
    await user.click(within(webmail).getByRole('button', { name: 'Save' }))
    expect(within(webmail).getByRole('alert')).toHaveTextContent('Use an https:// address.')
    expect(field).toHaveFocus()
    expect(putSetting).not.toHaveBeenCalled()
  })
})

describe('Settings: the admin app’s addresses', () => {
  it('tags the host in use and asks before saving a list without it', async () => {
    const user = setup()
    render()
    const hosts = await card('Addresses')
    expect(within(hosts).getByRole('list', { name: 'Addresses' })).toHaveTextContent('admin.example.orgThis page')
    await user.type(within(hosts).getByRole('textbox', { name: 'Add to Addresses' }), 'panel.example.org{Enter}')
    await user.click(within(hosts).getByRole('button', { name: 'Remove admin.example.org' }))
    await user.click(within(hosts).getByRole('button', { name: 'Save' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Leave out admin.example.org?' })
    expect(dialog).toHaveTextContent('Stops opening the admin app on admin.example.org.')
    expect(putSetting).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Leave out' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledWith('adminHosts', { hosts: ['panel.example.org'] }))
  })

  it('refuses to save an empty list, saying why', async () => {
    const user = setup()
    render()
    const hosts = await card('Addresses')
    await user.click(within(hosts).getByRole('button', { name: 'Remove admin.example.org' }))
    const save = within(hosts).getByRole('button', { name: 'Save' })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription('Add an address')
  })

  it('shows the records a new name needs, from the server’s public address, never for a private name or the host in use', async () => {
    const user = setup()
    render()
    const hosts = await card('Addresses')
    await user.type(within(hosts).getByRole('textbox', { name: 'Add to Addresses' }), 'panel.example.org admin.localhost{Enter}')
    const records = within(hosts).getByRole('region', { name: 'DNS records' })
    expect(within(records).getAllByRole('listitem')).toHaveLength(1)
    expect(records).toHaveTextContent('panel.example.org')
    expect(records).toHaveTextContent('203.0.113.10')
    expect(records).not.toHaveTextContent('localhost')
  })

  it('shows each saved host’s DNS and whether it reaches this server', async () => {
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), adminHosts: { value: { hosts: ['admin.example.org', 'panel.example.org'] }, source: 'dashboard', fileSet: false } })
    vi.mocked(checkAdminHosts).mockResolvedValue([
      { host: 'admin.example.org', ok: true, addresses: ['203.0.113.10'] },
      { host: 'panel.example.org', ok: false, addresses: ['198.51.100.1'] },
    ])
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url.includes('panel.example.org')) throw new TypeError('Failed to fetch')
        return new Response(null)
      }),
    )
    render()
    const status = within(await card('Addresses')).getByRole('region', { name: 'Reaches this server' })
    const rows = within(status).getAllByRole('listitem')
    await waitFor(() => expect(rows[0]).toHaveTextContent('Points here'))
    await waitFor(() => expect(rows[0]).toHaveTextContent('Reachable'))
    await waitFor(() => expect(rows[1]).toHaveTextContent('Points elsewhere198.51.100.1'))
    await waitFor(() => expect(rows[1]).toHaveTextContent('Not reachable yet'))
    expect(checkAdminHosts).toHaveBeenCalledWith(['admin.example.org', 'panel.example.org'])
  })
})

describe('Settings: keys', () => {
  it('lists the keys by when they were made, the active one marked', async () => {
    render({ page: 'keys' })
    const keys = document.body
    const list = await within(keys).findByRole('list', { name: 'Keys' })
    const items = within(list).getAllByRole('listitem')
    expect(items[0]).toHaveTextContent(/Added.*k2.*Active/)
    expect(items[1]).toHaveTextContent(/Added.*k1.*Older/)
  })

  it('rotates after a confirm that says what happens to stored secrets', async () => {
    const user = setup()
    vi.mocked(rotateKeys).mockResolvedValue(undefined)
    render({ page: 'keys' })
    const keys = document.body
    await within(keys).findByRole('list', { name: 'Keys' })
    await user.click(within(keys).getByRole('button', { name: 'Rotate' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Rotate the keys?' })
    expect(dialog).toHaveTextContent('Stored secrets are resealed with the new key; the old key stays until then. Back up the keyset afterwards')
    expect(rotateKeys).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Rotate' }))
    await waitFor(() => expect(rotateKeys).toHaveBeenCalled())
    await waitFor(() => expect(listKeys).toHaveBeenCalledTimes(2))
  })

  it('offers Rotate disabled while secrets are being resealed', async () => {
    vi.mocked(listKeys).mockResolvedValue({ keys: [{ id: 'k2', createdAt: '2026-11-30T10:00:00Z', active: true }], resealing: true, resealFailed: false })
    render({ page: 'keys' })
    const keys = document.body
    await within(keys).findByRole('list', { name: 'Keys' })
    const rotate = within(keys).getByRole('button', { name: 'Rotate' })
    expect(rotate).toHaveAttribute('aria-disabled', 'true')
    expect(rotate).toHaveAccessibleDescription('Resealing must finish first')
  })
})
