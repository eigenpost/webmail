import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, useState, type Ref } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { SearchFilters } from '@eigenpost/api/types'
import { installMatchMedia, type MatchMediaControl } from '@/test-utils/match-media'
import { FilterPanel, type FilterPanelHandle } from './filter-panel'
import { presetRange } from './filter-values'

/** The panel over filters it owns, as the list holds them in the address; `onChange` sees each change. */
function Harness({
  initial,
  onChange,
  unavailableReason,
  handleRef,
}: {
  initial?: SearchFilters
  onChange: (next: SearchFilters | undefined) => void
  unavailableReason?: string
  handleRef?: Ref<FilterPanelHandle>
}) {
  const [filters, setFilters] = useState(initial)
  return (
    <FilterPanel
      filters={filters}
      onChange={(next) => {
        onChange(next)
        setFilters(next)
      }}
      unavailableReason={unavailableReason}
      handleRef={handleRef}
    />
  )
}

function setup(props: Omit<Parameters<typeof Harness>[0], 'onChange'> = {}) {
  const onChange = vi.fn<(next: SearchFilters | undefined) => void>()
  const user = userEvent.setup()
  render(<Harness onChange={onChange} {...props} />)
  return { onChange, user }
}

async function openPanel(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: /^Filters/ }))
  return screen.findByRole('dialog', { name: 'Filters' })
}

let media: MatchMediaControl

describe('FilterPanel', () => {
  beforeEach(() => {
    media = installMatchMedia(1280)
  })
  afterEach(() => {
    media.restore()
  })

  it('names the count on its button', () => {
    setup({ initial: { unread: true, since: '2026-11-01', until: '2026-11-05' } })
    expect(screen.getByRole('button', { name: 'Filters (2)' })).toBeInTheDocument()
  })

  it('applies a switch at once', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.click(screen.getByRole('switch', { name: 'Unread' }))

    expect(onChange).toHaveBeenLastCalledWith({ unread: true })
    expect(screen.getByRole('button', { name: 'Filters (1)' })).toBeInTheDocument()
  })

  it('applies From on Enter, not per keystroke', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.type(screen.getByLabelText('From'), 'alice')
    expect(onChange).not.toHaveBeenCalled()

    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledTimes(1)
    expect(onChange).toHaveBeenLastCalledWith({ from: 'alice' })
  })

  it('applies typed text on closing', async () => {
    const { onChange, user } = setup({ initial: { unread: true } })
    await openPanel(user)

    await user.type(screen.getByLabelText('To or Cc'), 'bob@example.com')
    expect(onChange).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')

    expect(onChange).toHaveBeenLastCalledWith({ unread: true, to: 'bob@example.com' })
  })

  it('shows Apply only while typed text differs, and applies it', async () => {
    const { onChange, user } = setup({ initial: { from: 'alice' } })
    await openPanel(user)
    const from = screen.getByLabelText('From')
    expect(screen.queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()

    await user.clear(from)
    await user.type(from, 'bob')
    await user.click(screen.getByRole('button', { name: 'Apply' }))

    expect(onChange).toHaveBeenLastCalledWith({ from: 'bob' })
    expect(screen.queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()
  })

  it('clearing From drops the filter', async () => {
    const { onChange, user } = setup({ initial: { from: 'alice' } })
    await openPanel(user)

    await user.clear(screen.getByLabelText('From'))
    await user.keyboard('{Enter}')

    expect(onChange).toHaveBeenLastCalledWith(undefined)
  })

  it("starts Custom from a preset's own days", async () => {
    const week = presetRange('last7')
    const { onChange, user } = setup({ initial: week })
    await openPanel(user)
    expect(screen.getByRole('button', { name: 'Last 7 days' })).toHaveAttribute('aria-pressed', 'true')

    await user.click(screen.getByRole('button', { name: 'Custom' }))

    expect(screen.getByRole('button', { name: 'Custom' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByLabelText('Start')).toHaveValue(week.since)
    expect(screen.getByLabelText('End')).toHaveValue(week.until)
    expect(onChange).not.toHaveBeenCalled()
  })

  it('starts Custom from Any with empty days', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.click(screen.getByRole('button', { name: 'Custom' }))

    expect(screen.getByLabelText('Start')).toHaveValue('')
    expect(screen.getByLabelText('End')).toHaveValue('')
    expect(onChange).not.toHaveBeenCalled()
  })

  it('applies a preset as its days', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.click(screen.getByRole('button', { name: 'Today' }))

    expect(onChange).toHaveBeenLastCalledWith(presetRange('today'))
  })

  it('moves the end when the start is picked after it', async () => {
    const { onChange, user } = setup({ initial: { since: '2026-11-01', until: '2026-11-05' } })
    await openPanel(user)

    fireEvent.change(screen.getByLabelText('Start'), { target: { value: '2026-11-10' } })

    expect(onChange).toHaveBeenLastCalledWith({ since: '2026-11-10', until: '2026-11-10' })
    expect(screen.getByLabelText('End')).toHaveValue('2026-11-10')
  })

  it('applies a size', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.click(screen.getByRole('combobox', { name: 'Size' }))
    await user.click(await screen.findByRole('option', { name: 'Larger than 5 MB' }))

    expect(onChange).toHaveBeenLastCalledWith({ largerMb: 5 })
  })

  it('opens from its handle', async () => {
    const handleRef = createRef<FilterPanelHandle>()
    setup({ handleRef })

    act(() => handleRef.current?.open())

    expect(await screen.findByRole('dialog', { name: 'Filters' })).toBeInTheDocument()
  })

  it('shows unavailable offline and does not open', async () => {
    const handleRef = createRef<FilterPanelHandle>()
    const { user } = setup({ handleRef, unavailableReason: 'Offline' })
    const button = screen.getByRole('button', { name: 'Filters' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription('Offline')

    await user.click(button)
    act(() => handleRef.current?.open())

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})

describe('FilterPanel on a phone', () => {
  beforeEach(() => {
    media = installMatchMedia(375)
  })
  afterEach(() => {
    media.restore()
  })

  it('is a sheet whose Done closes it and applies typed text', async () => {
    const { onChange, user } = setup()
    await openPanel(user)

    await user.type(screen.getByLabelText('From'), 'alice')
    await user.click(screen.getByRole('button', { name: 'Done' }))

    expect(onChange).toHaveBeenLastCalledWith({ from: 'alice' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
