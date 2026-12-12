import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ShortcutsDialog, ShortcutsProvider } from '@/components/shortcuts-dialog'
import { useShowShortcuts } from '@/context/shortcuts-context'

/** A group's rows as "keys → action", each key's text (legend, then any spoken name)
 * joined by spaces. */
function rows(group: HTMLElement): string[] {
  return within(group)
    .getAllByRole('term')
    .map((term) => {
      const keys = Array.from(term.querySelectorAll('kbd')).map((kbd) => kbd.textContent)
      return `${keys.join(' ')} → ${term.nextElementSibling?.textContent}`
    })
}

describe('ShortcutsDialog', () => {
  it('lists exactly the five groups, in order', () => {
    render(<ShortcutsDialog open onOpenChange={vi.fn()} />)

    const dialog = screen.getByRole('dialog', { name: 'Keyboard shortcuts' })
    const groups = within(dialog).getAllByRole('region')
    expect(groups.map((group) => group.getAttribute('aria-labelledby'))).toEqual([
      'shortcuts-move',
      'shortcuts-write',
      'shortcuts-compose',
      'shortcuts-act',
      'shortcuts-find',
    ])
    expect(within(dialog).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual([
      'Move',
      'Write',
      'Compose',
      'Act',
      'Find',
    ])
  })

  it('has every listed key and the Esc row', () => {
    render(<ShortcutsDialog open onOpenChange={vi.fn()} />)

    const group = (name: string) => screen.getByRole('region', { name })
    // Esc's legend is "Esc", spoken "Escape".
    expect(rows(group('Move'))).toEqual([
      'J K → Next, previous message',
      'N P → Next, previous in conversation',
      'O → Open or fold message',
      'EscEscape → Close',
    ])
    expect(rows(group('Write'))).toEqual([
      'C → New message',
      'Shift C → New message in new window',
      'R → Reply',
      'A → Reply all',
      'F → Forward',
    ])
    // Compose's own keys.
    expect(rows(group('Compose'))).toEqual([
      'Ctrl Enter → Send',
      'Ctrl Shift Enter → Send and archive',
      'EscEscape → Minimise',
      'Ctrl Alt ←↑→↓an arrow key → Swap with the tile that way',
    ])
    expect(rows(group('Act'))).toEqual([
      'E → Archive',
      '# → Delete',
      'U → Read or unread',
      'X → Select',
      '! → Spam or not spam',
      'M → Mute or unmute',
      'Z → Undo',
    ])
    expect(rows(group('Find'))).toEqual([
      '/ → Search',
      'Shift F → Filters',
      '] → Show or hide the side panel',
      'Ctrl K → Find a setting',
      'Shift / → Keyboard shortcuts',
    ])
  })

  it('names the Esc key for screen readers', () => {
    render(<ShortcutsDialog open onOpenChange={vi.fn()} />)

    const esc = within(screen.getByRole('region', { name: 'Move' })).getByText('Escape')
    expect(esc).toHaveClass('sr-only')
    expect(esc.previousElementSibling).toHaveAttribute('aria-hidden', 'true')
  })

  it('lists no touch gestures and no unlisted keys', () => {
    render(<ShortcutsDialog open onOpenChange={vi.fn()} />)

    const dialog = screen.getByRole('dialog')
    expect(dialog).not.toHaveTextContent(/long press|tap|swipe|touch/i)
    // Arrow keys and Enter appear only in the Compose group.
    const others = screen
      .getAllByRole('region')
      .filter((region) => region.getAttribute('aria-labelledby') !== 'shortcuts-compose')
    for (const region of others) expect(region).not.toHaveTextContent(/arrow|↑|↓|Home|End|Delete key|Enter/i)
    expect(within(dialog).queryByRole('heading', { name: /anywhere|message list|touch/i })).toBeNull()
  })

  it('renders nothing while closed', () => {
    render(<ShortcutsDialog open={false} onOpenChange={vi.fn()} />)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})

describe('ShortcutsProvider', () => {
  function Opener() {
    const show = useShowShortcuts()
    return (
      <button type="button" onClick={() => show?.()}>
        Keyboard shortcuts
      </button>
    )
  }

  it('opens the one dialog from anywhere below it, and Escape closes it', async () => {
    render(
      <ShortcutsProvider>
        <Opener />
      </ShortcutsProvider>,
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Keyboard shortcuts' }))
    const dialog = await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })

    act(() => {
      fireEvent.keyDown(dialog, { key: 'Escape' })
    })
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('has no opener outside the provider', () => {
    let show: (() => void) | null = () => {}
    function Probe() {
      show = useShowShortcuts()
      return null
    }
    render(<Probe />)
    expect(show).toBeNull()
  })
})
