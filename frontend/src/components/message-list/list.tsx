/**
 * The scrolling list body: rows inside a `ScrollArea`, the empty/loading/error states,
 * load-more and row keyboard navigation.
 *
 * - Load-more: a sentinel under the last row is watched by an IntersectionObserver
 *   rooted on the scroll viewport, 600 px ahead of its end. Each landed page mounts a
 *   fresh sentinel (and loads on if it is still within reach); `onLoadMore` itself is
 *   single-flight.
 *   A failed page shows a retry row under the loaded rows, which stay (F5).
 * - Keyboard: roving tabindex; ArrowUp/Down/Home/End move real focus and scroll the
 *   row into view; with the message pane beside the list they also open it (URL
 *   replaced), and Shift + ↑/↓ ticks a range (spec 020 R12). Only a key press moves
 *   focus, never a data change.
 * - Scroll anchoring: rows inserted or removed above the first visible row keep the
 *   visible rows in place (done here rather than by the browser's `overflow-anchor`,
 *   which not every engine supports).
 * - The open row: when the open message changes from outside the list (Prev/Next, a
 *   deep link), its row is scrolled into view once, as soon as it is rendered. The
 *   user scrolling first, or opening it from the list, cancels that.
 */
import type React from 'react'
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { ApiError } from '@/lib/api'
import type { MessageSummary, SearchScope, SpecialFolders } from '@/lib/api-types'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Skeleton } from '@/components/ui/skeleton'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'
import { usePreference } from '@/hooks/use-preference'
import type { SwipeAction } from '@/lib/preferences'
import { cn } from '@/lib/utils'
import { describeSearchError } from './helpers'
import { rowKey, type ListRow } from './list-state'
import { MessageRow, type RowSwipe } from './row'
import type { MessageSelection, MoveKind } from './types'

export interface MessageListBodyProps {
  folder: string | null
  /** The open message's row key, or `null`. */
  selectedKey: string | null
  specialFolders?: SpecialFolders | null
  /** Opens a row; `replace` when the arrow keys moved to it beside an open message. */
  onSelectMessage: (message: MessageSummary, folder: string, replace?: boolean) => void

  /** The folder's loaded rows, each with the folder it belongs to. */
  listRows: ListRow[]
  hasMore: boolean
  /** A page request is out. */
  loading: boolean
  /** The last page request failed; loaded rows stay. */
  error: Error | null
  /** Requests the next page; ignored while one is in flight. */
  onLoadMore: () => void
  /** Repeats the failed page request. */
  onRetry: () => void

  hasActiveSearch: boolean
  searchError: Error | null
  searchLoading: boolean
  searchResultsList: ListRow[]
  searchScope: SearchScope
  trimmedSearchQuery: string

  selection: MessageSelection
  activeRowKey: string | null
  /** Row keys in the order shown — the roving-nav order. */
  visibleKeys: string[]

  setActiveRowKey: (key: string) => void
  toggleSelected: (rowFolder: string, uid: number, shiftKey: boolean) => void
  /** Shift + ↑/↓: ticks from the selection anchor (else `fromKey`) through `toKey`. */
  selectRange: (fromKey: string, toKey: string) => void
  /** Messages in this folder (Sent, Drafts) show as read and have no "u". */
  ignoresReadState: (rowFolder: string) => boolean
  onToggleRead: (
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ) => Promise<void>
  /** Flags or unflags the row's message (a swipe). */
  onToggleFlag: (message: MessageSummary, messageFolder: string, isSearchRow: boolean) => Promise<void>
  onMove: (
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ) => Promise<void>
}

export function MessageListBody({
  folder,
  selectedKey,
  specialFolders,
  onSelectMessage,
  listRows,
  hasMore,
  loading,
  error,
  onLoadMore,
  onRetry,
  hasActiveSearch,
  searchError,
  searchLoading,
  searchResultsList,
  searchScope,
  trimmedSearchQuery,
  selection,
  activeRowKey,
  visibleKeys,
  setActiveRowKey,
  toggleSelected,
  selectRange,
  ignoresReadState,
  onToggleRead,
  onToggleFlag,
  onMove,
}: MessageListBodyProps) {
  const layoutMode = useLayoutMode()
  // Spec 020 R12: with the message pane beside the list, moving to a row opens it.
  const opensOnMove = !useSinglePane()
  // Spec 020 R11: single-key row shortcuts, and what a row swipe does each way.
  const shortcuts = usePreference('shortcuts')
  const swipeLeftAction = usePreference('swipeLeft')
  const swipeRightAction = usePreference('swipeRight')
  // Elements held in state (callback refs), so the effects below re-run when they mount.
  const [viewport, setViewport] = useState<HTMLDivElement | null>(null)
  const [sentinel, setSentinel] = useState<HTMLDivElement | null>(null)

  const loadMore = useEffectEvent(() => onLoadMore())
  useEffect(() => {
    if (!viewport || !sentinel) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) loadMore()
      },
      { root: viewport, rootMargin: '600px' },
    )
    observer.observe(sentinel)
    return () => observer.disconnect()
  }, [viewport, sentinel])

  // Roving focus: the row buttons by key, so a key press can move real focus.
  const rowButtons = useRef(new Map<string, HTMLButtonElement>())
  function registerRowButton(key: string, el: HTMLButtonElement | null) {
    if (el) rowButtons.current.set(key, el)
    else rowButtons.current.delete(key)
  }
  function focusRow(key: string) {
    setActiveRowKey(key)
    const el = rowButtons.current.get(key)
    if (!el) return
    el.focus({ preventScroll: true })
    el.scrollIntoView({ block: 'nearest' })
  }

  // Scroll anchoring: the first visible row and its offset from the viewport top,
  // taken after every scroll and every commit; a commit that moved it scrolls back.
  const anchor = useRef<{ key: string; top: number } | null>(null)
  const shownRows = hasActiveSearch ? searchResultsList : listRows
  useLayoutEffect(() => {
    if (!viewport) return
    const previous = anchor.current
    if (previous && viewport.scrollTop > 0) {
      const now = findRow(viewport, previous.key)
      if (now) {
        const delta = rowTop(viewport, now) - previous.top
        if (delta !== 0) viewport.scrollTop += delta
      }
    }
    anchor.current = firstVisibleRow(viewport)
  }, [viewport, shownRows])
  useEffect(() => {
    if (!viewport) return
    const onScroll = () => {
      anchor.current = firstVisibleRow(viewport)
    }
    viewport.addEventListener('scroll', onScroll, { passive: true })
    return () => viewport.removeEventListener('scroll', onScroll)
  }, [viewport])

  // The open row, scrolled into view once per open message: `revealedKey` is the key
  // already dealt with (scrolled to, opened from the list, or given up on because the
  // user scrolled while its page was still loading).
  const revealedKey = useRef<string | null>(null)
  const selectedKeyRef = useRef(selectedKey)
  useLayoutEffect(() => {
    selectedKeyRef.current = selectedKey
    if (selectedKey === null) {
      revealedKey.current = null
      return
    }
    if (!viewport || revealedKey.current === selectedKey) return
    const el = findRow(viewport, selectedKey)
    if (!el) return
    revealedKey.current = selectedKey
    scrollToNearest(viewport, el)
    anchor.current = firstVisibleRow(viewport)
  }, [viewport, selectedKey, shownRows])
  useEffect(() => {
    if (!viewport) return
    // Only input from the user counts, not the list's own scrolling (anchoring). The
    // scroll area's root also holds its scrollbar.
    const area = viewport.parentElement ?? viewport
    const onUserScroll = () => {
      revealedKey.current = selectedKeyRef.current
    }
    const events = ['wheel', 'touchmove', 'pointerdown', 'keydown'] as const
    for (const name of events) area.addEventListener(name, onUserScroll, { passive: true })
    return () => {
      for (const name of events) area.removeEventListener(name, onUserScroll)
    }
  }, [viewport])

  /** Arrow-key roving navigation (opening the row when the pane is beside the list,
   * Shift + ↑/↓ ticking a range, spec 020 R12) plus a small set of Gmail-style single-letter
   * shortcuts, both scoped to whichever row's own open-message button actually has
   * focus (`MessageRow`'s `onKeyDown`) — never a document-level listener, which is
   * what makes the shortcuts safe: they can only ever fire when a row itself is
   * focused, never while typing in the search input or anywhere else. `key` is the
   * row's own `rowKey(folder, uid)` identity, its position in `visibleKeys` giving the
   * roving-nav order. A modifier key (Ctrl/Alt/Meta) held down always falls through
   * untouched, so this never shadows a browser or OS shortcut that happens to share
   * a letter. */
  function handleRowKeyDown(
    event: React.KeyboardEvent<HTMLButtonElement>,
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    key: string,
  ) {
    if (event.altKey || event.ctrlKey || event.metaKey) return

    if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End') {
      event.preventDefault()
      const index = visibleKeys.indexOf(key)
      const nextIndex =
        event.key === 'ArrowDown'
          ? Math.min(index + 1, visibleKeys.length - 1)
          : event.key === 'ArrowUp'
            ? Math.max(index - 1, 0)
            : event.key === 'Home'
              ? 0
              : visibleKeys.length - 1
      const nextKey = visibleKeys[nextIndex]
      if (!nextKey) return
      focusRow(nextKey)
      if (event.shiftKey) {
        // Shift + ↑/↓ ticks a range; Shift + Home/End only moves.
        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') selectRange(key, nextKey)
        return
      }
      if (opensOnMove && nextKey !== selectedKey) {
        const row = shownRows.find((candidate) => rowKey(candidate.folder, candidate.message.uid) === nextKey)
        if (row) {
          // Already scrolled into view by `focusRow`.
          revealedKey.current = nextKey
          // In place of an open message, so Back doesn't step through every row.
          onSelectMessage(row.message, row.folder, selectedKey !== null)
        }
      }
      return
    }

    // Shortcuts off (spec 020 R11): the arrows and Home/End above keep working.
    if (!shortcuts) return

    // "x" mirrors Gmail's own row-select mnemonic.
    if (event.key.toLowerCase() === 'x') {
      event.preventDefault()
      toggleSelected(rowFolder, message.uid, event.shiftKey)
      return
    }

    if (event.key.toLowerCase() === 'u' && !ignoresReadState(rowFolder)) {
      event.preventDefault()
      void onToggleRead(message, rowFolder, isSearchRow, event)
      return
    }

    if (specialFolders?.archive && event.key.toLowerCase() === 'e') {
      event.preventDefault()
      if (rowFolder === specialFolders.archive) {
        void onMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow, event)
      } else {
        void onMove(message, rowFolder, specialFolders.archive as string, 'archived', isSearchRow, event)
      }
      return
    }

    // "#" mirrors Gmail's own delete mnemonic; "Delete" is the more discoverable
    // alternative for anyone who doesn't already know it. Moving an already-
    // trashed message to Trash again is meaningless, so from inside Trash itself
    // this restores to Inbox instead — same swap the toolbar's Delete/Restore
    // button makes.
    if (specialFolders?.trash && (event.key === '#' || event.key === 'Delete')) {
      event.preventDefault()
      if (rowFolder === specialFolders.trash) {
        void onMove(message, rowFolder, 'INBOX', 'unarchived', isSearchRow, event)
        return
      }
      void onMove(message, rowFolder, specialFolders.trash as string, 'deleted', isSearchRow, event)
    }
  }

  /** What swiping `message`'s row does for `action`, through the same handlers as its
   * keys (moves report with Undo); `null` where the action doesn't apply to the row
   * (Archive in Archive, Delete in Trash, read state in Sent and Drafts). */
  function rowSwipe(
    action: SwipeAction,
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
  ): RowSwipe | null {
    const archive = specialFolders?.archive
    const trash = specialFolders?.trash
    switch (action) {
      case 'archive':
        return archive && rowFolder !== archive
          ? { action, run: () => void onMove(message, rowFolder, archive, 'archived', isSearchRow) }
          : null
      case 'delete':
        return trash && rowFolder !== trash
          ? { action, run: () => void onMove(message, rowFolder, trash, 'deleted', isSearchRow) }
          : null
      case 'read':
        return ignoresReadState(rowFolder)
          ? null
          : { action, run: () => void onToggleRead(message, rowFolder, isSearchRow) }
      case 'flag':
        return { action, run: () => void onToggleFlag(message, rowFolder, isSearchRow) }
      case 'none':
        return null
    }
  }

  function renderMessageRow(
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    folderLabel: string | undefined,
  ) {
    const key = rowKey(rowFolder, message.uid)
    return (
      <MessageRow
        key={key}
        rowKey={key}
        message={message}
        rowFolder={rowFolder}
        showsReadState={!ignoresReadState(rowFolder)}
        folderLabel={folderLabel}
        isSelected={key === selectedKey}
        isChecked={selection.has(key)}
        selectionSize={selection.size}
        isActive={key === activeRowKey}
        onToggleSelected={toggleSelected}
        registerButton={registerRowButton}
        onFocusRow={setActiveRowKey}
        onKeyDown={(event) => handleRowKeyDown(event, message, rowFolder, isSearchRow, key)}
        swipeLeft={rowSwipe(swipeLeftAction, message, rowFolder, isSearchRow)}
        swipeRight={rowSwipe(swipeRightAction, message, rowFolder, isSearchRow)}
        onSelectMessage={(selected, selectedFolder) => {
          // Opened from the list: the row is already where the user is looking.
          revealedKey.current = key
          onSelectMessage(selected, selectedFolder)
        }}
      />
    )
  }

  let body: ReactNode
  if (folder === null) {
    body = <div className="p-3 text-sm text-muted-foreground">Select a folder</div>
  } else if (hasActiveSearch) {
    if (searchError) {
      body = (
        <div className="p-3 text-sm text-destructive" role="alert">
          {describeSearchError(searchError)}
        </div>
      )
    } else if (searchLoading && searchResultsList.length === 0) {
      body = (
        <div className="flex flex-col gap-1 p-2" role="status">
          <span className="sr-only">Searching…</span>
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="flex flex-col gap-1.5 rounded-lg px-2.5 py-1.5">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-3 w-1/2" />
              <Skeleton className="h-3 w-1/3" />
            </div>
          ))}
        </div>
      )
    } else if (searchResultsList.length === 0) {
      body = (
        <div className="p-3 text-sm text-muted-foreground">No messages match &quot;{trimmedSearchQuery}&quot;</div>
      )
    } else {
      body = (
        <div className="flex flex-col">
          <ul className="flex flex-col" aria-label="Search results">
            {searchResultsList.map((result) =>
              renderMessageRow(
                result.message,
                result.folder,
                true,
                searchScope === 'all_folders' ? result.folder : undefined,
              ),
            )}
          </ul>
        </div>
      )
    }
  } else if (listRows.length === 0) {
    if (error) {
      body = (
        <div className="p-3 text-sm text-destructive" role="alert">
          {describeLoadError(error)}
        </div>
      )
    } else if (loading) {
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
    } else {
      body = <div className="p-3 text-sm text-muted-foreground">No messages in this folder</div>
    }
  } else {
    let footer: ReactNode = null
    if (error && !loading) {
      footer = (
        <div className="flex items-center justify-between gap-2 px-3 py-2 text-sm text-destructive" role="alert">
          <span>Couldn&apos;t load more</span>
          <Button variant="outline" size="sm" onClick={onRetry}>
            Retry
          </Button>
        </div>
      )
    } else if (hasMore) {
      // Keyed by the row count: each landed page mounts a fresh sentinel, whose new
      // observer reports at once whether the end is still within reach.
      footer = (
        <div
          key={listRows.length}
          ref={setSentinel}
          className="p-3 text-center text-sm text-muted-foreground"
          role="status"
        >
          {loading && 'Loading…'}
        </div>
      )
    }
    body = (
      <div className="flex flex-col">
        <ul className="flex flex-col" aria-label="Messages">
          {listRows.map((row) => renderMessageRow(row.message, row.folder, false, undefined))}
        </ul>
        {footer}
      </div>
    )
  }

  return (
    <ScrollArea className="min-h-0 flex-1" viewportRef={setViewport} viewportClassName="[overflow-anchor:none]">
      {/* On phones the floating Compose button (App.tsx: 3.5rem, 1rem above the safe
          area) sits over the list's end: room under the last row lets it scroll clear. */}
      <div className={cn(layoutMode === 'phone' && 'pb-[calc(5.5rem+env(safe-area-inset-bottom))]')}>{body}</div>
    </ScrollArea>
  )
}

function describeLoadError(error: Error): string {
  const code = error instanceof ApiError ? error.code : undefined
  if (code === 'imap_unavailable') return 'Server unreachable'
  if (code === 'reauth_required') return 'Sign in again'
  if (code === 'not_found') return 'Folder not found.'
  return 'Something went wrong loading messages.'
}

function rows(viewport: HTMLElement): HTMLElement[] {
  return Array.from(viewport.querySelectorAll<HTMLElement>('[data-row-key]'))
}

function findRow(viewport: HTMLElement, key: string): HTMLElement | undefined {
  return rows(viewport).find((el) => el.dataset.rowKey === key)
}

function rowTop(viewport: HTMLElement, el: HTMLElement): number {
  return el.getBoundingClientRect().top - viewport.getBoundingClientRect().top
}

/** Scrolls `viewport` the least needed to show all of `el` (`block: 'nearest'`), without
 * scrolling any outer container. */
function scrollToNearest(viewport: HTMLElement, el: HTMLElement) {
  const view = viewport.getBoundingClientRect()
  const rect = el.getBoundingClientRect()
  if (rect.top < view.top) viewport.scrollTop += rect.top - view.top
  else if (rect.bottom > view.bottom) viewport.scrollTop += Math.min(rect.bottom - view.bottom, rect.top - view.top)
}

function firstVisibleRow(viewport: HTMLElement): { key: string; top: number } | null {
  const viewTop = viewport.getBoundingClientRect().top
  for (const el of rows(viewport)) {
    const rect = el.getBoundingClientRect()
    if (rect.bottom > viewTop && el.dataset.rowKey !== undefined) {
      return { key: el.dataset.rowKey, top: rect.top - viewTop }
    }
  }
  return null
}
