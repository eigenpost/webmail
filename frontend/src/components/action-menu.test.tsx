import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ActionMenu } from '@/components/action-menu'

describe('ActionMenu', () => {
  it('opens its actions on right-click and runs the one picked', async () => {
    const rename = vi.fn()
    render(
      <ActionMenu
        groups={[
          [{ id: 'rename', label: 'Rename…', run: rename }],
          [{ id: 'delete', label: 'Delete folder…', run: vi.fn(), destructive: true }],
        ]}
      >
        <div>Receipts</div>
      </ActionMenu>,
    )
    fireEvent.contextMenu(screen.getByText('Receipts'))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Rename…' }))
    expect(rename).toHaveBeenCalledOnce()
  })

  it('leaves the browser menu alone with one action, or none that can run', () => {
    const { rerender } = render(
      <ActionMenu groups={[[{ id: 'only', label: 'Open', run: vi.fn() }]]}>
        <div>Row</div>
      </ActionMenu>,
    )
    expect(fireEvent.contextMenu(screen.getByText('Row'))).toBe(true)
    rerender(
      <ActionMenu
        groups={[
          [
            { id: 'a', label: 'Activate', run: vi.fn(), disabled: true },
            { id: 'b', label: 'Delete…', run: vi.fn(), disabled: true },
          ],
        ]}
      >
        <div>Row</div>
      </ActionMenu>,
    )
    expect(fireEvent.contextMenu(screen.getByText('Row'))).toBe(true)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })
})
