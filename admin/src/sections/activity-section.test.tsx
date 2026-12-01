/** Activity: every change, newest first as the server sends it, filtered by person and domain, paged. */
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listActivity, listDomains, listUsers } from '@imapio/api'
import type { ActivityEntry } from '@imapio/api/types'
import { domain, renderPage } from '@/test-render'
import { ActivitySection } from '@/sections/activity-section'

vi.mock('@imapio/api', () => import('@/test-api').then((m) => m.mockedApi()))

function entry(id: number, action: string, target: string): ActivityEntry {
  return { id, at: '2026-11-30T10:00:00Z', user: { id: 'u1', address: 'alice@example.org' }, action, target }
}

const setup = () => userEvent.setup({ pointerEventsCheck: 0 })

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  vi.mocked(listDomains).mockResolvedValue([domain('example.org')])
  vi.mocked(listUsers).mockResolvedValue([
    { id: 'u1', address: 'alice@example.org', administrator: true, twoFactor: true, createdAt: '2026-01-01T00:00:00Z' },
    { id: 'u2', address: 'bob@example.org', administrator: true, twoFactor: true, createdAt: '2026-01-01T00:00:00Z' },
  ])
})

describe('Activity', () => {
  it('shows who changed what, in plain words', async () => {
    vi.mocked(listActivity).mockResolvedValue({ entries: [entry(2, 'mailbox.remove', 'carol@example.org'), entry(1, 'user.grant_admin', 'bob@example.org')], next: null })
    renderPage(<ActivitySection />, '/activity')
    const table = await screen.findByRole('table', { name: 'Activity' })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows[0]).toHaveTextContent('Deleted mailbox')
    expect(rows[0]).toHaveTextContent('carol@example.org')
    expect(rows[0]).toHaveTextContent('alice@example.org')
    expect(rows[1]).toHaveTextContent('Made administrator')
  })

  it('filters by person', async () => {
    const user = setup()
    vi.mocked(listActivity).mockResolvedValue({ entries: [entry(1, 'domain.add', 'example.org')], next: null })
    renderPage(<ActivitySection />, '/activity')
    await screen.findByRole('table', { name: 'Activity' })
    const person = screen.getByRole('combobox', { name: 'Person, Everyone' })
    await waitFor(() => expect(person).not.toBeDisabled())
    await user.click(person)
    await user.click(await screen.findByRole('option', { name: 'bob@example.org' }))
    await waitFor(() => expect(listActivity).toHaveBeenLastCalledWith({ user: 'u2', domain: undefined }))
  })

  it('filters by the domain chosen in the top bar', async () => {
    vi.mocked(listActivity).mockResolvedValue({ entries: [], next: null })
    renderPage(<ActivitySection />, '/activity?domain=example.org')
    expect(await screen.findByText('No activity')).toBeInTheDocument()
    expect(listActivity).toHaveBeenCalledWith({ user: undefined, domain: 'example.org' })
  })

  it('fetches the next entries when the pages run out', async () => {
    const user = setup()
    const first = Array.from({ length: 50 }, (_, i) => entry(200 - i, 'domain.add', `d${200 - i}.example.org`))
    const second = Array.from({ length: 50 }, (_, i) => entry(150 - i, 'domain.add', `d${150 - i}.example.org`))
    vi.mocked(listActivity).mockImplementation(async ({ before } = {}) => (before === undefined ? { entries: first, next: 151 } : { entries: second, next: null }))
    renderPage(<ActivitySection />, '/activity')
    await screen.findByRole('table', { name: 'Activity' })
    expect(screen.getByText('1–50 of 50+')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Next page' }))
    await waitFor(() => expect(listActivity).toHaveBeenLastCalledWith({ user: undefined, domain: undefined, before: 151 }))
    expect(await screen.findByText('51–100 of 100')).toBeInTheDocument()
    expect(screen.getByText('d150.example.org')).toBeInTheDocument()
  })
})
