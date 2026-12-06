/**
 * The scrolling list body: rows inside a plain scrolling element, the empty/loading/error states,
 * load-more and row keyboard navigation.
 *
 * - Load-more: a sentinel under the last row is watched by an IntersectionObserver
 *   rooted on the scroll viewport, 600 px ahead of its end. Each landed page mounts a
 *   fresh sentinel (and loads on if it is still within reach); `onLoadMore` itself is
 *   single-flight.
 *   A failed page shows a retry row under the loaded rows, which stay.
 * - Keyboard: roving tabindex; ArrowUp/Down/Home/End move real focus and scroll the
 *   whole row into view, never opening it (Enter or a click opens); Shift + ↑/↓ ticks
 *   a range and Delete deletes the row. The single letters (E # U X)
 *   are global shortcuts (`App.tsx`), not row keys. Only a key press moves focus, never
 *   a data change.
 * - Scroll anchoring: rows inserted or removed above the first visible row keep the
 *   visible rows in place (done here rather than by the browser's `overflow-anchor`,
 *   which not every engine supports). At the very top it holds too while the person holds
 *   rows (a selection, a swipe), so nothing moves under the finger.
 * - Row motion (`row-motion.ts`): rows leaving collapse and rows coming back open up, on
 *   screen only. New mail that arrives while the list is scrolled away shows a pill instead
 *   of moving the list; a tap goes to the top.
 * - The open row: when the open message (or J/K's held highlight) changes from outside
 *   the list (Prev/Next, a deep link), its row is scrolled fully into view once, as
 *   soon as it is rendered. The user scrolling first, or opening it from the list,
 *   cancels that.
 */
import type React from 'react'
import { Fragment, useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type DragEvent, type ReactNode } from 'react'
import { loadFailureCode } from '@/lib/load-failure'
import { getLanguage, t as translate, useT } from '@/i18n'
import { formatCount, formatMessages } from '@/lib/format-count'
import type { MessageSummary, ScheduledItem, SearchScope, SpecialFolders } from '@eigenpost/api/types'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ArrowUpIcon,
  BellIcon,
  BellOffIcon,
  ChevronRightIcon,
  CloudOffIcon,
  ExternalLinkIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  ForwardIcon,
  InboxIcon,
  ListFilterIcon,
  MailIcon,
  MailOpenIcon,
  ReplyAllIcon,
  ReplyIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  ShieldXIcon,
  SquareCheckIcon,
  Trash2Icon,
  Undo2Icon,
} from 'lucide-react'
import { useFilterLikeThis } from '@/context/filter-like-this-context'
import { LOCAL_MESSAGE_ACTIONS } from '@/components/pane-action'
import { Button } from '@eigenpost/ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { ActionSheet } from '@/components/action-sheet'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useTouch } from '@eigenpost/ui/hooks/use-touch'
import { usePreference } from '@/hooks/use-preference'
import type { SwipeAction } from '@/lib/preferences'
import { cn } from '@eigenpost/ui/lib/utils'
import { UnavailableMenuItem } from '@eigenpost/ui/components/unavailable'
import { describeSearchError } from './helpers'
import { rowKey, type ConversationInfo, type ListRow } from './list-state'
import { MessageRow, type RowSwipe } from './row'
import { prefersLessMotion, useRowMotion, type RowMotion } from './row-motion'
import type { MessageSelection, MoveKind, RowAction, RowMenuAction } from './types'

export interface MessageListBodyProps {
  folder: string | null
  /** The open message's row key, or `null`. */
  selectedKey: string | null
  /** The row J/K's held key has reached, shown as the open row until it opens. */
  highlightKey?: string | null
  specialFolders?: SpecialFolders | null
  onSelectMessage: (message: MessageSummary, folder: string) => void

  /** The folder's loaded rows, each with the folder it belongs to. */
  listRows: ListRow[]
  /** In Spam, the row that opens Refused (the server's Rejects) and its total; absent when it
   * holds nothing. */
  refused?: FolderLink & { count: number }
  /** The name an all-folders result shows for its folder. */
  folderLabelOf?: (folder: string) => string
  /** Every connected mailbox's address, lower-cased: `me` among a conversation's people. */
  ownAddresses?: string[]
  hasMore: boolean
  /** A page request is out. */
  loading: boolean
  /** The last page request failed; loaded rows stay. */
  error: Error | null
  /** The rows are the local cache's, not yet the server's. */
  fromCache?: boolean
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
  /** Filters the server couldn't apply, which the results ignore. */
  searchSkipped?: string[]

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
  /** Rows in this folder name the recipients instead of the sender. */
  listsRecipients: (rowFolder: string) => boolean
  /** A row's action by key (Delete), the same as the global shortcuts'. */
  onRowAction: (message: MessageSummary, rowFolder: string, isSearchRow: boolean, action: RowAction) => void
  onToggleRead: (
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ) => Promise<void>
  /** Flags or unflags the row's message (a swipe). */
  /** The spam action for a row in this folder, `null` when there's none. */
  /** `not_spam_no_inbox`: in Spam without an Inbox, Not spam shows disabled with why. */
  spamKind: (rowFolder: string) => 'spam' | 'not_spam' | 'not_spam_no_inbox' | null
  /** A row is being dragged toward a folder in the sidebar. */
  onRowDragStart: (event: DragEvent, message: MessageSummary, rowFolder: string, isSearchRow: boolean, key: string) => void
  onRowDragEnd: () => void
  /** Folders a row can move to (its own is left out per row). */
  moveDestinations: { value: string; label: string }[]
  /** A right-click on a ticked row: the selection's actions. */
  selectionMenu: RowMenuAction[]
  onToggleFlag: (message: MessageSummary, messageFolder: string, isSearchRow: boolean) => Promise<void>
  /** Mutes or unmutes a conversation row. */
  onToggleMute: (message: MessageSummary, rowFolder: string) => void
  /** Why Mute can't be used in the folder shown (it holds no keywords); `undefined` when it can. */
  muteUnavailableReason?: string
  onMove: (
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ) => Promise<void>
  /** A row's schedule, when it waits in the Scheduled folder. */
  scheduleOf?: (rowFolder: string, uid: number) => ScheduledItem | undefined
}

/** A folder opened from inside the list: a real link, so it can open in a new tab too. */
export interface FolderLink {
  label: string
  href: string
  onOpen: () => void
}

export function MessageListBody({
  folder,
  selectedKey,
  highlightKey = null,
  specialFolders,
  onSelectMessage,
  listRows,
  refused,
  folderLabelOf = (name) => name,
  ownAddresses,
  hasMore,
  loading,
  error,
  fromCache = false,
  onLoadMore,
  onRetry,
  hasActiveSearch,
  searchError,
  searchLoading,
  searchResultsList,
  searchScope,
  trimmedSearchQuery,
  searchSkipped = [],
  selection,
  activeRowKey,
  visibleKeys,
  setActiveRowKey,
  toggleSelected,
  selectRange,
  ignoresReadState,
  listsRecipients,
  onRowAction,
  onToggleRead,
  onToggleFlag,
  onToggleMute,
  muteUnavailableReason,
  spamKind,
  onRowDragStart,
  onRowDragEnd,
  moveDestinations,
  selectionMenu,
  onMove,
  scheduleOf,
}: MessageListBodyProps) {
  const t = useT()
  // Offline, rows can still be opened and ticked, but nothing that asks the server runs.
  const offlineReason = useOfflineReason()
  const filterLikeThis = useFilterLikeThis()
  // `closed` keeps a closing sheet's actions drawn while it slides away, rather than an empty sheet.
  const [rowMenu, setRowMenu] = useState<{ x: number; y: number; actions: RowMenuAction[]; closed?: boolean } | null>(null)
  const layoutMode = useLayoutMode()
  const touch = useTouch()
  // The row drawn as open: J/K's held highlight, else the open message.
  const shownOpenKey = highlightKey ?? selectedKey
  // The Delete key follows the single-key shortcuts setting, and what a
  // row swipe does each way.
  const shortcuts = usePreference('shortcuts')
  const swipeLeftAction = usePreference('swipeLeft')
  const swipeRightAction = usePreference('swipeRight')
  // Elements held in state (callback refs), so the effects below re-run when they mount.
  const [viewport, setViewport] = useState<HTMLDivElement | null>(null)
  const [sentinel, setSentinel] = useState<HTMLDivElement | null>(null)

  const loadMore = useEffectEvent(() => {
    if (offlineReason === undefined) onLoadMore()
  })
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
    // The whole row (the button sits inside its padding), within the list only.
    const row = el.closest<HTMLElement>('[data-row-key]')
    if (viewport && row) {
      scrollToNearest(viewport, row)
      // Taken now: a commit before the scroll event would otherwise "anchor" back.
      anchor.current = firstVisibleRow(viewport)
    }
  }

  // Scroll anchoring: the first visible row and its offset from the viewport top,
  // taken after every scroll and every commit; a commit that moved it scrolls back.
  const anchor = useRef<{ key: string; top: number } | null>(null)
  const shownRows = hasActiveSearch ? searchResultsList : listRows
  // A sideways swipe is under way on some row.
  const swiping = useRef(false)
  const selectionSize = selection.size
  const rowMotion = useRowMotion({
    rows: shownRows,
    source: [folder ?? '', hasActiveSearch ? `search:${searchScope}:${trimmedSearchQuery}` : 'list'].join('\u0000'),
    viewport,
    held: () => selectionSize > 0 || swiping.current,
  })
  const { dismissNewMail } = rowMotion
  useLayoutEffect(() => {
    if (!viewport) return
    const previous = anchor.current
    if (previous && (viewport.scrollTop > 0 || selectionSize > 0 || swiping.current)) {
      const now = findRow(viewport, previous.key)
      if (now) {
        const delta = rowTop(viewport, now) - previous.top
        if (delta !== 0) viewport.scrollTop += delta
      }
    }
    anchor.current = firstVisibleRow(viewport)
  }, [viewport, shownRows, selectionSize])
  useEffect(() => {
    if (!viewport) return
    const onScroll = () => {
      anchor.current = firstVisibleRow(viewport)
      // Back at the top, the new mail is in view.
      if (viewport.scrollTop < 1) dismissNewMail()
    }
    viewport.addEventListener('scroll', onScroll, { passive: true })
    return () => viewport.removeEventListener('scroll', onScroll)
  }, [viewport, dismissNewMail])

  /** The pill: to the top of the list, where the new mail is, and focus on its first row. */
  function showNewMail() {
    dismissNewMail()
    if (!viewport) return
    if (typeof viewport.scrollTo === 'function') {
      viewport.scrollTo({ top: 0, behavior: prefersLessMotion() ? 'auto' : 'smooth' })
    } else {
      viewport.scrollTop = 0
    }
    const first = visibleKeys[0]
    if (first === undefined) return
    setActiveRowKey(first)
    rowButtons.current.get(first)?.focus({ preventScroll: true })
  }

  // The open row, scrolled into view once per open message: `revealedKey` is the key
  // already dealt with (scrolled to, opened from the list, or given up on because the
  // user scrolled while its page was still loading).
  const revealedKey = useRef<string | null>(null)
  const selectedKeyRef = useRef(shownOpenKey)
  useLayoutEffect(() => {
    selectedKeyRef.current = shownOpenKey
    if (shownOpenKey === null) {
      revealedKey.current = null
      return
    }
    if (!viewport || revealedKey.current === shownOpenKey) return
    const el = findRow(viewport, shownOpenKey)
    if (!el) return
    revealedKey.current = shownOpenKey
    scrollToNearest(viewport, el)
    anchor.current = firstVisibleRow(viewport)
  }, [viewport, shownOpenKey, shownRows])
  // Focus in the list follows a row opened from outside it (J/K, Prev/Next): the row
  // focused before would otherwise take the keyboard outline from the key press.
  const focusFollowedKey = useRef(shownOpenKey)
  useLayoutEffect(() => {
    if (focusFollowedKey.current === shownOpenKey) return
    focusFollowedKey.current = shownOpenKey
    if (shownOpenKey === null || !viewport) return
    const active = document.activeElement
    if (!(active instanceof HTMLElement) || !viewport.contains(active) || active.closest('[data-row-key]') === null) return
    const button = rowButtons.current.get(shownOpenKey)
    if (!button || button === active) return
    setActiveRowKey(shownOpenKey)
    button.focus({ preventScroll: true })
  }, [viewport, shownOpenKey, setActiveRowKey])
  // The row that last had focus and where it stood, until focus moves somewhere else
  // on the page. When that row goes (E or # on it, or on the open message from the
  // pane) focus would fall to <body>; it moves to the row that opened next, else the
  // row now in its place, so a keyboard user keeps their place.
  const lastFocusedRow = useRef<{ key: string; index: number } | null>(null)
  useEffect(() => {
    if (!viewport) return
    const onFocusIn = (event: FocusEvent) => {
      const key = event.target instanceof HTMLElement ? event.target.closest<HTMLElement>('[data-row-key]')?.dataset.rowKey : undefined
      lastFocusedRow.current = key === undefined ? null : { key, index: visibleKeysRef.current.indexOf(key) }
    }
    const onFocusOut = (event: FocusEvent) => {
      // `null`: the row was removed, or the window lost focus; keep it.
      if (event.relatedTarget !== null && !viewport.contains(event.relatedTarget as Node)) lastFocusedRow.current = null
    }
    viewport.addEventListener('focusin', onFocusIn)
    viewport.addEventListener('focusout', onFocusOut)
    return () => {
      viewport.removeEventListener('focusin', onFocusIn)
      viewport.removeEventListener('focusout', onFocusOut)
    }
  }, [viewport])
  const visibleKeysRef = useRef(visibleKeys)
  useLayoutEffect(() => {
    visibleKeysRef.current = visibleKeys
    const lost = lastFocusedRow.current
    if (lost === null || rowButtons.current.has(lost.key)) return
    const active = document.activeElement
    if (active !== null && active !== document.body) {
      lastFocusedRow.current = null
      return
    }
    const key =
      shownOpenKey !== null && rowButtons.current.has(shownOpenKey)
        ? shownOpenKey
        : visibleKeys[Math.min(Math.max(lost.index, 0), visibleKeys.length - 1)]
    if (key === undefined) return
    focusRow(key)
  })
  useEffect(() => {
    if (!viewport) return
    // Only input from the user counts, not the list's own scrolling (anchoring). The
    // scrollbar is the element's own, so its drags land here too.
    const area = viewport
    const onUserScroll = () => {
      revealedKey.current = selectedKeyRef.current
    }
    const events = ['wheel', 'touchmove', 'pointerdown', 'keydown'] as const
    for (const name of events) area.addEventListener(name, onUserScroll, { passive: true })
    return () => {
      for (const name of events) area.removeEventListener(name, onUserScroll)
    }
  }, [viewport])

  /** Roving navigation and the row's own keys, scoped to whichever row's open-message
   * button has focus (`MessageRow`'s `onKeyDown`). ↑/↓/Home/End move focus only
   * (Enter or a click opens); Shift + ↑/↓ ticks a range like Shift-click;
   * Delete deletes the row. The single letters are global shortcuts (`App.tsx`), so
   * each key is handled once. A modifier (Ctrl/Alt/Meta) always falls through, so a
   * browser or OS shortcut is never shadowed. */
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
      // Shift + ↑/↓ ticks a range; Shift + Home/End only moves.
      if (event.shiftKey && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) selectRange(key, nextKey)
      return
    }

    if (shortcuts && event.key === 'Delete' && !event.shiftKey && offlineReason === undefined) {
      event.preventDefault()
      onRowAction(message, rowFolder, isSearchRow, 'delete')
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
    // Every swipe changes the message on the server.
    if (offlineReason !== undefined) return null
    const archive = specialFolders?.archive
    const trash = specialFolders?.trash
    switch (action) {
      // Through the row's own action, which makes Archive or Trash when the account has none.
      case 'archive':
        return specialFolders && rowFolder !== archive
          ? { action, run: () => onRowAction(message, rowFolder, isSearchRow, 'archive') }
          : null
      case 'delete':
        return specialFolders && rowFolder !== trash
          ? { action, run: () => onRowAction(message, rowFolder, isSearchRow, 'delete') }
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

  /** What a row's menu and hover buttons offer, through the same handlers as its keys. */
  function rowActions(
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    conversation?: ConversationInfo,
  ): RowMenuAction[] {
    const archive = specialFolders?.archive
    const trash = specialFolders?.trash
    const unread = conversation ? conversation.unread : !message.flags.includes('\\Seen')
    const flagged = conversation ? conversation.flagged : message.flags.includes('\\Flagged')
    const act = (action: RowAction) => () => onRowAction(message, rowFolder, isSearchRow, action)
    const spam = spamKind(rowFolder)
    const inTrash = trash !== undefined && rowFolder === trash
    const destinations = moveDestinations.filter((destination) => destination.value !== rowFolder)
    // A mail client's order: another way to open it, answer it, mark it, file it, remove it; Select last.
    const actions: RowMenuAction[] = [
      {
        id: 'openWindow',
        group: 0,
        label: t('list.actions.openInWindow'),
        icon: <ExternalLinkIcon className="rtl:-scale-x-100" />,
        run: act('openWindow'),
      },
      { id: 'reply', group: 1, label: t('list.actions.reply'), icon: <ReplyIcon className="rtl:-scale-x-100" />, run: act('reply') },
      { id: 'replyAll', group: 1, label: t('list.actions.replyAll'), icon: <ReplyAllIcon className="rtl:-scale-x-100" />, run: act('replyAll') },
      { id: 'forward', group: 1, label: t('list.actions.forward'), icon: <ForwardIcon className="rtl:-scale-x-100" />, run: act('forward') },
    ]
    if (!ignoresReadState(rowFolder)) {
      actions.push({
        id: 'read',
        group: 2,
        label: unread ? t('list.actions.markRead') : t('list.actions.markUnread'),
        icon: unread ? <MailOpenIcon /> : <MailIcon />,
        run: () => void onToggleRead(message, rowFolder, isSearchRow),
      })
    }
    actions.push({
      id: 'flag',
      group: 2,
      label: flagged ? t('list.actions.unflag') : t('list.actions.flag'),
      icon: flagged ? <FlagOffIcon /> : <FlagIcon />,
      run: () => void onToggleFlag(message, rowFolder, isSearchRow),
    })
    if (conversation && !isSearchRow) {
      actions.push({
        id: 'mute',
        group: 2,
        label: conversation.muted ? t('list.actions.unmute') : t('list.actions.mute'),
        icon: conversation.muted ? <BellIcon /> : <BellOffIcon />,
        run: () => onToggleMute(message, rowFolder),
        unavailableReason: muteUnavailableReason,
      })
    }
    if (destinations.length > 0) {
      actions.push({
        id: 'move',
        group: 3,
        label: t('list.actions.moveTo'),
        icon: <FolderInputIcon />,
        run: () => undefined,
        submenu: destinations.map((destination) => ({
          id: destination.value,
          label: destination.label,
          run: () => void onMove(message, rowFolder, destination.value, 'moved', isSearchRow),
        })),
      })
    }
    // Archive and Delete show once the account's folders are known; one it lacks is made on
    // first use.
    if (inTrash) {
      actions.push({ id: 'restore', group: 3, label: t('list.actions.restore'), icon: <Undo2Icon className="rtl:-scale-x-100" />, run: act('restore') })
    } else if (specialFolders) {
      const unarchive = archive !== null && rowFolder === archive
      actions.push({
        id: 'archive',
        group: 3,
        label: unarchive ? t('list.actions.unarchive') : t('list.actions.archive'),
        icon: unarchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
        run: act('archive'),
      })
    }
    if (spam === 'not_spam_no_inbox') {
      actions.push({
        id: 'spam',
        group: 3,
        label: t('list.actions.notSpam'),
        icon: <ShieldCheckIcon />,
        run: () => undefined,
        unavailableReason: t('notices.unavailable.noInbox'),
      })
    } else if (spam) {
      actions.push({
        id: 'spam',
        group: 3,
        label: spam === 'not_spam' ? t('list.actions.notSpam') : t('list.actions.reportSpam'),
        icon: spam === 'not_spam' ? <ShieldCheckIcon /> : <ShieldAlertIcon />,
        run: act('spam'),
      })
    }
    const sender = message.envelope.from[0]?.email.trim() ?? ''
    if (filterLikeThis !== null && sender !== '') {
      actions.push({
        id: 'filterLike',
        group: 3,
        label: t('list.actions.filterLike'),
        icon: <ListFilterIcon />,
        run: () => filterLikeThis.open({ email: sender }),
        unavailableReason: filterLikeThis.unavailableReason,
      })
    }
    if (specialFolders) {
      actions.push({
        id: 'delete',
        group: 4,
        label: inTrash ? t('list.actions.deleteForever') : t('common.delete'),
        icon: <Trash2Icon />,
        run: act('delete'),
        // Red only where it can't be undone: a Delete elsewhere goes to Trash, with Undo.
        destructive: inTrash,
      })
    }
    actions.push({ id: 'select', group: 5, label: t('list.actions.select'), icon: <SquareCheckIcon />, run: act('toggleSelect') })
    return needingServer(actions, offlineReason, LOCAL_MESSAGE_ACTIONS)
  }

  function renderMessageRow(
    message: MessageSummary,
    rowFolder: string,
    isSearchRow: boolean,
    folderLabel: string | undefined,
    conversation: ConversationInfo | undefined,
    motion: RowMotion,
  ) {
    const key = rowKey(rowFolder, message.uid)
    return (
      <MessageRow
        key={key}
        rowKey={key}
        motion={motion}
        onSwipeActive={(active) => {
          swiping.current = active
        }}
        message={message}
        conversation={conversation}
        ownAddresses={ownAddresses}
        rowFolder={rowFolder}
        showsReadState={!ignoresReadState(rowFolder)}
        folderLabel={folderLabel}
        isSelected={key === shownOpenKey}
        isChecked={selection.has(key)}
        selectionSize={selection.size}
        isActive={key === activeRowKey}
        onToggleSelected={toggleSelected}
        registerButton={registerRowButton}
        onFocusRow={setActiveRowKey}
        onKeyDown={(event) => handleRowKeyDown(event, message, rowFolder, isSearchRow, key)}
        swipeLeft={rowSwipe(swipeLeftAction, message, rowFolder, isSearchRow)}
        swipeRight={rowSwipe(swipeRightAction, message, rowFolder, isSearchRow)}
        actions={rowActions(message, rowFolder, isSearchRow, conversation)}
        selectionActions={selectionMenu}
        onOpenMenu={(x, y, actions) => setRowMenu({ x, y, actions })}
        onDragStart={(event) => onRowDragStart(event, message, rowFolder, isSearchRow, key)}
        onDragEnd={onRowDragEnd}
        schedule={scheduleOf?.(rowFolder, message.uid)}
        showsRecipients={listsRecipients(rowFolder)}
        onSelectMessage={(selected, selectedFolder) => {
          // Opened from the list: the row is already where the user is looking.
          revealedKey.current = key
          onSelectMessage(selected, selectedFolder)
        }}
      />
    )
  }

  // Said once above the results (or the empty state) rather than failing the search, naming
  // what the results ignore.
  const skippedLine =
    searchSkipped.length > 0 ? (
      <p role="status">{t('list.body.filtersSkipped', { filters: skippedFilterNames(searchSkipped, t) })}</p>
    ) : null

  let body: ReactNode
  if (folder === null) {
    body = <div className="p-3 text-sm text-muted-foreground">{t('list.body.selectFolder')}</div>
  } else if (hasActiveSearch) {
    if (searchError) {
      body = (
        <div className="p-3 text-sm text-destructive" role="alert">
          {describeSearchError(searchError)}
        </div>
      )
    } else if (searchLoading && searchResultsList.length === 0) {
      body = (
        <div className={cn('flex flex-col gap-1 p-2', FADE_IN)} role="status">
          <span className="sr-only">{t('list.body.searching')}</span>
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
        <div className="flex flex-col items-start gap-2 p-3 text-sm text-muted-foreground">
          {skippedLine}
          {trimmedSearchQuery !== ''
            ? t('list.body.noMatches', { query: trimmedSearchQuery })
            : t('list.body.noMatchesFilters')}
        </div>
      )
    } else {
      body = (
        <div className={cn('flex flex-col', FADE_IN)}>
          {/* How many matched: what tells the person whether to narrow or widen. */}
          <div className="flex flex-col gap-0.5 px-3 pt-1 pb-2 text-xs text-muted-foreground">
            <p role="status" className="tabular-nums">
              {formatMessages(searchResultsList.length)}
            </p>
            {skippedLine}
          </div>
          <ul className="flex flex-col" aria-label={t('list.body.searchResults')}>
            {rowMotion.shown.map(({ row, motion }) =>
              renderMessageRow(
                row.message,
                row.folder,
                true,
                searchScope === 'all_folders' ? folderLabelOf(row.folder) : undefined,
                undefined,
                motion,
              ),
            )}
          </ul>
        </div>
      )
    }
  } else if (listRows.length === 0) {
    // Offline, a folder the cache kept as empty is just empty.
    const keptEmpty = fromCache && offlineReason !== undefined
    if (error && !keptEmpty && offlineReason !== undefined && loadFailureCode(error) === 'imap_unavailable') {
      // Offline with nothing kept for this folder: a state, not an error.
      body = (
        <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-sm text-muted-foreground" role="status">
          <CloudOffIcon className="size-6" aria-hidden="true" />
          {t('reading.message.notAvailableOffline')}
        </div>
      )
    } else if (error && !keptEmpty) {
      body = (
        <div className="p-3 text-sm text-destructive" role="alert">
          {describeLoadError(error)}
        </div>
      )
    } else if (loading && !keptEmpty) {
      body = (
        <div className={cn('flex flex-col gap-1 p-2', FADE_IN)} role="status">
          <span className="sr-only">{t('list.body.loadingMessages')}</span>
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
      body = (
        <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
          <InboxIcon className="size-6" aria-hidden="true" />
          {t('list.body.empty')}
        </div>
      )
    }
  } else {
    let footer: ReactNode = null
    if (offlineReason !== undefined) {
      // Older mail comes from the server, so the list stops at what is kept.
      footer = hasMore ? <div className="p-3 text-center text-sm text-muted-foreground">{offlineReason}</div> : null
    } else if (error && !loading) {
      footer = (
        <div className="flex items-center justify-between gap-2 px-3 py-2 text-sm text-destructive" role="alert">
          <span>{t('list.body.loadMoreFailed')}</span>
          <Button variant="outline" size="sm" onClick={onRetry}>
            {t('list.body.retry')}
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
          {loading && t('common.loading')}
        </div>
      )
    }
    body = (
      <div className={cn('flex flex-col', FADE_IN)}>
        <ul className="flex flex-col" aria-label={t('list.body.messages')}>
          {rowMotion.shown.map(({ row, motion }) =>
            renderMessageRow(row.message, row.folder, false, undefined, row.conversation, motion),
          )}
        </ul>
        {footer}
      </div>
    )
  }

  return (
    <>
    {rowMotion.newMail && folder !== null && (
      // Over the list's top edge, taking no room, so the rows under it stay where they are.
      <div className="relative z-20 h-0">
        <div className="pointer-events-none absolute inset-x-0 top-2 flex justify-center">
          <Button
            type="button"
            size="sm"
            className="pointer-events-auto rounded-full shadow-md motion-fade transition-[opacity,translate] duration-(--motion-base) ease-motion starting:translate-y-2 starting:opacity-0"
            onClick={showNewMail}
          >
            <ArrowUpIcon data-icon="inline-start" />
            {t('list.newMail')}
          </Button>
        </div>
      </div>
    )}
    {/* A plain scroller, so its scrollbar is the themed native one every other pane has.
        tabIndex -1 keeps it out of the Tab order: the rows carry focus, and Chrome would
        otherwise make an empty scroller a Tab stop of its own. The browser's own anchoring is
        off because the list anchors its rows itself. The data-slot is what tests find it by. */}
    <div
      ref={setViewport}
      data-slot="scroll-area-viewport"
      tabIndex={-1}
      className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto outline-none [overflow-anchor:none]"
    >
      {/* On phones the floating Compose button (App.tsx: 3.5rem, 1rem above the safe
          area) sits over the list's end: room under the last row lets it scroll clear. */}
      {/* The same nesting the old scroll area had (scroller, content, rows), which the list's
          tests rely on. */}
      <div className="min-w-0">
        <div className={cn(layoutMode === 'phone' && 'pb-[calc(5.5rem+env(safe-area-inset-bottom))]')}>
          {refused && folder !== null && !hasActiveSearch && <RefusedRow {...refused} />}
          {body}
        </div>
      </div>
    </div>
      {touch ? (
        <ActionSheet
          open={rowMenu !== null && rowMenu.closed !== true}
          onOpenChange={(open) => {
            if (!open) setRowMenu((menu) => menu && { ...menu, closed: true })
          }}
          groups={rowMenu ? groupedByGroup(rowMenu.actions) : []}
        />
      ) : (
        <DropdownMenu
          open={rowMenu !== null && rowMenu.closed !== true}
          onOpenChange={(open) => {
            if (!open) setRowMenu(null)
          }}
        >
          {/* A trigger where the pointer was, never seen or reached: Base UI links a submenu to its
              menu through the menu's trigger, and without one Move to opened as a sibling menu,
              which closed this one the moment the pointer reached it. */}
          <DropdownMenuTrigger
            // An anchor, not a control: it's never shown or reached, so it isn't a button.
            nativeButton={false}
            render={
              <span
                aria-hidden="true"
                tabIndex={-1}
                className="pointer-events-none fixed size-0"
                style={rowMenu ? { left: rowMenu.x, top: rowMenu.y } : undefined}
              />
            }
          />
          <DropdownMenuContent
            anchor={rowMenu ? { getBoundingClientRect: () => new DOMRect(rowMenu.x, rowMenu.y, 0, 0) } : undefined}
            sideOffset={0}
            className="w-auto min-w-44"
          >
            {rowMenu?.actions.map((action, index, all) => (
              <Fragment key={action.id}>
                {index > 0 && all[index - 1].group !== action.group && <DropdownMenuSeparator />}
                {action.unavailableReason !== undefined ? (
                  <UnavailableMenuItem reason={action.unavailableReason} icon={action.icon}>
                    {action.label}
                  </UnavailableMenuItem>
                ) : action.submenu ? (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      {action.icon}
                      {action.label}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="max-h-80 max-w-72">
                      {action.submenu.map((entry) => (
                        <DropdownMenuItem key={entry.id} title={entry.id} onClick={entry.run}>
                          <span className="truncate">{entry.label}</span>
                        </DropdownMenuItem>
                      ))}
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                ) : (
                  <DropdownMenuItem variant={action.destructive ? 'destructive' : 'default'} onClick={action.run}>
                    {action.icon}
                    {action.label}
                  </DropdownMenuItem>
                )}
              </Fragment>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </>
  )
}

/** Spam's way into Refused: a quiet row above the messages, not one of them. A plain click opens
 * it in place; a modified or middle click is the browser's. */
function RefusedRow({ label, href, onOpen, count }: FolderLink & { count: number }) {
  return (
    <a
      href={href}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
        event.preventDefault()
        onOpen()
      }}
      className="flex min-h-10 items-center gap-2 px-3 text-sm text-muted-foreground outline-ring transition-colors hover:bg-muted/60 hover:text-foreground focus-visible:outline-1 focus-visible:-outline-offset-1 compact:min-h-9 pointer-coarse:min-h-11"
    >
      <ShieldXIcon className="size-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      <span aria-hidden="true" className="shrink-0 text-xs tabular-nums">
        {formatCount(count)}
      </span>
      <span className="sr-only">{formatMessages(count)}</span>
      <ChevronRightIcon className="size-4 shrink-0 rtl:-scale-x-100" aria-hidden="true" />
    </a>
  )
}

/** Loading placeholders and the content that replaces them fade in. */
const FADE_IN = 'motion-fade transition-opacity duration-150 starting:opacity-0'

/** The row menu's flat list, split where its group changes: the sheet draws a separator
 * between groups as the dropdown does. */
function groupedByGroup(actions: RowMenuAction[]): RowMenuAction[][] {
  const groups: RowMenuAction[][] = []
  actions.forEach((action, index) => {
    if (index === 0 || actions[index - 1].group !== action.group) groups.push([action])
    else groups[groups.length - 1].push(action)
  })
  return groups
}

function describeLoadError(error: Error): string {
  const code = loadFailureCode(error)
  if (code === 'imap_unavailable') return translate('list.errors.serverUnreachable')
  if (code === 'reauth_required') return translate('list.errors.passwordChanged')
  if (code === 'not_found') return translate('list.errors.folderNotFound')
  return translate('list.errors.loadFailed')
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
 * scrolling any outer container. The part of the viewport that can be seen is what
 * counts (nothing in the list is sticky; the window's bottom edge can cut it). */
function scrollToNearest(viewport: HTMLElement, el: HTMLElement) {
  const box = viewport.getBoundingClientRect()
  const top = box.top
  const bottom = Math.min(box.bottom, window.innerHeight || box.bottom)
  const rect = el.getBoundingClientRect()
  if (rect.top < top) viewport.scrollTop += rect.top - top
  else if (rect.bottom > bottom) viewport.scrollTop += Math.min(rect.bottom - bottom, rect.top - top)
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

/** The filters the server refused, by the names the panel gives them, as the language lists them. */
function skippedFilterNames(skipped: string[], t: ReturnType<typeof useT>): string {
  const labels: Record<string, string> = {
    unread: t('list.filters.unread'),
    flagged: t('list.filters.flagged'),
    attachments: t('list.filters.attachments'),
    from: t('list.filters.from'),
    to: t('list.filters.to'),
    since: t('list.filters.date'),
    until: t('list.filters.date'),
    larger: t('list.filters.size'),
  }
  // Since and until are one date filter: named once.
  const names = [...new Set(skipped.map((name) => labels[name] ?? name))]
  return new Intl.ListFormat(getLanguage(), { style: 'long', type: 'conjunction' }).format(names)
}
