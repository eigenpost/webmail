/** Overview: what needs attention, each linking to where it's fixed, then the counts. */
import { screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, getOverview, getPreferences, getSettings, listActivity, listBrands, listDomains, listProviders, listQueue, listSignIns, listUsers } from '@eigenpost/api'
import type { AdminOverview } from '@eigenpost/api/types'
import { domain, renderPage, signedInAdmin } from '@/test-render'
import { OverviewSection } from '@/sections/overview-section'

vi.mock('@eigenpost/api', () => import('@/test-api').then((m) => m.mockedApi()))

const COUNTS = { domains: 2, mailboxes: 7, aliases: 3, administrators: 2, queued: 4 }

function overview(attention: AdminOverview['attention']): AdminOverview {
  return { counts: COUNTS, attention, version: 'v0.0.15' }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  signedInAdmin()
  vi.mocked(getPreferences).mockResolvedValue({ preferences: {}, updatedAt: null })
  vi.mocked(getSettings).mockRejectedValue(new ApiError({ status: 500, code: 'internal_error', message: 'internal error' }))
  vi.mocked(listBrands).mockResolvedValue([])
  vi.mocked(listProviders).mockResolvedValue([])
  vi.mocked(listActivity).mockResolvedValue({ entries: [], next: null })
  vi.mocked(listSignIns).mockResolvedValue([])
  vi.mocked(listQueue).mockResolvedValue([])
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
    expect(domainItem).toHaveAttribute('href', '/domains/example.org/checks')
    expect(screen.getByRole('link', { name: 'Problem: 2 messages failing to send' })).toHaveAttribute('href', '/outgoing')
    expect(screen.getByRole('link', { name: 'Problem: Listed on zen.example.com' })).toHaveAttribute('href', '/deliverability')
    expect(screen.getByRole('link', { name: 'Warning: 30 failed sign-ins in the last hour' })).toHaveAttribute('href', '/sign-ins?show=failed')
    // An administrator without two-factor is one too; someone who isn't an administrator isn't.
    expect(await screen.findByRole('link', { name: 'Warning: bob@example.org: two-factor off' })).toHaveAttribute('href', '/users?role=administrators&q=bob%40example.org')
    expect(screen.queryByText(/carol@example.org/)).not.toBeInTheDocument()
    expect(within(attentionList()).getAllByRole('link')).toHaveLength(5)
  })

  it('says in one line when nothing needs attention, and shows the counts as links', async () => {
    vi.mocked(getOverview).mockResolvedValue(overview([]))
    renderPage(<OverviewSection />, '/')
    expect(await screen.findByText('Nothing needs attention')).toBeInTheDocument()
    const counts = screen.getByRole('region', { name: 'Counts' })
    const tile = (name: string) => within(counts).getByRole('link', { name })
    expect(tile('Domains, 2')).toHaveAttribute('href', '/domains')
    expect(tile('Mailboxes, 7')).toHaveAttribute('href', '/domains')
    expect(tile('Administrators, 2')).toHaveAttribute('href', '/users?role=administrators')
    expect(within(counts).getAllByRole('link')).toHaveLength(3)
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
    expect(within(counts).getByRole('link', { name: 'Administrators, 1' })).toBeInTheDocument()
  })
})
