/**
 * `useLiveFolder` keeps a live stream open on the folder being shown and turns its
 * events (specs/010 contracts/live-events.md) into calls on `handlers`, which apply
 * them to the list without disturbing the user's place:
 *
 * - `new`: the new rows are fetched (without previews, which follow) and inserted;
 * - `removed`, `flags`: applied as sent;
 * - `flagsMayHaveChanged` (servers without CONDSTORE): the first page's flags are
 *   refetched and applied;
 * - `reload`: the list reloads from its first page;
 * - `inbox`: the inbox count is updated;
 * - `folderGone`: the folder was deleted or renamed elsewhere.
 *
 * `reconnecting` turns true once the stream has been down for 10 s, so the list can
 * say it may be out of date.
 */
import { useEffect, useRef, useState } from 'react'
import { listMessages } from '@/lib/api'
import type { MessageSummary } from '@/lib/api-types'
import { connectLiveFolder, type LiveStatus, type StreamEvent } from '@/lib/event-stream'
import { fetchAllPreviews } from '@/hooks/use-messages'

export interface LiveFlagChange {
  uid: number
  flags: string[]
}

export interface LiveFolderHandlers {
  onInsert: (rows: MessageSummary[]) => void
  onPreviews: (previews: Record<number, string>, uids: number[]) => void
  onRemoved: (uids: number[]) => void
  onFlags: (changes: LiveFlagChange[]) => void
  onReload: () => void
  onInbox: (counts: { messages: number; unseen: number }) => void
  onFolderGone: () => void
}

export interface UseLiveFolderResult {
  status: LiveStatus | null
  reconnecting: boolean
}

/** How many rows `new` and `flagsMayHaveChanged` look at: the list's first page. */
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
    let downTimer: ReturnType<typeof setTimeout> | null = null
    const h = () => handlersRef.current

    const firstPage = () => listMessages(accountId, folder, { limit: FIRST_PAGE, deferPreviews: true })

    const handle = (event: StreamEvent) => {
      let data: Record<string, unknown> = {}
      try {
        data = JSON.parse(event.data) as Record<string, unknown>
      } catch (err) {
        if (!(err instanceof SyntaxError)) throw err
        console.warn(`Live event "${event.event}" dropped: malformed data`)
        return
      }
      switch (event.event) {
        case 'new': {
          const uids = new Set((data.uids as number[] | undefined) ?? [])
          void firstPage()
            .then((rows) => {
              if (!active) return
              const added = rows.filter((r) => uids.has(r.uid))
              if (added.length === 0) return
              h().onInsert(added)
              const pending = added.map((r) => r.uid)
              return fetchAllPreviews(accountId, folder, pending)
                .catch(() => ({}) as Record<number, string>)
                .then((previews) => {
                  if (active) h().onPreviews(previews, pending)
                })
            })
            .catch((err: unknown) => console.warn('Live update: fetching new messages failed', err))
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
      if (downTimer) clearTimeout(downTimer)
      stop()
    }
  }, [accountId, folder])

  return { status, reconnecting }
}
