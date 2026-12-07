import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, setEigenpostReporter } from '@/lib/api'
import {
  connectLiveFolder,
  HIDDEN_PAUSE_MS,
  openEventStream,
  type OpenEventStreamOptions,
  reconnectLiveNow,
  SSEParser,
  STREAM_SILENCE_MS,
} from '@/lib/event-stream'

describe('SSEParser', () => {
  it('parses events split across chunks at any point', () => {
    const text = ': connected\n\nid: 41\nevent: new\ndata: {"uids":[7]}\n\n'
    for (let cut = 0; cut <= text.length; cut++) {
      const parser = new SSEParser()
      const events = [...parser.push(text.slice(0, cut)), ...parser.push(text.slice(cut))]
      expect(events).toEqual([{ id: '41', event: 'new', data: '{"uids":[7]}' }])
    }
  })

  it('ignores comments and joins multi-line data', () => {
    const parser = new SSEParser()
    expect(parser.push(': heartbeat\n\nevent: x\ndata: a\ndata: b\n\n')).toEqual([{ id: null, event: 'x', data: 'a\nb' }])
  })

  it('accepts CRLF line endings, even split between chunks', () => {
    const parser = new SSEParser()
    expect(parser.push('event: x\r')).toEqual([])
    expect(parser.push('\ndata: 1\r\n\r\n')).toEqual([{ id: null, event: 'x', data: '1' }])
  })
})

describe('openEventStream', () => {
  afterEach(() => vi.restoreAllMocks())

  function streamResponse(chunks: string[]): Response {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        for (const c of chunks) controller.enqueue(new TextEncoder().encode(c))
        controller.close()
      },
    })
    return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
  }

  it('sends Last-Event-ID, delivers events and reports a clean end', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(streamResponse([': connected\n\nid: 5\nevent: re', 'moved\ndata: {}\n\n']))
    const events: string[] = []
    const ended = new Promise<unknown>((resolve) =>
      openEventStream('acct', 'Sent Items', {
        lastEventId: '4',
        baseUrl: 'http://x',
        onEvent: (e) => events.push(`${e.id}:${e.event}`),
        onEnd: resolve,
      }),
    )
    expect(await ended).toBeNull()
    expect(events).toEqual(['5:removed'])
    const [url, init] = fetchMock.mock.calls[0]!
    expect(url).toBe('http://x/api/v1/accounts/acct/events?folder=Sent%20Items')
    expect((init!.headers as Record<string, string>)['Last-Event-ID']).toBe('4')
  })

  it('reports every chunk received, comments included', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(streamResponse([': connected\n\n', ': heartbeat\n\n']))
    const onData = vi.fn()
    await new Promise<unknown>((resolve) =>
      openEventStream('acct', 'INBOX', { baseUrl: 'http://x', onEvent: () => {}, onData, onEnd: resolve }),
    )
    expect(onData).toHaveBeenCalledTimes(2)
  })

  it('reports an error response as an ApiError', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ error: 'unsupported_extension', message: 'off' }), { status: 404 }),
    )
    const err = await new Promise<unknown>((resolve) =>
      openEventStream('acct', 'INBOX', { baseUrl: 'http://x', onEvent: () => {}, onEnd: resolve }),
    )
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).code).toBe('unsupported_extension')
  })

  it('reports nothing after close', async () => {
    let abortSignal: AbortSignal | undefined
    vi.spyOn(globalThis, 'fetch').mockImplementation((_url, init) => {
      abortSignal = init?.signal ?? undefined
      return new Promise((_resolve, reject) => abortSignal?.addEventListener('abort', () => reject(new Error('aborted'))))
    })
    const onEnd = vi.fn()
    const close = openEventStream('acct', 'INBOX', { baseUrl: 'http://x', onEvent: () => {}, onEnd })
    close()
    await Promise.resolve()
    await Promise.resolve()
    expect(abortSignal?.aborted).toBe(true)
    expect(onEnd).not.toHaveBeenCalled()
  })
})

describe('connectLiveFolder', () => {
  type Opened = OpenEventStreamOptions & { closed: boolean }
  let opened: Opened[]
  const openStream = (_a: string, _f: string, options: OpenEventStreamOptions) => {
    const entry: Opened = { ...options, closed: false }
    opened.push(entry)
    return () => {
      entry.closed = true
    }
  }

  let stops: (() => void)[]
  const connect = (...args: Parameters<typeof connectLiveFolder>) => {
    const stop = connectLiveFolder(...args)
    stops.push(stop)
    return stop
  }

  beforeEach(() => {
    opened = []
    stops = []
    vi.useFakeTimers()
  })
  afterEach(() => {
    for (const stop of stops) stop()
    vi.useRealTimers()
  })

  it('reconnects with backoff and the last event id', () => {
    const statuses: string[] = []
    const events: string[] = []
    const stop = connect('acct', 'INBOX', { openStream, onEvent: (e) => events.push(e.event), onStatus: (s) => statuses.push(s) })

    opened[0]!.onOpen?.()
    opened[0]!.onEvent({ id: '9', event: 'new', data: '{}' })
    opened[0]!.onEnd(new Error('network'))
    expect(statuses).toEqual(['connecting', 'open', 'reconnecting'])

    vi.advanceTimersByTime(999)
    expect(opened).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(opened).toHaveLength(2)
    expect(opened[1]!.lastEventId).toBe('9')

    opened[1]!.onEnd(new Error('again'))
    vi.advanceTimersByTime(1999)
    expect(opened).toHaveLength(2)
    vi.advanceTimersByTime(1)
    expect(opened).toHaveLength(3)

    expect(events).toEqual(['new'])
    stop()
    expect(opened[2]!.closed).toBe(true)
  })

  it('passes a server event through without touching the last event id', () => {
    const events: { event: string; data: string }[] = []
    connect('acct', 'INBOX', { openStream, onEvent: (e) => events.push({ event: e.event, data: e.data }) })

    opened[0]!.onOpen?.()
    opened[0]!.onEvent({ id: '5', event: 'new', data: '{}' })
    opened[0]!.onEvent({ id: null, event: 'server', data: '{"reachable": false}' })
    opened[0]!.onEnd(new Error('network'))
    vi.advanceTimersByTime(1000)

    expect(events).toEqual([
      { event: 'new', data: '{}' },
      { event: 'server', data: '{"reachable": false}' },
    ])
    expect(opened[1]!.lastEventId).toBe('5')
  })

  it('refreshes the token and reconnects when it expired', async () => {
    const refreshToken = vi.fn().mockResolvedValue(true)
    connect('acct', 'INBOX', { openStream, onEvent: () => {}, refreshToken })
    opened[0]!.onOpen?.()
    opened[0]!.onEvent({ id: '3', event: 'token-expired', data: '{}' })
    opened[0]!.onEnd(null)
    await vi.waitFor(() => expect(opened).toHaveLength(2))
    expect(refreshToken).toHaveBeenCalledOnce()
    expect(opened[1]!.lastEventId).toBe('3')
  })

  it('backs off and reconnects when the token refresh fails without signing out', async () => {
    const statuses: string[] = []
    const refreshToken = vi.fn().mockRejectedValue(new ApiError({ status: 503, code: undefined, message: 'down' }))
    connect('acct', 'INBOX', { openStream, onEvent: () => {}, onStatus: (s) => statuses.push(s), refreshToken })
    opened[0]!.onOpen?.()
    opened[0]!.onEvent({ id: '4', event: 'token-expired', data: '{}' })
    opened[0]!.onEnd(null)
    await vi.waitFor(() => expect(statuses.at(-1)).toBe('reconnecting'))
    vi.advanceTimersByTime(1000)
    expect(opened).toHaveLength(2)
    expect(opened[1]!.lastEventId).toBe('4')
  })

  it('stops when the token refresh finds the session gone', async () => {
    const statuses: string[] = []
    const refreshToken = vi.fn().mockResolvedValue(false)
    connect('acct', 'INBOX', { openStream, onEvent: () => {}, onStatus: (s) => statuses.push(s), refreshToken })
    opened[0]!.onEvent({ id: '5', event: 'token-expired', data: '{}' })
    opened[0]!.onEnd(null)
    await vi.waitFor(() => expect(statuses.at(-1)).toBe('unavailable'))
    vi.advanceTimersByTime(60_000)
    expect(opened).toHaveLength(1)
  })

  it('stops when live updates are unavailable', () => {
    const statuses: string[] = []
    connect('acct', 'INBOX', { openStream, onEvent: () => {}, onStatus: (s) => statuses.push(s) })
    opened[0]!.onEnd(new ApiError({ status: 404, code: 'unsupported_extension', message: 'off' }))
    vi.advanceTimersByTime(60_000)
    expect(opened).toHaveLength(1)
    expect(statuses.at(-1)).toBe('unavailable')
  })

  it('stops on a 409 reauth_required instead of reconnecting', () => {
    const statuses: string[] = []
    const refreshToken = vi.fn().mockResolvedValue(true)
    connect('acct', 'INBOX', { openStream, onEvent: () => {}, onStatus: (s) => statuses.push(s), refreshToken })
    opened[0]!.onEnd(new ApiError({ status: 409, code: 'reauth_required', message: 'credentials rejected' }))
    vi.advanceTimersByTime(60_000)
    expect(opened).toHaveLength(1)
    expect(refreshToken).not.toHaveBeenCalled()
    expect(statuses.at(-1)).toBe('unavailable')
  })

  it('reconnects at once when the browser comes back online', () => {
    connect('acct', 'INBOX', { openStream, onEvent: () => {} })
    opened[0]!.onEnd(new Error('offline'))
    window.dispatchEvent(new Event('online'))
    expect(opened).toHaveLength(2)
  })

  it('pauses while hidden for long and resumes when shown', () => {
    connect('acct', 'INBOX', { openStream, onEvent: () => {} })
    opened[0]!.onOpen?.()
    opened[0]!.onEvent({ id: '12', event: 'new', data: '{}' })

    Object.defineProperty(document, 'hidden', { configurable: true, value: true })
    document.dispatchEvent(new Event('visibilitychange'))
    // Heartbeats keep arriving while hidden, so the 40 s silence check stays quiet.
    for (let t = 0; t < HIDDEN_PAUSE_MS; t += 25_000) {
      vi.advanceTimersByTime(Math.min(25_000, HIDDEN_PAUSE_MS - t))
      if (!opened[0]!.closed) opened[0]!.onData?.()
    }
    expect(opened).toHaveLength(1)
    expect(opened[0]!.closed).toBe(true)

    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
    document.dispatchEvent(new Event('visibilitychange'))
    expect(opened).toHaveLength(2)
    expect(opened[1]!.lastEventId).toBe('12')
  })
  describe('Eigenpost health', () => {
    let down: boolean[]
    let onLine: ReturnType<typeof vi.spyOn>

    beforeEach(() => {
      down = []
      setEigenpostReporter((d) => down.push(d))
      onLine = vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(true)
    })
    afterEach(() => {
      setEigenpostReporter(null)
      onLine.mockRestore()
    })

    it('reports Eigenpost down after 40 s of silence and reconnects with the last event id', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onOpen?.()
      opened[0]!.onEvent({ id: '7', event: 'new', data: '{}' })
      vi.advanceTimersByTime(30_000)
      opened[0]!.onData?.()
      vi.advanceTimersByTime(STREAM_SILENCE_MS - 1)
      expect(down).not.toContain(true)
      expect(opened).toHaveLength(1)

      vi.advanceTimersByTime(1)
      expect(down.at(-1)).toBe(true)
      expect(opened[0]!.closed).toBe(true)
      expect(opened).toHaveLength(2)
      expect(opened[1]!.lastEventId).toBe('7')

      opened[1]!.onOpen?.()
      opened[1]!.onData?.() // ": heartbeat"
      expect(down.at(-1)).toBe(false)
    })

    it('reports Eigenpost down when the connect fails on the network while online', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onEnd(new TypeError('Failed to fetch'))
      expect(down).toEqual([true])
    })

    it('does not report Eigenpost down for a network failure while offline', () => {
      onLine.mockReturnValue(false)
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onEnd(new TypeError('Failed to fetch'))
      expect(down).toEqual([])
    })

    it('reports Eigenpost down for a 5xx error page before the stream starts', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onEnd(new ApiError({ status: 502, code: undefined, message: 'Request failed with status 502' }))
      expect(down).toEqual([true])
    })

    it('leaves a 502 imap_unavailable to the mail server state', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onEnd(new ApiError({ status: 502, code: 'imap_unavailable', message: 'down' }))
      expect(down).toEqual([])
    })

    it('does not report a dropped open stream as Eigenpost down', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onOpen?.()
      opened[0]!.onEnd(new TypeError('network error'))
      expect(down).not.toContain(true)
    })
  })

  describe('reconnectLiveNow', () => {
    it('skips the backoff once, with the last event id', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onOpen?.()
      opened[0]!.onEvent({ id: '21', event: 'new', data: '{}' })
      opened[0]!.onEnd(new Error('network'))
      expect(opened).toHaveLength(1)

      reconnectLiveNow()
      expect(opened).toHaveLength(2)
      expect(opened[1]!.lastEventId).toBe('21')

      vi.advanceTimersByTime(30_000)
      expect(opened).toHaveLength(2)
    })

    it('leaves an open stream and a connect in flight alone', () => {
      connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      reconnectLiveNow() // connecting
      expect(opened).toHaveLength(1)
      opened[0]!.onOpen?.()
      reconnectLiveNow() // open
      expect(opened).toHaveLength(1)
      expect(opened[0]!.closed).toBe(false)
    })

    it('does nothing once stopped', () => {
      const stop = connect('acct', 'INBOX', { openStream, onEvent: () => {} })
      opened[0]!.onEnd(new Error('network'))
      stop()
      reconnectLiveNow()
      expect(opened).toHaveLength(1)
    })
  })
})
