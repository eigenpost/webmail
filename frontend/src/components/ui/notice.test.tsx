import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Notice } from '@/components/ui/notice'

describe('Notice', () => {
  it.each([
    ['danger', 'alert', ['bg-destructive/10', 'text-destructive']],
    ['warning', 'alert', ['bg-amber-500/10', 'text-amber-700']],
    ['success', 'status', ['bg-emerald-500/10', 'text-emerald-700']],
    ['neutral', 'status', ['bg-muted', 'text-muted-foreground']],
  ] as const)('%s renders as %s with its tint', (tone, role, classes) => {
    render(<Notice tone={tone}>Hello</Notice>)
    const notice = screen.getByRole(role)
    expect(notice).toHaveTextContent('Hello')
    expect(notice).toHaveAttribute('data-tone', tone)
    for (const name of classes) expect(notice).toHaveClass(name)
  })

  it('takes a role override', () => {
    render(
      <Notice tone="danger" role="status">
        Down
      </Notice>,
    )
    expect(screen.getByRole('status')).toHaveTextContent('Down')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('has no close button without onClose', () => {
    render(<Notice tone="neutral">Hi</Notice>)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('renders a Dismiss button with onClose and calls it', () => {
    const onClose = vi.fn()
    render(
      <Notice tone="success" onClose={onClose}>
        Saved
      </Notice>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('renders the action slot', () => {
    const onUndo = vi.fn()
    render(
      <Notice
        tone="neutral"
        action={
          <button type="button" onClick={onUndo}>
            Undo
          </button>
        }
      >
        Moved
      </Notice>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))
    expect(onUndo).toHaveBeenCalledTimes(1)
  })
})
