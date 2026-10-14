import { act, render, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { bannerText, useConnection, useMailConnection } from '@/context/connection-context'
import { ConnectionProvider, MailConnectionProvider } from '@/context/connection-provider'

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
    [{ offline: false, imapioDown: false, mailDown: false }, null],
    [{ offline: true, imapioDown: false, mailDown: false }, "You're offline"],
    [{ offline: true, imapioDown: true, mailDown: true }, "You're offline"],
    [{ offline: false, imapioDown: true, mailDown: false }, 'Server not responding'],
    [{ offline: false, imapioDown: false, mailDown: true }, 'Server not responding'],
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

  it('setImapioDown drives imapioDown and the banner', () => {
    const { result } = renderHook(() => useConnection(), { wrapper: appOnly })
    act(() => result.current.setImapioDown(true))
    expect(result.current.imapioDown).toBe(true)
    expect(result.current.banner).toBe('Server not responding')
    act(() => result.current.setImapioDown(false))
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
