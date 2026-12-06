/** One report in its panel: a DMARC report's sources with their results, a TLS report's policies with their failures. */
import { screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, getDmarcReport, getTlsReport, listDomains } from '@eigenpost/api'
import { domain, renderPage } from '@/test-render'
import { ReportSheet, type OpenReport } from '@/sections/report-detail'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

function renderReport(report: OpenReport) {
  return renderPage(<ReportSheet report={report} onClose={() => {}} />, '/deliverability')
}

function badge(scope: HTMLElement, text: string) {
  return [...scope.querySelectorAll('[data-slot="status-badge"]')].find((element) => element.textContent === text)
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
})

describe('Report detail', () => {
  it('lists a DMARC report’s sources with each check’s result as a badge', async () => {
    vi.mocked(getDmarcReport).mockResolvedValue({
      reporter: 'reports.example.com',
      start: '2026-11-30T00:00:00Z',
      end: '2026-12-01T00:00:00Z',
      policy: { domain: 'example.org', p: 'reject', sp: '', pct: 100 },
      rows: [
        {
          sourceIp: '192.0.2.10',
          count: 12,
          disposition: 'none',
          dkim: [{ domain: 'example.org', selector: '2026a', result: 'pass' }],
          spf: [{ domain: 'example.org', result: 'pass' }],
        },
        {
          sourceIp: '198.51.100.7',
          count: 3,
          disposition: 'reject',
          dkim: [],
          spf: [{ domain: 'example.net', result: 'fail' }],
        },
      ],
    })
    renderReport({ kind: 'dmarc', domain: 'example.org', id: 'r1', reporter: 'reports.example.com' })
    const sheet = await screen.findByRole('dialog', { name: 'reports.example.com' })
    const table = await within(sheet).findByRole('table', { name: 'Sources' })
    expect(getDmarcReport).toHaveBeenCalledWith('example.org', 'r1')
    expect(within(sheet).getByText('p=reject; pct=100')).toBeInTheDocument()

    const [first, second] = within(table).getAllByRole('row').slice(1)
    expect(first).toHaveTextContent('192.0.2.10')
    expect(badge(first!, 'pass')).toBeDefined()
    expect(within(first!).getByText('2026a._domainkey.example.org')).toBeInTheDocument()
    expect(second).toHaveTextContent('198.51.100.7')
    expect(badge(second!, 'fail')).toBeDefined()
    expect(within(second!).getByText('example.net')).toBeInTheDocument()
  })

  it('lists a TLS report’s policies with their successes and failures', async () => {
    vi.mocked(getTlsReport).mockResolvedValue({
      reporter: 'tls.example.com',
      start: '2026-11-30T00:00:00Z',
      end: '2026-12-01T00:00:00Z',
      policies: [
        {
          policy: 'sts',
          successes: 40,
          failures: [{ type: 'certificate-expired', sendingMta: 'mx.example.com', receivingHost: 'mail.example.org', count: 2, reason: 'expired' }],
        },
        { policy: 'no-policy-found', successes: 5, failures: [] },
      ],
    })
    renderReport({ kind: 'tls', domain: 'example.org', id: 't1', reporter: 'tls.example.com' })
    const sheet = await screen.findByRole('dialog', { name: 'tls.example.com' })
    const failures = await within(sheet).findByRole('table', { name: 'Policy sts' })
    expect(getTlsReport).toHaveBeenCalledWith('example.org', 't1')
    const sts = within(sheet).getByRole('region', { name: 'Policy sts' })
    expect(badge(sts, '40 succeeded')).toBeDefined()
    expect(badge(sts, '2 failed')).toBeDefined()
    const [row] = within(failures).getAllByRole('row').slice(1)
    expect(row).toHaveTextContent('certificate-expired')
    expect(row).toHaveTextContent('mx.example.com')
    expect(row).toHaveTextContent('expired')

    const clean = within(sheet).getByRole('region', { name: 'Policy no-policy-found' })
    expect(badge(clean, '0 failed')).toBeDefined()
    expect(within(clean).getByText('No failures')).toBeInTheDocument()
  })

  it('says when the report could not be loaded', async () => {
    vi.mocked(getDmarcReport).mockRejectedValue(new ApiError({ status: 500, code: 'internal_error', message: 'internal error' }))
    renderReport({ kind: 'dmarc', domain: 'example.org', id: 'r1', reporter: 'reports.example.com' })
    const sheet = await screen.findByRole('dialog', { name: 'reports.example.com' })
    expect(await within(sheet).findByText('Could not load the report.')).toBeInTheDocument()
    expect(within(sheet).getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })
})
