import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ContextMenu, ContextMenuContent, ContextMenuTrigger } from '@imapio/ui/components/context-menu'
import { Button } from '@imapio/ui/components/button'
import { Unavailable, UnavailableMenuItem } from '@/components/unavailable'

const REASON = 'This account has no Inbox'

function renderUnavailable(onClick = vi.fn()) {
  render(
    <Unavailable reason={REASON}>
      <Button type="button" onClick={onClick}>
        Not spam
      </Button>
    </Unavailable>,
  )
  return { onClick, button: screen.getByRole('button', { name: 'Not spam' }) }
}

describe('Unavailable', () => {
  it('marks the control disabled and names the reason for screen readers', () => {
    const { button } = renderUnavailable()
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAttribute('aria-description', REASON)
  })

  it('ignores a click, Enter and Space', async () => {
    const user = userEvent.setup()
    const { onClick, button } = renderUnavailable()

    await user.click(button)
    button.focus()
    await user.keyboard('{Enter}')
    await user.keyboard(' ')

    expect(onClick).not.toHaveBeenCalled()
  })

  it('stays in the Tab order and shows the reason on focus', async () => {
    const user = userEvent.setup()
    const { button } = renderUnavailable()

    // Disabled buttons drop out of the Tab order; this one must not, or the reason is unreachable.
    await user.tab()
    expect(button).toHaveFocus()
    expect(await screen.findByText(REASON, {}, { timeout: 2000 })).toBeInTheDocument()
  })
})

describe('UnavailableMenuItem', () => {
  it('shows the reason under its label, disabled', async () => {
    render(
      <ContextMenu>
        <ContextMenuTrigger>
          <div>Row</div>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <UnavailableMenuItem reason={REASON}>Not spam</UnavailableMenuItem>
        </ContextMenuContent>
      </ContextMenu>,
    )
    fireEvent.contextMenu(screen.getByText('Row'))

    const item = await screen.findByRole('menuitem', { name: /Not spam/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveAttribute('aria-description', REASON)
    expect(item).toHaveTextContent(REASON)
  })
})
