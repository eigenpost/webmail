/**
 * Accounts: one card of rows, each with a Sign in and an Add switch, saved together; "Only your domains can sign
 * in"; the smaller services following Everything else; Microsoft held off until set up; addresses and domains added
 * and removed; a change that would sign the administrator out held.
 * Google's and Microsoft's rows hold their sign-in set-up, Set up now or Change opening the wizard in a dialog
 * (Change at the paste step); Test, then Save with the refusal on its field; Microsoft's one command ends at
 * Restart, then check; Remove.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, deleteProvider, getSettings, listAccounts, listDomains, listProviders, putProvider, putSetting, testProvider } from '@imapio/api'
import type { AccessSetting, AdminProvider, OperatorSettings } from '@imapio/api/types'
import { ADMIN_ADDRESS, access, domain, externalAccounts, renderPage } from '@/test-render'
import { AccountsSection } from '@/sections/accounts-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function provider(rest: Partial<AdminProvider> & Pick<AdminProvider, 'provider'>): AdminProvider {
  return {
    configured: false,
    source: 'none',
    clientId: null,
    tenant: null,
    secretSetAt: null,
    redirectUris: ['https://admin.example.org/api/v1/auth/oauth/callback'],
    consoleUrl: 'https://console.example.com',
    ...rest,
  }
}

function settings(): OperatorSettings {
  return {
    signIn: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    addAccount: { value: { allow: [], block: [] }, source: 'default', fileSet: false },
    assistants: { value: { enabled: true, allow: [], block: [] }, source: 'default', fileSet: false },
    mailServers: { value: { default: null, domains: [] }, source: 'default', fileSet: false },
    webmail: { value: { url: 'https://mail.example.org' }, source: 'default', fileSet: false },
    systemMail: { value: { address: '', smtp: { host: '', port: 587, tls: 'starttls' }, username: '', passwordSet: false }, source: 'default', fileSet: false },
    adminHosts: { value: { hosts: [] }, source: 'default', fileSet: false },
    externalAccounts: externalAccounts(),
    access: access(),
  }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(getSettings).mockResolvedValue(settings())
})

/** A provider's sign-in set-up, on its row. */
function card(name: string) {
  return screen.getByRole('group', { name: `${name} sign-in page` })
}

/** Waits for a provider's set-up to show on its row. */
async function open(name: string) {
  return screen.findByRole('group', { name: `${name} sign-in page` })
}

/** The row named `row`'s Sign in or Add switch. */
function choiceOf(row: string) {
  return screen.getByRole('radiogroup', { name: row })
}

function option(row: string, choice: 'Sign in' | 'Add' | 'Off') {
  return within(choiceOf(row)).getByRole('radio', { name: choice })
}

function sent(): AccessSetting {
  expect(putSetting).toHaveBeenCalledTimes(1)
  expect(vi.mocked(putSetting).mock.calls[0]?.[0]).toBe('access')
  return vi.mocked(putSetting).mock.calls[0]?.[1] as AccessSetting
}

describe('Accounts: who may use this webmail', () => {
  beforeEach(() => {
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' }), provider({ provider: 'microsoft' })])
    vi.mocked(putSetting).mockImplementation(async (_key, value) => ({ value, source: 'dashboard', fileSet: false }) as never)
  })

  it('shows each row with its choice; your domains have none, and Microsoft is held off until set up', async () => {
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), access: access([{ match: 'alice@example.net', signIn: false, addAccount: true }]) })
    renderPage(<AccountsSection />, '/accounts')
    await screen.findByRole('region', { name: 'Who may use this webmail' })
    expect(screen.queryByRole('radiogroup', { name: 'Your domains' })).not.toBeInTheDocument()
    expect(option('alice@example.net', 'Add')).toHaveAttribute('aria-checked', 'true')
    expect(option('Everything else', 'Sign in')).toBeInTheDocument()
    await open('Microsoft')
    expect(option('Microsoft', 'Off')).toHaveAttribute('aria-checked', 'true')
    expect(option('Microsoft', 'Add')).toBeDisabled()
    expect(choiceOf('Microsoft')).toHaveAccessibleDescription('Needs Microsoft sign-in.')
    expect(option('Google', 'Sign in')).toHaveAttribute('aria-checked', 'true')
  })

  it('saves a changed row with every rule', async () => {
    const user = setup()
    renderPage(<AccountsSection />, '/accounts')
    await screen.findByRole('region', { name: 'Who may use this webmail' })
    await user.click(option('Google', 'Add'))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    const expected = access().value.rules.map((rule) => (rule.match === 'service:google' ? { ...rule, signIn: false } : rule))
    expect(sent()).toEqual({ rules: expected, domains: [] })
  })

  it('lets only your domains sign in, and the smaller services follow Everything else', async () => {
    const user = setup()
    renderPage(<AccountsSection />, '/accounts')
    await screen.findByRole('region', { name: 'Who may use this webmail' })
    await user.click(screen.getByRole('switch', { name: 'Only your domains can sign in' }))
    expect(option('Google', 'Add')).toHaveAttribute('aria-checked', 'true')
    expect(option('Everything else', 'Sign in')).toBeDisabled()
    await user.click(option('Everything else', 'Off'))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    for (const rule of sent().rules) {
      const follows = rule.match === '*' || ['yahoo', 'icloud', 'fastmail', 'zoho', 'aol', 'gmx'].some((service) => rule.match === `service:${service}`)
      expect({ signIn: rule.signIn, addAccount: rule.addAccount }).toEqual({ signIn: rule.match === 'own', addAccount: !follows })
    }
  })

  it('adds an address or domain before everything else, refuses it twice or as your domain, and removes it', async () => {
    const user = setup()
    renderPage(<AccountsSection />, '/accounts')
    const field = await screen.findByRole('textbox', { name: 'Add an address or domain' })
    await user.type(field, 'Example.NET{Enter}')
    expect(option('example.net', 'Sign in')).toHaveAttribute('aria-checked', 'true')
    await user.type(field, 'example.net{Enter}')
    expect(screen.getByRole('alert')).toHaveTextContent('Already in the list')
    await user.clear(field)
    await user.type(field, 'example.org{Enter}')
    expect(screen.getByRole('alert')).toHaveTextContent('Already one of your domains')
    await user.clear(field)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sent().rules.map((rule) => rule.match).slice(-2)).toEqual(['example.net', '*'])
    await user.click(screen.getByRole('button', { name: 'Remove example.net' }))
    expect(screen.queryByRole('radiogroup', { name: 'example.net' })).not.toBeInTheDocument()
  })

  it('holds a change that would sign the administrator out, naming its row', async () => {
    const user = setup()
    vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: ADMIN_ADDRESS, address: ADMIN_ADDRESS, isPrimary: true, credentialStatus: 'ok' }])
    renderPage(<AccountsSection />, '/accounts')
    await screen.findByRole('region', { name: 'Who may use this webmail' })
    await user.type(screen.getByRole('textbox', { name: 'Add an address or domain' }), `${ADMIN_ADDRESS}{Enter}`)
    await user.click(option(ADMIN_ADDRESS, 'Off'))
    await waitFor(() => expect(choiceOf(ADMIN_ADDRESS)).toHaveAccessibleDescription(`This would sign you out (${ADMIN_ADDRESS})`))
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription('This would sign you out')
  })
})

describe('Accounts: Google and Microsoft sign-in', () => {
  it('offers Set up now for a provider not set up; one the server lacks shows it disabled, with why', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' })])
    renderPage(<AccountsSection />, '/accounts')
    await open('Microsoft')
    const microsoft = within(card('Microsoft')).getByRole('button', { name: 'Set up now' })
    expect(microsoft).toHaveAttribute('aria-disabled', 'true')
    expect(microsoft).toHaveAccessibleDescription('Not offered by this server')
    await open('Google')
    expect(within(card('Google')).queryByLabelText('Client ID')).not.toBeInTheDocument()
    await user.click(within(card('Google')).getByRole('button', { name: 'Set up now' }))
    // The wizard opens in a dialog at the first step; someone with a client already goes straight to pasting it.
    const dialog = await screen.findByRole('dialog', { name: 'Set up Google' })
    expect(await within(dialog).findByRole('heading', { name: 'Create or pick a project' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'I already have a client ID and secret' }))
    expect(within(dialog).getByLabelText('Client ID')).toBeInTheDocument()
  })

  it('tests before saving; Test waits for a secret, saying so', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google', source: 'file', configured: true, clientId: 'abc' })])
    vi.mocked(testProvider).mockResolvedValue({ ok: true, problem: null })
    renderPage(<AccountsSection />, '/accounts')
    await open('Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Change' }))
    const dialog = await screen.findByRole('dialog', { name: 'Change Google' })
    const test = await within(dialog).findByRole('button', { name: 'Test' })
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(test).toBeDisabled()
    expect(test).toHaveAccessibleDescription('Enter the client secret')
    await user.type(screen.getByLabelText('Client secret'), 's3cret')
    await user.click(test)
    await waitFor(() => expect(testProvider).toHaveBeenCalledWith('google', { clientId: 'abc', tenant: null, secret: 's3cret' }))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('Works')
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  it('names a refused secret on its field when saving', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google', source: 'file', configured: true, clientId: 'abc' })])
    vi.mocked(testProvider).mockResolvedValue({ ok: true, problem: null })
    vi.mocked(putProvider).mockRejectedValue(new ApiError({ status: 422, code: 'provider_test_failed', message: 'refused', problem: 'secret' }))
    renderPage(<AccountsSection />, '/accounts')
    await open('Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Change' }))
    const dialog = await screen.findByRole('dialog', { name: 'Change Google' })
    await user.type(await within(dialog).findByLabelText('Client secret'), 'wrong')
    await user.click(within(dialog).getByRole('button', { name: 'Test' }))
    await within(dialog).findByRole('status')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent("The secret doesn't match")
    expect(screen.getByLabelText('Client secret')).toHaveAttribute('aria-invalid', 'true')
  })

  it('ends the one-command path at Restart, then check, with no paste step; Check reloads the list', async () => {
    const user = setup()
    vi.mocked(listProviders)
      .mockResolvedValueOnce([provider({ provider: 'microsoft' })])
      .mockResolvedValue([provider({ provider: 'microsoft', source: 'file', configured: true, clientId: 'def', tenant: 'common' })])
    renderPage(<AccountsSection />, '/accounts')
    await open('Microsoft')
    await user.click(within(card('Microsoft')).getByRole('button', { name: 'Set up now' }))
    const dialog = await screen.findByRole('dialog', { name: 'Set up Microsoft' })
    await user.click(within(dialog).getByRole('radio', { name: 'One command' }))
    await user.click(within(dialog).getByRole('button', { name: 'Next' }))
    expect(await within(dialog).findByRole('heading', { name: 'One command' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Next' }))
    expect(await within(dialog).findByRole('heading', { name: 'Restart, then check' })).toBeInTheDocument()
    expect(within(dialog).queryByText('Paste, test and save')).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Check' }))
    expect(await within(dialog).findByText('Ready')).toBeInTheDocument()
    expect(listProviders).toHaveBeenCalledTimes(2)
  })

  it('keeps a stored secret unseen: says when it was set, with Replace', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([
      provider({ provider: 'google', source: 'dashboard', configured: true, clientId: 'abc', secretSetAt: '2026-11-01T10:00:00Z' }),
    ])
    renderPage(<AccountsSection />, '/accounts')
    await open('Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Details' }))
    expect(await screen.findByText(/^Set on /)).toBeInTheDocument()
    await user.click(within(card('Google')).getByRole('button', { name: 'Change' }))
    expect(await screen.findByRole('button', { name: 'Replace' })).toBeInTheDocument()
  })

  it('removes settings made here after asking; offers no Remove for a set-up not made here', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([
      provider({ provider: 'google', source: 'dashboard', configured: true, clientId: 'abc', secretSetAt: '2026-11-01T10:00:00Z' }),
      provider({ provider: 'microsoft', source: 'file', configured: true, clientId: 'def', tenant: 'common', secretSetAt: '2026-11-01T10:00:00Z' }),
    ])
    vi.mocked(deleteProvider).mockResolvedValue(undefined)
    renderPage(<AccountsSection />, '/accounts')
    await open('Microsoft')
    expect(within(card('Microsoft')).queryByRole('button', { name: 'Remove…' })).not.toBeInTheDocument()

    await open('Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Google sign-in settings?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(deleteProvider).toHaveBeenCalledWith('google'))
  })
})
