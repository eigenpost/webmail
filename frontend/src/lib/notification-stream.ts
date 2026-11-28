/**
 * The person's new-mail stream, across every account (`GET /api/v1/notifications/events`).
 * Only the tab holding the notifier lock opens it (`hooks/use-notifier.ts`).
 *
 * It is read like the folder stream (`lib/event-stream.ts`): with `fetch`, so the access token
 * goes in the header, a fresh token and a new connection when the server says the token
 * expired, backoff on failure and at once when the browser is back online. Unlike the folder
 * stream it keeps running while the tab is hidden, since a hidden tab is when notifications
 * matter, and it sends no `Last-Event-ID`: the server starts each connection from fresh
 * counts, so mail that arrived in between shows in the counts rather than notifying late.
 */
import { ApiError, refreshAccessToken } from '@/lib/api'
import { openEventStreamAt, RECONNECT_DELAYS_MS, STREAM_SILENCE_MS, type StreamEvent } from '@/lib/event-stream'

export const NOTIFICATIONS_PATH = '/api/v1/notifications/events'

export interface ArrivedMessage {
  accountId: string
  folder: string
  uid: number
  uidValidity: number
  from: { name: string; email: string }
  subject: string
}

/** New unread mail gathered over a moment: at most five messages listed, `count` all of them. */
export interface Arrived {
  messages: ArrivedMessage[]
  count: number
}

export interface FolderCount {
  accountId: string
  folder: string
  unseen: number
}

export interface NotificationStreamOptions {
  onArrived: (arrived: Arrived) => void
  onCounts: (folders: FolderCount[]) => void
  /** A new connection is open: counts sent before it are stale. */
  onOpen?: () => void
  /** The stream ended for good: notifications were turned off, the session is gone, or
   * this server has no such stream. */
  onStopped?: (reason: 'off' | 'signed-out' | 'unavailable') => void
  /** Test seams. */
  openStream?: typeof openEventStreamAt
  refreshToken?: () => Promise<boolean>
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function parseJson(data: string, event: string): unknown {
  try {
    return JSON.parse(data)
  } catch (err) {
    console.warn(`Ignoring an unreadable ${event} event`, err)
    return null
  }
}

function parseMessage(value: unknown): ArrivedMessage | null {
  if (!isRecord(value)) return null
  const { accountId, folder, uid, uidValidity, from, subject } = value
  if (typeof accountId !== 'string' || typeof folder !== 'string') return null
  if (typeof uid !== 'number' || typeof uidValidity !== 'number') return null
  const sender = isRecord(from) ? from : {}
  return {
    accountId,
    folder,
    uid,
    uidValidity,
    from: {
      name: typeof sender.name === 'string' ? sender.name : '',
      email: typeof sender.email === 'string' ? sender.email : '',
    },
    subject: typeof subject === 'string' ? subject : '',
  }
}

export function parseArrived(data: string): Arrived | null {
  const value = parseJson(data, 'arrived')
  if (!isRecord(value) || !Array.isArray(value.messages)) return null
  const messages = value.messages.map(parseMessage).filter((m): m is ArrivedMessage => m !== null)
  const count = typeof value.count === 'number' && value.count >= messages.length ? value.count : messages.length
  if (count === 0) return null
  return { messages, count }
}

export function parseCounts(data: string): FolderCount[] | null {
  const value = parseJson(data, 'counts')
  if (!isRecord(value) || !Array.isArray(value.folders)) return null
  const folders: FolderCount[] = []
  for (const entry of value.folders) {
    if (!isRecord(entry)) continue
    const { accountId, folder, unseen } = entry
    if (typeof accountId === 'string' && typeof folder === 'string' && typeof unseen === 'number' && unseen >= 0) {
      folders.push({ accountId, folder, unseen })
    }
  }
  return folders
}

/** Keeps the stream open until the returned function is called or the stream stops. */
export function connectNotificationStream(options: NotificationStreamOptions): () => void {
  const open = options.openStream ?? openEventStreamAt
  const refresh = options.refreshToken ?? (() => refreshAccessToken())
  let closeStream: (() => void) | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let silenceTimer: ReturnType<typeof setTimeout> | null = null
  let attempt = 0
  let stopped = false
  let streamOpen = false

  const clearSilence = () => {
    if (silenceTimer) clearTimeout(silenceTimer)
    silenceTimer = null
  }

  // A connection a proxy left hanging sends nothing, not even the heartbeat: reconnect.
  const watchSilence = () => {
    clearSilence()
    silenceTimer = setTimeout(() => {
      silenceTimer = null
      connect()
    }, STREAM_SILENCE_MS)
  }

  const stop = (reason: 'off' | 'signed-out' | 'unavailable') => {
    if (stopped) return
    stopped = true
    cleanup()
    options.onStopped?.(reason)
  }

  const handle = (event: StreamEvent) => {
    if (event.event === 'arrived') {
      const arrived = parseArrived(event.data)
      if (arrived) options.onArrived(arrived)
    } else if (event.event === 'counts') {
      const folders = parseCounts(event.data)
      if (folders) options.onCounts(folders)
    } else if (event.event === 'off') {
      stop('off')
    }
    // `server` says an account's server stopped or started answering: nothing to show here.
  }

  const connect = () => {
    if (stopped) return
    if (retryTimer) {
      clearTimeout(retryTimer)
      retryTimer = null
    }
    closeStream?.()
    let tokenExpired = false
    streamOpen = false
    watchSilence()
    closeStream = open(NOTIFICATIONS_PATH, {
      onOpen: () => {
        streamOpen = true
        attempt = 0
        options.onOpen?.()
      },
      onData: watchSilence,
      onEvent: (event) => {
        if (event.event === 'token-expired') {
          tokenExpired = true
          return
        }
        handle(event)
      },
      onEnd: (error) => {
        closeStream = null
        streamOpen = false
        clearSilence()
        if (stopped) return
        if (error instanceof ApiError && error.status === 401) {
          stop('signed-out')
          return
        }
        // An older server without the stream, or a request it will never accept.
        if (error instanceof ApiError && error.status >= 400 && error.status < 500 && error.status !== 429) {
          console.warn('New-mail stream refused', error)
          stop('unavailable')
          return
        }
        if (tokenExpired) {
          refresh().then(
            (ok) => {
              if (stopped) return
              if (ok) connect()
              else stop('signed-out')
            },
            () => scheduleReconnect(),
          )
          return
        }
        scheduleReconnect()
      },
    })
  }

  const scheduleReconnect = () => {
    if (stopped) return
    const delay = RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)]
    attempt++
    retryTimer = setTimeout(connect, delay)
  }

  const onOnline = () => {
    if (!streamOpen) connect()
  }

  const cleanup = () => {
    if (retryTimer) clearTimeout(retryTimer)
    retryTimer = null
    clearSilence()
    window.removeEventListener('online', onOnline)
    closeStream?.()
    closeStream = null
  }

  window.addEventListener('online', onOnline)
  connect()

  return () => {
    stopped = true
    cleanup()
  }
}
