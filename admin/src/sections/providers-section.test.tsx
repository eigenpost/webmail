/** Sign-in providers: an unset one folded to Set up; Test, Save with the refusal on its field, Remove. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, deleteProvider, listDomains, listProviders, putProvider, testProvider } from '@imapio/api'
import type { AdminProvider } from '@imapio/api/types'
import { domain, renderPage } from '@/test-render'
import { ProvidersSection } from '@/sections/providers-section'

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

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

function card(name: string) {
  return screen.getByRole('heading', { name }).closest('[data-slot=card]') as HTMLElement
}

describe('Sign-in providers', () => {
  it('folds a provider not set up to its name and Set up; one the server lacks shows Set up disabled, with why', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google' })])
    renderPage(<ProvidersSection />, '/providers')
    await screen.findByRole('heading', { name: 'Google' })
    expect(within(card('Google')).queryByLabelText('Client ID')).not.toBeInTheDocument()
    const microsoft = within(card('Microsoft')).getByRole('button', { name: 'Set up' })
    expect(microsoft).toBeDisabled()
    expect(microsoft).toHaveAccessibleDescription('Not offered by this server')
    await user.click(within(card('Google')).getByRole('button', { name: 'Set up' }))
    expect(within(card('Google')).getByLabelText('Client ID')).toBeInTheDocument()
  })

  it('tests before saving; Test waits for a secret, saying so', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google', source: 'file', configured: true, clientId: 'abc' })])
    vi.mocked(testProvider).mockResolvedValue({ ok: true, problem: null })
    renderPage(<ProvidersSection />, '/providers')
    const test = await screen.findByRole('button', { name: 'Test' })
    expect(test).toBeDisabled()
    expect(test).toHaveAccessibleDescription('Enter the client secret')
    await user.type(screen.getByLabelText('Client secret'), 's3cret')
    await user.click(test)
    await waitFor(() => expect(testProvider).toHaveBeenCalledWith('google', { clientId: 'abc', tenant: null, secret: 's3cret' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Works')
  })

  it('names a refused secret on its field when saving', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([provider({ provider: 'google', source: 'file', configured: true, clientId: 'abc' })])
    vi.mocked(putProvider).mockRejectedValue(new ApiError({ status: 422, code: 'provider_test_failed', message: 'refused', problem: 'secret' }))
    renderPage(<ProvidersSection />, '/providers')
    await user.type(await screen.findByLabelText('Client secret'), 'wrong')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Google refused this secret.')
    expect(screen.getByLabelText('Client secret')).toHaveAttribute('aria-invalid', 'true')
  })

  it('keeps a stored secret unseen: says when it was set, with Replace', async () => {
    vi.mocked(listProviders).mockResolvedValue([
      provider({ provider: 'google', source: 'dashboard', configured: true, clientId: 'abc', secretSetAt: '2026-11-01T10:00:00Z' }),
    ])
    renderPage(<ProvidersSection />, '/providers')
    expect(await screen.findByText(/^Set on /)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Replace' })).toBeInTheDocument()
  })

  it('removes settings made here after asking; Remove is disabled with why when nothing is set here', async () => {
    const user = setup()
    vi.mocked(listProviders).mockResolvedValue([
      provider({ provider: 'google', source: 'dashboard', configured: true, clientId: 'abc', secretSetAt: '2026-11-01T10:00:00Z' }),
      provider({ provider: 'microsoft', source: 'file', configured: true, clientId: 'def', tenant: 'common', secretSetAt: '2026-11-01T10:00:00Z' }),
    ])
    vi.mocked(deleteProvider).mockResolvedValue(undefined)
    renderPage(<ProvidersSection />, '/providers')
    await screen.findByRole('heading', { name: 'Microsoft' })
    const microsoftRemove = within(card('Microsoft')).getByRole('button', { name: 'Remove…' })
    expect(microsoftRemove).toBeDisabled()
    expect(microsoftRemove).toHaveAccessibleDescription('Not set in the dashboard')

    await user.click(within(card('Google')).getByRole('button', { name: 'Remove…' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Google sign-in settings?' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(deleteProvider).toHaveBeenCalledWith('google'))
  })
})
