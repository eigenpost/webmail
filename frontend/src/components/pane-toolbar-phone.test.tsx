import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { paneCommand, type PaneAction } from '@/components/pane-action'
import { PaneBottomBar, PaneToolbar } from '@/components/pane-toolbar'

// The bar sits on a phone, so its menus are the touch ones.
vi.mock('@eigenpost/ui/hooks/use-touch', () => ({ useTouch: () => true }))

function move(onPick: (value: string) => void = () => {}): PaneAction {
  return {
    kind: 'folders',
    id: 'move',
    label: 'Move',
    destinations: [
      { value: 'Receipts', label: 'Receipts' },
      { value: 'Travel', label: 'Travel' },
    ],
    onPick,
  }
}

describe('PaneBottomBar', () => {
  it('renders each action as a labelled cell that runs it', () => {
    const archive = vi.fn()
    render(
      <PaneBottomBar
        label="Message actions"
        actions={[paneCommand('archive', 'Archive', null, archive), paneCommand('delete', 'Delete', null, vi.fn())]}
      />,
    )
    const bar = screen.getByRole('toolbar', { name: 'Message actions' })
    expect(within(bar).getAllByRole('button').map((button) => button.textContent)).toEqual(['Archive', 'Delete'])
    fireEvent.click(within(bar).getByRole('button', { name: 'Archive' }))
    expect(archive).toHaveBeenCalledOnce()
  })

  it('opens the folder list directly from a folders action', async () => {
    const onPick = vi.fn()
    render(<PaneBottomBar label="Message actions" actions={[move(onPick)]} />)
    fireEvent.click(screen.getByRole('button', { name: 'Move' }))
    const page = await screen.findByRole('group', { name: 'Move' })
    fireEvent.click(within(page).getByRole('button', { name: 'Travel' }))
    expect(onPick).toHaveBeenCalledWith('Travel')
  })

  it('shows the short text under the icon and keeps the full label as the name', () => {
    const markUnread: PaneAction = { ...paneCommand('markUnread', 'Mark as unread', null, vi.fn()), short: 'Unread' }
    render(<PaneBottomBar label="Message actions" actions={[markUnread]} />)
    const cell = screen.getByRole('button', { name: 'Mark as unread' })
    expect(cell).toHaveTextContent(/^Unread$/)
  })

  it('shows More only when given menu groups', () => {
    const actions = [paneCommand('archive', 'Archive', null, vi.fn())]
    const { rerender } = render(<PaneBottomBar label="Message actions" actions={actions} />)
    expect(screen.queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
    rerender(
      <PaneBottomBar label="Message actions" actions={actions} menuGroups={[[paneCommand('flag', 'Flag', null, vi.fn())]]} />,
    )
    expect(screen.getByRole('button', { name: 'More' })).toBeInTheDocument()
  })
})

describe('PaneToolbar with navigation at the end', () => {
  it('puts Previous and Next after Back at the far end, not beside it', () => {
    render(
      <PaneToolbar
        onBack={vi.fn()}
        navigationAtEnd
        hasPrevious
        hasNext
        positionLabel="2 of 5"
        listSelecting={false}
        label="Message actions"
        groups={[]}
        menuGroups={null}
      />,
    )
    const back = screen.getByRole('button', { name: 'Back' })
    const previous = screen.getByRole('button', { name: 'Previous message' })
    const next = screen.getByRole('button', { name: 'Next message' })
    // Back's own group holds nothing else.
    expect(within(back.parentElement as HTMLElement).getAllByRole('button')).toEqual([back])
    expect(back.compareDocumentPosition(previous) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(previous.compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(previous.parentElement).toBe(next.parentElement)
    expect(previous.parentElement).not.toBe(back.parentElement)
    // Up and down, as the list runs, with no position text between them.
    expect(previous.querySelector('.lucide-chevron-up')).not.toBeNull()
    expect(next.querySelector('.lucide-chevron-down')).not.toBeNull()
    expect(screen.queryByText('2 of 5')).not.toBeInTheDocument()
  })
})
