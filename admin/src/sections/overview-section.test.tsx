/** Overview: what needs attention, each linking to where it's fixed, then the counts. */
import { screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, getOverview, listDomains, listUsers } from '@imapio/api'
import type { AdminOverview } from '@imapio/api/types'
import { domain, renderPage } from '@/test-render'
import { OverviewSection } from '@/sections/overview-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

const COUNTS = { domains: 2, mailboxes: 7, aliases: 3, administrators: 2, queued: 4 }

function overview(attention: AdminOverview['attention']): AdminOverview {
  return { counts: COUNTS, attention, version: 'v0.0.15' }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org', { ready: false }), domain('example.net')])
  vi.mocked(listUsers).mockResolvedValue([])
})

function attentionList() {
  return screen.getByRole('region', { name: /Needs attention/ })
}

describe('Overview', () => {
  it('lists each thing needing attention as a link to the page where it is fixed', async () => {
    vi.mocked(getOverview).mockResolvedValue(
      overview([
        { kind: 'domain_not_ready', target: 'example.org', count: 4 },
        { kind: 'queue_failing', target: null, count: 2 },
        { kind: 'blocklisted', target: 'zen.example.com', count: null },
        { kind: 'sign_in_failures', target: null, count: 30 },
      ]),
    )
    vi.mocked(listUsers).mockResolvedValue([
      { id: 'u1', address: 'alice@example.org', administrator: true, twoFactor: true, createdAt: '2026-01-01T00:00:00Z' },
      { id: 'u2', address: 'bob@example.org', administrator: true, twoFactor: false, createdAt: '2026-01-01T00:00:00Z' },
      { id: 'u3', address: 'carol@example.org', administrator: false, twoFactor: false, createdAt: '2026-01-01T00:00:00Z' },
    ])
    renderPage(<OverviewSection />, '/')

    const domainItem = await screen.findByRole('link', { name: /example\.org: 4 checks failing/ })
    expect(domainItem).toHaveAttribute('href', '/domains?domain=example.org')
    expect(screen.getByRole('link', { name: '2 messages failing to send' })).toHaveAttribute('href', '/outgoing')
    expect(screen.getByRole('link', { name: 'Listed on zen.example.com' })).toHaveAttribute('href', '/deliverability')
    expect(screen.getByRole('link', { name: '30 failed sign-ins in the last hour' })).toHaveAttribute('href', '/sign-ins?show=failed')
    // An administrator without two-factor is one too; someone who isn't an administrator isn't.
    expect(await screen.findByRole('link', { name: 'bob@example.org: two-factor off' })).toHaveAttribute('href', '/users?role=administrators')
    expect(screen.queryByText(/carol@example.org/)).not.toBeInTheDocument()
    expect(within(attentionList()).getAllByRole('link')).toHaveLength(5)
  })

  it('says in one line when nothing needs attention, and shows the counts as links', async () => {
    vi.mocked(getOverview).mockResolvedValue(overview([]))
    renderPage(<OverviewSection />, '/')
    expect(await screen.findByText('Nothing needs attention')).toBeInTheDocument()
    const counts = screen.getByRole('region', { name: 'Counts' })
    const tile = (name: RegExp) => within(counts).getByRole('link', { name })
    expect(tile(/^Domains\s*2$/)).toHaveAttribute('href', '/domains')
    expect(tile(/^Mailboxes\s*7$/)).toHaveAttribute('href', '/mailboxes')
    expect(tile(/^Aliases\s*3$/)).toHaveAttribute('href', '/addresses')
    expect(tile(/^Administrators\s*2$/)).toHaveAttribute('href', '/users?role=administrators')
    expect(tile(/^Waiting to send\s*4$/)).toHaveAttribute('href', '/outgoing')
  })

  it('with a domain chosen, shows only that domain’s items and keeps the domain on its links', async () => {
    vi.mocked(getOverview).mockResolvedValue(
      overview([
        { kind: 'domain_not_ready', target: 'example.org', count: null },
        { kind: 'domain_unchecked', target: 'example.net', count: null },
        { kind: 'queue_failing', target: null, count: 1 },
      ]),
    )
    renderPage(<OverviewSection />, '/?domain=example.net')
    expect(await screen.findByRole('link', { name: /^example\.net hasn't been checked/ })).toHaveAttribute('href', '/domains?domain=example.net')
    expect(screen.queryByText('example.org is not ready')).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '1 message failing to send' })).toHaveAttribute('href', '/outgoing?domain=example.net')
  })

  it('without a mail server of its own, counts only administrators and flags nothing about mail', async () => {
    vi.mocked(getOverview).mockRejectedValue(new ApiError({ status: 404, code: 'not_found', message: 'not found' }))
    vi.mocked(listUsers).mockResolvedValue([
      { id: 'u1', address: 'alice@example.org', administrator: true, twoFactor: true, createdAt: '2026-01-01T00:00:00Z' },
    ])
    renderPage(<OverviewSection />, '/', { bundled: false })
    expect(await screen.findByText('Nothing needs attention')).toBeInTheDocument()
    const counts = screen.getByRole('region', { name: 'Counts' })
    expect(within(counts).getAllByRole('link')).toHaveLength(1)
    expect(within(counts).getByRole('link', { name: /^Administrators\s*1$/ })).toBeInTheDocument()
  })
})
