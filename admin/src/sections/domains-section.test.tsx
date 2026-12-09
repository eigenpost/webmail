/** Domains: a list that never waits on DNS, a domain's checks as a fix list, catch-all, and turning a domain off. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  addDomain,
  getClientSettings,
  getDomainChecks,
  getDomainRecords,
  listDomains,
  listMailboxes,
  recheckDomain,
  setCatchAll,
  setDomainDisabled,
} from '@eigenpost/api'
import type { DomainChecks } from '@eigenpost/api/types'
import { currentUrl, domain, renderApp, renderPage, signedInAdmin } from '@/test-render'
import { DomainChecksSection, DomainsSection } from '@/sections/domains-section'
import { AddressesSection } from '@/sections/addresses-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const FRESH = new Date().toISOString()

const CHECKS: DomainChecks = {
  ready: false,
  checkedAt: FRESH,
  checking: false,
  checks: [
    { area: 'mx', ok: false, errors: ['looking up mx records: no such host'], warnings: [], instructions: [] },
    { area: 'spf', ok: true, errors: [], warnings: [], instructions: [] },
    { area: 'dkim', ok: true, errors: [], warnings: [], instructions: [] },
  ],
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(getDomainRecords).mockResolvedValue({
    records: ['example.org. MX 10 mail.example.org.', 'example.org. TXT "v=spf1 mx -all"'],
  })
  vi.mocked(getClientSettings).mockResolvedValue({
    imap: { host: 'mail.example.org', port: 993, security: 'tls' },
    smtp: { host: 'mail.example.org', port: 465, security: 'tls' },
  })
  vi.mocked(listMailboxes).mockResolvedValue([
    { address: 'alice@example.org', addresses: [], disabled: false, system: false },
    { address: 'bob@example.org', addresses: [], disabled: false, system: false },
  ])
})

function user() {
  // Menus and dialogs animate in; jsdom never ends the animation's pointer-events: none.
  return userEvent.setup({ pointerEventsCheck: 0 })
}

describe('Domains: the list', () => {
  it('shows every domain at once from the stored checks, saying which is being checked', async () => {
    vi.mocked(listDomains).mockResolvedValue([
      domain('example.org', { checkedAt: FRESH, mailboxes: 2 }),
      domain('example.net', { ready: null, checkedAt: null, checking: true }),
    ])
    renderPage(<DomainsSection />, '/domains')
    const table = await screen.findByRole('table', { name: 'Domains' })
    expect(within(table).getByRole('link', { name: 'example.org' })).toBeInTheDocument()
    expect(within(table).getByRole('link', { name: 'example.net' })).toBeInTheDocument()
    expect(within(table).getByText('Ready')).toBeInTheDocument()
    expect(within(table).getByText('Checking…')).toBeInTheDocument()
    // The list carries each domain's state; no check is asked for from here.
    expect(getDomainChecks).not.toHaveBeenCalled()
  })

  it('searches the domains', async () => {
    vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
    renderPage(<DomainsSection />, '/domains')
    const table = await screen.findByRole('table', { name: 'Domains' })
    await user().type(screen.getByRole('searchbox', { name: 'Search domains' }), '.net')
    expect(within(table).queryByRole('link', { name: 'example.org' })).not.toBeInTheDocument()
    expect(within(table).getByRole('link', { name: 'example.net' })).toBeInTheDocument()
  })

  it('after adding a domain still routed to another server, says so on its page with the command', async () => {
    const u = user()
    signedInAdmin({ domains: [domain('example.org')] })
    vi.mocked(addDomain).mockResolvedValue({ ...domain('example.net', { ready: null, checkedAt: null }), routedElsewhere: true })
    vi.mocked(getDomainChecks).mockResolvedValue(CHECKS)
    renderApp('/domains')
    await u.click(await screen.findByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'New domain' })
    await u.type(within(dialog).getByLabelText('Domain'), 'Example.net')
    vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net', { ready: null, checkedAt: null })])
    await u.click(within(dialog).getByRole('button', { name: 'Add domain' }))
    await waitFor(() => expect(addDomain).toHaveBeenCalledWith('example.net'))
    const notice = await screen.findByRole('alert')
    expect(notice).toHaveTextContent('Still routed to another server')
    expect(within(notice).getByText('docker compose run --rm backend config server-remove example.net')).toBeInTheDocument()
    expect(within(notice).getByRole('button', { name: 'Copy command' })).toBeInTheDocument()
  })

  it('says nothing more after adding a domain routed here', async () => {
    const u = user()
    signedInAdmin({ domains: [domain('example.org')] })
    vi.mocked(addDomain).mockResolvedValue({ ...domain('example.net'), routedElsewhere: false })
    vi.mocked(getDomainChecks).mockResolvedValue(CHECKS)
    renderApp('/domains')
    await u.click(await screen.findByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'New domain' })
    await u.type(within(dialog).getByLabelText('Domain'), 'example.net')
    vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
    await u.click(within(dialog).getByRole('button', { name: 'Add domain' }))
    await waitFor(() => expect(currentUrl().pathname).toBe('/domains/example.net/checks'))
    expect(await screen.findByRole('heading', { name: 'Checks', level: 1 })).toBeInTheDocument()
    expect(screen.queryByText('Still routed to another server')).not.toBeInTheDocument()
  })

  it('offers Delete disabled, with the reason, while a domain has mailboxes', async () => {
    const u = user()
    vi.mocked(listDomains).mockResolvedValue([domain('example.org', { mailboxes: 2 })])
    renderPage(<DomainsSection />, '/domains')
    await u.click(await screen.findByRole('button', { name: 'Actions for example.org' }))
    const item = await screen.findByRole('menuitem', { name: /Delete…/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(within(item).getByText('Has 2 mailboxes')).toBeInTheDocument()
  })
})

describe('Domains: a domain’s checks and catch-all', () => {
  beforeEach(() => {
    vi.mocked(listDomains).mockResolvedValue([domain('example.org', { ready: false, checkedAt: FRESH, catchAll: null })])
  })

  it('shows its health as a list of what to fix, each with its records, the server’s text behind Details', async () => {
    const u = user()
    vi.mocked(getDomainChecks).mockResolvedValue(CHECKS)
    renderPage(<DomainChecksSection />, '/domains/example.org/checks', { route: '/domains/:domain/checks' })
    const checks = await screen.findByRole('region', { name: /Checks/ })
    expect(await within(checks).findByText('No MX record')).toBeInTheDocument()
    expect(within(checks).getByText('Failing')).toBeInTheDocument()
    expect(within(checks).getByText('2 of 3 passed')).toBeInTheDocument()
    // The record that fixes it, without the zone file's trailing dot, ready to copy.
    expect(await within(checks).findByText('10 mail.example.org.')).toBeInTheDocument()
    expect(within(checks).getByRole('button', { name: 'Copy MX value' })).toBeInTheDocument()
    // The mail server's own words are folded away until asked for.
    expect(within(checks).queryByText('looking up mx records: no such host')).not.toBeInTheDocument()
    await u.click(within(checks).getByRole('button', { name: 'Details' }))
    expect(await within(checks).findByText('looking up mx records: no such host')).toBeInTheDocument()
    // What passed folds into one line.
    expect(within(checks).getByRole('button', { name: '2 passed' })).toBeInTheDocument()
  })

  it('Check again asks the server to check afresh', async () => {
    vi.mocked(getDomainChecks).mockResolvedValue(CHECKS)
    vi.mocked(recheckDomain).mockResolvedValue({ ...CHECKS, ready: true, checks: CHECKS.checks.map((check) => ({ ...check, ok: true, errors: [] })) })
    renderPage(<DomainChecksSection />, '/domains/example.org/checks', { route: '/domains/:domain/checks' })
    await user().click(await screen.findByRole('button', { name: 'Check again' }))
    await waitFor(() => expect(recheckDomain).toHaveBeenCalledWith('example.org'))
    expect(await screen.findByText('3 of 3 passed')).toBeInTheDocument()
  })

  it('shows the mail app settings with copy buttons', async () => {
    renderPage(<DomainChecksSection />, '/domains/example.org/checks', { route: '/domains/:domain/checks' })
    const settings = await screen.findByRole('region', { name: 'Mail app settings' })
    expect(await within(settings).findByRole('button', { name: 'Copy IMAP Port' })).toBeInTheDocument()
    expect(within(settings).getByText('993')).toBeInTheDocument()
    expect(within(settings).getByRole('button', { name: 'Copy SMTP Server' })).toBeInTheDocument()
  })

  it('sets a catch-all mailbox', async () => {
    const u = user()
    vi.mocked(setCatchAll).mockResolvedValue(undefined)
    renderPage(<AddressesSection />, '/domains/example.org/addresses', { route: '/domains/:domain/addresses' })
    const section = await screen.findByRole('region', { name: 'Catch-all' })
    const select = within(section).getByRole('combobox')
    await waitFor(() => expect(select).not.toBeDisabled())
    await u.click(select)
    await u.click(await screen.findByRole('option', { name: 'bob@example.org' }))
    await waitFor(() => expect(setCatchAll).toHaveBeenCalledWith('example.org', 'bob@example.org'))
  })

  it('clearing the catch-all is confirmed first', async () => {
    const u = user()
    vi.mocked(listDomains).mockResolvedValue([domain('example.org', { checkedAt: FRESH, catchAll: 'bob@example.org' })])
    vi.mocked(setCatchAll).mockResolvedValue(undefined)
    renderPage(<AddressesSection />, '/domains/example.org/addresses', { route: '/domains/:domain/addresses' })
    const section = await screen.findByRole('region', { name: 'Catch-all' })
    const select = within(section).getByRole('combobox')
    await waitFor(() => expect(select).not.toBeDisabled())
    await u.click(select)
    await u.click(await screen.findByRole('option', { name: 'None' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Clear the catch-all for example.org?' })
    expect(setCatchAll).not.toHaveBeenCalled()
    await u.click(within(dialog).getByRole('button', { name: 'Clear catch-all' }))
    await waitFor(() => expect(setCatchAll).toHaveBeenCalledWith('example.org', null))
  })

  it('turns the domain off only once its name is typed', async () => {
    const u = user()
    vi.mocked(setDomainDisabled).mockResolvedValue(undefined)
    renderPage(<DomainsSection />, '/domains')
    await u.click(await screen.findByRole('button', { name: 'Actions for example.org' }))
    await u.click(await screen.findByRole('menuitem', { name: 'Suspend…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Suspend example.org?' })
    const confirm = within(dialog).getByRole('button', { name: 'Suspend' })
    expect(confirm).toBeDisabled()
    await u.type(within(dialog).getByLabelText('Type the domain to confirm'), 'example.com')
    expect(confirm).toBeDisabled()
    await u.clear(within(dialog).getByLabelText('Type the domain to confirm'))
    await u.type(within(dialog).getByLabelText('Type the domain to confirm'), 'Example.org')
    expect(confirm).toBeEnabled()
    await u.click(confirm)
    await waitFor(() => expect(setDomainDisabled).toHaveBeenCalledWith('example.org', true, 'example.org'))
  })

  it('turns a domain that is off back on without asking', async () => {
    const u = user()
    vi.mocked(listDomains).mockResolvedValue([domain('example.org', { disabled: true, checkedAt: FRESH })])
    vi.mocked(setDomainDisabled).mockResolvedValue(undefined)
    renderPage(<DomainsSection />, '/domains')
    expect(await screen.findByText('Suspended')).toBeInTheDocument()
    await u.click(screen.getByRole('button', { name: 'Actions for example.org' }))
    await u.click(await screen.findByRole('menuitem', { name: 'Reactivate' }))
    await waitFor(() => expect(setDomainDisabled).toHaveBeenCalledWith('example.org', false))
  })
})
