/**
 * `MessageList` renders the live message summary list for a folder (via `useMessages`),
 * with "load more" cursor pagination on the `before` `FetchWindow` field
 * (contracts/rest-api.md: `GET .../messages?limit=&before=`). Since `useMessages` only
 * ever reflects the *latest* fetched window/page, this component accumulates pages
 * locally so "load more" appends rather than replaces.
 *
 * Message actions (mark read/unread, flag/unflag, archive, move, delete-as-move-to-
 * trash) live in one compact, icon-only toolbar folded into the header's own title
 * row (`toolbar.tsx`, rendered inline next to the folder name/Empty Trash) rather
 * than a separate stacked band — an Outlook-style unification of what used to be two
 * separate surfaces (per-row hover icons plus a bulk selection bar). Clicking a row
 * both opens it (`onSelectMessage`) and implicitly "arms" the
 * toolbar for that one message (`findOpenMessage` below) without requiring its own
 * checkbox too; checking one or more boxes switches the toolbar into bulk mode
 * (`bulkModeActive`) and every button then acts on the checked set instead. Per-row
 * checkboxes stay hidden until hover/focus/a coarse pointer, until the row's own
 * message is the open one, or until any selection is active (then every row's
 * checkbox shows, matching Outlook). Archive only renders when the account's
 * `specialFolders.archive` resolves to a real folder name (and Delete needs
 * `.trash`) — `App.tsx` supplies `specialFolders` from its one shared `useFolders`
 * call, so this component never re-derives that resolution itself. When the folder
 * being *viewed* is itself the Archive folder, the Archive button becomes Unarchive
 * (move back to `INBOX`) instead — archiving an already-archived message isn't a
 * real action.
 *
 * The header's search input (`useMessageSearch`, debounced via `useDebouncedValue`,
 * `specs/006-search-and-folder-management-frontend`) searches either the open folder
 * or every folder (a scope toggle) and renders `SearchResult[]` through the exact same
 * row markup as the normal accumulated list — each row's action handlers use the
 * *result's own* folder (which may differ from the folder currently open) rather than
 * assuming every visible row lives in `folder`, since an all-folders search result can
 * belong to any folder.
 *
 * User Story 4's "Empty trash" (FR-014) lives in this header, not `folder-list.tsx`'s
 * sidebar rail or `message-view.tsx`'s per-message toolbar: it's a whole-folder action
 * that only makes sense while *viewing* Trash, and it needs to be reachable even with
 * no message currently open (unlike "Permanently delete," which acts on one already-
 * open message and so lives in `message-view.tsx`'s menu instead). This header already
 * carries the folder's name and is the one place always visible while Trash is open.
 */
import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react'
import { BULK_ACTION_MAX_TARGETS, bulkMessageAction, emptyTrash, moveMessage, setMessageFlags } from '@/lib/api'
import { fetchAllPreviews, mergePreviews, useMessages, type MessageWindow } from '@/hooks/use-messages'
import { useMessageSearch } from '@/hooks/use-message-search'
import type { BulkActionResultItem, BulkTarget, MessageSummary, SearchResult, SearchScope } from '@/lib/api-types'
import { BulkFailures, EmptyTrashDialog, LargeBulkActionDialog, UndoBanner } from './bulk-actions'
import { buildBulkRequest, describeActionError, isComposeOnlyFolder } from './helpers'
import { MessageListBody } from './list'
import { MessageListHeader, MessageListToolbar } from './toolbar'
import {
  LARGE_BULK_ACTION_THRESHOLD,
  PAGE_SIZE,
  type BulkActionKind,
  type BulkUndoItem,
  type MessageListHandle,
  type MessageListProps,
  type MessageSelection,
  type MoveKind,
  type OpenMessage,
  type PendingBulkUndo,
  type PendingUndo,
} from './types'

export const MessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    accountId,
    folder,
    selectedUid,
    onSelectMessage,
    specialFolders,
    folders,
    onMessageRemoved,
    onFoldersChanged,
    onMessagesChanged,
    onReadStateChanged,
    liveReconnecting,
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
  // Roving-tabindex bookkeeping (Alex/Sam personas: no keyboard list navigation
  // existed at all) — `activeRowKey` is the one row's own open-message button that
  // sits in the normal Tab order (`tabIndex={0}`; every other row gets `-1`), so
  // tabbing into the list lands on exactly one predictable row instead of the first
  // of up to 50 rows in a row. `rowButtonRefs` lets the ArrowUp/ArrowDown/Home/End
  // handler in `list.tsx` move real DOM focus imperatively — deliberately
  // not done via a `useEffect` on `activeRowKey`, since that state also gets
  // reset by data changes (folder switch, a message removed) that must NOT steal
  // focus the way an arrow-key press should.
  const [activeRowKey, setActiveRowKey] = useState<string | null>(null)
  const rowButtonRefs = useRef(new Map<string, HTMLButtonElement>())
  function registerRowButton(rowKey: string, el: HTMLButtonElement | null) {
    if (el) rowButtonRefs.current.set(rowKey, el)
    else rowButtonRefs.current.delete(rowKey)
  }
  function focusRow(key: string) {
    setActiveRowKey(key)
    rowButtonRefs.current.get(key)?.focus()
  }
  const [actionError, setActionError] = useState<string | null>(null)
  const [undo, setUndo] = useState<PendingUndo | PendingBulkUndo | null>(null)

  const [searchQuery, setSearchQuery] = useState('')
  const [searchScope, setSearchScope] = useState<SearchScope>('folder')
  const [searchResultsList, setSearchResultsList] = useState<SearchResult[]>([])

  const [emptyTrashOpen, setEmptyTrashOpen] = useState(false)
  const [emptyTrashPending, setEmptyTrashPending] = useState(false)
  const [emptyTrashError, setEmptyTrashError] = useState<string | null>(null)

  // User Story 5 (bulk actions) — see `MessageSelection`'s own doc comment for the
  // keying rule. `bulkMoveDest` is the Move `Select`'s own controlled value, reset
  // after every bulk attempt so a repeat Move always starts from the placeholder
  // rather than silently reusing the last destination. `bulkError` covers both the
  // client-side batch-cap guard (FR-019) and any thrown request failure; `bulkFailures`
  // holds the last request's per-target failures (FR-018) — populated independently of
  // `bulkError` since a bulk request can resolve `200 OK` with individual failures
  // rather than throwing at all.
  const [selection, setSelection] = useState<MessageSelection>(new Map())
  // The last row toggled via checkbox (its `${folder}:${uid}` key) — the anchor for
  // a Shift+click range-select (`toggleSelected` below), a Finder/Gmail-standard
  // convention absent from this list until now (critique's Alex-persona finding).
  const [lastToggledKey, setLastToggledKey] = useState<string | null>(null)
  const [bulkPending, setBulkPending] = useState(false)
  const [bulkMoveDest, setBulkMoveDest] = useState('')
  const [bulkError, setBulkError] = useState<string | null>(null)
  const [bulkFailures, setBulkFailures] = useState<BulkActionResultItem[]>([])
  // A move/delete against more than `LARGE_BULK_ACTION_THRESHOLD` targets waits
  // here for confirmation instead of firing immediately — `destFolder` is only
  // meaningful for 'move' (mirrors `handleBulkAction`'s own optional param).
  const [pendingLargeBulkAction, setPendingLargeBulkAction] = useState<{
    kind: 'move' | 'delete'
    destFolder?: string
  } | null>(null)

  // Reset accumulated pages, the fetch window, and any active search whenever the
  // folder changes — none of this view-scoped state should survive a folder switch.
  useEffect(() => {
    isLoadMoreRef.current = false
    setWin({ limit: PAGE_SIZE })
    setAccumulated([])
    setHasMore(true)
    setActionError(null)
    setUndo(null)
    setSearchQuery('')
    setSearchScope('folder')
    setEmptyTrashOpen(false)
    setEmptyTrashPending(false)
    setEmptyTrashError(null)
    // Selection is scoped to messages currently rendered — a fresh folder invalidates
    // every previously-selected row (data-model.md's "cleared on folder navigation").
    setSelection(new Map())
    setLastToggledKey(null)
    setBulkError(null)
    setBulkFailures([])
    setPendingLargeBulkAction(null)
  }, [folder])

  const { data, error, loading, refetch } = useMessages(accountId, folder, win)
  const {
    hasActiveSearch,
    results: searchResultsData,
    error: searchError,
    loading: searchLoading,
  } = useMessageSearch(accountId, searchQuery, searchScope, folder)

  // Mirrors the hook's latest results into locally-owned state so row actions
  // (mark read/unread, archive, delete) can update it optimistically the same way
  // `accumulated` is updated for the normal folder view — the hook itself only ever
  // reflects the *last fetched* response.
  useEffect(() => {
    setSearchResultsList(searchResultsData)
  }, [searchResultsData])

  // Mirrors `accumulated` out to `App.tsx` (via a `setState` prop, referentially
  // stable — safe to omit from the deps below) purely so `message-view.tsx`'s
  // Previous/Next header buttons can step through the same ordering this list
  // renders, without `App.tsx` reaching into this component imperatively for it.
  useEffect(() => {
    onMessagesChanged?.(accumulated)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accumulated])

  // Each loaded page arrives without previews (deferred, specs/010); they are
  // fetched here, per page, and merged into the accumulated rows by uid — so a
  // page's previews still land after the user has scrolled on and the next page
  // loaded. Only a folder switch (`previewGeneration`) discards them.
  const previewGeneration = useRef(0)
  useEffect(() => {
    previewGeneration.current++
  }, [folder])
  useEffect(() => {
    if (data === null) return
    if (isLoadMoreRef.current) {
      setAccumulated((prev) => [...prev, ...data])
    } else {
      setAccumulated(data)
    }
    setHasMore(data.length >= PAGE_SIZE)
    isLoadMoreRef.current = false

    const pending = data.filter((m) => m.previewPending).map((m) => m.uid)
    if (pending.length === 0 || folder === null) return
    const generation = previewGeneration.current
    fetchAllPreviews(accountId, folder, pending)
      .catch(() => ({}) as Record<number, string>) // keep the rows, with empty previews
      .then((previews) => {
        if (previewGeneration.current !== generation) return
        setAccumulated((prev) => mergePreviews(prev, previews, pending))
      })
    // accountId/folder are read for this page only; a change of either refetches.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data])

  // Cursors off the *last loaded* message (`accumulated`'s own list order),
  // not e.g. its lowest uid across every page loaded so far: ListMessages sorts
  // by envelope date rather than uid, so a uid-only cursor silently skips or
  // duplicates messages once a moved/copied/restored message (fresh uid, old
  // date — restoring from Trash does exactly this) is in the folder. Both
  // `before`/`beforeDate` must travel together (contracts/rest-api.md).
  // `isLoadMoreRef` doubles as the in-flight guard here: set synchronously
  // (unlike `loading`, which only flips after `useMessages`' own effect runs a
  // render later) so two IntersectionObserver callbacks firing back-to-back —
  // easy to trigger by re-observing on every render below — can't both slip
  // through and fire duplicate fetches.
  function handleLoadMore() {
    if (accumulated.length === 0 || isLoadMoreRef.current) return
    const last = accumulated[accumulated.length - 1]
    isLoadMoreRef.current = true
    setWin({ limit: PAGE_SIZE, before: last.uid, beforeDate: last.envelope.date })
  }

  // Infinite scroll: fetches the next page once the sentinel div below the list
  // (rendered whenever `hasMore`) comes within `rootMargin` of the *scrollable
  // pane's* own edge, replacing a manual "Load more" button. `root` is explicitly
  // this pane (`scrollContainerRef`, the `overflow-y-auto` div below), not the
  // default `null`/browser-viewport root: this list scrolls inside its own pane
  // rather than the whole page scrolling, and rootMargin only ever expands
  // whichever element is set as root — against the default viewport root it
  // would've expanded the *browser window's* bounds, which does nothing useful
  // when the pane itself already sits well inside that window, silently turning
  // "load 600px early" into "load only once the sentinel is already on-screen."
  // Deliberately has no dependency array — it re-observes on every render rather
  // than e.g. depending on `[hasMore]`, because the sentinel is a plain
  // (non-callback) ref: a folder switch unmounts/remounts it (via the
  // loading-skeleton branch in between) while `hasMore` itself stays `true`
  // throughout, so a `[hasMore]`-gated effect would keep observing the old,
  // now-detached DOM node and silently stop triggering loads. Re-running every
  // render costs little (`observer.observe` on an unchanged node is a no-op) and
  // `handleLoadMore`'s own ref guard (above) keeps the extra reruns from causing
  // duplicate fetches.
  const scrollContainerRef = useRef<HTMLDivElement | null>(null)
  const loadMoreSentinelRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    const sentinel = loadMoreSentinelRef.current
    if (!sentinel) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          handleLoadMore()
        }
      },
      { root: scrollContainerRef.current, rootMargin: '600px' },
    )
    observer.observe(sentinel)
    return () => observer.disconnect()
  })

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
    applyLive: {
      insert: (rows) =>
        setAccumulated((prev) => {
          const known = new Set(prev.map((m) => m.uid))
          const added = rows.filter((r) => !known.has(r.uid))
          return added.length > 0 ? [...added, ...prev] : prev
        }),
      previews: (previews, uids) => setAccumulated((prev) => mergePreviews(prev, previews, uids)),
      remove: (uids) => {
        const gone = new Set(uids)
        setAccumulated((prev) => prev.filter((m) => !gone.has(m.uid)))
        setSelection((prev) => {
          const next = new Map(prev)
          for (const [key, target] of prev) {
            if (target.folder === folder && gone.has(target.uid)) next.delete(key)
          }
          return next.size === prev.size ? prev : next
        })
      },
      flags: (changes) => {
        const byUid = new Map(changes.map((c) => [c.uid, c.flags]))
        setAccumulated((prev) => prev.map((m) => (byUid.has(m.uid) ? { ...m, flags: byUid.get(m.uid)! } : m)))
      },
      reload: () => {
        isLoadMoreRef.current = false
        setHasMore(true)
        setWin({ limit: PAGE_SIZE })
        refetch()
      },
    },
  }))

  /** Toggles read/unread for `message`, which lives in `messageFolder` — the
   * currently-open `folder` prop for a normal row, or the result's own `folder` field
   * for a search-result row (`isSearchRow`), since those can differ. */
  async function handleToggleRead(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    // `React.SyntheticEvent`, not `React.MouseEvent`: this fires from both a row
    // action button's onClick and the row's own onKeyDown (the "u" shortcut) — both
    // need `stopPropagation`/`preventDefault`, which every synthetic event carries.
    event: React.SyntheticEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    const isUnread = !message.flags.includes('\\Seen')
    try {
      if (isUnread) {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Seen'], [])
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Seen'])
      }
      setActionError(null)
      if (isSearchRow) {
        setSearchResultsList((prev) =>
          prev.map((r) =>
            r.folder === messageFolder && r.message.uid === message.uid
              ? {
                  ...r,
                  message: {
                    ...r.message,
                    flags: isUnread
                      ? [...r.message.flags, '\\Seen']
                      : r.message.flags.filter((f) => f !== '\\Seen'),
                  },
                }
              : r,
          ),
        )
      } else {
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
      }
      // `isUnread` is the *pre*-toggle state, so the row is now the opposite — tell
      // `App.tsx` which way this went so it can keep its explicit-unread protection
      // set in sync with this row toggle too, not just `message-view.tsx`'s button.
      onReadStateChanged?.(message.uid, isUnread)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Toggles the `\Flagged` flag for `message` in `messageFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead`, added for the
   * unified toolbar's Flag/Unflag buttons acting on the single open message (no
   * single-row flag toggle existed before; only the bulk toolbar had flag/unflag). */
  async function handleToggleFlag(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.SyntheticEvent,
  ) {
    event.stopPropagation()
    event.preventDefault()
    const isFlagged = message.flags.includes('\\Flagged')
    try {
      if (isFlagged) {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Flagged'])
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Flagged'], [])
      }
      setActionError(null)
      if (isSearchRow) {
        setSearchResultsList((prev) =>
          prev.map((r) =>
            r.folder === messageFolder && r.message.uid === message.uid
              ? {
                  ...r,
                  message: {
                    ...r.message,
                    flags: isFlagged
                      ? r.message.flags.filter((f) => f !== '\\Flagged')
                      : [...r.message.flags, '\\Flagged'],
                  },
                }
              : r,
          ),
        )
      } else {
        setAccumulated((prev) =>
          prev.map((m) =>
            m.uid === message.uid
              ? { ...m, flags: isFlagged ? m.flags.filter((f) => f !== '\\Flagged') : [...m.flags, '\\Flagged'] }
              : m,
          ),
        )
      }
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Moves `message` (living in `messageFolder`) to `destFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead` above. `event` is
   * optional because the unified toolbar's Move-to-folder `Select` (single-message
   * mode) has no DOM event to forward — nothing there needs stopPropagation. */
  async function handleMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    // Same reasoning as `handleToggleRead` above — the "e" and "#"/Delete row
    // shortcuts call this from a `KeyboardEvent`, not just a button's `onClick`.
    event?: React.SyntheticEvent,
  ) {
    event?.stopPropagation()
    event?.preventDefault()
    const index = isSearchRow
      ? searchResultsList.findIndex((r) => r.folder === messageFolder && r.message.uid === message.uid)
      : accumulated.findIndex((m) => m.uid === message.uid)
    try {
      const { newUid } = await moveMessage(accountId, messageFolder, message.uid, destFolder)
      setActionError(null)
      if (isSearchRow) {
        setSearchResultsList((prev) =>
          prev.filter((r) => !(r.folder === messageFolder && r.message.uid === message.uid)),
        )
      } else {
        const next = removeFromList(message.uid)
        if (message.uid === selectedUid) {
          onMessageRemoved?.(next)
        }
      }
      setUndo({
        type: 'single',
        message,
        index,
        kind,
        sourceFolder: messageFolder,
        destFolder,
        uidInDestFolder: newUid,
        fromSearch: isSearchRow,
      })
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  async function handleUndo() {
    if (!undo) return
    if (undo.type === 'bulk') {
      await handleUndoBulk(undo)
      return
    }
    // uidInDestFolder is required, not just undo itself: without a UID the server
    // actually confirmed for this message in destFolder, there is no reliable target
    // to move back — moving undo.message.uid would address whatever message now
    // happens to hold that UID number in destFolder, which is not necessarily (or
    // even likely) the same message.
    if (undo.uidInDestFolder === null) return
    try {
      const { newUid } = await moveMessage(accountId, undo.destFolder, undo.uidInDestFolder, undo.sourceFolder)
      setActionError(null)
      // The restored message gets yet another new UID back in `sourceFolder` (moving
      // it back is still a move) — reflect that rather than resurrecting the stale
      // pre-move UID, which would desync this row from what's really in the mailbox.
      const restoredMessage = newUid !== null ? { ...undo.message, uid: newUid } : undo.message
      if (undo.fromSearch) {
        setSearchResultsList((prev) => [...prev, { folder: undo.sourceFolder, message: restoredMessage }])
      } else {
        setAccumulated((prev) => {
          const restored = [...prev]
          restored.splice(Math.min(undo.index, restored.length), 0, restoredMessage)
          return restored
        })
      }
      setUndo(null)
      onFoldersChanged?.()
    } catch (err) {
      setActionError(describeActionError(err))
    }
  }

  /** Undo for a bulk move/delete (User Story 5) — moves every restorable item
   * (`PendingBulkUndo.items`, i.e. every succeeded target the server gave a
   * destination UID for) back to its own `sourceFolder` in parallel, then splices
   * each restored message back into whichever local list(s) it was removed from at
   * whichever index it was removed from — matching the single-message `handleUndo`'s
   * "restore to the same spot" behavior, just across an arbitrary number of messages
   * and (for an all-folders search) an arbitrary number of source folders at once.
   * Restores as many items as it can rather than all-or-nothing: one failed move
   * shouldn't strand every other message that undid successfully back in the wrong
   * folder. */
  async function handleUndoBulk(bulkUndo: PendingBulkUndo) {
    const outcomes = await Promise.allSettled(
      bulkUndo.items.map((item) =>
        moveMessage(accountId, bulkUndo.destFolder, item.uidInDestFolder, item.sourceFolder),
      ),
    )

    const restoredAccumulated: { index: number; message: MessageSummary }[] = []
    const restoredSearch: { index: number; result: SearchResult }[] = []
    const failedSubjects: string[] = []

    outcomes.forEach((outcome, i) => {
      const item = bulkUndo.items[i]
      if (outcome.status === 'rejected') {
        failedSubjects.push(item.message.envelope.subject || '(no subject)')
        return
      }
      // Same reasoning as the single-message path: the restored message gets yet
      // another new UID back in `sourceFolder`, so reflect that rather than
      // resurrecting the stale pre-bulk-action UID.
      const restoredMessage = outcome.value.newUid !== null ? { ...item.message, uid: outcome.value.newUid } : item.message
      if (item.accumulatedIndex !== null) {
        restoredAccumulated.push({ index: item.accumulatedIndex, message: restoredMessage })
      }
      if (item.searchIndex !== null) {
        restoredSearch.push({ index: item.searchIndex, result: { folder: item.sourceFolder, message: restoredMessage } })
      }
    })

    if (restoredAccumulated.length > 0) {
      setAccumulated((prev) => {
        const restored = [...prev]
        // Ascending index order so an earlier splice doesn't shift where a later
        // one needs to land.
        ;[...restoredAccumulated]
          .sort((a, b) => a.index - b.index)
          .forEach(({ index, message }) => restored.splice(Math.min(index, restored.length), 0, message))
        return restored
      })
    }
    if (restoredSearch.length > 0) {
      setSearchResultsList((prev) => {
        const restored = [...prev]
        ;[...restoredSearch]
          .sort((a, b) => a.index - b.index)
          .forEach(({ index, result }) => restored.splice(Math.min(index, restored.length), 0, result))
        return restored
      })
    }

    setUndo(null)
    if (failedSubjects.length === 0) {
      setActionError(null)
    } else {
      setActionError(
        `Restored ${bulkUndo.items.length - failedSubjects.length} of ${bulkUndo.items.length} messages — couldn't restore: ${failedSubjects.join(', ')}.`,
      )
    }
    onFoldersChanged?.()
  }

  /** Empties Trash entirely (FR-014) — distinct from every other action here, which
   * only ever removes/relocates one message. On success the accumulated list is
   * cleared locally (the folder really is now empty) rather than waiting on a
   * refetch, matching this component's existing "update local state immediately on a
   * confirmed server success" pattern for every other action. */
  async function handleEmptyTrashConfirm() {
    if (folder === null) return
    setEmptyTrashPending(true)
    setEmptyTrashError(null)
    try {
      await emptyTrash(accountId)
      setEmptyTrashOpen(false)
      setAccumulated([])
      setHasMore(false)
      if (selectedUid !== null) {
        onMessageRemoved?.(null)
      }
      onFoldersChanged?.()
    } catch (err) {
      setEmptyTrashError(describeActionError(err))
    } finally {
      setEmptyTrashPending(false)
    }
  }

  function handleEmptyTrashOpenChange(nextOpen: boolean) {
    setEmptyTrashOpen(nextOpen)
    if (!nextOpen) {
      setEmptyTrashError(null)
    }
  }

  /** `shiftKey` extends the selection from `lastToggledKey` (the anchor) through
   * `rowFolder:uid` across every row in between, in current render order —
   * `visibleKeys`/`visibleTargets` below give that order, the same "what's actually
   * rendered" scope `handleToggleSelectAllVisible` already uses (never "every message
   * in the folder," per spec.md's Edge Cases). Falls back to a plain single toggle
   * when there's no anchor yet, or the anchor scrolled out of the current render
   * (folder/search switched) — a range against a stale anchor would be meaningless. */
  function toggleSelected(rowFolder: string, uid: number, shiftKey: boolean) {
    const key = `${rowFolder}:${uid}`
    const anchorIndex = lastToggledKey ? visibleKeys.indexOf(lastToggledKey) : -1
    const targetIndex = visibleKeys.indexOf(key)
    if (shiftKey && anchorIndex !== -1 && targetIndex !== -1) {
      const [start, end] = anchorIndex <= targetIndex ? [anchorIndex, targetIndex] : [targetIndex, anchorIndex]
      setSelection((prev) => {
        const next = new Map(prev)
        for (let i = start; i <= end; i++) {
          next.set(visibleKeys[i], visibleTargets[i])
        }
        return next
      })
    } else {
      setSelection((prev) => {
        const next = new Map(prev)
        if (next.has(key)) {
          next.delete(key)
        } else {
          next.set(key, { folder: rowFolder, uid })
        }
        return next
      })
    }
    setLastToggledKey(key)
  }

  /** Applies a bulk request's *successful* per-target results to whichever of
   * `accumulated`/`searchResultsList` currently holds each affected message —
   * mirrors `handleToggleRead`/`handleMove`'s "update local state immediately on a
   * confirmed server success" pattern, just across every succeeded target at once
   * instead of one message. Failed targets are left completely untouched in both
   * lists (their rows keep whatever state they already had) — only `bulkFailures`
   * reflects them, per FR-018. */
  function applyBulkSuccess(
    kind: BulkActionKind,
    succeeded: BulkActionResultItem[],
    currentFolder: string,
    /** Where the bulk request moved/deleted these messages *to* — the picked Move
     * destination, or the resolved Trash folder for a bulk delete (`specialFolders`,
     * the same source `handleMove`'s single-row delete already uses). `undefined`
     * only in practice-unreachable cases (the Move/Delete controls that call
     * `handleBulkAction` are themselves hidden without a resolved destination) —
     * undo is simply skipped rather than offered against an unknown folder. */
    undoDestFolder: string | undefined,
  ): PendingBulkUndo | null {
    if (succeeded.length === 0) return null
    const successKeys = new Set(succeeded.map((r) => `${r.folder}:${r.uid}`))

    if (kind === 'move' || kind === 'delete') {
      let selectedWasRemoved = false
      let nextSelection: MessageSummary | null = null
      // Captured before the list is filtered down — Undo needs both the removed
      // message's own data (to restore it) and its original position (to restore it
      // to the same spot), neither of which survives the filter below.
      const removedFromAccumulated = new Map<string, { message: MessageSummary; index: number }>()
      const remaining = accumulated.filter((m, index) => {
        const key = `${currentFolder}:${m.uid}`
        const match = successKeys.has(key)
        if (match) {
          removedFromAccumulated.set(key, { message: m, index })
          if (m.uid === selectedUid) {
            selectedWasRemoved = true
            nextSelection = accumulated[index + 1] ?? accumulated[index - 1] ?? null
          }
        }
        return !match
      })
      setAccumulated(remaining)

      const removedFromSearch = new Map<string, { message: MessageSummary; index: number }>()
      const remainingSearch = searchResultsList.filter((r, index) => {
        const key = `${r.folder}:${r.message.uid}`
        const match = successKeys.has(key)
        if (match) removedFromSearch.set(key, { message: r.message, index })
        return !match
      })
      setSearchResultsList(remainingSearch)

      if (selectedWasRemoved) {
        onMessageRemoved?.(nextSelection)
      }

      if (!undoDestFolder) return null
      // Only targets both (a) actually rendered locally (so there's a message and a
      // position to restore) and (b) confirmed with a destination UID (no UIDPLUS
      // means no reliable address to move back, same rule as the single-message
      // path) make it into `items`; `succeededCount` still reflects everything the
      // bulk request itself succeeded at, so the banner can distinguish "moved" from
      // "moved and undoable."
      const items: BulkUndoItem[] = []
      succeeded.forEach((r) => {
        const key = `${r.folder}:${r.uid}`
        const message = removedFromAccumulated.get(key)?.message ?? removedFromSearch.get(key)?.message
        const uidInDestFolder = r.newUid ?? null
        if (!message || uidInDestFolder === null) return
        items.push({
          message,
          sourceFolder: r.folder,
          uidInDestFolder,
          accumulatedIndex: removedFromAccumulated.get(key)?.index ?? null,
          searchIndex: removedFromSearch.get(key)?.index ?? null,
        })
      })
      return {
        type: 'bulk',
        kind: kind === 'move' ? 'bulk_moved' : 'bulk_deleted',
        destFolder: undoDestFolder,
        succeededCount: succeeded.length,
        items,
      }
    }

    // The four `set_flags`-derived kinds: apply the same add/remove pair every
    // successful target got, to every row (in either list) that target names.
    const addFlag = kind === 'mark_read' ? '\\Seen' : kind === 'flag' ? '\\Flagged' : null
    const removeFlag = kind === 'mark_unread' ? '\\Seen' : kind === 'unflag' ? '\\Flagged' : null
    const applyFlags = (flags: string[]) => {
      let next = flags
      if (removeFlag) next = next.filter((f) => f !== removeFlag)
      if (addFlag && !next.includes(addFlag)) next = [...next, addFlag]
      return next
    }
    setAccumulated((prev) =>
      prev.map((m) => (successKeys.has(`${currentFolder}:${m.uid}`) ? { ...m, flags: applyFlags(m.flags) } : m)),
    )
    setSearchResultsList((prev) =>
      prev.map((r) =>
        successKeys.has(`${r.folder}:${r.message.uid}`)
          ? { ...r, message: { ...r.message, flags: applyFlags(r.message.flags) } }
          : r,
      ),
    )
    if (kind === 'mark_read' || kind === 'mark_unread') {
      // Same reasoning as `handleToggleRead`'s own call: keeps `App.tsx`'s
      // explicit-unread protection set in sync with every row this bulk action
      // actually changed in the currently-open folder (a search result belonging to a
      // different folder doesn't affect this folder's own unread bookkeeping).
      succeeded.forEach((r) => {
        if (r.folder === currentFolder) onReadStateChanged?.(r.uid, kind === 'mark_read')
      })
    }
    // The four set_flags-derived kinds have no Undo — same as `handleToggleRead`'s
    // own row-level mark-read/unread toggle, which is a plain unconfirmed action too.
    return null
  }

  /** Runs one bulk action against the whole current selection (FR-017). Enforces the
   * client-side batch-cap guard (FR-019, research.md §5) BEFORE ever calling
   * `bulkMessageAction` — the server's own `400 batch_too_large` stays as a
   * defense-in-depth fallback the `catch` below still handles cleanly, but the normal
   * path never reaches it. On a fully-successful response the selection clears
   * (FR-017); on any per-target failure it's left alone so the person can see exactly
   * what failed and retry without having to re-select everything (FR-018). */
  async function handleBulkAction(kind: BulkActionKind, destFolder?: string) {
    if (folder === null) return
    const targets = Array.from(selection.values())
    if (targets.length === 0) return
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      setBulkError(
        `You can act on up to ${BULK_ACTION_MAX_TARGETS} messages at once — ${targets.length} are currently selected. Narrow your selection and try again.`,
      )
      return
    }
    setBulkError(null)
    setBulkFailures([])
    setBulkPending(true)
    try {
      const request = buildBulkRequest(kind, targets, destFolder)
      const { results } = await bulkMessageAction(accountId, request)
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      // Delete has no explicit destFolder of its own (the server resolves Trash),
      // but Undo still needs to know where these messages actually ended up —
      // `specialFolders.trash` is the same resolved-Trash source the single-row
      // delete path already trusts for this.
      const undoDestFolder = kind === 'delete' ? (specialFolders?.trash ?? undefined) : destFolder
      const bulkUndo = applyBulkSuccess(kind, succeeded, folder, undoDestFolder)
      if (bulkUndo) {
        setUndo(bulkUndo)
      }
      setBulkFailures(failed)
      if (failed.length === 0) {
        setSelection(new Map())
      }
      if (succeeded.length > 0) {
        onFoldersChanged?.()
      }
    } catch (err) {
      setBulkError(describeActionError(err))
    } finally {
      setBulkPending(false)
      setBulkMoveDest('')
    }
  }

  /** Gate in front of `handleBulkAction` for its two potentially costly kinds
   * ('move' — including Archive, which is just a move — and 'delete'): above
   * `LARGE_BULK_ACTION_THRESHOLD` targets, this asks first via `pendingLargeBulkAction`
   * instead of firing immediately. Below the threshold, or for the frictionless
   * flag/read kinds (which never call this at all), behavior is unchanged. */
  function requestBulkAction(kind: 'move' | 'delete', destFolder?: string) {
    if (selection.size > LARGE_BULK_ACTION_THRESHOLD) {
      setPendingLargeBulkAction({ kind, destFolder })
      return
    }
    void handleBulkAction(kind, destFolder)
  }

  async function handleConfirmLargeBulkAction() {
    if (!pendingLargeBulkAction) return
    const { kind, destFolder } = pendingLargeBulkAction
    setPendingLargeBulkAction(null)
    await handleBulkAction(kind, destFolder)
  }


  // The rail is icon-only now (folder-list.tsx) — this header is the only place the
  // selected folder's actual name is visible outside a tooltip.
  const trimmedSearchQuery = searchQuery.trim()
  const isViewingTrash = folder !== null && specialFolders?.trash === folder
  const isViewingArchive = folder !== null && specialFolders?.archive === folder

  // "Select all visible" (FR-016) means exactly what's currently rendered — the
  // accumulated folder list, or the search results list when a search is actually
  // showing (not just debouncing/loading) — never every message the folder actually
  // holds (spec.md's Edge Cases). `hasActiveSearch` alone isn't enough here: while a
  // search errored or hasn't resolved its first page yet, `searchResultsList` may
  // still hold a prior query's stale rows that the `body` switch above no longer
  // renders as the "search" branch's success case, so mirror that same distinction.
  const isShowingSearchResults = hasActiveSearch && !searchError
  const visibleTargets: BulkTarget[] =
    folder === null
      ? []
      : isShowingSearchResults
        ? searchResultsList.map((r) => ({ folder: r.folder, uid: r.message.uid }))
        : accumulated.map((m) => ({ folder, uid: m.uid }))
  const visibleKeys = visibleTargets.map((t) => `${t.folder}:${t.uid}`)
  const selectedVisibleCount = visibleKeys.filter((key) => selection.has(key)).length
  const allVisibleSelected = visibleKeys.length > 0 && selectedVisibleCount === visibleKeys.length
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected

  // Keeps the roving-tabindex target valid as the rendered rows change (folder
  // switch, search results landing, a row removed by its own action) — bookkeeping
  // only, never moves real focus (see `rowButtonRefs`'s doc comment above), so a
  // background list refresh can never yank focus away from wherever the person
  // actually is.
  useEffect(() => {
    if (visibleKeys.length === 0) {
      setActiveRowKey(null)
    } else if (activeRowKey === null || !visibleKeys.includes(activeRowKey)) {
      setActiveRowKey(visibleKeys[0])
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visibleKeys.join(' ')])

  function handleToggleSelectAllVisible() {
    setSelection((prev) => {
      const next = new Map(prev)
      if (allVisibleSelected) {
        visibleTargets.forEach((t) => next.delete(`${t.folder}:${t.uid}`))
      } else {
        visibleTargets.forEach((t) => next.set(`${t.folder}:${t.uid}`, t))
      }
      return next
    })
  }

  /** Best-effort label for a bulk-failure item (FR-018's "identify which specific
   * messages failed" — a bare `folder:uid` pair means nothing to a person). Looks the
   * message up in whichever local list still has it; a message removed from view by
   * some other means before this render falls back to the raw address. */
  function findMessageLabel(targetFolder: string, uid: number): string {
    const fromAccumulated = targetFolder === folder ? accumulated.find((m) => m.uid === uid) : undefined
    if (fromAccumulated) return fromAccumulated.envelope.subject || '(no subject)'
    const fromSearch = searchResultsList.find((r) => r.folder === targetFolder && r.message.uid === uid)
    if (fromSearch) return fromSearch.message.envelope.subject || '(no subject)'
    return `${targetFolder} #${uid}`
  }

  const moveDestinations = (folders ?? []).filter(
    (candidate) => candidate.name !== folder && !isComposeOnlyFolder(candidate),
  )

  /** The single message the fixed toolbar acts on when nothing is checked —
   * Outlook-style: clicking a row both opens it (`onSelectMessage`) and implicitly
   * "arms" the toolbar for that one message, without also requiring its checkbox.
   * Returns `null` once any checkbox is checked (bulk mode takes over below) or
   * nothing is currently open. Looked up from whichever list is currently rendered,
   * same folder-scoping rule `findMessageLabel` above already uses. */
  function findOpenMessage(): OpenMessage | null {
    if (selection.size > 0 || selectedUid === null) return null
    if (isShowingSearchResults) {
      const found = searchResultsList.find((r) => r.message.uid === selectedUid)
      return found ? { message: found.message, rowFolder: found.folder, isSearchRow: true } : null
    }
    if (folder === null) return null
    const found = accumulated.find((m) => m.uid === selectedUid)
    return found ? { message: found, rowFolder: folder, isSearchRow: false } : null
  }

  const openMessage = findOpenMessage()
  const bulkModeActive = selection.size > 0
  const openMessageIsUnread = openMessage ? !openMessage.message.flags.includes('\\Seen') : false
  const openMessageIsFlagged = openMessage ? openMessage.message.flags.includes('\\Flagged') : false
  // Drives the toolbar's grayed-out-vs-lit-up state (Outlook-style): nothing checked
  // and nothing open means every button is disabled, not just hidden.
  const toolbarActiveCount = bulkModeActive ? selection.size : openMessage ? 1 : 0

  /** Looks up a checked target's actual message (same folder-scoping rule
   * `findMessageLabel` above uses) so the merged read/unread and flag/unflag
   * toggle buttons below can inspect real flags for a bulk selection — a message
   * removed from view by some other means before this render is simply skipped. */
  function findSelectedMessage(target: BulkTarget): MessageSummary | undefined {
    const fromAccumulated = target.folder === folder ? accumulated.find((m) => m.uid === target.uid) : undefined
    if (fromAccumulated) return fromAccumulated
    return searchResultsList.find((r) => r.folder === target.folder && r.message.uid === target.uid)?.message
  }

  /** Merges "Mark read"/"Mark unread" (and "Flag"/"Unflag") into one toggle button
   * each, mirroring Gmail's own bulk-toolbar convention: a mixed selection (some
   * read, some unread) toggles toward "mark read" — the same "any unread/unflagged
   * still counts as not-yet-done" rule a single message's own state already implies.
   * Single-message mode just reads the open message's own flags directly. */
  const toolbarIsUnread = bulkModeActive
    ? Array.from(selection.values()).some((t) => {
        const m = findSelectedMessage(t)
        return m ? !m.flags.includes('\\Seen') : false
      })
    : openMessageIsUnread
  const toolbarIsFlagged = bulkModeActive
    ? !Array.from(selection.values()).some((t) => {
        const m = findSelectedMessage(t)
        return m ? !m.flags.includes('\\Flagged') : false
      })
    : openMessageIsFlagged

  // A compact, icon-only toolbar (Outlook-style) that lives in the header's own
  // title row rather than a separate stacked band. Only rendered once there's at
  // least one visible message to act on.
  const toolbar = visibleTargets.length > 0 && (
    <MessageListToolbar
      specialFolders={specialFolders}
      allVisibleSelected={allVisibleSelected}
      someVisibleSelected={someVisibleSelected}
      onToggleSelectAllVisible={handleToggleSelectAllVisible}
      bulkModeActive={bulkModeActive}
      bulkPending={bulkPending}
      openMessage={openMessage}
      toolbarActiveCount={toolbarActiveCount}
      toolbarIsUnread={toolbarIsUnread}
      toolbarIsFlagged={toolbarIsFlagged}
      isViewingArchive={isViewingArchive}
      isViewingTrash={isViewingTrash}
      moveDestinations={moveDestinations}
      bulkMoveDest={bulkMoveDest}
      setBulkMoveDest={setBulkMoveDest}
      handleBulkAction={handleBulkAction}
      requestBulkAction={requestBulkAction}
      handleToggleRead={handleToggleRead}
      handleToggleFlag={handleToggleFlag}
      handleMove={handleMove}
    />
  )

  return (
    <div className="flex h-full flex-col">
      {folder !== null && (
        <MessageListHeader
          folder={folder}
          bulkModeActive={bulkModeActive}
          selectionSize={selection.size}
          bulkPending={bulkPending}
          liveReconnecting={liveReconnecting}
          toolbar={toolbar}
          isViewingTrash={isViewingTrash}
          onEmptyTrash={() => setEmptyTrashOpen(true)}
          searchQuery={searchQuery}
          setSearchQuery={setSearchQuery}
          trimmedSearchQuery={trimmedSearchQuery}
          searchScope={searchScope}
          setSearchScope={setSearchScope}
        />
      )}
      {actionError && (
        <div role="alert" className="p-2 text-xs text-destructive">
          {actionError}
        </div>
      )}
      {undo && <UndoBanner undo={undo} onUndo={() => void handleUndo()} />}
      {bulkError && (
        <div role="alert" className="p-2 text-xs text-destructive">
          {bulkError}
        </div>
      )}
      {bulkFailures.length > 0 && (
        <BulkFailures
          failures={bulkFailures}
          selectionSize={selection.size}
          findMessageLabel={findMessageLabel}
          onDismiss={() => setBulkFailures([])}
        />
      )}
      <MessageListBody
        folder={folder}
        selectedUid={selectedUid}
        specialFolders={specialFolders}
        onSelectMessage={onSelectMessage}
        accumulated={accumulated}
        hasMore={hasMore}
        loading={loading}
        error={error}
        hasActiveSearch={hasActiveSearch}
        searchError={searchError}
        searchLoading={searchLoading}
        searchResultsList={searchResultsList}
        searchScope={searchScope}
        trimmedSearchQuery={trimmedSearchQuery}
        selection={selection}
        activeRowKey={activeRowKey}
        visibleKeys={visibleKeys}
        scrollContainerRef={scrollContainerRef}
        loadMoreSentinelRef={loadMoreSentinelRef}
        setActiveRowKey={setActiveRowKey}
        registerRowButton={registerRowButton}
        focusRow={focusRow}
        toggleSelected={toggleSelected}
        onToggleRead={handleToggleRead}
        onMove={handleMove}
      />

      <EmptyTrashDialog
        open={emptyTrashOpen}
        onOpenChange={handleEmptyTrashOpenChange}
        pending={emptyTrashPending}
        error={emptyTrashError}
        onConfirm={() => void handleEmptyTrashConfirm()}
      />

      <LargeBulkActionDialog
        pendingAction={pendingLargeBulkAction}
        selectionSize={selection.size}
        bulkPending={bulkPending}
        onCancel={() => setPendingLargeBulkAction(null)}
        onConfirm={() => void handleConfirmLargeBulkAction()}
      />
    </div>
  )
})
