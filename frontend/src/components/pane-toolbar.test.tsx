import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { paneCommand } from '@/components/pane-action'
import { PaneToolbar } from '@/components/pane-toolbar'

const REASON = 'This account has no Inbox'

function renderToolbar(notSpam: () => void, inMore: boolean) {
  const action = paneCommand('spam', 'Not spam', null, notSpam, { unavailableReason: REASON })
  const reply = paneCommand('reply', 'Reply', null, vi.fn())
  render(
    <PaneToolbar
      listSelecting={false}
      label="Message actions"
      groups={inMore ? [[reply]] : [[reply, action]]}
      menuGroups={inMore ? [[action]] : null}
    />,
  )
}

describe('PaneToolbar with an unavailable action', () => {
  it('keeps the button, disabled with its reason, and ignores a click', async () => {
    const user = userEvent.setup()
    const notSpam = vi.fn()
    renderToolbar(notSpam, false)

    const button = screen.getByRole('button', { name: 'Not spam' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAttribute('aria-description', REASON)
    await user.click(button)
    expect(notSpam).not.toHaveBeenCalled()
  })

  it('shows the reason in More', async () => {
    const user = userEvent.setup()
    const notSpam = vi.fn()
    renderToolbar(notSpam, true)

    await user.click(screen.getByRole('button', { name: 'More' }))
    const item = await screen.findByRole('menuitem', { name: /Not spam/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveTextContent(REASON)
    await user.click(item)
    expect(notSpam).not.toHaveBeenCalled()
  })
})
