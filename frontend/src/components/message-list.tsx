/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, this component accumulates pages
 * locally so "load more" appends rather than replaces.
 *
 * Each row also carries the message-actions plan's single-message actions (mark
 * read/unread, archive, delete-as-move-to-trash) as a hover/focus-revealed icon
 * cluster (contracts/rest-api.md's `PATCH .../flags` and `POST .../move`). Archive/
 * Delete only render when the account's `specialFolders.archive`/`.trash` resolves to
 * a real folder name (hidden, not disabled, when it doesn't) — `App.tsx` supplies
 * `specialFolders` from its one shared `useFolders` call, so this component never
 * re-derives that resolution itself. When the folder being *viewed* is itself the
 * Archive folder, the Archive action becomes Unarchive (move back to `INBOX`)
 * instead — archiving an already-archived message isn't a real action.
 */
import { forwardRef, useEffect, useImperativeHandle, useRef, useState, type ReactNode } from 'react'
import { ArchiveIcon, ArchiveRestoreIcon, MailIcon, MailOpenIcon, SearchIcon, Trash2Icon } from 'lucide-react'
import { ApiError, moveMessage, setMessageFlags } from '@/lib/api'
import { useMessages, type MessageWindow } from '@/hooks/use-messages'
import type { MessageSummary, SpecialFolders } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

export interface MessageListProps {
  accountId: string
  folder: string | null
  selectedUid: number | null
  onSelectMessage: (message: MessageSummary) => void
  specialFolders?: SpecialFolders | null
  /** Called only when the message that was just archived/deleted was the one
   * currently selected — `nextMessage` is the sensible replacement selection (the
   * next-oldest remaining message, or `null` if the folder is now empty), so
   * `App.tsx` never strands the person on a dead "message not found" pane. */
  onMessageRemoved?: (nextMessage: MessageSummary | null) => void
  /** Called after any successful mark-read/unread, archive, delete, or undo — these
   * all can change a folder's unseen count or message membership, which `App.tsx`'s
   * shared `useFolders` call (and so the sidebar rail's unseen badges) has no other
   * way to learn about, since none of that lives in this component's own state. */
  onFoldersChanged?: () => void
  /** Fired whenever this component's own accumulated page list changes (fresh folder,
   * page loaded, load-more, row action) — lets `App.tsx` mirror the current ordering
   * without reaching into this component imperatively, purely so `message-view.tsx`'s
   * Previous/Next header buttons can step through it. */
  onMessagesChanged?: (messages: MessageSummary[]) => void
  /** Fired after this component's own row-level read/unread toggle succeeds, with the
   * message's new read state — `App.tsx` uses this (alongside `message-view.tsx`'s
   * "Mark unread" button) to keep its explicit-unread protection set in sync, so
   * auto-mark-read never overrides an unread state the person set on purpose,
   * regardless of which of the two mark-unread entry points they used. */
  onReadStateChanged?: (uid: number, read: boolean) => void
}

/** Imperative escape hatch so `App.tsx` can keep this component's own accumulated
 * list in sync when a message is archived/deleted from `message-view.tsx`'s header
 * actions instead of from a row here — those two call sites both perform the
 * `moveMessage` call themselves, but only this component owns the paginated list
 * that needs to visually drop the moved message. */
export interface MessageListHandle {
  /** Removes `uid` from the accumulated list (if present) and returns the sensible
   * next selection (or `null` if the list is now empty) — mirrors the same logic
   * used for this component's own row-level archive/delete actions. */
  removeMessage: (uid: number) => MessageSummary | null
  /** Optimistically flags `uid` as read in the accumulated list (if present and not
   * already read) — `App.tsx` calls this after opening a message from
   * `message-view.tsx`'s Previous/Next (which bypasses this component's own row
   * click handler entirely), so the row's unread dot/bold clears without waiting on
   * a full refetch. */
  markRead: (uid: number) => void
  /** Mirrors `markRead` for the opposite direction — `App.tsx` calls this after
   * `message-view.tsx`'s "Mark unread" toolbar button succeeds, since that action
   * has no other way to reach this component's own accumulated list either. */
  markUnread: (uid: number) => void
}

const PAGE_SIZE = 50

/** Distinct-per-`ApiErrorCode` copy for the mark read/unread, archive, and delete
 * actions below — matches the same pattern already used for the list's own load
 * error state (and folder-list.tsx/message-view.tsx's equivalents). */
function describeActionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      case 'reauth_required':
        return 'Please sign in again to continue.'
      case 'not_found':
        return 'Message not found — it may have already been moved.'
      default:
        return err.message || 'Something went wrong performing that action.'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong performing that action.'
}

interface PendingUndo {
  message: MessageSummary
  index: number
  kind: 'archived' | 'unarchived' | 'deleted'
  destFolder: string
  /** The message's UID in `destFolder`, from `moveMessage`'s result — IMAP UIDs are
   * unique only within one mailbox, so `message.uid` (its UID back in the *original*
   * folder) no longer identifies anything reliable in `destFolder`. `null` when the
   * server didn't report a new UID (no UIDPLUS support) — Undo is unavailable in that
   * case (see `handleUndo`), since there's no reliable way to address the message. */
  uidInDestFolder: number | null
}

export const MessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    accountId,
    folder,
    selectedUid,
    onSelectMessage,
    specialFolders,
    onMessageRemoved,
    onFoldersChanged,
    onMessagesChanged,
    onReadStateChanged,
  },
  ref,
) {
  const [win, setWin] = useState<MessageWindow>({ limit: PAGE_SIZE })
  const [accumulated, setAccumulated] = useState<MessageSummary[]>([])
  // A page shorter than PAGE_SIZE means the folder has no more messages before it —
  // the API returns a flat list with no total/hasMore field, so this is the only
  // signal available. Reset to true on every folder change (a fresh folder always
  // starts assuming there's at least one page to load).
  const [hasMore, setHasMore] = useState(true)
  const isLoadMoreRef = useRef(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [undo, setUndo] = useState<PendingUndo | null>(null)

  // Reset accumulated pages and the fetch window whenever the folder changes.
  useEffect(() => {
    isLoadMoreRef.current = false
    setWin({ limit: PAGE_SIZE })
    setAccumulated([])
    setHasMore(true)
    setActionError(null)
    setUndo(null)
  }, [folder])

  const { data, error, loading } = useMessages(accountId, folder, win)

  // Mirrors `accumulated` out to `App.tsx` (via a `setState` prop, referentially
  // stable — safe to omit from the deps below) purely so `message-view.tsx`'s
  // Previous/Next header buttons can step through the same ordering this list
  // renders, without `App.tsx` reaching into this component imperatively for it.
  useEffect(() => {
    onMessagesChanged?.(accumulated)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accumulated])

  useEffect(() => {
    if (data === null) return
    if (isLoadMoreRef.current) {
      setAccumulated((prev) => [...prev, ...data])
    } else {
      setAccumulated(data)
    }
    setHasMore(data.length >= PAGE_SIZE)
    isLoadMoreRef.current = false
  }, [data])

  function handleLoadMore() {
    if (accumulated.length === 0) return
    const oldestUid = Math.min(...accumulated.map((m) => m.uid))
    isLoadMoreRef.current = true
    setWin({ limit: PAGE_SIZE, before: oldestUid })
  }

  /** Shared by the row actions below and the imperative handle: removes `uid` from
   * `accumulated`, returning the next sensible message to select (the following row,
   * falling back to the preceding one, or `null` once the list is empty). Reads/writes
   * `accumulated` synchronously (rather than via a functional `setState` updater) so
   * the returned "next" value is always accurate to the caller immediately, without
   * depending on when React happens to flush the update. */
  function removeFromList(uid: number): MessageSummary | null {
    const index = accumulated.findIndex((m) => m.uid === uid)
    if (index === -1) return null
    const remaining = [...accumulated.slice(0, index), ...accumulated.slice(index + 1)]
    setAccumulated(remaining)
    return remaining[index] ?? remaining[index - 1] ?? null
  }

  function markReadInList(uid: number) {
    setAccumulated((prev) =>
      prev.map((m) => (m.uid === uid && !m.flags.includes('\\Seen') ? { ...m, flags: [...m.flags, '\\Seen'] } : m)),
    )
  }

  function markUnreadInList(uid: number) {
    setAccumulated((prev) =>
      prev.map((m) => (m.uid === uid ? { ...m, flags: m.flags.filter((f) => f !== '\\Seen') } : m)),
    )
  }

  // No deps array: `removeFromList`/`markReadInList`/`markUnreadInList` close over
  // `accumulated` and are redefined every render anyway (plain functions, not
  // `useCallback`), so memoizing the handle itself would just mean tracking that same
  // dependency by hand here too.
  useImperativeHandle(ref, () => ({
    removeMessage: removeFromList,
    markRead: markReadInList,
    markUnread: markUnreadInList,
  }))

  async function handleToggleRead(message: MessageSummary, event: React.MouseEvent) {
    event.stopPropagation()
    event.preventDefault()
    if (folder === null) return
    const isUnread = !message.flags.includes('\\Seen')
    try {
      if (isUnread) {
        await setMessageFlags(accountId, folder, message.uid, ['\\Seen'], [])
      } else {
        await setMessageFlags(accountId, folder, message.uid, [], ['\\Seen'])
      }
      setActionError(null)
      setAccumulated((prev) =>
        prev.map((m) =>
          m.uid === message.uid
            ? {
                ...m,
                flags: isUnread ? [...m.flags, '\\Seen'] : m.flags.filter((f) => f !== '\\Seen'),
              }
            : m,
        ),
      )
      // `isUnread` is the *pre*-toggle state, so the row is now the opposite — tell
      // `App.tsx` which way this went so it can keep its explicit-unread protection
      // set in sync with this row toggle too, not just `message-view.tsx`'s button.
      onReadStateChanged?.(message.uid, isUnread)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  async function handleMove(
    message: MessageSummary,
    destFolder: string,
    kind: 'archived' | 'unarchived' | 'deleted',
    event: React.MouseEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    if (folder === null) return
    const index = accumulated.findIndex((m) => m.uid === message.uid)
    try {
      const { newUid } = await moveMessage(accountId, folder, message.uid, destFolder)
      setActionError(null)
      const next = removeFromList(message.uid)
      setUndo({ message, index, kind, destFolder, uidInDestFolder: newUid })
      if (message.uid === selectedUid) {
        onMessageRemoved?.(next)
      }
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  async function handleUndo() {
    // uidInDestFolder is required, not just undo itself: without a UID the server
    // actually confirmed for this message in destFolder, there is no reliable target
    // to move back — moving undo.message.uid would address whatever message now
    // happens to hold that UID number in destFolder, which is not necessarily (or
    // even likely) the same message.
    if (!undo || undo.uidInDestFolder === null || folder === null) return
    try {
      const { newUid } = await moveMessage(accountId, undo.destFolder, undo.uidInDestFolder, folder)
      setActionError(null)
      setAccumulated((prev) => {
        const restored = [...prev]
        // The restored message gets yet another new UID back in `folder` (moving
        // it back is still a move) — reflect that rather than resurrecting the
        // stale pre-move UID, which would desync this row from what's really in
        // the mailbox.
        const restoredMessage = newUid !== null ? { ...undo.message, uid: newUid } : undo.message
        restored.splice(Math.min(undo.index, restored.length), 0, restoredMessage)
        return restored
      })
      setUndo(null)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  // The rail is icon-only now (folder-list.tsx) — this header is the only place the
  // selected folder's actual name is visible outside a tooltip.
  //
  // The search input below is a placeholder: there is no search endpoint anywhere in
  // the backend yet (no IMAP SEARCH usage, no REST route), so it's disabled rather
  // than wired to a no-op — it exists to reserve the spot in the layout, not to imply
  // working functionality.
  const header = folder !== null && (
    <div className="flex flex-col gap-2 border-b p-3">
      <h2 className="text-sm font-semibold">{folder}</h2>
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          type="search"
          placeholder="Search mail (coming soon)"
          disabled
          className="pl-8"
          aria-label="Search mail"
        />
      </div>
    </div>
  )

  let body: ReactNode
  if (folder === null) {
    body = <div className="p-3 text-sm text-muted-foreground">Select a folder</div>
  } else if (error) {
    const code = error instanceof ApiError ? error.code : undefined
    let message = 'Something went wrong loading messages.'
    if (code === 'imap_unavailable') {
      message = 'Mail server unreachable. There is a problem connecting to IMAP right now.'
    } else if (code === 'reauth_required') {
      message = 'Please sign in again to view your messages.'
    } else if (code === 'not_found') {
      message = 'Folder not found.'
    }
    body = (
      <div className="p-3 text-sm text-destructive" role="alert">
        {message}
      </div>
    )
  } else if (loading && accumulated.length === 0) {
    body = (
      <div className="flex flex-col gap-1 p-2" role="status">
        <span className="sr-only">Loading messages…</span>
        {Array.from({ length: 8 }).map((_, i) => (
          <div key={i} className="flex flex-col gap-1.5 rounded-lg px-2.5 py-1.5">
            <Skeleton className="h-4 w-3/4" />
            <Skeleton className="h-3 w-1/2" />
            <Skeleton className="h-3 w-1/3" />
          </div>
        ))}
      </div>
    )
  } else if (accumulated.length === 0) {
    body = <div className="p-3 text-sm text-muted-foreground">No messages in this folder</div>
  } else {
    body = (
      <div className="flex flex-col">
        <ul className="flex flex-col" aria-label="Messages">
          {accumulated.map((message) => {
            const isSelected = message.uid === selectedUid
            const isUnread = !message.flags.includes('\\Seen')
            const from = message.envelope.from[0] ?? '(unknown sender)'
            let dateLabel = message.envelope.date
            const parsed = new Date(message.envelope.date)
            if (!Number.isNaN(parsed.getTime())) {
              dateLabel = parsed.toLocaleString()
            }
            return (
              <li key={message.uid} className="group relative">
                <button
                  type="button"
                  onClick={() => onSelectMessage(message)}
                  aria-current={isSelected ? 'true' : undefined}
                  className={cn(
                    'flex w-full flex-col items-start gap-0.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-muted',
                    isSelected && 'bg-muted',
                  )}
                >
                  <span className="flex w-full items-center gap-1.5">
                    {isUnread && (
                      <span
                        aria-label="unread"
                        className="inline-block size-2 shrink-0 rounded-full bg-primary"
                      />
                    )}
                    <span className={cn('truncate', isUnread && 'font-semibold')}>
                      {message.envelope.subject || '(no subject)'}
                    </span>
                  </span>
                  <span className="truncate text-xs text-muted-foreground">{from}</span>
                  <span className="text-xs text-muted-foreground">{dateLabel}</span>
                </button>
                <div className="absolute top-1.5 right-1.5 flex items-center gap-0.5 rounded-md bg-background p-0.5 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100">
                  <button
                    type="button"
                    aria-label={isUnread ? 'Mark as read' : 'Mark as unread'}
                    onClick={(event) => void handleToggleRead(message, event)}
                    className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                  >
                    {isUnread ? <MailOpenIcon className="size-3.5" /> : <MailIcon className="size-3.5" />}
                  </button>
                  {specialFolders?.archive && folder === specialFolders.archive ? (
                    <button
                      type="button"
                      aria-label="Unarchive"
                      onClick={(event) => void handleMove(message, 'INBOX', 'unarchived', event)}
                      className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                    >
                      <ArchiveRestoreIcon className="size-3.5" />
                    </button>
                  ) : (
                    specialFolders?.archive && (
                      <button
                        type="button"
                        aria-label="Archive"
                        onClick={(event) =>
                          void handleMove(message, specialFolders.archive as string, 'archived', event)
                        }
                        className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                      >
                        <ArchiveIcon className="size-3.5" />
                      </button>
                    )
                  )}
                  {specialFolders?.trash && (
                    <button
                      type="button"
                      aria-label="Delete"
                      onClick={(event) =>
                        void handleMove(message, specialFolders.trash as string, 'deleted', event)
                      }
                      className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                    >
                      <Trash2Icon className="size-3.5" />
                    </button>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
        {hasMore && (
          <div className="p-2">
            <Button type="button" variant="outline" size="sm" onClick={handleLoadMore} disabled={loading}>
              {loading ? 'Loading…' : 'Load more'}
            </Button>
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="flex h-full flex-col">
      {header}
      {actionError && (
        <div role="alert" className="p-2 text-xs text-destructive">
          {actionError}
        </div>
      )}
      {undo && (
        <div className="flex items-center justify-between gap-2 border-b bg-muted/50 p-2 text-xs">
          <span>
            {undo.kind === 'archived'
              ? 'Message archived.'
              : undo.kind === 'unarchived'
                ? 'Message moved to Inbox.'
                : 'Message moved to trash.'}
          </span>
          {/* No reliable UID to move back with (server lacks UIDPLUS) — omit Undo
              rather than offer a button that can't work correctly. */}
          {undo.uidInDestFolder !== null && (
            <Button type="button" variant="outline" size="xs" onClick={() => void handleUndo()}>
              Undo
            </Button>
          )}
        </div>
      )}
      <div className="min-h-0 flex-1 overflow-y-auto">{body}</div>
    </div>
  )
})
