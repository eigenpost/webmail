/** Deliverability: blocklists, listed first; DMARC and TLS reports per sender, per domain or added up. */
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getDeliverabilityReports, listBlocklists, listDomains } from '@imapio/api'
import { domain, renderPage } from '@/test-render'
import { DeliverabilitySection } from '@/sections/deliverability-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org'), domain('example.net')])
  vi.mocked(listBlocklists).mockResolvedValue([])
  vi.mocked(getDeliverabilityReports).mockResolvedValue({ dmarc: [], tls: [] })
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

  it('shows the chosen domain’s DMARC reports, senders with failures first', async () => {
    vi.mocked(getDeliverabilityReports).mockResolvedValue({
      dmarc: [
        { reporter: 'a.example.com', messages: 10, passed: 10, failed: 0 },
        { reporter: 'b.example.com', messages: 5, passed: 3, failed: 2 },
      ],
      tls: [{ reporter: 'c.example.com', succeeded: 7, failed: 0 }],
    })
    renderPage(<DeliverabilitySection />, '/deliverability?domain=example.org')
    const dmarc = await screen.findByRole('table', { name: 'DMARC reports, last 30 days' })
    expect(getDeliverabilityReports).toHaveBeenCalledWith('example.org', 30)
    expect(getDeliverabilityReports).toHaveBeenCalledTimes(1)
    const rows = within(dmarc).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('b.example.com')
    expect(screen.getByRole('table', { name: 'TLS reports, last 30 days' })).toHaveTextContent('c.example.com')
  })

  it('adds up every domain’s reports per sender with All domains', async () => {
    vi.mocked(getDeliverabilityReports).mockResolvedValue({ dmarc: [{ reporter: 'a.example.com', messages: 4, passed: 3, failed: 1 }], tls: [] })
    renderPage(<DeliverabilitySection />, '/deliverability')
    const dmarc = await screen.findByRole('table', { name: 'DMARC reports, last 30 days' })
    await waitFor(() => expect(getDeliverabilityReports).toHaveBeenCalledTimes(2))
    const row = within(dmarc).getAllByRole('row')[1]!
    // Messages, passed and failed, each the two domains' sum.
    const counts = within(row).getAllByRole('cell').slice(1).map((cell) => cell.textContent?.replace(/\D/g, ''))
    expect(counts).toEqual(['8', '6', '2'])
    expect(screen.getByText('No reports')).toBeInTheDocument()
  })
})
