import { render, screen, fireEvent } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ComposeButton } from '@/components/compose-button'
import type { ComposeDialogProps } from '@/components/compose-dialog'

vi.mock('@/components/compose-dialog', () => ({
  ComposeDialog: (props: ComposeDialogProps) => (
    <div data-testid="compose-dialog" data-open={props.open} data-account-id={props.accountId}>
      <button type="button" onClick={() => props.onOpenChange(false)}>
        close-dialog
      </button>
    </div>
  ),
}))

describe('ComposeButton', () => {
  it('renders a trigger button and passes accountId through, initially closed', () => {
    render(<ComposeButton accountId="test" />)

    expect(screen.getByRole('button', { name: /compose/i })).toBeInTheDocument()
    expect(screen.getByTestId('compose-dialog')).toHaveAttribute('data-open', 'false')
    expect(screen.getByTestId('compose-dialog')).toHaveAttribute('data-account-id', 'test')
  })

  it('opens the dialog when the trigger is clicked', () => {
    render(<ComposeButton accountId="test" />)

    fireEvent.click(screen.getByRole('button', { name: /compose/i }))

    expect(screen.getByTestId('compose-dialog')).toHaveAttribute('data-open', 'true')
  })

  it('closes the dialog when onOpenChange(false) is invoked', () => {
    render(<ComposeButton accountId="test" />)

    fireEvent.click(screen.getByRole('button', { name: /compose/i }))
    expect(screen.getByTestId('compose-dialog')).toHaveAttribute('data-open', 'true')

    fireEvent.click(screen.getByText('close-dialog'))
    expect(screen.getByTestId('compose-dialog')).toHaveAttribute('data-open', 'false')
  })
})
