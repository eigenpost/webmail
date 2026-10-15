import { act, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConnectionBanner } from '@/components/connection-banner'
import { NoticeSlot, NotifyProvider } from '@/components/notice-host'
import { useConnection } from '@/context/connection-context'
import { ConnectionProvider } from '@/context/connection-provider'
import { useNotify, type Notify } from '@/context/notify-context'

let notify: Notify

function Capture() {
  notify = useNotify()
  return null
}

function renderHost(children?: ReactNode) {
  return render(
    <NotifyProvider>
      <Capture />
      {children}
    </NotifyProvider>,
  )
}

function show(...args: Parameters<Notify>) {
  act(() => notify(...args))
}

function advance(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
})

afterEach(() => {
  vi.useRealTimers()
})

describe('notify()', () => {
  it('shows one message; the newest replaces it', () => {
    renderHost()
    show({ tone: 'neutral', text: 'Archived' })
    expect(screen.getByRole('status')).toHaveTextContent('Archived')
    show({ tone: 'danger', text: "Couldn't move message" })
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent("Couldn't move message")
  })

  it('keeps an error over a success from an action that started before it', () => {
    renderHost()
    const before = Date.now()
    advance(100)
    show({ tone: 'danger', text: 'Failed' })
    show({ tone: 'success', text: 'Sent', startedAt: before })
    expect(screen.getByRole('alert')).toHaveTextContent('Failed')
    expect(screen.queryByText('Sent')).not.toBeInTheDocument()
  })

  it('replaces an error with a success from an action that started after it', () => {
    renderHost()
    show({ tone: 'warning', text: 'Saved, with problems' })
    advance(100)
    show({ tone: 'success', text: 'Sent', startedAt: Date.now() })
    expect(screen.getByRole('status')).toHaveTextContent('Sent')
    expect(screen.queryByText('Saved, with problems')).not.toBeInTheDocument()
  })

  it('lets a newer error replace a success whatever its start', () => {
    renderHost()
    show({ tone: 'success', text: 'Sent' })
    show({ tone: 'danger', text: 'Failed', startedAt: Date.now() - 10_000 })
    expect(screen.getByRole('alert')).toHaveTextContent('Failed')
  })

  it("closes a message through notify()'s return, and only that message", () => {
    renderHost()
    let dismiss = () => {}
    act(() => {
      dismiss = notify({ tone: 'neutral', text: 'Archived' })
    })
    act(() => dismiss())
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()

    act(() => {
      dismiss = notify({ tone: 'neutral', text: 'Archived' })
    })
    show({ tone: 'neutral', text: 'Deleted' })
    act(() => dismiss())
    expect(screen.getByRole('status')).toHaveTextContent('Deleted')
  })

  it('hides success and neutral after 5 s by default, or after duration', () => {
    renderHost()
    show({ tone: 'success', text: 'Sent' })
    advance(4999)
    expect(screen.getByText('Sent')).toBeInTheDocument()
    advance(1)
    expect(screen.queryByText('Sent')).not.toBeInTheDocument()

    show({ tone: 'neutral', text: 'Archived', duration: 1000 })
    advance(1000)
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
  })

  it('pauses while hovered and resumes after', () => {
    renderHost()
    show({ tone: 'neutral', text: 'Archived' })
    advance(3000)
    fireEvent.mouseEnter(screen.getByRole('status'))
    advance(10_000)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    fireEvent.mouseLeave(screen.getByRole('status'))
    advance(1999)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    advance(1)
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
  })

  it('pauses while focus is inside and resumes after', () => {
    renderHost(<button type="button">outside</button>)
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => {} } })
    advance(3000)
    act(() => screen.getByRole('button', { name: 'Undo' }).focus())
    advance(10_000)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    act(() => screen.getByRole('button', { name: 'Dismiss' }).focus())
    advance(10_000)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    act(() => screen.getByRole('button', { name: 'outside' }).focus())
    advance(1999)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    advance(1)
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
  })

  it('keeps danger and warning until closed', () => {
    renderHost()
    show({ tone: 'danger', text: 'Failed' })
    advance(60_000)
    expect(screen.getByRole('alert')).toHaveTextContent('Failed')
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText('Failed')).not.toBeInTheDocument()

    show({ tone: 'warning', text: 'Partly sent' })
    advance(60_000)
    expect(screen.getByRole('alert')).toHaveTextContent('Partly sent')
  })

  it('closes on Dismiss, on every tone', () => {
    renderHost()
    for (const tone of ['danger', 'warning', 'success', 'neutral'] as const) {
      show({ tone, text: tone })
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
      expect(screen.queryByText(tone)).not.toBeInTheDocument()
    }
  })

  it('runs the action once and closes the message', () => {
    renderHost()
    const onAction = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction } })
    const undo = screen.getByRole('button', { name: 'Undo' })
    fireEvent.click(undo)
    fireEvent.click(undo)
    expect(onAction).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
  })

  it('reaches the action and Dismiss by Tab order', () => {
    renderHost()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => {} } })
    for (const name of ['Undo', 'Dismiss']) {
      const button = screen.getByRole('button', { name })
      expect(button).not.toHaveAttribute('tabindex', '-1')
      expect(button).not.toBeDisabled()
    }
  })

  it("doesn't let a replaced message's timer hide the new one", () => {
    renderHost()
    show({ tone: 'neutral', text: 'Archived' })
    advance(4000)
    show({ tone: 'success', text: 'Sent' })
    advance(1000)
    expect(screen.getByText('Sent')).toBeInTheDocument()
    advance(3999)
    expect(screen.getByText('Sent')).toBeInTheDocument()
    advance(1)
    expect(screen.queryByText('Sent')).not.toBeInTheDocument()
  })

  it('shows the bottom message beside the connection banner', () => {
    function DownButton() {
      const { setImapioDown } = useConnection()
      return (
        <button type="button" onClick={() => setImapioDown(true)}>
          down
        </button>
      )
    }
    render(
      <ConnectionProvider>
        <ConnectionBanner />
        <NotifyProvider>
          <Capture />
          <DownButton />
        </NotifyProvider>
      </ConnectionProvider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'down' }))
    show({ tone: 'danger', text: "Couldn't move message" })
    const banner = screen.getByText('Server not responding')
    const notice = screen.getByRole('alert')
    expect(banner).toBeVisible()
    expect(notice).toBeVisible()
    expect(notice).toHaveTextContent("Couldn't move message")
    expect(banner.contains(notice)).toBe(false)
    expect(notice.contains(banner)).toBe(false)
  })

  it('renders inside the slot when a layout provides one', () => {
    renderHost(
      <main data-testid="inset" className="relative">
        <NoticeSlot />
      </main>,
    )
    show({ tone: 'neutral', text: 'Archived' })
    expect(screen.getByTestId('inset')).toContainElement(screen.getByRole('status'))
  })

  it('renders on a route without a slot', () => {
    render(
      <MemoryRouter initialEntries={['/settings']}>
        <NotifyProvider>
          <Capture />
          <Routes>
            <Route
              path="/"
              element={
                <main data-testid="inset">
                  <NoticeSlot />
                </main>
              }
            />
            <Route path="/settings" element={<h1>Settings</h1>} />
          </Routes>
        </NotifyProvider>
      </MemoryRouter>,
    )
    show({ tone: 'success', text: 'Saved' })
    expect(screen.getByRole('status')).toHaveTextContent('Saved')
    expect(screen.queryByTestId('inset')).not.toBeInTheDocument()
  })
})
