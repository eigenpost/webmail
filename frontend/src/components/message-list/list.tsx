/** The scrolling list body: rows, empty/loading/error states, the load-more sentinel
 * and row keyboard navigation. */
import type React from 'react'
import type { ReactNode, RefObject } from 'react'
import { ApiError } from '@/lib/api'
import type { MessageSummary, SearchResult, SearchScope, SpecialFolders } from '@/lib/api-types'
import { Skeleton } from '@/components/ui/skeleton'
import { describeSearchError } from './helpers'
import { MessageRow } from './row'
import type { MessageSelection, MoveKind } from './types'

export interface MessageListBodyProps {
  folder: string | null
  selectedUid: number | null
  specialFolders?: SpecialFolders | null
  onSelectMessage: (message: MessageSummary) => void

  accumulated: MessageSummary[]
  hasMore: boolean
  loading: boolean
  error: Error | null

  hasActiveSearch: boolean
  searchError: Error | null
  searchLoading: boolean
  searchResultsList: SearchResult[]
  searchScope: SearchScope
  trimmedSearchQuery: string

  selection: MessageSelection
  activeRowKey: string | null
  /** Row keys in the order shown — the roving-nav order. */
  visibleKeys: string[]

  scrollContainerRef: RefObject<HTMLDivElement | null>
  loadMoreSentinelRef: RefObject<HTMLDivElement | null>

  setActiveRowKey: (key: string) => void
  registerRowButton: (rowKey: string, el: HTMLButtonElement | null) => void
  /** Makes `key` the active row and moves real DOM focus to it. */
  focusRow: (key: string) => void
  toggleSelected: (rowFolder: string, uid: number, shiftKey: boolean) => void
  onToggleRead: (
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event: React.SyntheticEvent,
  ) => Promise<void>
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
  selectedUid,
  specialFolders,
  onSelectMessage,
  accumulated,
  hasMore,
  loading,
  error,
  hasActiveSearch,
  searchError,
  searchLoading,
  searchResultsList,
  searchScope,
  trimmedSearchQuery,
  selection,
  activeRowKey,
  visibleKeys,
  scrollContainerRef,
  loadMoreSentinelRef,
  setActiveRowKey,
  registerRowButton,
  focusRow,
  toggleSelected,
  onToggleRead,
  onMove,
}: MessageListBodyProps) {
  /** Arrow-key roving navigation plus a small set of Gmail-style single-letter
   * shortcuts, both scoped to whichever row's own open-message button actually has
   * focus (`MessageRow`'s `onKeyDown`) — never a document-level listener, which is
   * what makes the shortcuts safe: they can only ever fire when a row itself is
   * focused, never while typing in the search input or anywhere else. `key` is the
   * row's own `${folder}:${uid}` identity, its position in `visibleKeys` giving the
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
      if (nextKey) {
        focusRow(nextKey)
      }
      return
    }

    // "x" mirrors Gmail's own row-select mnemonic.
    if (event.key.toLowerCase() === 'x') {
      event.preventDefault()
      toggleSelected(rowFolder, message.uid, event.shiftKey)
      return
    }

    if (event.key.toLowerCase() === 'u') {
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

  function renderMessageRow(
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    folderLabel: string | undefined,
  ) {
    const rowKey = `${rowFolder}:${message.uid}`
    return (
      <MessageRow
        key={isSearchRow ? rowKey : message.uid}
        message={message}
        rowFolder={rowFolder}
        folderLabel={folderLabel}
        isSelected={message.uid === selectedUid}
        isChecked={selection.has(rowKey)}
        selectionSize={selection.size}
        isActive={rowKey === activeRowKey}
        onToggleSelected={toggleSelected}
        registerButton={registerRowButton}
        onFocusRow={setActiveRowKey}
        onKeyDown={(event) => handleRowKeyDown(event, message, rowFolder, isSearchRow, rowKey)}
        onSelectMessage={onSelectMessage}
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
          {accumulated.map((message) => renderMessageRow(message, folder, false, undefined))}
        </ul>
        {hasMore && (
          <div ref={loadMoreSentinelRef} className="p-3 text-center text-sm text-muted-foreground" role="status">
            {loading && 'Loading more messages…'}
          </div>
        )}
      </div>
    )
  }

  return (
    <div ref={scrollContainerRef} className="min-h-0 flex-1 overflow-y-auto">{body}</div>
  )
}
