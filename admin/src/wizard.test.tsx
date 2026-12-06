/** The wizard's dialog: the confirmation before discarding holds focus and opens on Keep editing. */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { Wizard, WizardActions, WizardDialog } from '@/wizard'

function Example({ onClose }: { onClose: () => void }) {
  return (
    <>
      <a href="#main">Skip to content</a>
      <WizardDialog open title="Set up" dirty discardTitle="Discard this setup?" onClose={onClose}>
        <Wizard
          label="Steps"
          steps={[
            { id: 'one', label: 'One' },
            { id: 'two', label: 'Two' },
          ]}
          current={0}
          actions={
            <WizardActions>
              <button type="submit">Next</button>
            </WizardActions>
          }
        >
          <input aria-label="Name" />
        </Wizard>
      </WizardDialog>
    </>
  )
}

describe('WizardDialog', () => {
  it('asks before discarding, with focus held on the question from Keep editing, each time', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    const onClose = vi.fn()
    render(<Example onClose={onClose} />)
    await screen.findByRole('dialog', { name: 'Set up' })

    for (let round = 0; round < 2; round++) {
      await user.keyboard('{Escape}')
      const question = await screen.findByRole('alertdialog', { name: 'Discard this setup?' })
      const keep = screen.getByRole('button', { name: 'Keep editing' })
      await waitFor(() => expect(keep).toHaveFocus())
      // Tab goes round the question's buttons, never out to the page behind; the focus guards at its
      // edges send it back in.
      for (let press = 0; press < 4; press++) {
        await user.tab()
        await waitFor(() => expect(question).toContainElement(document.activeElement as HTMLElement))
        expect(screen.getByRole('link', { name: 'Skip to content', hidden: true })).not.toHaveFocus()
      }
      keep.focus()
      await user.keyboard('{Enter}')
      await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
      expect(screen.getByRole('dialog', { name: 'Set up' })).toBeInTheDocument()
    }
    expect(onClose).not.toHaveBeenCalled()
  })
})
