/** Accounts' outside accounts: every service a row opening its own dialog; Google's and Microsoft's hold their sign-in set-up with Set up or Change, each opening the wizard in a dialog (Change at the paste step); Test, then Save with the refusal on its field; Microsoft's one command ends at Restart, then check; Remove. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, deleteProvider, getSettings, listDomains, listProviders, putProvider, putSetting, testProvider } from '@imapio/api'
import type { AdminProvider, OperatorSettings } from '@imapio/api/types'
import { domain, externalAccounts, renderPage } from '@/test-render'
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
  }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(getSettings).mockResolvedValue(settings())
})

function card(name: string) {
  return screen.getByRole('region', { name: `${name} sign-in page` })
}

/** Opens a service's dialog from its row; its sign-in set-up is in it. */
async function open(user: ReturnType<typeof setup>, name: string) {
  await user.click(await screen.findByRole('button', { name: new RegExp(`^${name}`) }))
  const dialog = await screen.findByRole('dialog', { name })
  await within(dialog).findByRole('region', { name: `${name} sign-in page` })
  return dialog
}

describe('Accounts: outside accounts', () => {
  it('lets the preset be chosen while online', async () => {
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' }), provider({ provider: 'microsoft' })])
    renderPage(<AccountsSection />, '/accounts')
    expect(await screen.findByRole('radio', { name: 'Sign in and add' })).toBeEnabled()
  })

  it('saves a preset and a service changed in its dialog together, with the card', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' }), provider({ provider: 'microsoft' })])
    renderPage(<AccountsSection />, '/accounts')
    await user.click(await screen.findByRole('radio', { name: 'Add only' }))
    await user.click(screen.getByRole('button', { name: /^Yahoo/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Yahoo' })
    await user.click(within(dialog).getByRole('switch', { name: 'Can be added' }))
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    expect(putSetting).not.toHaveBeenCalled()
    const outside = screen.getByRole('region', { name: 'Outside accounts' })
    await user.click(within(outside).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(putSetting).toHaveBeenCalledTimes(1))
    const sent = vi.mocked(putSetting).mock.calls[0]?.[1] as { services: Record<string, { signIn: boolean; addAccount: boolean }> }
    expect(sent.services.google).toEqual({ signIn: false, addAccount: true })
    expect(sent.services.yahoo).toEqual({ signIn: false, addAccount: false })
  })

  it('folds a provider not set up to its name and Set up; one the server lacks shows Set up disabled, with why', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' })])
    renderPage(<AccountsSection />, '/accounts')
    const microsoftDialog = await open(user, 'Microsoft')
    const microsoft = within(card('Microsoft')).getByRole('button', { name: 'Set up' })
    expect(microsoft).toBeDisabled()
    expect(microsoft).toHaveAccessibleDescription('Not offered by this server')
    await user.click(within(microsoftDialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Microsoft' })).not.toBeInTheDocument())
    await open(user, 'Google')
    expect(within(card('Google')).queryByLabelText('Client ID')).not.toBeInTheDocument()
    await user.click(within(card('Google')).getByRole('button', { name: 'Set up' }))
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
    await open(user, 'Google')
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
    await open(user, 'Google')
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
    await open(user, 'Microsoft')
    await user.click(within(card('Microsoft')).getByRole('button', { name: 'Set up' }))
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
    await open(user, 'Google')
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
    const microsoftDialog = await open(user, 'Microsoft')
    expect(within(card('Microsoft')).queryByRole('button', { name: 'Remove…' })).not.toBeInTheDocument()
    await user.click(within(microsoftDialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Microsoft' })).not.toBeInTheDocument())

    await open(user, 'Google')
    await user.click(within(card('Google')).getByRole('button', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Google sign-in settings?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(deleteProvider).toHaveBeenCalledWith('google'))
  })
})
