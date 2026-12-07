import { act, render, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { bannerText, useConnection, useMailConnection } from '@/context/connection-context'
import { ConnectionProvider, MailConnectionProvider } from '@/context/connection-provider'
import { listFolders } from '@/lib/api'
import { connectLiveFolder, type OpenEventStreamOptions, STREAM_SILENCE_MS } from '@/lib/event-stream'

afterEach(() => {
  vi.restoreAllMocks()
})

function appOnly({ children }: { children: ReactNode }) {
  return <ConnectionProvider>{children}</ConnectionProvider>
}

function withMail({ children }: { children: ReactNode }) {
  return (
    <ConnectionProvider>
      <MailConnectionProvider>{children}</MailConnectionProvider>
    </ConnectionProvider>
  )
}

describe('bannerText', () => {
  it.each([
    [{ offline: false, eigenpostDown: false, mailDown: false }, null],
    [{ offline: true, eigenpostDown: false, mailDown: false }, "You're offline"],
    [{ offline: true, eigenpostDown: true, mailDown: true }, "You're offline"],
    [{ offline: false, eigenpostDown: true, mailDown: false }, 'Server not responding'],
    [{ offline: false, eigenpostDown: false, mailDown: true }, 'Server not responding'],
  ])('%o -> %s', (inputs, expected) => {
    expect(bannerText(inputs)).toBe(expected)
  })
})

describe('ConnectionProvider', () => {
  it('reads navigator.onLine and follows online/offline events', () => {
    const onLine = vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    expect(result.current.offline).toBe(false)
    expect(result.current.banner).toBeNull()

    onLine.mockReturnValue(false)
    act(() => {
      window.dispatchEvent(new Event('offline'))
    })
    expect(result.current.offline).toBe(true)
    expect(result.current.banner).toBe("You're offline")

    onLine.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    expect(result.current.offline).toBe(false)
  })

  it('removes its window listeners on unmount', () => {
    const add = vi.spyOn(window, 'addEventListener')
    const remove = vi.spyOn(window, 'removeEventListener')
    const { unmount } = render(<ConnectionProvider>{null}</ConnectionProvider>)
    const added = add.mock.calls.filter(([type]) => type === 'online' || type === 'offline')
    expect(added.map(([type]) => type).sort()).toEqual(['offline', 'online'])
    unmount()
    for (const [type, listener] of added) {
      expect(remove).toHaveBeenCalledWith(type, listener)
    }
  })

  it('setEigenpostDown drives eigenpostDown and the banner', () => {
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    act(() => result.current.setEigenpostDown(true))
    expect(result.current.eigenpostDown).toBe(true)
    expect(result.current.banner).toBe('Server not responding')
    act(() => result.current.setEigenpostDown(false))
    expect(result.current.banner).toBeNull()
  })

  it('mailDown is false with no mailbox mounted', () => {
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    expect(result.current.mailDown).toBe(false)
  })

  it('useConnection throws outside a ConnectionProvider', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(() => renderHook(() => useConnection())).toThrow(/ConnectionProvider/)
  })
})

describe('MailConnectionProvider', () => {
  it('setMailDown drives mailDown and the banner', () => {
    const { result } = renderHook(() => ({ connection: useConnection(), mail: useMailConnection() }), {
      wrapper: withMail,
    })
    act(() => result.current.mail.setMailDown(true))
    expect(result.current.mail.mailDown).toBe(true)
    expect(result.current.connection.mailDown).toBe(true)
    expect(result.current.connection.banner).toBe('Server not responding')
    act(() => result.current.mail.setMailDown(false))
    expect(result.current.connection.banner).toBeNull()
  })

  it('unmounting the mailbox clears mailDown, and its old setter does nothing after', () => {
    let connection: ReturnType<typeof useConnection> | undefined
    let setMailDown: ((down: boolean) => void) | undefined
    function Probe() {
      connection = useConnection()
      return null
    }
    function Mail() {
      setMailDown = useMailConnection().setMailDown
      return null
    }
    function Tree({ mailbox }: { mailbox: boolean }) {
      return (
        <ConnectionProvider>
          <Probe />
          {mailbox && (
            <MailConnectionProvider>
              <Mail />
            </MailConnectionProvider>
          )}
        </ConnectionProvider>
      )
    }
    const { rerender } = render(<Tree mailbox />)
    act(() => setMailDown?.(true))
    expect(connection?.banner).toBe('Server not responding')

    rerender(<Tree mailbox={false} />)
    expect(connection?.mailDown).toBe(false)
    expect(connection?.banner).toBeNull()

    act(() => setMailDown?.(true))
    expect(connection?.mailDown).toBe(false)
  })

  it('MailConnectionProvider throws outside a ConnectionProvider', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(() => render(<MailConnectionProvider>{null}</MailConnectionProvider>)).toThrow(/ConnectionProvider/)
  })

  it('useMailConnection throws outside a MailConnectionProvider', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    expect(() => renderHook(() => useMailConnection(), { wrapper: appOnly })).toThrow(/MailConnectionProvider/)
  })
})

describe('Eigenpost down and catch-up', () => {
  type Opened = OpenEventStreamOptions & { closed: boolean }
  let opened: Opened[]
  let stops: (() => void)[]
  let onLine: ReturnType<typeof vi.spyOn>
  const openStream = (_a: string, _f: string, options: OpenEventStreamOptions) => {
    const entry: Opened = { ...options, closed: false }
    opened.push(entry)
    return () => {
      entry.closed = true
    }
  }
  const live = () => stops.push(connectLiveFolder('acct', 'INBOX', { openStream, onEvent: () => {} }))

  beforeEach(() => {
    opened = []
    stops = []
    onLine = vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    vi.useFakeTimers()
  })
  afterEach(() => {
    for (const stop of stops) stop()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('40 s of stream silence shows "Server not responding" and a heartbeat clears it', () => {
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    live()
    act(() => opened[0]!.onOpen?.())
    act(() => vi.advanceTimersByTime(STREAM_SILENCE_MS))
    expect(result.current.eigenpostDown).toBe(true)
    expect(result.current.banner).toBe('Server not responding')

    act(() => {
      opened[1]!.onOpen?.()
      opened[1]!.onData?.()
    })
    expect(result.current.banner).toBeNull()
  })

  it('a network failure while online sets it and any later response clears it', async () => {
    vi.useRealTimers()
    const fetchMock = vi.fn<typeof fetch>()
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })

    fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    await act(() => expect(listFolders('acct', 'http://x')).rejects.toBeInstanceOf(TypeError))
    expect(result.current.banner).toBe('Server not responding')

    fetchMock.mockResolvedValueOnce(new Response('{}', { status: 404, headers: { 'Content-Type': 'application/json' } }))
    await act(() => expect(listFolders('acct', 'http://x')).rejects.toMatchObject({ status: 404 }))
    expect(result.current.eigenpostDown).toBe(false)
    expect(result.current.banner).toBeNull()
  })

  it('a network failure while offline shows offline, not eigenpostDown', async () => {
    vi.useRealTimers()
    onLine.mockReturnValue(false)
    const fetchMock = vi.fn<typeof fetch>().mockRejectedValueOnce(new TypeError('Failed to fetch'))
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })

    await act(() => expect(listFolders('acct', 'http://x')).rejects.toBeInstanceOf(TypeError))
    expect(result.current.eigenpostDown).toBe(false)
    expect(result.current.banner).toBe("You're offline")
  })

  it('the banner clearing reconnects the stream once, at once, with Last-Event-ID', () => {
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    live()
    act(() => {
      opened[0]!.onOpen?.()
      opened[0]!.onEvent({ id: '33', event: 'new', data: '{}' })
    })
    act(() => opened[0]!.onEnd(new Error('network')))
    // The reconnect fails on the network: Eigenpost down, next try in 2 s.
    act(() => vi.advanceTimersByTime(1000))
    act(() => opened[1]!.onEnd(new TypeError('Failed to fetch')))
    expect(result.current.banner).toBe('Server not responding')
    expect(opened).toHaveLength(2)

    act(() => result.current.setEigenpostDown(false)) // e.g. an API request answered
    expect(opened).toHaveLength(3)
    expect(opened[2]!.lastEventId).toBe('33')

    act(() => vi.advanceTimersByTime(30_000))
    expect(opened).toHaveLength(3)
  })

  it('going online reconnects the stream exactly once', () => {
    onLine.mockReturnValue(false)
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    live()
    act(() => {
      opened[0]!.onOpen?.()
      opened[0]!.onEvent({ id: '8', event: 'new', data: '{}' })
      opened[0]!.onEnd(new TypeError('Failed to fetch'))
    })
    expect(result.current.banner).toBe("You're offline")

    onLine.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    expect(result.current.banner).toBeNull()
    expect(opened).toHaveLength(2)
    expect(opened[1]!.lastEventId).toBe('8')
  })

  it('a banner that was never up triggers no reconnect', () => {
    renderHook(() => useConnection(), { wrapper: appOnly })
    live()
    act(() => opened[0]!.onOpen?.())
    act(() => vi.advanceTimersByTime(10_000))
    expect(opened).toHaveLength(1)
  })
})
