/**
 * The reading pane for a conversation: the message the URL
 * names opens with every message of its conversation (`GET .../messages/{uid}/conversation`)
 * as cards, oldest first. The newest and the unread start expanded; the rest are one line
 * (sender, preview, date) and expand on click, Enter or Space. Past 20 cards the newest 20
 * show, with "Show N earlier" above them; more than 4 collapsed cards in a row between the
 * first card and the last two fold into one "N more". Focus stays on a card's toggle as it
 * expands or collapses, and on opening the first unread card (else the newest expanded one)
 * scrolls to the top.
 *
 * An expanded card is one message as the single-message pane shows it (`message-content.tsx`):
 * its header, body and attachments, with Reply, Reply all, Forward and More of its own. A
 * card replying to another member hides its trailing quote behind `•••` (research R5). The
 * toolbar acts on the conversation (contracts/conversations.md "Actions"): Archive, Delete
 * and Move take the members in the folder read; read state and flags take them all.
 *
 * A message doesn't wait for its conversation: the row's envelope is enough
 * for the anchor's card, which loads at once. The lookup runs beside it, from the local cache
 * and then the server, and the other members join without moving the anchor. Reading marks
 * and actions wait for the members they apply to.
 */
import {
  Fragment,
  useCallback,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type Ref,
} from 'react'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  CopyIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileCodeIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  ForwardIcon,
  MailIcon,
  MailOpenIcon,
  MoreVerticalIcon,
  PaperclipIcon,
  PrinterIcon,
  ReplyAllIcon,
  ReplyIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from 'lucide-react'
import {
  ApiError,
  bulkMessageAction,
  fetchConversation,
  isUidValidityChanged,
  isUidValidityChangedResult,
  setMessageFlags,
} from '@/lib/api'
import type { ApiErrorCode, ConversationMember, Envelope, Folder, MessageRef, SpecialFolders } from '@/lib/api-types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { MessageHeader } from '@/components/message-header'
import { MessageBody } from '@/components/message-content'
import { ScheduledBar } from '@/components/scheduled-bar'
import { useMessageContent } from '@/hooks/use-message-content'
import type { MessageViewHandle } from '@/components/message-view'
import { ActionItem, PaneToolbar, ToolbarIconButton } from '@/components/pane-toolbar'
import { useEnsureFolder, type EnsurableRole } from '@/hooks/use-ensure-folder'
import { LOCAL_MESSAGE_ACTIONS, MESSAGE_MENU_GROUPS, paneCommand, paneMenuGroups, regroup, type PaneAction } from '@/components/pane-action'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { ActionMenu } from '@/components/action-menu'
import { useFilterLikeThisAction } from '@/components/filter-like-this-action'
import { useCopyTo } from '@/hooks/use-copy-to'
import type { ComposeMode } from '@/components/message-list/types'
import { ConfirmDeleteDialog } from '@/components/message-list/bulk-actions'
import {
  buildBulkRequest,
  clearJunkKeyword,
  describeActionError,
  describeBulkFailures,
  cantUndo,
  describeMove,
  isComposeOnlyFolder,
} from '@/components/message-list/helpers'
import { rowKey } from '@/components/message-list/list-state'
import type { MoveKind } from '@/components/message-list/types'
import { loadFailureCode } from '@/lib/load-failure'
import { readConversation, saveConversation } from '@/lib/mail-cache/store'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useNotify, useUndoKey, type NotifyInput } from '@/context/notify-context'
import { useClock } from '@/hooks/use-clock'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'
import { usePreference } from '@/hooks/use-preference'
import { useT, type Translate } from '@/i18n'
import {
  folderDisplayName,
  folderIgnoresReadState,
  folderRole,
  inboxFolderName,
  junkFolderName,
} from '@/lib/folder-role'
import { formatAddressName } from '@/lib/format-address'
import { formatFullDate, formatMessageDate } from '@/lib/format-date'
import { decodeEncodedWords } from '@/lib/mime'
import { snippetBeforeQuote } from '@/lib/quoted-history'
import { baseSubject } from '@/lib/subject'
import { formatAddress } from '@/lib/reply'
import { cn } from '@/lib/utils'

/** Cards shown at first, and how many more "Show N earlier" adds. */
const CARDS_SHOWN = 20
/** Mark as read "after 3 seconds", per card. */
/** More collapsed cards than this in a row, between the first card and the last two,
 * fold into one "N more". */
const MIDDLE_FOLD_AFTER = 4

/** A member's key: `rowKey(folder, uid)`. */
function memberKey(member: { folder: string; uid: number }): string {
  return rowKey(member.folder, member.uid)
}

/** A Message-ID without its angle brackets, lower-cased, for comparing. */
function normalizeId(id: string | undefined): string {
  return (id ?? '').trim().replace(/^<|>$/g, '').trim().toLowerCase()
}

/** The last id of a References header. */
function lastReference(references: string | undefined): string {
  if (!references) return ''
  const ids = references.match(/<[^>]*>/g)
  if (ids && ids.length > 0) return normalizeId(ids[ids.length - 1])
  const words = references.trim().split(/\s+/)
  return normalizeId(words[words.length - 1])
}

/** The open conversation: its members, which cards are expanded, which members it has
 * shown before (a refetch expands only new ones by the opening rule), how many of the
 * newest show, and the collapsed cards "N more" revealed. `key` is the message it was
 * opened for; `source` is where the members came from (`row`: only the anchor, from the
 * list's row). */
interface OpenConversation {
  key: string
  source: 'row' | 'cache' | 'server'
  members: ConversationMember[]
  expanded: ReadonlySet<string>
  known: ReadonlySet<string>
  shown: number
  revealed: ReadonlySet<string>
}

/** The conversation as far as the list's row knows it: the anchor alone. Its flags aren't
 * known here, so it counts as read until the members arrive. */
function rowConversation(key: string, anchor: MessageRef, envelope: Envelope): OpenConversation {
  const member: ConversationMember = {
    ...anchor,
    envelope,
    flags: ['\\Seen'],
    snippet: '',
    hasAttachments: false,
    messageId: '',
    inReplyTo: '',
  }
  const only = new Set([memberKey(member)])
  return { key, source: 'row', members: [member], expanded: only, known: only, shown: CARDS_SHOWN, revealed: new Set<string>() }
}

/** One entry of the card list: a card, or a run of collapsed cards folded into "N more". */
type CardSlot = { kind: 'card'; member: ConversationMember } | { kind: 'fold'; members: ConversationMember[] }

/** The shown cards with each run of more than 4 collapsed (and not revealed) cards between
 * the first card and the last two folded into one slot. */
function foldMiddle(
  visible: ConversationMember[],
  expanded: ReadonlySet<string>,
  revealed: ReadonlySet<string>,
): CardSlot[] {
  const slots: CardSlot[] = []
  let run: ConversationMember[] = []
  const flush = () => {
    if (run.length > MIDDLE_FOLD_AFTER) slots.push({ kind: 'fold', members: run })
    else for (const member of run) slots.push({ kind: 'card', member })
    run = []
  }
  visible.forEach((member, index) => {
    const key = memberKey(member)
    const middle = index > 0 && index < visible.length - 2
    if (middle && !expanded.has(key) && !revealed.has(key)) {
      run.push(member)
      return
    }
    flush()
    slots.push({ kind: 'card', member })
  })
  flush()
  return slots
}

/** A conversation move from the pane, kept only in its bottom message's Undo. */
interface ConversationMove {
  sourceFolder: string
  destFolder: string
  /** A Spam: Undo also removes `$Junk` from what it moves back. */
  spam: boolean
  moves: { newUid: number; destUidValidity?: number }[]
}

/** Reply, Reply all and Forward of one expanded card, for the R, A and F keys. */
interface CardHandle {
  reply: () => boolean
  replyAll: () => boolean
  forward: () => boolean
}

export interface ConversationViewProps {
  ref?: Ref<MessageViewHandle>
  accountId: string
  /** The folder read (the list's): its members are what Archive, Delete and Move take. */
  folder: string
  /** The message the URL names; `null` when none is open. */
  anchor: { folder: string; uid: number; uidValidity?: number } | null
  /** The open message's envelope from the list: the subject until the members arrive. */
  envelope?: Envelope
  /** Changes when the folder changed live: the members are fetched again. */
  refreshKey: number
  specialFolders?: SpecialFolders | null
  folders?: Folder[] | null
  /** Every connected mailbox's address, lower-cased. */
  ownAddresses: string[]
  onReply?: (initialValues: ComposeInitialValues) => void
  /** Reply, Reply all or Forward chosen on the row: the newest open card starts it once loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  /** The conversation (all its member keys) moved out of the folder. */
  onMoved?: (memberKeys: string[]) => void
  /** An Undo moved it back. */
  onRestored?: () => void
  /** Its read or flag state changed here; the list's row follows. */
  onStateChanged?: (memberKeys: string[], state: { unread?: boolean; flagged?: boolean }) => void
  onFoldersChanged?: () => void
  /** Mark as unread went through: the mailbox goes back to the list. */
  onMarkedUnread?: () => void
  /** A request was refused with `uid_validity_changed`, for `folder` when it is not the
   * folder read. */
  onUidValidityChanged?: (folder?: string) => void
  /** The open message was removed elsewhere (a live update). */
  gone?: boolean
  /** The message the URL names couldn't be opened: this text shows instead. */
  missing?: string
  onBackToList?: () => void
  onPrevious?: () => void
  onNext?: () => void
  hasPrevious?: boolean
  hasNext?: boolean
  positionLabel?: string
  onBack?: () => void
  onClose?: () => void
  /** Rows are ticked in the list: the selection bar owns the conversation's actions. */
  listSelecting?: boolean
  /** "Open in new window" for the open message (More) and for each card's message. */
  onOpenInWindow?: (message: { folder: string; uid: number; uidValidity?: number }) => void
  /** Back's name; when set, Back shows at any width (a window of its own, where Back leaves for the
   * mailbox). */
  backLabel?: string
  /** Previous, Next and the position; off where there is no list to step through. */
  showNavigation?: boolean
}

export function ConversationView({
  ref,
  accountId,
  folder,
  anchor,
  composeOnLoad,
  onComposeStarted,
  envelope,
  refreshKey,
  specialFolders,
  folders = null,
  ownAddresses,
  onReply,
  onMoved,
  onRestored,
  onStateChanged,
  onFoldersChanged,
  onMarkedUnread,
  onUidValidityChanged,
  gone = false,
  missing,
  onBackToList,
  onPrevious,
  onNext,
  hasPrevious,
  hasNext,
  positionLabel,
  onBack,
  onClose,
  listSelecting = false,
  onOpenInWindow,
  backLabel,
  showNavigation = true,
}: ConversationViewProps) {
  const anchorFolder = anchor?.folder ?? null
  const anchorUid = anchor?.uid ?? null
  const anchorUidValidity = anchor?.uidValidity
  const anchorKey = anchorFolder === null || anchorUid === null ? null : `${rowKey(anchorFolder, anchorUid)}:${anchorUidValidity ?? ''}`

  const [conversation, setConversation] = useState<OpenConversation | null>(null)
  const [loadError, setLoadError] = useState<{ key: string; code: ApiErrorCode | undefined } | null>(null)
  // The row is here: the anchor's card shows in this very render, before any answer.
  if (
    anchorKey !== null &&
    conversation?.key !== anchorKey &&
    envelope !== undefined &&
    anchorFolder !== null &&
    anchorUid !== null &&
    anchorUidValidity !== undefined
  ) {
    setConversation(rowConversation(anchorKey, { folder: anchorFolder, uid: anchorUid, uidValidity: anchorUidValidity }, envelope))
  }
  const open = conversation !== null && conversation.key === anchorKey ? conversation : null
  const error = loadError !== null && loadError.key === anchorKey ? loadError : null

  // Results go to the bottom message; the pane's last one closes with it.
  const notify = useNotify()
  const t = useT()
  const offlineReason = useOfflineReason()
  const undoKey = useUndoKey()
  const ensureFolder = useEnsureFolder(accountId, onFoldersChanged)
  const lastNotice = useRef<(() => void) | null>(null)
  const report = useCallback(
    (input: NotifyInput) => {
      lastNotice.current = notify(input)
    },
    [notify],
  )
  useEffect(() => {
    const notices = lastNotice
    return () => notices.current?.()
  }, [])

  const markRead = usePreference('markRead')
  const markReadSeconds = usePreference('markReadSeconds')
  const confirmDelete = usePreference('confirmDelete')
  const undoSeconds = usePreference('undoSeconds')
  const [actionPending, setActionPending] = useState(false)
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)
  // A move of this conversation is in flight: its own live "removed" is not `gone`.
  const [moving, setMoving] = useState(false)
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()
  const compact = layoutMode === 'phone'

  // Marked unread here: cards opened from now on stay unread until another opens.
  const keptUnread = useRef(false)
  // Pending "after 3 seconds" marks, by member key.
  const readTimers = useRef(new Map<string, number>())
  // The expanded cards' Reply, Reply all and Forward.
  const cardHandles = useRef(new Map<string, CardHandle>())
  // The open conversation as last rendered, for handlers that resume after an `await`.
  const latest = useRef<OpenConversation | null>(open)
  useEffect(() => {
    latest.current = open
  })
  // The cards' list items by member key, the card list's scroller, the card whose toggle
  // takes focus after the next render, and the conversation last scrolled to on opening.
  const cardItems = useRef(new Map<string, HTMLLIElement>())
  const scrollerRef = useRef<HTMLDivElement>(null)
  const focusCard = useRef<string | null>(null)
  const scrolledFor = useRef<string | null>(null)
  // The anchor's body showed, for this conversation: from then on it is being read.
  const anchorRead = useRef<string | null>(null)
  // Where the anchor's card stood before members joined, to put it back.
  const pinnedTop = useRef<number | null>(null)
  // Cards whose bodies loaded before the server named the members and their flags.
  const loadedEarly = useRef(new Set<string>())

  const isUnread = useCallback(
    (member: ConversationMember) =>
      !member.flags.includes('\\Seen') && !folderIgnoresReadState(member.folder, folders),
    [folders],
  )

  const reportUidValidityChanged = useEffectEvent(() => onUidValidityChanged?.())
  /** The anchor's card, measured from the top of the card list; null when it isn't shown. */
  function anchorTop(): number | null {
    const item = anchorFolder === null || anchorUid === null ? undefined : cardItems.current.get(rowKey(anchorFolder, anchorUid))
    const scroller = scrollerRef.current
    return item === undefined || scroller === null ? null : item.getBoundingClientRect().top - scroller.getBoundingClientRect().top
  }

  const opening = useEffectEvent((key: string, members: ConversationMember[], source: 'cache' | 'server') => {
    // The cache only fills in for what hasn't been answered yet.
    const shown = latest.current
    if (source === 'cache' && shown !== null && shown.key === key && shown.source !== 'row') return
    if (source === 'server') setLoadError(null)
    // Someone is reading (the anchor's body showed, or they scrolled): it stays where it is,
    // and the opening scroll is off. Before that, the card to start at can still be chosen.
    const reading = anchorRead.current === key || (scrollerRef.current?.scrollTop ?? 0) > 0 || scrolledFor.current === key
    if (reading) {
      pinnedTop.current = anchorTop()
      scrolledFor.current = key
    }
    setConversation((previous) => {
      const same = previous !== null && previous.key === key
      if (source === 'cache' && same && previous.source !== 'row') return previous
      const present = new Set(members.map(memberKey))
      const expanded = new Set(same ? [...previous.expanded].filter((k) => present.has(k)) : [])
      members.forEach((member, index) => {
        const k = memberKey(member)
        if (same && previous.known.has(k)) return
        if (index === members.length - 1 || isUnread(member)) expanded.add(k)
      })
      return {
        key,
        source,
        members,
        expanded,
        known: present,
        shown: same ? previous.shown : CARDS_SHOWN,
        revealed: same ? previous.revealed : new Set<string>(),
      }
    })
  })

  // Another message opened: what was set for the last one goes.
  useEffect(() => {
    keptUnread.current = false
    loadedEarly.current.clear()
    anchorRead.current = null
    setActionPending(false)
    setConfirmDeleteOpen(false)
    const timers = readTimers.current
    return () => {
      for (const timer of timers.values()) window.clearTimeout(timer)
      timers.clear()
    }
  }, [anchorKey])

  useEffect(() => {
    if (anchorKey === null || anchorFolder === null || anchorUid === null) return
    let cancelled = false
    let answered = false
    if (anchorUidValidity !== undefined) {
      void readConversation(accountId, anchorFolder, anchorUid, anchorUidValidity).then((cached) => {
        if (!cancelled && !answered && cached !== null) opening(anchorKey, cached.members, 'cache')
      })
    }
    fetchConversation(accountId, anchorFolder, anchorUid, anchorUidValidity)
      .then((response) => {
        answered = true
        if (anchorUidValidity !== undefined) void saveConversation(accountId, anchorFolder, anchorUid, anchorUidValidity, response)
        if (!cancelled) opening(anchorKey, response.members, 'server')
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the conversation failed', err)
        setLoadError({ key: anchorKey, code: loadFailureCode(err) })
        if (isUidValidityChanged(err)) reportUidValidityChanged()
      })
    return () => {
      cancelled = true
    }
  }, [accountId, anchorKey, anchorFolder, anchorUid, anchorUidValidity, refreshKey])

  // Members joined: the anchor's card goes back to where it was.
  useLayoutEffect(() => {
    const before = pinnedTop.current
    const scroller = scrollerRef.current
    if (before === null || scroller === null) return
    pinnedTop.current = null
    const now = anchorTop()
    if (now !== null && now !== before) scroller.scrollTop += now - before
  })

  // The server has named the members: cards that loaded before that count as loaded now.
  useEffect(() => {
    if (open?.source !== 'server' || loadedEarly.current.size === 0) return
    const early = loadedEarly.current
    loadedEarly.current = new Set()
    for (const member of open.members) if (early.has(memberKey(member))) handleCardLoaded(member)
  })

  const members = open?.members ?? []
  const memberKeys = members.map(memberKey)
  const hiddenCount = open === null ? 0 : Math.max(0, members.length - open.shown)
  const visible = members.slice(hiddenCount)
  const expanded = open?.expanded ?? new Set<string>()
  const anyCollapsed = visible.some((member) => !expanded.has(memberKey(member)))
  const slots = foldMiddle(visible, expanded, open?.revealed ?? new Set<string>())
  const anyUnread = members.some(isUnread)
  const anyFlagged = members.some((member) => member.flags.includes('\\Flagged'))
  const inFolder = members.filter((member) => member.folder === folder)
  const messageIds = new Set(members.map((member) => normalizeId(member.messageId)).filter((id) => id !== ''))
  const showsReadState = !folderIgnoresReadState(folder, folders)
  const isViewingArchive = specialFolders?.archive != null && folder === specialFolders.archive
  const isGone = gone && !moving

  /** `keys`' flags changed here: patch the members and tell the list the new state. */
  function applyFlags(keys: string[], add: string[], remove: string[]) {
    const wanted = new Set(keys)
    const patch = (list: ConversationMember[]) =>
      list.map((member) => {
        if (!wanted.has(memberKey(member))) return member
        const flags = member.flags.filter((flag) => !remove.includes(flag))
        for (const flag of add) if (!flags.includes(flag)) flags.push(flag)
        return { ...member, flags }
      })
    const now = latest.current
    if (now === null) return
    const next = patch(now.members)
    // Seen at once by another change landing before the next render.
    latest.current = { ...now, members: next }
    // The next visit starts from these flags, not the ones it was opened with.
    if (anchorFolder !== null && anchorUid !== null && anchorUidValidity !== undefined) {
      void saveConversation(accountId, anchorFolder, anchorUid, anchorUidValidity, { members: next })
    }
    setConversation((previous) =>
      previous !== null && previous.key === now.key ? { ...previous, members: patch(previous.members) } : previous,
    )
    const state: { unread?: boolean; flagged?: boolean } = {}
    if (add.includes('\\Seen') || remove.includes('\\Seen')) state.unread = next.some(isUnread)
    if (add.includes('\\Flagged') || remove.includes('\\Flagged')) {
      state.flagged = next.some((member) => member.flags.includes('\\Flagged'))
    }
    onStateChanged?.(next.map(memberKey), state)
  }

  /** A card's body loaded: mark it read now, after `markReadSeconds`, or never. */
  function handleCardLoaded(member: ConversationMember) {
    if (anchorKey !== null && member.folder === anchorFolder && member.uid === anchorUid) anchorRead.current = anchorKey
    if (latest.current?.source !== 'server') {
      loadedEarly.current.add(memberKey(member))
      return
    }
    if (markRead === 'manual' || !isUnread(member)) return
    const key = memberKey(member)
    if (markRead === 'open') {
      void markCardRead(key)
      return
    }
    const timers = readTimers.current
    if (timers.has(key)) return
    timers.set(
      key,
      window.setTimeout(() => {
        timers.delete(key)
        void markCardRead(key)
      }, markReadSeconds * 1000),
    )
  }

  /** Marks the member `key` read if it still shows unread and expanded. Best-effort: a
   * failure is logged, the message reads fine either way. */
  async function markCardRead(key: string) {
    const now = latest.current
    const member = now?.members.find((candidate) => memberKey(candidate) === key)
    if (!now || !member || !now.expanded.has(key) || !isUnread(member) || keptUnread.current) return
    try {
      await setMessageFlags(accountId, member.folder, member.uid, ['\\Seen'], [], member.uidValidity)
      applyFlags([key], ['\\Seen'], [])
      onFoldersChanged?.()
    } catch (err) {
      console.warn('Mark-as-read on open failed', err)
      if (isUidValidityChanged(err)) onUidValidityChanged?.(member.folder === folder ? undefined : member.folder)
    }
  }

  function toggleCard(key: string) {
    // The toggle is replaced (the collapsed line by the header, or back): focus follows it.
    focusCard.current = key
    setConversation((previous) => {
      if (previous === null) return previous
      const next = new Set(previous.expanded)
      if (!next.has(key)) return { ...previous, expanded: next.add(key) }
      next.delete(key)
      // A card folded by hand stays in sight (and keeps focus), never into "N more".
      return { ...previous, expanded: next, revealed: new Set([...previous.revealed, key]) }
    })
    const timer = readTimers.current.get(key)
    if (timer !== undefined) {
      window.clearTimeout(timer)
      readTimers.current.delete(key)
    }
  }

  function expandAll() {
    setConversation((previous) =>
      previous === null ? previous : { ...previous, expanded: new Set(previous.members.map(memberKey)) },
    )
  }

  /** Every card but the newest folds to its one line, and the middle folds again. */
  function collapseAll() {
    setConversation((previous) => {
      if (previous === null || previous.members.length === 0) return previous
      return {
        ...previous,
        expanded: new Set([memberKey(previous.members[previous.members.length - 1])]),
        revealed: new Set<string>(),
      }
    })
  }

  /** "N more": its cards show (collapsed), and the first of them takes focus. */
  function reveal(keys: string[]) {
    if (keys.length === 0) return
    focusCard.current = keys[0]
    setConversation((previous) =>
      previous === null ? previous : { ...previous, revealed: new Set([...previous.revealed, ...keys]) },
    )
  }

  function showEarlier() {
    setConversation((previous) => (previous === null ? previous : { ...previous, shown: previous.shown + CARDS_SHOWN }))
  }

  const registerCard = useCallback((key: string, handle: CardHandle | null) => {
    if (handle) cardHandles.current.set(key, handle)
    else cardHandles.current.delete(key)
  }, [])

  /** The newest expanded card shown: what R, A and F act on. */
  const newestExpandedKey = [...visible].reverse().map(memberKey).find((key) => expanded.has(key)) ?? null
  function newestExpanded(): CardHandle | undefined {
    for (let index = visible.length - 1; index >= 0; index--) {
      const key = memberKey(visible[index])
      if (expanded.has(key)) return cardHandles.current.get(key)
    }
    return undefined
  }

  /** Moves the members in the folder read to `destFolder` (the person's copies stay in
   * Sent) and reports it with an Undo that moves exactly those back. */
  async function moveConversation(destFolder: string, kind: MoveKind) {
    const targets = inFolder.map((member) => ({ folder: member.folder, uid: member.uid, uidValidity: member.uidValidity }))
    if (targets.length === 0) return
    const keys = memberKeys
    setActionPending(true)
    setMoving(true)
    const startedAt = Date.now()
    const undoable = undoKey?.startUndoable()
    try {
      // Spam and Not spam go through the bulk route's own actions.
      const bulkKind = kind === 'spam' || kind === 'not_spam' ? kind : 'move'
      const { results } = await bulkMessageAction(accountId, buildBulkRequest(bulkKind, targets, destFolder))
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      if (failed.some(isUidValidityChangedResult)) onUidValidityChanged?.()
      if (succeeded.length > 0) {
        onMoved?.(keys)
        onFoldersChanged?.()
      }
      const restorable = succeeded.every((r) => r.newUid != null)
      const move: ConversationMove | null =
        succeeded.length > 0 && restorable
          ? {
              sourceFolder: folder,
              destFolder,
              spam: kind === 'spam',
              moves: succeeded.map((r) => ({ newUid: r.newUid ?? 0, destUidValidity: r.uidValidity })),
            }
          : null
      const action = move === null ? undefined : { label: t('notices.undo'), onAction: () => undoMove(move) }
      const undoNow = undoable?.undoRequested ?? false
      if (failed.length > 0) {
        report({ tone: 'danger', text: describeBulkFailures('move', failed.length), startedAt, action, runNow: undoNow })
      } else {
        report({
          tone: 'neutral',
          // Moved, but the server didn't say where: nothing to move back.
          text: move === null && succeeded.length > 0 ? cantUndo(describeMove(kind, destFolder)) : describeMove(kind, destFolder),
          startedAt,
          action,
          duration: undoSeconds * 1000,
          runNow: undoNow,
        })
      }
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
    } finally {
      undoable?.done()
      setActionPending(false)
      setMoving(false)
    }
  }

  /** Moves a conversation move's messages back where they were read. */
  async function undoMove(move: ConversationMove): Promise<void> {
    const startedAt = Date.now()
    try {
      const { results } = await bulkMessageAction(accountId, {
        action: 'move',
        targets: move.moves.map((m) => ({ folder: move.destFolder, uid: m.newUid, uidValidity: m.destUidValidity })),
        destFolder: move.sourceFolder,
      })
      const failedCount = results.filter((r) => r.error !== null).length
      if (move.spam) {
        clearJunkKeyword(
          accountId,
          results.flatMap((r) =>
            r.error !== null || r.newUid == null
              ? []
              : [{ folder: move.sourceFolder, uid: r.newUid, uidValidity: r.uidValidity }],
          ),
        )
      }
      if (failedCount > 0) report({ tone: 'danger', text: t('reading.conversationView.notRestored', { count: failedCount }), startedAt })
      onRestored?.()
      onFoldersChanged?.()
    } catch (err) {
      const targetGone = (err instanceof ApiError && err.code === 'not_found') || isUidValidityChanged(err)
      report({
        tone: 'danger',
        text: describeActionError(err),
        startedAt,
        action: targetGone ? undefined : { label: t('reading.actions.retry'), onAction: () => undoMove(move) },
      })
      if (isUidValidityChanged(err)) onUidValidityChanged?.(move.destFolder)
    }
  }

  /** Read state and flags take every member, Sent included. */
  /** True when at least one member changed. */
  async function setFlagsOnAll(add: string[], remove: string[]): Promise<boolean> {
    const targets = members.map((member) => ({ folder: member.folder, uid: member.uid, uidValidity: member.uidValidity }))
    if (targets.length === 0) return false
    setActionPending(true)
    const startedAt = Date.now()
    try {
      const { results } = await bulkMessageAction(accountId, { action: 'set_flags', targets, add, remove })
      const done = results.filter((r) => r.error === null).map((r) => memberKey(r))
      const failed = results.length - done.length
      if (results.some((r) => r.error !== null && isUidValidityChangedResult(r))) onUidValidityChanged?.()
      if (done.length > 0) {
        applyFlags(done, add, remove)
        onFoldersChanged?.()
      }
      if (failed > 0) report({ tone: 'danger', text: describeBulkFailures('flag', failed), startedAt })
      return done.length > 0
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
      return false
    } finally {
      setActionPending(false)
    }
  }

  /** The folder for `role`, made first when the account has none; `null` once the
   * reason it couldn't be is shown. */
  async function folderFor(role: EnsurableRole, known: string | null | undefined): Promise<string | null> {
    const startedAt = Date.now()
    try {
      return await ensureFolder(role, known)
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      return null
    }
  }

  async function archiveToggle() {
    // Straight on when the folder is there; only a missing one waits to be made.
    const destFolder = isViewingArchive ? 'INBOX' : (specialFolders?.archive ?? (await folderFor('archive', null)))
    if (!destFolder) return
    await moveConversation(destFolder, isViewingArchive ? 'unarchived' : 'archived')
  }

  async function deleteConversation() {
    const trash = specialFolders?.trash ?? (await folderFor('trash', null))
    if (trash) await moveConversation(trash, 'deleted')
  }

  function requestDelete() {
    if (!specialFolders) return
    if (confirmDelete === 'always') {
      setConfirmDeleteOpen(true)
      return
    }
    void deleteConversation()
  }

  /** Spam / Not spam: only with a Spam folder; in Spam it is Not spam. */
  const spamFolder = junkFolderName(folders)
  const isViewingSpam = spamFolder !== null && folder === spamFolder
  // In Spam without an Inbox, Not spam has nowhere to go: it shows, disabled, with why.
  const notSpamNoInbox = isViewingSpam && inboxFolderName(folders) === null
  const spamMove: { destFolder: string; kind: 'spam' | 'not_spam' } | null =
    spamFolder === null || notSpamNoInbox
      ? null
      : isViewingSpam
        ? { destFolder: 'INBOX', kind: 'not_spam' }
        : { destFolder: spamFolder, kind: 'spam' }

  /** Report spam with no Spam folder makes one first. */
  async function markSpam() {
    if (notSpamNoInbox) return
    if (spamMove) {
      await moveConversation(spamMove.destFolder, spamMove.kind)
      return
    }
    const junk = await folderFor('junk', null)
    if (junk) await moveConversation(junk, 'spam')
  }

  function setRead(read: boolean) {
    if (read) {
      void setFlagsOnAll(['\\Seen'], [])
      return
    }
    keptUnread.current = true
    // Unread means "later": back to the list.
    void setFlagsOnAll([], ['\\Seen']).then((changed) => {
      if (changed) onMarkedUnread?.()
    })
  }

  // A card just toggled (or revealed): its new toggle takes the focus the old one had.
  useEffect(() => {
    const key = focusCard.current
    if (key === null) return
    focusCard.current = null
    cardItems.current.get(key)?.querySelector<HTMLElement>('[data-card-toggle]')?.focus()
  })

  // Once per conversation opened, not on refreshes: the first unread card, else the newest
  // expanded one, scrolls to the top of the card list. At once, never smoothly.
  useEffect(() => {
    const scroller = scrollerRef.current
    // The row's one card is at the top already; the members decide once they are in.
    if (open === null || open.source === 'row' || scroller === null || scrolledFor.current === open.key) return
    scrolledFor.current = open.key
    const target = visible.find(isUnread) ?? visible.findLast((member) => expanded.has(memberKey(member)))
    // The first card is in view already, under the subject; scrolling to it would hide the
    // subject for nothing.
    if (target === visible[0]) return
    const item = target === undefined ? undefined : cardItems.current.get(memberKey(target))
    if (item === undefined) return
    const gap = Number.parseFloat(getComputedStyle(item.parentElement ?? item).paddingTop) || 0
    scroller.scrollTop += item.getBoundingClientRect().top - scroller.getBoundingClientRect().top - gap
  })

  // Here, above the early returns, as hooks must be.
  useImperativeHandle(ref, () => {
    const acts = open !== null && open.source !== 'row' && !isGone && !listSelecting && !actionPending
    return {
      reply: () => newestExpanded()?.reply() ?? false,
      replyAll: () => newestExpanded()?.replyAll() ?? false,
      forward: () => newestExpanded()?.forward() ?? false,
      archive: () => {
        if (acts) void archiveToggle()
      },
      delete: () => {
        if (acts) requestDelete()
      },
      markUnread: () => {
        if (acts && showsReadState) setRead(false)
      },
      spam: () => {
        if (acts) void markSpam()
      },
    }
  })

  if (isGone || (anchor === null && missing !== undefined) || (error !== null && (open === null || error.code === 'not_found'))) {
    const text = isGone
      ? t('reading.message.removed')
      : anchor === null && missing !== undefined
        ? missing
        : error?.code === 'imap_unavailable'
          ? offlineReason !== undefined
            ? t('reading.message.notAvailableOffline')
            : t('reading.message.serverUnreachable')
          : error?.code === 'reauth_required'
            ? t('reading.message.passwordChanged')
            : error?.code === 'not_found'
              ? t('reading.message.notFound')
              : t('reading.message.loadFailed')
    return (
      <div role="status" className="flex flex-col items-start gap-1 p-3 text-sm text-muted-foreground">
        <span>{text}</span>
        {onBackToList && (
          <Button type="button" variant="link" size="sm" onClick={onBackToList} className="h-auto p-0">
            {t('reading.message.backToList')}
          </Button>
        )}
      </div>
    )
  }

  if (anchor === null) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-muted-foreground">
        <MailIcon aria-hidden className="size-9" strokeWidth={1.5} />
        <p className="text-sm">{t('reading.message.noneSelected')}</p>
      </div>
    )
  }

  const firstSubject = members[0]?.envelope.subject ?? envelope?.subject ?? ''
  const subject = baseSubject(decodeEncodedWords(firstSubject)) || t('reading.message.noSubject')

  const moveDestinations = (folders ?? [])
    .filter((candidate) => candidate.name !== folder && !isComposeOnlyFolder(candidate))
    .map((candidate) => ({
      value: candidate.name,
      label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
    }))
  const disabled = actionPending || open === null || open.source === 'row'
  // Archive, Delete and Spam show once the account's folders are known; one it lacks is
  // made on first use.
  const conversationGroup: PaneAction[] = needingServer([
    specialFolders
      ? paneCommand(
          'archive',
          isViewingArchive ? t('reading.actions.unarchive') : t('reading.actions.archive'),
          isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
          () => void archiveToggle(),
          { disabled, fold: 'archive', labelled: 'actions' },
        )
      : null,
    specialFolders
      ? paneCommand('delete', t('reading.actions.delete'), <Trash2Icon />, requestDelete, { disabled, fold: 'delete', labelled: 'actions' })
      : null,
    paneCommand(
      'flag',
      anyFlagged ? t('reading.actions.unflag') : t('reading.actions.flag'),
      anyFlagged ? <FlagOffIcon /> : <FlagIcon />,
      () => void (anyFlagged ? setFlagsOnAll([], ['\\Flagged']) : setFlagsOnAll(['\\Flagged'], [])),
      { disabled, fold: 'flag' },
    ),
    spamMove || notSpamNoInbox || (folders && spamFolder === null)
      ? paneCommand(
          'spam',
          isViewingSpam ? t('reading.actions.notSpam') : t('reading.actions.reportSpam'),
          isViewingSpam ? <ShieldCheckIcon /> : <ShieldAlertIcon />,
          () => void markSpam(),
          {
            disabled: disabled || notSpamNoInbox,
            unavailableReason: notSpamNoInbox ? t('notices.unavailable.noInbox') : undefined,
            fold: 'spam',
          },
        )
      : null,
  ].filter((action) => action !== null), offlineReason)
  const menuGroups: PaneAction[][] = ([
    ...(moveDestinations.length > 0
      ? [
          [
            {
              kind: 'folders' as const,
              id: 'move',
              label: t('reading.actions.moveTo'),
              icon: <FolderInputIcon />,
              disabled,
              destinations: moveDestinations,
              onPick: (destFolder: string) => void moveConversation(destFolder, 'moved'),
            },
          ],
        ]
      : []),
    ...(showsReadState
      ? [
          [
            anyUnread
              ? paneCommand('markRead', t('reading.actions.markRead'), <MailOpenIcon />, () => setRead(true), { disabled })
              : paneCommand('markUnread', t('reading.actions.markUnread'), <MailIcon />, () => setRead(false), { disabled }),
          ],
        ]
      : []),
    ...(onOpenInWindow && anchor !== null
      ? [
          [
            paneCommand('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, () =>
              onOpenInWindow(anchor),
            ),
          ],
        ]
      : []),
  ] satisfies PaneAction[][]).map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))

  return (
    <div className="flex h-full min-w-0 flex-col">
      {/* The pane bar. Also the container the toolbar folds by: the pane's own width, not
          the viewport's. */}
      <div className="@container flex h-pane-bar shrink-0 flex-col justify-center border-b px-3">
        <PaneToolbar
          onBack={onBack !== undefined && (singlePane || backLabel !== undefined) ? onBack : undefined}
          backLabel={backLabel}
          showNavigation={showNavigation}
          onPrevious={onPrevious}
          onNext={onNext}
          hasPrevious={hasPrevious}
          hasNext={hasNext}
          positionLabel={positionLabel}
          listSelecting={listSelecting}
          label={t('reading.actions.conversationActions')}
          groups={listSelecting ? [] : [conversationGroup]}
          menuGroups={listSelecting || menuGroups.length === 0 ? null : menuGroups}
          onClose={onClose}
        />
      </div>

      <div ref={scrollerRef} className="@container min-h-0 flex-1 overflow-auto">
        {/* Starts as far below the bar as the list's search does, and scrolls with the cards. */}
        {/* Expand all sits on the subject's first line, however tall its button. */}
        <div className={cn('flex items-baseline gap-3 px-3', compact ? 'pt-2' : 'pt-3 pb-1')}>
          <h1
            title={compact ? subject : undefined}
            dir="auto"
            className={cn(
              'bidi-start min-w-0 flex-1 leading-snug font-semibold tracking-tight wrap-break-word',
              compact ? 'line-clamp-2 text-lg' : 'text-2xl text-balance',
            )}
          >
            {subject}
          </h1>
          {anyCollapsed ? (
            <Button type="button" variant="ghost" size="sm" onClick={expandAll} className="shrink-0 text-muted-foreground">
              {t('reading.conversationView.expandAll')}
            </Button>
          ) : (
            open !== null &&
            open.members.length > 1 && (
              <Button type="button" variant="ghost" size="sm" onClick={collapseAll} className="shrink-0 text-muted-foreground">
                {t('reading.conversationView.collapseAll')}
              </Button>
            )
          )}
        </div>
        {open === null ? (
          <div className="flex flex-col gap-2 p-3" role="status">
            <span className="sr-only">{t('reading.message.loading')}</span>
            <Skeleton className="h-11 w-full rounded-xl" />
            <Skeleton className="h-40 w-full rounded-xl" />
          </div>
        ) : (
          // Several messages are cards on the pane's edge; a lone one has no card and is
          // laid out as the message view lays out a message (DESIGN.md "Reading pane").
          <ol aria-label={subject} className={cn('flex flex-col gap-2', open.members.length === 1 ? 'pb-3' : 'p-3')}>
            {hiddenCount > 0 && (
              <li>
                <Button type="button" variant="ghost" size="sm" onClick={showEarlier} className="text-muted-foreground">
                  {t('reading.conversationView.showEarlier', { count: Math.min(CARDS_SHOWN, hiddenCount) })}
                </Button>
              </li>
            )}
            {slots.map((slot) => {
              if (slot.kind === 'fold') {
                const keys = slot.members.map(memberKey)
                return (
                  <li key={`fold:${keys[0]}`} className="flex items-center gap-3">
                    <span aria-hidden className="h-px flex-1 bg-border" />
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      onClick={() => reveal(keys)}
                      className="rounded-full px-3 text-muted-foreground tabular-nums"
                    >
                      {t('reading.conversationView.more', { count: slot.members.length })}
                    </Button>
                    <span aria-hidden className="h-px flex-1 bg-border" />
                  </li>
                )
              }
              const { member } = slot
              const key = memberKey(member)
              return (
                <li
                  key={key}
                  ref={(item) => {
                    if (item) cardItems.current.set(key, item)
                    else cardItems.current.delete(key)
                  }}
                >
                  {expanded.has(key) ? (
                    <ExpandedCard
                    flat={open.members.length === 1}
                      accountId={accountId}
                      member={member}
                      folder={folder}
                      folders={folders}
                      ownAddresses={ownAddresses}
                      messageIds={messageIds}
                      compact={compact}
                      onCollapse={() => toggleCard(key)}
                      onReply={onReply}
                      report={report}
                      onLoaded={() => handleCardLoaded(member)}
                      onUidValidityChanged={onUidValidityChanged}
                      register={registerCard}
                      composeOnLoad={key === newestExpandedKey ? composeOnLoad : undefined}
                      onComposeStarted={onComposeStarted}
                      onOpenInWindow={onOpenInWindow && (() => onOpenInWindow(member))}
                      onFoldersChanged={onFoldersChanged}
                    />
                  ) : (
                    <CollapsedCard
                      member={member}
                      ownAddresses={ownAddresses}
                      unread={isUnread(member)}
                      onExpand={() => toggleCard(key)}
                    />
                  )}
                </li>
              )
            })}
          </ol>
        )}
      </div>

      <ConfirmDeleteDialog
        open={confirmDeleteOpen}
        onCancel={() => setConfirmDeleteOpen(false)}
        onConfirm={() => {
          setConfirmDeleteOpen(false)
          void deleteConversation()
        }}
      />
    </div>
  )
}

/** The name a card shows for its sender: `me` for the person's own addresses. */
function senderLabel(member: ConversationMember, ownAddresses: string[], t: Translate): string {
  const sender = member.envelope.from[0]
  if (!sender) return t('reading.message.unknownSender')
  if (ownAddresses.includes(sender.email.trim().toLowerCase())) return t('reading.header.me')
  return formatAddressName(sender).trim() || sender.email
}

/** A card's date as the expanded header shows it, and in full for its title. */
function cardDate(date: string, clock: ReturnType<typeof useClock>): { label: string; full: string } {
  if (!date) return { label: '', full: '' }
  return { label: formatMessageDate(date, undefined, undefined, clock), full: formatFullDate(date, undefined, clock) }
}

/** A collapsed card: a button that expands it. One line (sender, preview, date) in a wide
 * pane; on a phone-width one the preview takes a second line. The preview stops where its
 * trailing quote starts. */
function CollapsedCard({
  member,
  ownAddresses,
  unread,
  onExpand,
}: {
  member: ConversationMember
  ownAddresses: string[]
  unread: boolean
  onExpand: () => void
}) {
  const clock = useClock()
  const t = useT()
  const date = member.envelope.date
  const { label: dateLabel, full } = cardDate(date, clock)
  const preview = snippetBeforeQuote(member.snippet)
  return (
    <button
      type="button"
      aria-expanded={false}
      data-card-toggle=""
      onClick={onExpand}
      className="grid w-full min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 rounded-xl px-3 py-2.5 text-start text-sm ring-1 ring-foreground/10 outline-none transition-colors hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 @sm:flex"
    >
      <span className="flex min-w-0 items-center gap-1.5 @sm:w-32 @sm:shrink-0 @min-[36rem]:w-44">
        {unread && (
          <span role="img" aria-label={t('reading.conversationView.unread')} className="inline-block size-2 shrink-0 rounded-full bg-brand-text" />
        )}
        <span dir="auto" className={cn('bidi-start min-w-0 truncate text-foreground', unread ? 'font-semibold' : 'font-medium')}>
          {senderLabel(member, ownAddresses, t)}
        </span>
      </span>
      <span dir="auto" className="bidi-start col-span-2 row-start-2 min-w-0 truncate text-muted-foreground @sm:flex-1">
        {preview}
      </span>
      {dateLabel && (
        <time
          dateTime={date}
          title={full}
          className="col-start-2 row-start-1 shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
        >
          {dateLabel}
        </time>
      )}
    </button>
  )
}

/** An expanded card: the message's header, body and attachments with its own Reply,
 * Reply all, Forward and More. */
function ExpandedCard({
  flat,
  accountId,
  member,
  folder,
  folders,
  ownAddresses,
  messageIds,
  compact,
  onCollapse,
  onReply,
  report,
  onLoaded,
  onUidValidityChanged,
  register,
  composeOnLoad,
  onComposeStarted,
  onOpenInWindow,
  onFoldersChanged,
}: {
  /** The only message shown: no card, since the pane already frames it. */
  flat: boolean
  accountId: string
  member: ConversationMember
  folder: string
  folders: Folder[] | null
  ownAddresses: string[]
  /** Every member's normalized Message-ID. */
  messageIds: ReadonlySet<string>
  compact: boolean
  onCollapse: () => void
  onReply?: (initialValues: ComposeInitialValues) => void
  report: (input: NotifyInput) => void
  onLoaded: () => void
  onUidValidityChanged?: (folder?: string) => void
  register: (key: string, handle: CardHandle | null) => void
  /** A reply chosen on the row, started here once this card has loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  onOpenInWindow?: () => void
  onFoldersChanged?: () => void
}) {
  const key = memberKey(member)
  const clock = useClock()
  const t = useT()
  const offlineReason = useOfflineReason()
  const reportUidValidity = () => onUidValidityChanged?.(member.folder === folder ? undefined : member.folder)
  const copyAction = useCopyTo({
    accountId,
    folder: member.folder,
    uid: member.uid,
    uidValidity: member.uidValidity,
    folders,
    icon: <CopyIcon />,
    onUidValidityChanged: reportUidValidity,
  })
  const content = useMessageContent({
    accountId,
    folder: member.folder,
    uid: member.uid,
    uidValidity: member.uidValidity,
    envelope: member.envelope,
    ownAddresses,
    onReply,
    report,
    onLoaded,
    onUidValidityChanged: reportUidValidity,
  })
  // A member still waiting in Scheduled isn't received mail: its bar acts on it instead.
  const isScheduled =
    folderRole(member.folder, folders?.find((candidate) => candidate.name === member.folder)?.attributes ?? []) === 'scheduled'
  const loaded = content.loaded
  const answerable = loaded && !isScheduled
  const filterLikeAction = useFilterLikeThisAction(content.headerFrom?.[0])

  // R, A and F reach the newest expanded card through the conversation.
  useEffect(() => {
    register(key, {
      reply: () => {
        if (answerable) void content.reply('reply')
        return answerable
      },
      replyAll: () => {
        if (answerable) void content.reply('replyAll')
        return answerable
      },
      forward: () => {
        if (answerable) void content.forward()
        return answerable
      },
    })
  })
  useEffect(() => () => register(key, null), [key, register])
  const startCompose = useEffectEvent((mode: ComposeMode) => {
    onComposeStarted?.()
    if (mode === 'forward') void content.forward()
    else void content.reply(mode)
  })
  useEffect(() => {
    if (composeOnLoad !== undefined && answerable) startCompose(composeOnLoad)
  }, [composeOnLoad, answerable])

  // The card answers another message of the conversation: its repeat of that message's
  // text (the trailing quote) folds away (research R5).
  const ownId = normalizeId(member.messageId)
  const parentId = normalizeId(member.inReplyTo) || lastReference(content.headers?.references)
  const foldQuote = parentId !== '' && parentId !== ownId && messageIds.has(parentId)

  const replyAction = paneCommand('reply', t('reading.actions.reply'), <ReplyIcon className="rtl:-scale-x-100" />, () => void content.reply('reply'), {
    disabled: !loaded,
    unavailableReason: offlineReason,
  })
  // Phones keep Reply beside the header; Reply all and Forward move into More.
  const replyActions: PaneAction[] = isScheduled
    ? []
    : needingServer([
        paneCommand('replyAll', t('reading.actions.replyAll'), <ReplyAllIcon className="rtl:-scale-x-100" />, () => void content.reply('replyAll'), { disabled: !loaded }),
        paneCommand('forward', t('reading.actions.forward'), <ForwardIcon className="rtl:-scale-x-100" />, () => void content.forward(), { disabled: !loaded }),
      ], offlineReason)
  const menu: PaneAction[][] = ([
    ...(compact && !isScheduled ? [replyActions] : []),
    isScheduled
      ? []
      : [
          paneCommand('forwardAttachment', t('reading.actions.forwardAttachment'), <PaperclipIcon />, content.forwardAsAttachment, {
            disabled: !loaded,
          }),
          ...(copyAction ? [copyAction] : []),
          ...(filterLikeAction ? [filterLikeAction] : []),
        ],
    [
      ...(onOpenInWindow
        ? [paneCommand('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, onOpenInWindow)]
        : []),
      paneCommand('download', t('reading.actions.download'), <DownloadIcon />, () => void content.download(), { disabled: !loaded }),
      paneCommand('print', t('reading.actions.print'), <PrinterIcon />, content.print, { disabled: !loaded }),
      paneCommand('raw', t('reading.actions.viewSource'), <FileCodeIcon />, () => void content.viewRaw()),
    ],
  ] satisfies PaneAction[][])
    .filter((group) => group.length > 0)
    .map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))

  return (
    <article
      aria-label={[senderLabel(member, ownAddresses, t), cardDate(member.envelope.date, clock).label].filter(Boolean).join(', ')}
      className={cn('flex flex-col overflow-hidden', !flat && 'rounded-xl ring-1 ring-foreground/10')}
    >
      <ActionMenu
        groups={paneMenuGroups(
          regroup([...(isScheduled ? [] : [replyAction]), ...replyActions, ...menu.slice(compact && !isScheduled ? 1 : 0).flat()], MESSAGE_MENU_GROUPS),
        )}
      >
      {/* Alone, the line under the sender, as in the message view; a card's border does
          that job when there are several. */}
      <div className={cn('flex items-start gap-2 p-3', flat && 'border-b pb-4')}>
        <MessageHeader
          personMenu
          onWrite={onReply ? (person) => onReply({ to: formatAddress(person) }) : undefined}
          card
          from={content.headerFrom}
          to={content.headerTo}
          cc={content.headerCc}
          date={content.rawDate}
          ownAddresses={ownAddresses}
          compact={compact}
          onCollapse={flat ? undefined : onCollapse}
        />
        <div role="toolbar" aria-label={t('reading.actions.messageActions')} className="flex shrink-0 items-center gap-0.5">
          {!isScheduled && (
            <ToolbarIconButton
              label={t('reading.actions.reply')}
              onClick={() => void content.reply('reply')}
              disabled={!loaded}
              unavailableReason={offlineReason}
            >
              <ReplyIcon className="rtl:-scale-x-100" />
            </ToolbarIconButton>
          )}
          {!compact &&
            replyActions.map((action) =>
              action.kind === 'command' ? (
                <ToolbarIconButton
                  key={action.id}
                  label={action.label}
                  onClick={action.onSelect}
                  disabled={action.disabled}
                  unavailableReason={action.unavailableReason}
                >
                  {action.icon}
                </ToolbarIconButton>
              ) : null,
            )}
          <DropdownMenu>
            <Tooltip>
              <TooltipTrigger
                render={
                  <DropdownMenuTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label={t('reading.actions.more')} />} />
                }
              >
                <MoreVerticalIcon />
              </TooltipTrigger>
              <TooltipContent>{t('reading.actions.more')}</TooltipContent>
            </Tooltip>
            <DropdownMenuContent align="end" className="w-auto">
              {menu.map((group, index) => (
                <Fragment key={group[0]?.id ?? index}>
                  {index > 0 && <DropdownMenuSeparator />}
                  {group.map((action) => (
                    <ActionItem key={action.id} action={action} />
                  ))}
                </Fragment>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
      </ActionMenu>
      {isScheduled && (
        <ScheduledBar
          accountId={accountId}
          folder={member.folder}
          uid={member.uid}
          uidValidity={member.uidValidity}
          folders={folders}
          onEdit={onReply}
          onFoldersChanged={onFoldersChanged}
          className="mx-3 mb-3 py-2"
        />
      )}
      <MessageBody content={content} frame="fit" foldQuote={foldQuote} />
    </article>
  )
}
