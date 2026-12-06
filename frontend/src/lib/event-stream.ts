/**
 * Live-update stream for one open folder.
 *
 * The backend sends Server-Sent Events, but the browser's `EventSource` can't send the
 * `Authorization: Bearer` header every other call uses, so the stream is read with
 * `fetch` and parsed here (`SSEParser`). `openEventStream` is one connection;
 * `connectLiveFolder` keeps one open: it reconnects with backoff and `Last-Event-ID`
 * (so missed events are replayed), refreshes the token when the server says it
 * expired, reconnects at once when the browser comes back online or `reconnectLiveNow`
 * is called, and pauses while the tab has been hidden for a while. It also reports
 * whether Eigenpost answers: a failed connect or 40 s without a byte is down,
 * any byte is up.
 */
import {
  ApiError,
  authorizedFetch,
  DEFAULT_BASE_URL,
  refreshAccessToken,
  reportEigenpost,
  throwApiError,
} from '@/lib/api'

/** One parsed SSE event. `id` is null when the event carried none. */
export interface StreamEvent {
  id: string | null
  event: string
  data: string
}

/**
 * Incremental SSE parser (the WHATWG event-stream format, minus `retry`): feed it
 * decoded text in whatever chunks arrive and it returns the complete events so far.
 * Lines may be split across chunks; comment lines (`:`) are ignored; several `data:`
 * lines are joined with `\n`.
 */
export class SSEParser {
  private buffer = ''
  private id: string | null = null
  private event = ''
  private data: string[] = []

  push(text: string): StreamEvent[] {
    this.buffer += text
    const out: StreamEvent[] = []
    let newline: number
    while ((newline = this.buffer.search(/\r\n|\r|\n/)) >= 0) {
      const line = this.buffer.slice(0, newline)
      const sepLength = this.buffer.startsWith('\r\n', newline) ? 2 : 1
      // A lone trailing "\r" might be the first half of "\r\n": wait for more.
      if (sepLength === 1 && this.buffer[newline] === '\r' && newline === this.buffer.length - 1) break
      this.buffer = this.buffer.slice(newline + sepLength)
      const event = this.line(line)
      if (event) out.push(event)
    }
    return out
  }

  private line(line: string): StreamEvent | null {
    if (line === '') {
      if (this.data.length === 0 && this.event === '') return null
      const event: StreamEvent = { id: this.id, event: this.event || 'message', data: this.data.join('\n') }
      this.event = ''
      this.data = []
      this.id = null
      return event
    }
    if (line.startsWith(':')) return null
    const colon = line.indexOf(':')
    const field = colon < 0 ? line : line.slice(0, colon)
    let value = colon < 0 ? '' : line.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'data') this.data.push(value)
    else if (field === 'event') this.event = value
    else if (field === 'id') this.id = value
    return null
  }
}

export interface OpenEventStreamOptions {
  lastEventId?: string | null
  onOpen?: () => void
  /** Called for every chunk received, comments (heartbeats) included. */
  onData?: () => void
  onEvent: (event: StreamEvent) => void
  /** Called once when the stream ends: `null` for a clean end by the server, an
   * `ApiError` for an error response, any other error for a network failure. Never
   * called after `close()`. */
  onEnd: (error: unknown) => void
  baseUrl?: string
}

/** Opens one stream on `folder`. Returns a function that closes it. */
export function openEventStream(accountId: string, folder: string, options: OpenEventStreamOptions): () => void {
  const path = `/api/v1/accounts/${encodeURIComponent(accountId)}/events?folder=${encodeURIComponent(folder)}`
  return openEventStreamAt(path, options)
}

/** Opens one stream on the API path `path` (with its query). Returns a function that closes it. */
export function openEventStreamAt(path: string, options: OpenEventStreamOptions): () => void {
  const controller = new AbortController()
  const baseUrl = options.baseUrl ?? DEFAULT_BASE_URL
  const url = `${baseUrl}${path}`
  const headers: Record<string, string> = { Accept: 'text/event-stream' }
  if (options.lastEventId) headers['Last-Event-ID'] = options.lastEventId

  const run = async () => {
    const response = await authorizedFetch(url, { headers, signal: controller.signal }, baseUrl)
    if (!response.ok) await throwApiError(response)
    if (!response.body) throw new Error('streaming is not supported')
    options.onOpen?.()
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    const parser = new SSEParser()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      options.onData?.()
      for (const event of parser.push(decoder.decode(value, { stream: true }))) {
        options.onEvent(event)
      }
    }
  }

  run().then(
    () => {
      if (!controller.signal.aborted) options.onEnd(null)
    },
    (err: unknown) => {
      if (!controller.signal.aborted) options.onEnd(err)
    },
  )
  return () => controller.abort()
}

/** The live connection's state, for the UI. */
export type LiveStatus = 'connecting' | 'open' | 'reconnecting' | 'unavailable'

export interface LiveFolderConnectionOptions {
  /** Every event except `token-expired`, which is handled here. */
  onEvent: (event: StreamEvent) => void
  onStatus?: (status: LiveStatus) => void
  baseUrl?: string
  /** Test seams. */
  openStream?: typeof openEventStream
  refreshToken?: () => Promise<boolean>
}

/** Reconnect delays: 1, 2, 4, 8 s, then 10 s (the server restarts watches within
 * 10 s too, so a recovery stays within 30 s). */
export const RECONNECT_DELAYS_MS = [1000, 2000, 4000, 8000, 10000]
/** A tab hidden this long stops streaming until it is shown again. */
export const HIDDEN_PAUSE_MS = 5 * 60 * 1000
/** No byte for this long (the server sends a heartbeat every 25 s) means Eigenpost is
 * not answering: the stream is dropped and reopened. */
export const STREAM_SILENCE_MS = 40_000

/** Each open live connection's "skip the backoff" hook. */
const liveConnections = new Set<() => void>()

/**
 * Catch-up after an outage: every live connection waiting out its backoff
 * reconnects now, with `Last-Event-ID`. An open stream or a connect in flight is left
 * alone.
 */
export function reconnectLiveNow(): void {
  for (const reconnect of liveConnections) reconnect()
}

/** A connect that failed because Eigenpost didn't answer: a network failure while online,
 * or a 5xx that isn't Eigenpost's JSON error (a proxy's error page). */
function isEigenpostDown(error: unknown): boolean {
  if (error instanceof TypeError) return navigator.onLine
  return error instanceof ApiError && error.status >= 500 && error.code === undefined
}

/**
 * Keeps a live stream open on `folder` until the returned function is called.
 */
export function connectLiveFolder(
  accountId: string,
  folder: string,
  options: LiveFolderConnectionOptions,
): () => void {
  const open = options.openStream ?? openEventStream
  const refresh = options.refreshToken ?? (() => refreshAccessToken(options.baseUrl))
  let lastEventId: string | null = null
  let closeStream: (() => void) | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let hiddenTimer: ReturnType<typeof setTimeout> | null = null
  let silenceTimer: ReturnType<typeof setTimeout> | null = null
  let attempt = 0
  let stopped = false
  let paused = false
  let status: LiveStatus | null = null

  const setStatus = (next: LiveStatus) => {
    if (next !== status) {
      status = next
      options.onStatus?.(next)
    }
  }

  const clearSilence = () => {
    if (silenceTimer) clearTimeout(silenceTimer)
    silenceTimer = null
  }

  /** (Re)starts the 40 s watch: silence closes the stream and connects again. */
  const watchSilence = () => {
    clearSilence()
    silenceTimer = setTimeout(() => {
      silenceTimer = null
      if (navigator.onLine) reportEigenpost(true)
      connect()
    }, STREAM_SILENCE_MS)
  }

  const received = () => {
    reportEigenpost(false)
    watchSilence()
  }

  const connect = () => {
    if (stopped || paused) return
    if (retryTimer) {
      clearTimeout(retryTimer)
      retryTimer = null
    }
    closeStream?.()
    let tokenExpired = false
    let streamOpen = false
    watchSilence()
    closeStream = open(accountId, folder, {
      lastEventId,
      baseUrl: options.baseUrl,
      onOpen: () => {
        streamOpen = true
        attempt = 0
        received()
        setStatus('open')
      },
      onData: received,
      onEvent: (event) => {
        if (event.id) lastEventId = event.id
        if (event.event === 'token-expired') {
          tokenExpired = true
          return
        }
        options.onEvent(event)
      },
      onEnd: (error) => {
        closeStream = null
        clearSilence()
        if (stopped) return
        if (!streamOpen && isEigenpostDown(error)) reportEigenpost(true)
        if (
          error instanceof ApiError &&
          (error.code === 'unsupported_extension' || error.code === 'reauth_required' || error.status === 401)
        ) {
          // Live updates are off on this server, the account's mail credentials need
          // updating, or the session is gone: the user refreshes by hand from here on.
          setStatus('unavailable')
          return
        }
        if (tokenExpired) {
          // Signed out (false): stop. Server unreachable (rejected): back off and retry.
          refresh().then(
            (ok) => {
              if (stopped) return
              if (ok) connect()
              else setStatus('unavailable')
            },
            () => scheduleReconnect(),
          )
          return
        }
        scheduleReconnect()
      },
    })
    if (status !== 'open') setStatus(status === null ? 'connecting' : 'reconnecting')
  }

  const scheduleReconnect = () => {
    if (stopped || paused) return
    setStatus('reconnecting')
    const delay = RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)]
    attempt++
    retryTimer = setTimeout(connect, delay)
  }

  // Back online: try now instead of waiting out the backoff.
  const onOnline = () => {
    if (status !== 'open' && status !== 'unavailable') connect()
  }
  // Catch-up: only a connection waiting out its backoff reconnects.
  const skipBackoff = () => {
    if (retryTimer) connect()
  }
  const onVisibility = () => {
    if (document.hidden) {
      hiddenTimer = setTimeout(() => {
        paused = true
        if (retryTimer) clearTimeout(retryTimer)
        retryTimer = null
        clearSilence()
        closeStream?.()
        closeStream = null
      }, HIDDEN_PAUSE_MS)
      return
    }
    if (hiddenTimer) clearTimeout(hiddenTimer)
    hiddenTimer = null
    if (paused) {
      paused = false
      connect() // with Last-Event-ID: replayed, or "reload"
    }
  }
  window.addEventListener('online', onOnline)
  document.addEventListener('visibilitychange', onVisibility)
  liveConnections.add(skipBackoff)

  connect()

  return () => {
    stopped = true
    if (retryTimer) clearTimeout(retryTimer)
    if (hiddenTimer) clearTimeout(hiddenTimer)
    clearSilence()
    liveConnections.delete(skipBackoff)
    window.removeEventListener('online', onOnline)
    document.removeEventListener('visibilitychange', onVisibility)
    closeStream?.()
  }
}
