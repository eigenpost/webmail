import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { NotifyProvider } from '@/components/notice-host'
import { Button } from '@imapio/ui/components/button'
import { Unavailable } from '@/components/unavailable'

// A finger has no hover to show the tooltip, so the tap has to report the reason.
vi.mock('@/hooks/use-touch', () => ({ useTouch: () => true }))

describe('Unavailable on touch', () => {
  it('shows the reason as a notice on a tap, and does not run the control', () => {
    const search = vi.fn()
    render(
      <NotifyProvider>
        <Unavailable reason="Offline">
          <Button type="button" onClick={search}>
            Search
          </Button>
        </Unavailable>
      </NotifyProvider>,
    )
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Search' }))
    expect(screen.getByRole('status')).toHaveTextContent('Offline')
    expect(search).not.toHaveBeenCalled()
  })

  it('does nothing outside a notice provider', () => {
    render(
      <Unavailable reason="Offline">
        <Button type="button">Search</Button>
      </Unavailable>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Search' }))
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })
})
