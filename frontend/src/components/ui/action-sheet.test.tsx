import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { MenuAction } from '@/components/action-menu'
import { ActionSheet } from '@/components/ui/action-sheet'

function folders(count: number, run: (id: string) => void = () => {}) {
  return Array.from({ length: count }, (_, index) => {
    const id = `folder-${index + 1}`
    return { id, label: index === 0 ? 'Receipts' : `Folder ${index + 1}`, run: () => run(id) }
  })
}

function renderSheet(groups: MenuAction[][], props: { startOn?: string; onOpenChange?: (open: boolean) => void } = {}) {
  const onOpenChange = props.onOpenChange ?? vi.fn()
  render(<ActionSheet open onOpenChange={onOpenChange} groups={groups} startOn={props.startOn} />)
  return { onOpenChange }
}

describe('ActionSheet', () => {
  it('shows each group with a separator between them, skipping empty ones', async () => {
    renderSheet([
      [
        { id: 'archive', label: 'Archive', run: vi.fn() },
        { id: 'delete', label: 'Delete', run: vi.fn(), destructive: true },
      ],
      [],
      [{ id: 'flag', label: 'Flag', run: vi.fn() }],
    ])
    const dialog = await screen.findByRole('dialog')
    const groups = within(dialog).getAllByRole('group')
    expect(groups).toHaveLength(2)
    expect(within(groups[0]).getAllByRole('button').map((button) => button.textContent)).toEqual(['Archive', 'Delete'])
    expect(within(groups[1]).getByRole('button', { name: 'Flag' })).toBeInTheDocument()
    expect(dialog.querySelectorAll('[data-slot="separator"]')).toHaveLength(1)
  })

  it('runs a row and closes the sheet', async () => {
    const archive = vi.fn()
    const { onOpenChange } = renderSheet([
      [
        { id: 'archive', label: 'Archive', run: archive },
        { id: 'flag', label: 'Flag', run: vi.fn() },
      ],
    ])
    fireEvent.click(await screen.findByRole('button', { name: 'Archive' }))
    expect(archive).toHaveBeenCalledOnce()
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('opens an action with a list as a second page, and Back returns focus to it', async () => {
    const moved = vi.fn()
    renderSheet([
      [
        { id: 'archive', label: 'Archive', run: vi.fn() },
        { id: 'move', label: 'Move to', run: vi.fn(), submenu: folders(3, moved) },
      ],
    ])
    fireEvent.click(await screen.findByRole('button', { name: 'Move to' }))
    const page = screen.getByRole('group', { name: 'Move to' })
    expect(within(page).getAllByRole('button')).toHaveLength(3)
    expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
    await waitFor(() => expect(within(page).getByRole('button', { name: 'Receipts' })).toHaveFocus())

    fireEvent.click(screen.getByRole('button', { name: 'Back' }))
    const move = await screen.findByRole('button', { name: 'Move to' })
    await waitFor(() => expect(move).toHaveFocus())
    expect(screen.getByRole('button', { name: 'Archive' })).toBeInTheDocument()
  })

  it('picks a destination on the second page', async () => {
    const moved = vi.fn()
    const { onOpenChange } = renderSheet([
      [
        { id: 'archive', label: 'Archive', run: vi.fn() },
        { id: 'move', label: 'Move to', run: vi.fn(), submenu: folders(3, moved) },
      ],
    ])
    fireEvent.click(await screen.findByRole('button', { name: 'Move to' }))
    fireEvent.click(screen.getByRole('button', { name: 'Folder 2' }))
    expect(moved).toHaveBeenCalledWith('folder-2')
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('with startOn opens on the list, and Back closes the sheet', async () => {
    const { onOpenChange } = renderSheet(
      [
        [
          { id: 'archive', label: 'Archive', run: vi.fn() },
          { id: 'move', label: 'Move to', run: vi.fn(), submenu: folders(3) },
        ],
      ],
      { startOn: 'move' },
    )
    expect(await screen.findByRole('group', { name: 'Move to' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Archive' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Back' }))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('offers a search above eight entries, which filters the list', async () => {
    renderSheet(
      [
        [
          { id: 'archive', label: 'Archive', run: vi.fn() },
          { id: 'move', label: 'Move to', run: vi.fn(), submenu: folders(9) },
        ],
      ],
      { startOn: 'move' },
    )
    const search = await screen.findByRole('searchbox')
    fireEvent.change(search, { target: { value: 'receipt' } })
    const page = screen.getByRole('group', { name: 'Move to' })
    expect(within(page).getAllByRole('button').map((button) => button.textContent)).toEqual(['Receipts'])
  })

  it('has no search at eight entries or fewer', async () => {
    renderSheet(
      [
        [
          { id: 'archive', label: 'Archive', run: vi.fn() },
          { id: 'move', label: 'Move to', run: vi.fn(), submenu: folders(8) },
        ],
      ],
      { startOn: 'move' },
    )
    await screen.findByRole('group', { name: 'Move to' })
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument()
  })

  it('shows an unavailable action with its reason and does not run it', async () => {
    const spam = vi.fn()
    const { onOpenChange } = renderSheet([
      [
        { id: 'archive', label: 'Archive', run: vi.fn() },
        { id: 'spam', label: 'Spam', run: spam, disabled: true, unavailableReason: 'No Spam folder on this account' },
      ],
    ])
    const row = await screen.findByRole('button', { name: /Spam/ })
    expect(row).toHaveAttribute('aria-disabled', 'true')
    expect(row).toHaveTextContent('No Spam folder on this account')
    fireEvent.click(row)
    expect(spam).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })
})
