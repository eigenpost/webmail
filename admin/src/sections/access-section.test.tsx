/**
 * Accounts: two questions, who can sign in and what they can add, with Anyone warned about; under each one list of
 * what differs, an address, a domain or a service by name, added, refused and removed; Microsoft's set-up named
 * while it can't connect; an answer that would refuse the administrator lists them instead; an entry that would is
 * held. Sign-in providers: each provider's set-up, Set up now or Change opening the wizard in a dialog (Change at
 * the paste step); Test, then Save with the refusal on its field; Microsoft's one command ends at Restart, then
 * check; Remove.
 */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, deleteProvider, getSettings, listAccounts, listDomains, listProviders, putProvider, putSetting, testProvider } from '@imapio/api'
import type { AccessSetting, AdminProvider, OperatorSettings } from '@imapio/api/types'
import { ADMIN_ADDRESS, access, domain, externalAccounts, renderPage } from '@/test-render'
import { AccessSection } from '@/sections/access-section'
import { BlocklistSection } from '@/sections/blocklist-section'
import { SignInProvidersSection } from '@/sections/sign-in-providers-section'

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

function sent(): AccessSetting {
  expect(putSetting).toHaveBeenCalledTimes(1)
  expect(vi.mocked(putSetting).mock.calls[0]?.[0]).toBe('access')
  return vi.mocked(putSetting).mock.calls[0]?.[1] as AccessSetting
}

/** Opens a list, ticking it on if it's an allowlist or blocklist not shown yet, and gives its field. */
async function fieldOf(list: string) {
  const user = setup()
  let section = screen.queryByRole('region', { name: list })
  if (section === null) {
    await user.click(await screen.findByRole('checkbox', { name: list }))
    section = await screen.findByRole('region', { name: list })
  }
  const name = /: domain, address or service$/
  const open = within(section).queryByRole('textbox', { name })
  if (open !== null) return open
  await user.click(within(section).getByRole('button', { name: /^Add\b/ }))
  return within(section).getByRole('textbox', { name })
}

/** An entry on a list, by its Remove. */
const removeOf = (name: string) => screen.queryByRole('button', { name: `Remove ${name}` })

describe('Accounts: who may use this webmail', () => {
  beforeEach(() => {
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' }), provider({ provider: 'microsoft' })])
    vi.mocked(putSetting).mockImplementation(async (_key, value) => ({ value, source: 'dashboard', fileSet: false }) as never)
  })

  it('asks who signs in and what they add, warns about Anyone, and lists only what differs', async () => {
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), access: access([{ match: 'alice@example.net', signIn: false, addAccount: true }]) })
    renderPage(<AccessSection />, '/settings/access')
    expect(await screen.findByRole('radio', { name: 'Anyone' })).toBeChecked()
    expect(screen.getByRole('alert')).toHaveTextContent('private network')
    expect(screen.getByRole('radio', { name: 'Any mail account' })).toBeChecked()
    expect(screen.queryByRole('checkbox', { name: /What accounts can they add\?/ })).not.toBeInTheDocument()
    expect(removeOf('Google')).not.toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'Set up now' })).toHaveAttribute('href', '/sign-in-providers#microsoft')
  })

  it('keeps a list through an answer changed and changed back', async () => {
    const user = setup()
    const organization = access([{ match: 'alice@example.net', signIn: true, addAccount: true }])
    organization.value.rules = organization.value.rules.map((rule) => (rule.match === 'own' || rule.match === 'alice@example.net' ? rule : { ...rule, signIn: false }))
    vi.mocked(getSettings).mockResolvedValue({ ...settings(), access: organization })
    renderPage(<AccessSection />, '/settings/access')
    expect(await screen.findByRole('radio', { name: 'Your organization and people you list' })).toBeChecked()
    expect(removeOf('alice@example.net')).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Anyone' }))
    expect(removeOf('alice@example.net')).not.toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Your organization and people you list' }))
    expect(removeOf('alice@example.net')).toBeInTheDocument()
  })

  it('lets only your organization sign in and add, everything else following', async () => {
    const user = setup()
    renderPage(<AccessSection />, '/settings/access')
    await user.click(await screen.findByRole('radio', { name: 'Only mailboxes in your organization' }))
    await user.click(screen.getByRole('radio', { name: 'People in your organization' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    for (const rule of sent().rules) {
      const own = rule.match === 'own'
      expect({ signIn: rule.signIn, addAccount: rule.addAccount }).toEqual({ signIn: own, addAccount: own })
    }
  })

  it('lists the administrator when only listed people may sign in, saying so', async () => {
    const user = setup()
    vi.mocked(listDomains).mockResolvedValue([domain('example.com')])
    vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: ADMIN_ADDRESS, address: ADMIN_ADDRESS, isPrimary: true, credentialStatus: 'ok' }])
    renderPage(<AccessSection />, '/settings/access')
    await user.click(await screen.findByRole('radio', { name: 'Only people you list' }))
    expect(await screen.findByRole('status')).toHaveTextContent(`${ADMIN_ADDRESS} was added to the list`)
    expect(screen.getByRole('region', { name: 'Who can sign in? People you list' })).toBeInTheDocument()
    expect(removeOf(ADMIN_ADDRESS)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sent().rules.map((rule) => rule.match).slice(-2)).toEqual([ADMIN_ADDRESS, '*'])
  })

})

describe('Blocklist', () => {
  it('blocks an address or a service by name, refuses one twice, removes it, and saves the rules unchanged', async () => {
    const user = setup()
    renderPage(<BlocklistSection />, '/settings/blocklist')
    await screen.findByRole('region', { name: 'Blocked' })
    const field = await fieldOf('Blocked')
    await user.type(field, 'Example.NET{Enter}')
    expect(removeOf('example.net')).toBeInTheDocument()
    await user.type(field, 'example.net{Enter}')
    expect(screen.getAllByRole('alert').at(-1)).toHaveTextContent('Already in the list')
    await user.clear(field)
    await user.type(field, 'google{Enter}')
    expect(removeOf('Google')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalled())
    expect(sent().blocklist).toEqual(['example.net', 'service:google'])
    expect(sent().rules).toEqual(access().value.rules)
    await user.click(removeOf('example.net') as HTMLElement)
    expect(removeOf('example.net')).not.toBeInTheDocument()
  })

  it('holds an entry that would sign the administrator out, saying so', async () => {
    const user = setup()
    vi.mocked(listAccounts).mockResolvedValue([{ id: 'a1', imapUsername: ADMIN_ADDRESS, address: ADMIN_ADDRESS, isPrimary: true, credentialStatus: 'ok' }])
    renderPage(<BlocklistSection />, '/settings/blocklist')
    await screen.findByRole('region', { name: 'Blocked' })
    await user.type(await fieldOf('Blocked'), `${ADMIN_ADDRESS}{Enter}`)
    expect(await screen.findByText(`This would sign you out (${ADMIN_ADDRESS})`)).toBeInTheDocument()
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription('This would sign you out')
  })
})

describe('Accounts: Google and Microsoft sign-in', () => {
  it('offers Set up now for a provider not set up; one the server lacks shows it disabled, with why', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' })])
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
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
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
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
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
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
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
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
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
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
    renderPage(<SignInProvidersSection />, '/sign-in-providers')
    await open('Microsoft')
    expect(within(card('Microsoft')).queryByRole('button', { name: 'Remove…' })).not.toBeInTheDocument()

    await open('Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Google sign-in settings?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(deleteProvider).toHaveBeenCalledWith('google'))
  })
})
