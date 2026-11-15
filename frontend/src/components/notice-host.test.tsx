import { act, fireEvent, render, screen } from '@testing-library/react'
import { useEffect, type ReactNode } from 'react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConnectionBanner } from '@/components/connection-banner'
import { NoticeSlot, NotifyProvider } from '@/components/notice-host'
import { useConnection } from '@/context/connection-context'
import { ConnectionProvider } from '@/context/connection-provider'
import { useNotify, useUndoKey, type Notify, type UndoKey } from '@/context/notify-context'
import { PreferencesContext } from '@/context/preferences-context'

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

describe('Z and the Undo button (spec 020 R13)', () => {
  let undoKey: UndoKey | null

  /** Takes the Z handle; with `handlesZ`, registers as a screen that handles Z, like the
   * mail screen does. */
  function Screen({ handlesZ }: { handlesZ: boolean }) {
    const key = useUndoKey()
    undoKey = key
    useEffect(() => (handlesZ ? key?.registerUndoKey() : undefined), [key, handlesZ])
    return null
  }

  function renderWith({ handlesZ = true, shortcuts }: { handlesZ?: boolean; shortcuts?: boolean } = {}) {
    const preferences = shortcuts === undefined ? {} : { shortcuts }
    return render(
      <PreferencesContext value={{ preferences, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }}>
        <NotifyProvider>
          <Capture />
          <Screen handlesZ={handlesZ} />
        </NotifyProvider>
      </PreferencesContext>,
    )
  }

  const undoButton = () => screen.getByRole('button', { name: /^Undo/ })

  it('runs the shown Undo once, closing the message', () => {
    renderWith()
    const onAction = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction } })

    let ran = false
    act(() => {
      ran = undoKey?.undoCurrent() ?? false
    })

    expect(ran).toBe(true)
    expect(onAction).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    act(() => {
      ran = undoKey?.undoCurrent() ?? false
    })
    expect(ran).toBe(false)
    expect(onAction).toHaveBeenCalledTimes(1)
  })

  it('shares run-once with the button: Z after a click does nothing', () => {
    renderWith()
    const onAction = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction } })
    const button = undoButton()

    fireEvent.click(button)
    // A second click on the same (now detached) button and Z both find it already run.
    fireEvent.click(button)
    act(() => {
      undoKey?.undoCurrent()
    })

    expect(onAction).toHaveBeenCalledTimes(1)
  })

  it('does nothing without a message, or for an action that is not Undo', () => {
    renderWith()
    expect(undoKey?.undoCurrent()).toBe(false)

    const onAction = vi.fn()
    show({ tone: 'danger', text: 'Failed', action: { label: 'Retry', onAction } })
    act(() => {
      expect(undoKey?.undoCurrent()).toBe(false)
    })

    expect(onAction).not.toHaveBeenCalled()
    expect(screen.getByRole('alert')).toHaveTextContent('Failed')
  })

  it('runs the newest Undo, not one it replaced', () => {
    renderWith()
    const first = vi.fn()
    const second = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: first } })
    show({ tone: 'neutral', text: 'Deleted', action: { label: 'Undo', onAction: second } })

    act(() => {
      undoKey?.undoCurrent()
    })

    expect(first).not.toHaveBeenCalled()
    expect(second).toHaveBeenCalledTimes(1)
  })

  it('shows a Z keycap, hidden on coarse pointers, while a screen handles Z and shortcuts are on', () => {
    renderWith()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: vi.fn() } })

    const button = undoButton()
    expect(button).toHaveAccessibleName('Undo')
    expect(button).toHaveAttribute('aria-keyshortcuts', 'z')
    const keycap = button.querySelector('kbd')
    expect(keycap).toHaveTextContent('Z')
    expect(keycap).toHaveAttribute('aria-hidden', 'true')
    expect(keycap).toHaveClass('pointer-coarse:hidden')
  })

  it('shows no keycap with shortcuts off', () => {
    renderWith({ shortcuts: false })
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: vi.fn() } })

    expect(undoButton().querySelector('kbd')).toBeNull()
    expect(undoButton()).not.toHaveAttribute('aria-keyshortcuts')
  })

  it('shows no keycap where no screen handles Z (Settings)', () => {
    renderWith({ handlesZ: false })
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: vi.fn() } })

    expect(undoButton().querySelector('kbd')).toBeNull()
  })

  it('shows no keycap on other actions', () => {
    renderWith()
    show({ tone: 'danger', text: 'Failed', action: { label: 'Retry', onAction: vi.fn() } })

    const retry = screen.getByRole('button', { name: 'Retry' })
    expect(retry.querySelector('kbd')).toBeNull()
  })

  it('drops the keycap once the screen that handles Z goes', () => {
    const { rerender } = renderWith()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: vi.fn() } })
    expect(undoButton().querySelector('kbd')).not.toBeNull()

    rerender(
      <PreferencesContext value={{ preferences: {}, setPreference: vi.fn(), resetLayout: vi.fn(), setFolderOrder: vi.fn(), setNotifyFolders: vi.fn(), setNotifyChoice: vi.fn() }}>
        <NotifyProvider>
          <Capture />
          <Screen handlesZ={false} />
        </NotifyProvider>
      </PreferencesContext>,
    )

    expect(undoButton().querySelector('kbd')).toBeNull()
  })
})

describe('Undo that waits (spec 020 R14)', () => {
  let undoKey: UndoKey | null

  function Screen() {
    undoKey = useUndoKey()
    return null
  }

  function renderWithKey() {
    return render(
      <NotifyProvider>
        <Capture />
        <Screen />
      </NotifyProvider>,
    )
  }

  function deferred() {
    let resolve!: () => void
    let reject!: (reason: unknown) => void
    const promise = new Promise<void>((res, rej) => {
      resolve = res
      reject = rej
    })
    return { promise, resolve, reject }
  }

  function pressZ(): boolean {
    let handled = false
    act(() => {
      handled = undoKey?.undoCurrent() ?? false
    })
    return handled
  }

  it('Z during a move marks it, and its message runs Undo as soon as it shows (runNow)', () => {
    renderWithKey()
    const move = undoKey!.startUndoable()
    expect(move.undoRequested).toBe(false)

    expect(pressZ()).toBe(true)
    expect(move.undoRequested).toBe(true)

    const onAction = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction }, runNow: move.undoRequested })
    act(() => move.done())

    expect(onAction).toHaveBeenCalledTimes(1)
    // A synchronous action closes its message at once.
    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    expect(pressZ()).toBe(false)
  })

  it('Z marks the latest move still unmarked, then the one before', () => {
    renderWithKey()
    const first = undoKey!.startUndoable()
    const second = undoKey!.startUndoable()

    expect(pressZ()).toBe(true)
    expect([first.undoRequested, second.undoRequested]).toEqual([false, true])
    expect(pressZ()).toBe(true)
    expect([first.undoRequested, second.undoRequested]).toEqual([true, true])
    expect(pressZ()).toBe(false)
  })

  it('Z after the move is done runs the shown Undo instead', () => {
    renderWithKey()
    const move = undoKey!.startUndoable()
    const onAction = vi.fn()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction } })
    act(() => move.done())

    expect(pressZ()).toBe(true)

    expect(move.undoRequested).toBe(false)
    expect(onAction).toHaveBeenCalledTimes(1)
  })

  it('keeps the message, its button busy and its timer paused until the action settles', async () => {
    renderWithKey()
    const undo = deferred()
    const onAction = vi.fn(() => undo.promise)
    show({ tone: 'neutral', text: 'Archived', duration: 1000, action: { label: 'Undo', onAction } })

    fireEvent.click(screen.getByRole('button', { name: /^Undo/ }))
    const button = screen.getByRole('button', { name: /^Undo/ })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute('aria-busy', 'true')
    advance(10_000)
    expect(screen.getByText('Archived')).toBeInTheDocument()
    expect(pressZ()).toBe(false)
    expect(onAction).toHaveBeenCalledTimes(1)

    await act(async () => {
      undo.resolve()
    })

    expect(screen.queryByText('Archived')).not.toBeInTheDocument()
  })

  it('lets the button work again when the action rejects', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    try {
      renderWithKey()
      const first = deferred()
      const onAction = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(undefined)
      show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction } })

      fireEvent.click(screen.getByRole('button', { name: /^Undo/ }))
      await act(async () => {
        first.reject(new Error('lost'))
      })

      const button = screen.getByRole('button', { name: /^Undo/ })
      expect(button).toBeEnabled()
      expect(button).not.toHaveAttribute('aria-busy')
      expect(consoleError).toHaveBeenCalledWith('Notice action failed', expect.any(Error))

      fireEvent.click(button)
      expect(onAction).toHaveBeenCalledTimes(2)
      expect(screen.queryByText('Archived')).not.toBeInTheDocument()
    } finally {
      consoleError.mockRestore()
    }
  })

  it('a message replaced while its action runs is not closed by it settling', async () => {
    renderWithKey()
    const undo = deferred()
    show({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => undo.promise } })

    fireEvent.click(screen.getByRole('button', { name: /^Undo/ }))
    show({ tone: 'danger', text: 'Server unreachable', action: { label: 'Retry', onAction: vi.fn() } })
    await act(async () => {
      undo.resolve()
    })

    expect(screen.getByRole('alert')).toHaveTextContent(/^Server unreachable/)
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  })
})
