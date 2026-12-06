import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { SearchFilters } from '@eigenpost/api/types'
import { formatDayRange } from '@eigenpost/i18n/format-date'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { FilterChips } from './filter-chips'
import { presetRange } from './filter-values'

const ALL: SearchFilters = {
  unread: true,
  flagged: true,
  attachments: true,
  from: 'alice',
  to: 'bob@example.com',
  since: '2025-03-01',
  until: '2025-03-09',
  largerMb: 10,
}

function setup(filters: SearchFilters | undefined) {
  const onChange = vi.fn<(next: SearchFilters | undefined) => void>()
  const user = userEvent.setup()
  render(<FilterChips filters={filters} onChange={onChange} />)
  return { onChange, user }
}

function chipTexts(): string[] {
  const list = screen.getByRole('list', { name: 'Active filters' })
  return within(list)
    .getAllByRole('listitem')
    .map((item) => item.textContent ?? '')
    .filter((text) => text !== 'Clear')
}

let media: MatchMediaControl

describe('FilterChips', () => {
  beforeEach(() => {
    media = installMatchMedia(1280)
  })
  afterEach(() => {
    media.restore()
  })

  it('shows nothing without filters', () => {
    const { container } = render(<FilterChips filters={undefined} onChange={vi.fn()} />)
    expect(container).toBeEmptyDOMElement()
  })

  it('shows one chip per filter', () => {
    setup(ALL)
    expect(chipTexts()).toEqual([
      'Unread',
      'Flagged',
      'Has attachments',
      'From: alice',
      'To: bob@example.com',
      formatDayRange('2025-03-01', '2025-03-09'),
      'Larger than 10 MB',
    ])
  })

  it('isolates typed text in its own direction', () => {
    setup({ from: 'alice' })
    const bdi = screen.getByText('alice')
    expect(bdi.tagName).toBe('BDI')
  })

  it('removes just the chip pressed', async () => {
    const { onChange, user } = setup(ALL)

    await user.click(screen.getByRole('button', { name: 'Remove From: alice' }))
    expect(onChange).toHaveBeenLastCalledWith({ ...ALL, from: undefined })

    await user.click(screen.getByRole('button', { name: `Remove ${formatDayRange('2025-03-01', '2025-03-09')}` }))
    expect(onChange).toHaveBeenLastCalledWith({ ...ALL, since: undefined, until: undefined })
  })

  it('removing the last chip leaves no filters', async () => {
    const { onChange, user } = setup({ unread: true })
    await user.click(screen.getByRole('button', { name: 'Remove Unread' }))
    expect(onChange).toHaveBeenLastCalledWith(undefined)
  })

  it('Clear clears them all', async () => {
    const { onChange, user } = setup(ALL)
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(onChange).toHaveBeenLastCalledWith(undefined)
  })

  it("names a preset while its days are today's", () => {
    setup(presetRange('last7'))
    expect(chipTexts()).toEqual(['Last 7 days'])
  })

  it('names one end alone', () => {
    setup({ since: '2025-03-01' })
    expect(chipTexts()[0]).toMatch(/^Since /)
  })
})

describe('FilterChips on a phone', () => {
  beforeEach(() => {
    media = installMatchMedia(375)
  })
  afterEach(() => {
    media.restore()
  })

  it('keeps Clear outside the scrolling list', () => {
    setup(ALL)
    const list = screen.getByRole('list', { name: 'Active filters' })
    const clear = screen.getByRole('button', { name: 'Clear filters' })
    expect(list).not.toContainElement(clear)
    expect(within(list).getAllByRole('listitem')).toHaveLength(7)
  })
})
