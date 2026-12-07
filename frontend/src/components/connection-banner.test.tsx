import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ConnectionBanner } from '@/components/connection-banner'
import { useConnection, useMailConnection } from '@/context/connection-context'
import { ConnectionProvider, MailConnectionProvider } from '@/context/connection-provider'

function Controls() {
  const { setEigenpostDown } = useConnection()
  const { setMailDown } = useMailConnection()
  return (
    <>
      <button type="button" onClick={() => setEigenpostDown(true)}>
        eigenpost down
      </button>
      <button type="button" onClick={() => setEigenpostDown(false)}>
        eigenpost up
      </button>
      <button type="button" onClick={() => setMailDown(true)}>
        mail down
      </button>
      <button type="button" onClick={() => setMailDown(false)}>
        mail up
      </button>
    </>
  )
}

function renderBanner() {
  return render(
    <ConnectionProvider>
      <ConnectionBanner />
      <MailConnectionProvider>
        <Controls />
      </MailConnectionProvider>
    </ConnectionProvider>,
  )
}

function goOffline() {
  vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(false)
  act(() => {
    window.dispatchEvent(new Event('offline'))
  })
}

function goOnline() {
  vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
  act(() => {
    window.dispatchEvent(new Event('online'))
  })
}

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('ConnectionBanner', () => {
  it('renders nothing while connected', () => {
    const { container } = renderBanner()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(container.querySelector('[role="status"]')).toBeNull()
  })

  it('shows "You\'re offline" at once when the device goes offline, and hides on online', () => {
    renderBanner()
    goOffline()
    const banner = screen.getByRole('status')
    expect(banner).toHaveTextContent(/^You're offline$/)
    expect(banner).toHaveAttribute('aria-live', 'polite')

    goOnline()
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
  })

  it('shows "You\'re offline" when the page loads offline', () => {
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(false)
    renderBanner()
    expect(screen.getByRole('status')).toHaveTextContent(/^You're offline$/)
  })

  it('shows "Server not responding" while Eigenpost is down', () => {
    renderBanner()
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost down' }))
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost up' }))
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
  })

  it("shows \"Server not responding\" while the account's mail server is down", () => {
    renderBanner()
    fireEvent.click(screen.getByRole('button', { name: 'mail down' }))
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
    fireEvent.click(screen.getByRole('button', { name: 'mail up' }))
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
  })

  it('offsets the app by its height while shown and by 0 when hidden', () => {
    vi.useFakeTimers()
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 800, 33))
    const root = document.documentElement
    renderBanner()
    expect(root.style.getPropertyValue('--app-top-offset')).toBe('0px')

    goOffline()
    expect(screen.getByRole('status')).toHaveAttribute('data-tone', 'warning')
    expect(root.style.getPropertyValue('--app-top-offset')).toBe('33px')

    goOnline()
    expect(screen.getByRole('status')).toHaveAttribute('data-tone', 'success')
    expect(root.style.getPropertyValue('--app-top-offset')).toBe('33px')

    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(root.style.getPropertyValue('--app-top-offset')).toBe('0px')
  })

  it('is in flow, not fixed over the app, and red for a down server', () => {
    renderBanner()
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost down' }))
    const banner = screen.getByRole('status')
    expect(banner).toHaveAttribute('data-tone', 'danger')
    expect(banner).not.toHaveClass('fixed')
    expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
  })

  it('offline wins over a down server', () => {
    renderBanner()
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost down' }))
    fireEvent.click(screen.getByRole('button', { name: 'mail down' }))
    goOffline()
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^You're offline$/)

    goOnline()
    expect(screen.getByRole('status')).toHaveTextContent(/^Server not responding$/)
  })

  it('shows "Back online" for 3 s after an outage, then hides', () => {
    vi.useFakeTimers()
    renderBanner()
    goOffline()
    goOnline()
    const banner = screen.getByRole('status')
    expect(banner).toHaveTextContent(/^Back online$/)
    expect(banner).toHaveAttribute('data-tone', 'success')
    expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()

    act(() => {
      vi.advanceTimersByTime(2999)
    })
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('does not show "Back online" on first render', () => {
    vi.useFakeTimers()
    renderBanner()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('a new outage within 3 s replaces "Back online"', () => {
    vi.useFakeTimers()
    renderBanner()
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost down' }))
    fireEvent.click(screen.getByRole('button', { name: 'eigenpost up' }))
    expect(screen.getByRole('status')).toHaveTextContent(/^Back online$/)

    act(() => {
      vi.advanceTimersByTime(1000)
    })
    goOffline()
    expect(screen.getAllByRole('status')).toHaveLength(1)
    expect(screen.getByRole('status')).toHaveTextContent(/^You're offline$/)
    expect(screen.getByRole('status')).toHaveAttribute('data-tone', 'warning')

    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(screen.getByRole('status')).toHaveTextContent(/^You're offline$/)
  })
})
