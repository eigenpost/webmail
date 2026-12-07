/** Deliverability: blocklists, listed first; every domain's DMARC and TLS reports, newest first. */
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listBlocklists, listDomains, listReports } from '@eigenpost/api'
import { domain, renderPage } from '@/test-render'
import { DeliverabilitySection } from '@/sections/deliverability-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
  vi.mocked(listBlocklists).mockResolvedValue([])
  vi.mocked(listReports).mockResolvedValue([])
})

describe('Deliverability', () => {
  it('names a list the server is on, listed ones first', async () => {
    vi.mocked(listBlocklists).mockResolvedValue([
      { ip: '192.0.2.1', list: 'clean.example.com', listed: false, detail: '' },
      { ip: '192.0.2.1', list: 'zen.example.com', listed: true, detail: 'Listed for spam' },
    ])
    renderPage(<DeliverabilitySection />, '/deliverability')
    const table = await screen.findByRole('table', { name: 'Blocklists' })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('zen.example.com')
    expect(within(rows[0]!).getByText('Listed')).toBeInTheDocument()
    expect(within(rows[0]!).getByText('Listed for spam')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('Not listed')).toBeInTheDocument()
  })

  it('says so when the server checks no blocklists', async () => {
    renderPage(<DeliverabilitySection />, '/deliverability')
    expect(await screen.findByText('The mail server checks no blocklists')).toBeInTheDocument()
  })

  it('lists every domain’s reports, newest first', async () => {
    vi.mocked(listReports).mockImplementation(async (kind, domain) =>
      kind === 'dmarc'
        ? [{ id: `${domain}-1`, domain, reporter: 'a.example.com', start: domain === 'example.org' ? '2026-11-01T00:00:00Z' : '2026-11-02T00:00:00Z', end: domain === 'example.org' ? '2026-11-02T00:00:00Z' : '2026-11-03T00:00:00Z', passed: 3, failed: 1 }]
        : [],
    )
    renderPage(<DeliverabilitySection />, '/deliverability')
    const dmarc = await screen.findByRole('table', { name: 'DMARC reports, last 30 days' })
    await waitFor(() => expect(listReports).toHaveBeenCalledTimes(4))
    const rows = within(dmarc).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('example.net')
    expect(rows[1]).toHaveTextContent('example.org')
    expect(screen.getByText('No reports')).toBeInTheDocument()
  })

  it('marks the failed count only when some failed', async () => {
    vi.mocked(listReports).mockImplementation(async (kind, domain) =>
      kind === 'dmarc' && domain === 'example.org'
        ? [
            { id: 'r1', domain, reporter: 'bad.example.com', start: '2026-11-02T00:00:00Z', end: '2026-11-03T00:00:00Z', passed: 9, failed: 4 },
            { id: 'r2', domain, reporter: 'good.example.com', start: '2026-11-01T00:00:00Z', end: '2026-11-02T00:00:00Z', passed: 7, failed: 0 },
          ]
        : [],
    )
    renderPage(<DeliverabilitySection />, '/deliverability')
    const dmarc = await screen.findByRole('table', { name: 'DMARC reports, last 30 days' })
    const [bad, good] = within(dmarc).getAllByRole('row').slice(1)
    expect(within(bad!).getByText('4').closest('[data-slot="status-badge"]')).not.toBeNull()
    expect(within(good!).getByText('0').closest('[data-slot="status-badge"]')).toBeNull()
  })

  it('offers to set report addresses where none came, on the one domain’s Checks', async () => {
    vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
    renderPage(<DeliverabilitySection />, '/deliverability')
    const links = await screen.findAllByRole('button', { name: 'Set report addresses' })
    expect(links).toHaveLength(2)
    expect(links[0]).toHaveAttribute('href', '/domains/example.org/checks#report-addresses')
  })

  it('sends to the Domains list for report addresses when there are several', async () => {
    renderPage(<DeliverabilitySection />, '/deliverability')
    const links = await screen.findAllByRole('button', { name: 'Set report addresses' })
    expect(links[0]).toHaveAttribute('href', '/domains')
  })
})
