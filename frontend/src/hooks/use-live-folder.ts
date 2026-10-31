/**
 * `useLiveFolder` keeps a live stream open on the folder being shown and turns its
 * events (specs/010 contracts/live-events.md) into calls on `handlers`, which apply
 * them to the list without disturbing the user's place:
 *
 * - `new`: the announced UIDs are fetched by UID, 100 per request (without previews,
 *   which follow), and inserted;
 * - `removed`, `flags`: applied as sent;
 * - `new` and `removed` carry the folder's `exists` after the change (specs/023), which
 *   goes to `onExists` for the header's total;
 * - `flagsMayHaveChanged` (servers without CONDSTORE): the first page's flags are
 *   refetched and applied;
 * - `reload`: the list reloads from its first page;
 * - `inbox`: the inbox count is updated;
 * - `folderGone`: the folder was deleted or renamed elsewhere;
 * - `server`: the account's mail server stopped or started answering (spec 013).
 *
 * `reconnecting` turns true once the stream has been down for 10 s, so the list can
 * say it may be out of date.
 */
import { useEffect, useRef, useState } from 'react'
import { LIST_BY_UID_MAX, listMessages, listMessagesByUid } from '@/lib/api'
import type { MessageSummary } from '@/lib/api-types'
import { connectLiveFolder, type LiveStatus, type StreamEvent } from '@/lib/event-stream'
import { fetchAllPreviews } from '@/hooks/use-messages'

export interface LiveFlagChange {
  uid: number
  flags: string[]
}

export interface LiveFolderHandlers {
  /** `uidValidity` is the folder's, reported with `rows` (specs/012). */
  onInsert: (rows: MessageSummary[], uidValidity: number) => void
  onPreviews: (previews: Record<number, string>, uids: number[]) => void
  onRemoved: (uids: number[]) => void
  /** The folder's message count after a `new` or `removed` event (specs/023). */
  onExists?: (exists: number) => void
  onFlags: (changes: LiveFlagChange[]) => void
  onReload: () => void
  onInbox: (counts: { messages: number; unseen: number }) => void
  onFolderGone: () => void
  /** `server` event: whether the account's mail server answers. */
  onServer?: (reachable: boolean) => void
}

export interface UseLiveFolderResult {
  status: LiveStatus | null
  reconnecting: boolean
}

/** How many rows `flagsMayHaveChanged` looks at: the list's first page. */
const FIRST_PAGE = 50
/** How long the stream may be down before the list says it is reconnecting. */
export const RECONNECTING_AFTER_MS = 10_000

export function useLiveFolder(
  accountId: string,
  folder: string | null,
  handlers: LiveFolderHandlers,
): UseLiveFolderResult {
  const handlersRef = useRef(handlers)
  handlersRef.current = handlers
  const [status, setStatus] = useState<LiveStatus | null>(null)
  const [reconnecting, setReconnecting] = useState(false)

  useEffect(() => {
    setStatus(null)
    setReconnecting(false)
    if (!accountId || folder === null) return

    let active = true
    const aborter = new AbortController()
    let downTimer: ReturnType<typeof setTimeout> | null = null
    const h = () => handlersRef.current

    const firstPage = () =>
      listMessages(accountId, folder, { limit: FIRST_PAGE, deferPreviews: true }).then((page) => page.messages)

    /** Fetches and inserts one chunk of new UIDs; its failure leaves the other chunks alone. */
    const insertNew = (chunk: number[]) =>
      listMessagesByUid(accountId, folder, chunk, { deferPreviews: true }, undefined, aborter.signal)
        .then(({ messages: added, uidValidity }) => {
          if (!active || added.length === 0) return
          h().onInsert(added, uidValidity)
          const pending = added.map((r) => r.uid)
          return fetchAllPreviews(accountId, folder, pending)
            .catch((err: unknown): Record<number, string> => {
              if (active) console.warn('Live update: fetching previews failed', err)
              return {}
            })
            .then((previews) => {
              if (active) h().onPreviews(previews, pending)
            })
        })
        .catch((err: unknown) => {
          if (active) console.warn('Live update: fetching new messages failed', err)
        })

    const handle = (event: StreamEvent) => {
      if (!active) return
      let data: Record<string, unknown> = {}
      try {
        data = JSON.parse(event.data) as Record<string, unknown>
      } catch (err) {
        if (!(err instanceof SyntaxError)) throw err
        console.warn(`Live event "${event.event}" dropped: malformed data`)
        return
      }
      // `exists` on `new`/`removed` (specs/023 contracts/essentials.md §4): the latest wins.
      if ((event.event === 'new' || event.event === 'removed') && typeof data.exists === 'number') {
        if (Number.isSafeInteger(data.exists) && data.exists >= 0) h().onExists?.(data.exists)
      }
      switch (event.event) {
        case 'new': {
          const raw = Array.isArray(data.uids) ? (data.uids as unknown[]) : []
          const uids = [...new Set(raw.filter((u): u is number => typeof u === 'number' && Number.isSafeInteger(u) && u > 0))]
          for (let i = 0; i < uids.length; i += LIST_BY_UID_MAX) {
            void insertNew(uids.slice(i, i + LIST_BY_UID_MAX))
          }
          break
        }
        case 'removed':
          h().onRemoved((data.uids as number[] | undefined) ?? [])
          break
        case 'flags':
          h().onFlags((data.changes as LiveFlagChange[] | undefined) ?? [])
          break
        case 'flagsMayHaveChanged':
          void firstPage()
            .then((rows) => {
              if (active) h().onFlags(rows.map((r) => ({ uid: r.uid, flags: r.flags })))
            })
            .catch((err: unknown) => console.warn('Live update: refreshing flags failed', err))
          break
        case 'reload':
          h().onReload()
          break
        case 'inbox':
          h().onInbox({ messages: Number(data.messages ?? 0), unseen: Number(data.unseen ?? 0) })
          break
        case 'folderGone':
          h().onFolderGone()
          break
        case 'server':
          if (typeof data.reachable === 'boolean') h().onServer?.(data.reachable)
          else console.warn('Live event "server" dropped: malformed data')
          break
      }
    }

    const stop = connectLiveFolder(accountId, folder, {
      onEvent: handle,
      onStatus: (next) => {
        if (!active) return
        setStatus(next)
        if (next === 'open' || next === 'unavailable') {
          if (downTimer) clearTimeout(downTimer)
          downTimer = null
          setReconnecting(false)
        } else if (next === 'reconnecting' && !downTimer) {
          downTimer = setTimeout(() => {
            if (active) setReconnecting(true)
          }, RECONNECTING_AFTER_MS)
        }
      },
    })
    return () => {
      active = false
      aborter.abort()
      if (downTimer) clearTimeout(downTimer)
      stop()
    }
  }, [accountId, folder])

  return { status, reconnecting }
}
