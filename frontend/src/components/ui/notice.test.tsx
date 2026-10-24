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

describe('Notice in a narrow container (spec 019 R8)', () => {
  it('is its own container and puts the action on a row below the text until it is wide', () => {
    render(
      <Notice tone="neutral" onClose={vi.fn()} action={<button type="button">Undo</button>}>
        Moved
      </Notice>,
    )
    const notice = screen.getByRole('status')
    expect(notice).toHaveClass('@container')

    const layout = notice.firstElementChild
    // Narrow: a grid, text and Dismiss on the first row, the action across the second.
    expect(layout).toHaveClass('grid', 'grid-cols-[minmax(0,1fr)_auto]', '@md:flex')
    expect(layout?.firstElementChild).toHaveTextContent('Moved')

    const action = notice.querySelector('[data-slot="notice-action"]')
    expect(action).toHaveClass('col-span-full', 'row-start-2', 'justify-start', '@md:shrink-0')
    expect(action).toContainElement(screen.getByRole('button', { name: 'Undo' }))
    expect(screen.getByRole('button', { name: 'Dismiss' })).toHaveClass('col-start-2', 'row-start-1')
  })

  it('without Dismiss the text takes the whole row', () => {
    render(<Notice tone="danger" action={<button type="button">Retry</button>}>Failed</Notice>)
    expect(screen.getByRole('alert').firstElementChild).toHaveClass('grid-cols-1')
  })
})
