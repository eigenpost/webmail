/**
 * The reading pane, for every folder: the message the URL names, with every message of its
 * conversation (`GET .../messages/{uid}/conversation`), newest first. A message read alone
 * (Drafts, Trash, Spam, or conversations off; `single`) is a conversation of one through this
 * same view. Every open message is the single message's component (`message-item.tsx`): its
 * header, then its body. The newest and the unread start open, and the newest stays open; the
 * rest are their header line with a preview in place of the recipients, and open on click, Enter
 * or Space. Past four messages, the folded ones between the second and the last fold into one
 * "N earlier messages". Focus stays on a message's toggle as it opens or folds, and on opening
 * the first unread message scrolls to the top, else the pane starts at the top.
 *
 * Each open message has Reply, Reply all, Forward and More of its own; an earlier one can also be
 * moved, archived or deleted alone from its More. A reply to another member hides its trailing
 * quote behind `•••`. The pane bar acts on the item: a conversation's actions
 * (docs/api/conversations.md#actions: Archive, Delete and Move take the members in the folder
 * read; read state and flags take them all), or the message read alone's, which its caller
 * (`message-view.tsx`) provides.
 *
 * A message doesn't wait for its conversation: the row's envelope is enough for the anchor,
 * which loads at once. The lookup runs beside it, from the local cache and then the server,
 * and the other members join without moving the anchor. Reading marks and actions wait for
 * the members they apply to.
 */
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from 'react'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  BellIcon,
  BellOffIcon,
  ExternalLinkIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  MailIcon,
  MailOpenIcon,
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
import type { ApiErrorCode, ConversationMember, Envelope, Folder, SpecialFolders } from '@eigenpost/api/types'
import type { ComposeInitialValues } from '@/components/compose-view'
import type { MessageViewHandle } from '@/components/message-view'
import { PaneBottomBar, PaneToolbar } from '@/components/pane-toolbar'
import { useEnsureFolder, type EnsurableRole } from '@/hooks/use-ensure-folder'
import { LOCAL_MESSAGE_ACTIONS, paneCommand, type PaneAction } from '@/components/pane-action'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import type { ComposeMode } from '@/components/message-list/types'
import { ConfirmDeleteDialog } from '@/components/message-list/bulk-actions'
import {
  buildBulkRequest,
  clearJunkKeyword,
  describeActionError,
  describeBulkFailures,
  describeMuteFailures,
  cantUndo,
  describeMove,
  refusesMovedMail,
} from '@/components/message-list/helpers'
import { rowKey } from '@/components/message-list/list-state'
import type { MoveKind } from '@/components/message-list/types'
import { loadFailureCode } from '@/lib/load-failure'
import { readConversation, saveConversation } from '@/lib/mail-cache/store'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { MessageSubject } from '@/components/message-header'
import { useNotify, useUndoKey, type NotifyInput } from '@eigenpost/ui/lib/notify'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'
import { usePreference } from '@/hooks/use-preference'
import { useT } from '@/i18n'
import { folderDisplayName, folderIgnoresReadState, folderRole, holdsSpam, inboxFolderName, junkFolderName } from '@/lib/folder-role'
import { decodeEncodedWords } from '@/lib/mime'
import { baseSubject } from '@/lib/subject'
import { cn } from '@eigenpost/ui/lib/utils'
import { EarlierMessages, FoldedMessage, OpenMessage, type MessageHandle } from '@/components/conversation/messages'
import {
  foldEarlier,
  memberKey,
  normalizeId,
  rowConversation,
  type ConversationMove,
  type OpenConversation,
  type ShownMember,
} from '@/components/conversation/helpers'
import { MUTED, hasKeyword, withoutKeywords } from '@/lib/keywords'

/** What the pane bar holds: the actions on the item read, a conversation or a message alone. */
export interface ItemActions {
  /** The bar's accessible name. */
  label: string
  /** The bar's buttons, folding into More as the pane narrows. */
  bar: PaneAction[]
  /** The bar's More. */
  more: PaneAction[][]
  /** A phone's bottom bar, before Reply. */
  bottom: PaneAction[]
  /** The bottom bar's More. */
  bottomMore: PaneAction[][]
  /** The keys E, #, U and !, and M where the item is a conversation. */
  keys: Pick<MessageViewHandle, 'archive' | 'delete' | 'markUnread' | 'spam'> & { toggleMute?: () => void }
  /** A move of the item is in flight: its own live "removed" is not `gone`. */
  moving: boolean
  /** The actions' confirmations. */
  dialogs?: ReactNode
}

/** A message read alone: its caller acts on it, and hears about it, as on a message. */
export interface SingleMessage {
  /** Its flags when it was listed. */
  flags?: string[]
  actions: ItemActions
  /** Its body request succeeded (the message exists): the mailbox marks it read. */
  onLoaded?: (folder: string, uid: number) => void
  /** Its body request returned 404. */
  onNotFound?: (folder: string, uid: number) => void
  /** It left Scheduled from its bar. */
  onScheduledLeft?: () => void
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
  /** How many messages the list's row says the conversation has, until they arrive. */
  memberCount?: number
  /** Set for a message read alone, which has no conversation to look up. */
  single?: SingleMessage
  /** Changes when the folder changed live: the members are fetched again. */
  refreshKey: number
  specialFolders?: SpecialFolders | null
  folders?: Folder[] | null
  /** Every connected mailbox's address, lower-cased. */
  ownAddresses: string[]
  onReply?: (initialValues: ComposeInitialValues) => void
  /** Reply, Reply all or Forward chosen on the row: the newest open message starts it once loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  /** The conversation (all its member keys) moved out of the folder. */
  onMoved?: (memberKeys: string[]) => void
  /** An Undo moved it back: each member's UID before the move, and its new one, in `folder`. */
  onRestored?: (restored: { uid: number; newUid: number; uidValidity?: number }[]) => void
  /** One of its messages was moved alone, or came back: the list's row changes. */
  onMembersChanged?: () => void
  /** Its read, flag or mute state changed here; the list's row follows. */
  onStateChanged?: (memberKeys: string[], state: { unread?: boolean; flagged?: boolean; muted?: boolean }) => void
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
  /** Rows are ticked in the list: the selection bar owns the item's actions. */
  listSelecting?: boolean
  /** "Open in new window" for the open message (More) and for each message's own More. */
  onOpenInWindow?: (message: { folder: string; uid: number; uidValidity?: number }) => void
  /** At the far end of the pane bar: the side panel's toggle, on the pane at the window's edge. */
  barEnd?: ReactNode
  /** Back's name; when set, Back shows at any width (a window of its own, where Back leaves for the
   * mailbox). */
  backLabel?: string
  /** Previous, Next and the position; off where there is no list to step through. */
  showNavigation?: boolean
}

/** A fold slot's key, beside the members' own. */
function foldKey(members: ShownMember[]): string {
  return `fold:${memberKey(members[0]!)}`
}

export function ConversationView({
  ref,
  accountId,
  folder,
  anchor,
  composeOnLoad,
  onComposeStarted,
  envelope,
  memberCount,
  single,
  refreshKey,
  specialFolders,
  folders = null,
  ownAddresses,
  onReply,
  onMoved,
  onRestored,
  onMembersChanged,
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
  barEnd,
  backLabel,
  showNavigation = true,
}: ConversationViewProps) {
  const alone = single !== undefined
  const anchorFolder = anchor?.folder ?? null
  const anchorUid = anchor?.uid ?? null
  const anchorUidValidity = anchor?.uidValidity
  const anchorKey = anchorFolder === null || anchorUid === null ? null : `${rowKey(anchorFolder, anchorUid)}:${anchorUidValidity ?? ''}`

  const [conversation, setConversation] = useState<OpenConversation | null>(null)
  const [loadError, setLoadError] = useState<{ key: string; code: ApiErrorCode | undefined } | null>(null)
  // The row is here: the anchor shows in this very render, before any answer.
  if (
    !alone &&
    anchorKey !== null &&
    conversation?.key !== anchorKey &&
    envelope !== undefined &&
    anchorFolder !== null &&
    anchorUid !== null &&
    anchorUidValidity !== undefined
  ) {
    setConversation(rowConversation(anchorKey, { folder: anchorFolder, uid: anchorUid, uidValidity: anchorUidValidity }, envelope))
  }
  const open = !alone && conversation !== null && conversation.key === anchorKey ? conversation : null
  const error = !alone && loadError !== null && loadError.key === anchorKey ? loadError : null
  // A message read alone whose envelope the pane didn't have: its subject from its headers.
  const [loadedSubject, setLoadedSubject] = useState<{ key: string; subject: string } | null>(null)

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
  // Delete waiting on "Delete message?" (confirm delete "always"): the conversation's, or one
  // message's alone.
  const [confirmingDelete, setConfirmingDelete] = useState<'conversation' | ShownMember | null>(null)
  // A move of this conversation is in flight: its own live "removed" is not `gone`.
  const [moving, setMoving] = useState(false)
  // Fetches the members again after one of them moved alone, or came back.
  const [membersChanged, setMembersChanged] = useState(0)
  // The message N, P and O act on, and R, A and F answer while it is open; the newest until one
  // is chosen. Kept per message opened.
  const [current, setCurrent] = useState<{ anchor: string; key: string } | null>(null)
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()
  const compact = layoutMode === 'phone'

  // Marked unread here: messages opened from now on stay unread until another opens.
  const keptUnread = useRef(false)
  // Pending "after 3 seconds" marks, by member key.
  const readTimers = useRef(new Map<string, number>())
  // The open messages' Reply, Reply all and Forward.
  const messageHandles = useRef(new Map<string, MessageHandle>())
  // The open conversation as last rendered, for handlers that resume after an `await`.
  // Synced at commit, as the handle is: a key pressed the moment the members show must see them.
  const latest = useRef<OpenConversation | null>(open)
  useLayoutEffect(() => {
    latest.current = open
  })
  // The pane's lines by key (a member's, or a fold's), the pane's scroller, the line that takes
  // focus after the next render, and the conversation last scrolled to on opening.
  const messageItems = useRef(new Map<string, HTMLLIElement>())
  const scrollerRef = useRef<HTMLDivElement>(null)
  const focusMessage = useRef<string | null>(null)
  const scrolledFor = useRef<string | null>(null)
  // The anchor's body showed, for this conversation: from then on it is being read.
  const anchorRead = useRef<string | null>(null)
  // Where the anchor stood before members joined, to put it back.
  const pinnedTop = useRef<number | null>(null)
  // Messages whose bodies loaded before the server named the members and their flags.
  const loadedEarly = useRef(new Set<string>())

  const isUnread = useCallback(
    (member: ShownMember) => !member.flags.includes('\\Seen') && !folderIgnoresReadState(member.folder, folders),
    [folders],
  )

  const reportUidValidityChanged = useEffectEvent(() => onUidValidityChanged?.())
  /** The anchor, measured from the top of the scroller; null when it isn't shown. */
  function anchorTop(): number | null {
    const item = anchorFolder === null || anchorUid === null ? undefined : messageItems.current.get(rowKey(anchorFolder, anchorUid))
    const scroller = scrollerRef.current
    return item === undefined || scroller === null ? null : item.getBoundingClientRect().top - scroller.getBoundingClientRect().top
  }

  const opening = useEffectEvent((key: string, members: ConversationMember[], source: 'cache' | 'server') => {
    // The cache only fills in for what hasn't been answered yet.
    const shown = latest.current
    if (source === 'cache' && shown !== null && shown.key === key && shown.source !== 'row') return
    if (source === 'server') setLoadError(null)
    // Someone is reading (the anchor's body showed, or they scrolled): it stays where it is,
    // and the opening scroll is off. Before that, the message to start at can still be chosen.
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
    setConfirmingDelete(null)
    const timers = readTimers.current
    return () => {
      for (const timer of timers.values()) window.clearTimeout(timer)
      timers.clear()
    }
  }, [anchorKey])

  useEffect(() => {
    if (alone || anchorKey === null || anchorFolder === null || anchorUid === null) return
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
  }, [alone, accountId, anchorKey, anchorFolder, anchorUid, anchorUidValidity, refreshKey, membersChanged])

  // Members joined: the anchor goes back to where it was.
  useLayoutEffect(() => {
    const before = pinnedTop.current
    const scroller = scrollerRef.current
    if (before === null || scroller === null) return
    pinnedTop.current = null
    const now = anchorTop()
    if (now !== null && now !== before) scroller.scrollTop += now - before
  })

  // The server has named the members: messages that loaded before that count as loaded now.
  useEffect(() => {
    if (open?.source !== 'server' || loadedEarly.current.size === 0) return
    const early = loadedEarly.current
    loadedEarly.current = new Set()
    for (const member of open.members) if (early.has(memberKey(member))) handleMessageLoaded(member)
  })

  // A message read alone is all there is; a conversation's members are what it has so far.
  const singleMember: ShownMember | null =
    single !== undefined && anchor !== null
      ? {
          folder: anchor.folder,
          uid: anchor.uid,
          uidValidity: anchor.uidValidity,
          envelope,
          flags: single.flags ?? ['\\Seen'],
          snippet: '',
          hasAttachments: false,
          messageId: '',
          inReplyTo: '',
        }
      : null
  const members: ShownMember[] = singleMember !== null ? [singleMember] : (open?.members ?? [])
  // Its members are known: the row's anchor alone isn't the conversation yet.
  const known = alone || (open !== null && open.source !== 'row')
  const memberKeys = members.map(memberKey)
  // Newest first: what was opened is at the top. The newest stays open, so there is always
  // a message to answer.
  const newestFirst = [...members].reverse()
  const newestKey = newestFirst.length > 0 ? memberKey(newestFirst[0]!) : null
  const expanded = new Set([...(open?.expanded ?? []), ...(newestKey === null ? [] : [newestKey])])
  const several = members.length > 1
  const anyCollapsed = members.some((member) => !expanded.has(memberKey(member)))
  const slots = foldEarlier(newestFirst, expanded, open?.revealed ?? new Set<string>())
  const slotKeys = slots.map((slot) => (slot.kind === 'fold' ? foldKey(slot.members) : memberKey(slot.member)))
  const anyUnread = members.some(isUnread)
  const anyFlagged = members.some((member) => member.flags.includes('\\Flagged'))
  const anyMuted = members.some((member) => hasKeyword(member.flags, MUTED))
  // Mute is a keyword on the messages: a folder that can't keep keywords can't hold it.
  const muteUnavailable =
    folders?.find((candidate) => candidate.name === folder)?.keywords === false ? t('notices.unavailable.noKeywords') : undefined
  const inFolder = members.filter((member) => member.folder === folder)
  const messageIds = new Set(members.map((member) => normalizeId(member.messageId)).filter((id) => id !== ''))
  const showsReadState = !folderIgnoresReadState(folder, folders)
  const isViewingArchive = specialFolders?.archive != null && folder === specialFolders.archive
  const currentKey = current !== null && current.anchor === anchorKey && slotKeys.includes(current.key) ? current.key : null
  // R, A and F answer the chosen message while it is open, else the newest.
  const targetKey = currentKey !== null && expanded.has(currentKey) ? currentKey : newestKey
  const openCount = members.filter((member) => expanded.has(memberKey(member))).length

  /** `keys`' flags changed here: patch the members and tell the list the new state. */
  function applyFlags(keys: string[], add: string[], remove: string[]) {
    const wanted = new Set(keys)
    const patch = (list: ConversationMember[]) =>
      list.map((member) => {
        if (!wanted.has(memberKey(member))) return member
        const flags = withoutKeywords(member.flags, remove)
        for (const flag of add) if (!hasKeyword(flags, flag)) flags.push(flag)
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
    const state: { unread?: boolean; flagged?: boolean; muted?: boolean } = {}
    if (add.includes('\\Seen') || remove.includes('\\Seen')) state.unread = next.some(isUnread)
    if (add.includes('\\Flagged') || remove.includes('\\Flagged')) {
      state.flagged = next.some((member) => member.flags.includes('\\Flagged'))
    }
    if (hasKeyword(add, MUTED) || hasKeyword(remove, MUTED)) state.muted = next.some((member) => hasKeyword(member.flags, MUTED))
    onStateChanged?.(next.map(memberKey), state)
  }

  /** A message's body loaded: a message read alone tells its caller, which marks it read; a
   * member is marked read now, after `markReadSeconds`, or never. */
  function handleMessageLoaded(member: ShownMember) {
    if (single !== undefined) {
      single.onLoaded?.(member.folder, member.uid)
      return
    }
    if (anchorKey !== null && member.folder === anchorFolder && member.uid === anchorUid) anchorRead.current = anchorKey
    if (latest.current?.source !== 'server') {
      loadedEarly.current.add(memberKey(member))
      return
    }
    if (markRead === 'manual' || !isUnread(member)) return
    const key = memberKey(member)
    if (markRead === 'open') {
      void markMessageRead(key)
      return
    }
    const timers = readTimers.current
    if (timers.has(key)) return
    timers.set(
      key,
      window.setTimeout(() => {
        timers.delete(key)
        void markMessageRead(key)
      }, markReadSeconds * 1000),
    )
  }

  /** Marks the member `key` read if it still shows unread and open. Best-effort: a
   * failure is logged, the message reads fine either way. */
  async function markMessageRead(key: string) {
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

  function toggleMessage(key: string) {
    // The newest stays open: a stray click can't fold what is being read.
    if (key === newestKey) return
    // The toggle is replaced (the folded line by the header, or back): focus follows it.
    focusMessage.current = key
    setConversation((previous) => {
      if (previous === null) return previous
      const next = new Set(previous.expanded)
      if (!next.has(key)) return { ...previous, expanded: next.add(key) }
      next.delete(key)
      // A message folded by hand stays in sight (and keeps focus), never into "N earlier messages".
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

  /** Every message but the newest folds to its line, and the earlier ones fold again. */
  function collapseAll() {
    setConversation((previous) => {
      if (previous === null || previous.members.length === 0) return previous
      return {
        ...previous,
        expanded: new Set([memberKey(previous.members[previous.members.length - 1]!)]),
        revealed: new Set<string>(),
      }
    })
  }

  /** "N earlier messages": they show (folded), and the first of them takes focus. */
  function reveal(keys: string[]) {
    if (keys.length === 0) return
    focusMessage.current = keys[0]!
    setConversation((previous) =>
      previous === null ? previous : { ...previous, revealed: new Set([...previous.revealed, ...keys]) },
    )
  }

  /** N and P: the next or previous line becomes the one N, P and O act on, and takes focus. */
  function stepMessage(direction: 1 | -1) {
    if (anchorKey === null || slotKeys.length === 0) return
    const at = currentKey === null ? 0 : slotKeys.indexOf(currentKey)
    const next = slotKeys[Math.min(slotKeys.length - 1, Math.max(0, at + direction))]!
    focusMessage.current = next
    setCurrent({ anchor: anchorKey, key: next })
  }

  /** O: the current message opens or folds; on "N earlier messages", they show. */
  function toggleCurrent() {
    const key = currentKey ?? slotKeys[0]
    if (key === undefined) return
    const slot = slots[slotKeys.indexOf(key)]
    if (slot?.kind === 'fold') reveal(slot.members.map(memberKey))
    else toggleMessage(key)
  }

  const registerMessage = useCallback((key: string, handle: MessageHandle | null) => {
    if (handle) messageHandles.current.set(key, handle)
    else messageHandles.current.delete(key)
  }, [])

  function targetMessage(): MessageHandle | undefined {
    return targetKey === null ? undefined : messageHandles.current.get(targetKey)
  }

  /** On a phone, the open message the screen shows: the one across its upper third. */
  function messageInView(): string | null {
    const scroller = scrollerRef.current
    if (scroller === null) return null
    const box = scroller.getBoundingClientRect()
    const probe = box.top + box.height / 3
    for (const key of memberKeys) {
      if (!expanded.has(key)) continue
      const item = messageItems.current.get(key)?.getBoundingClientRect()
      if (item !== undefined && item.top <= probe && item.bottom > probe) return key
    }
    return null
  }

  /** Moves `targets` to `destFolder` and reports it with an Undo that moves exactly those back.
   * `whole`: the conversation's members in the folder read (the person's copies stay in Sent);
   * otherwise one message, moved out of the conversation alone. */
  async function moveMembers(targets: ShownMember[], destFolder: string, kind: MoveKind, whole: boolean) {
    if (targets.length === 0) return
    const keys = memberKeys
    const sourceFolder = whole ? folder : targets[0]!.folder
    setActionPending(true)
    if (whole) setMoving(true)
    const startedAt = Date.now()
    const undoable = undoKey?.startUndoable()
    try {
      // Spam and Not spam go through the bulk route's own actions.
      const bulkKind = kind === 'spam' || kind === 'not_spam' ? kind : 'move'
      const request = targets.map((member) => ({ folder: member.folder, uid: member.uid, uidValidity: member.uidValidity }))
      const { results } = await bulkMessageAction(accountId, buildBulkRequest(bulkKind, request, destFolder))
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      if (failed.some(isUidValidityChangedResult)) onUidValidityChanged?.(whole || sourceFolder === folder ? undefined : sourceFolder)
      if (succeeded.length > 0) {
        if (whole) {
          onMoved?.(keys)
        } else {
          // It leaves the conversation at once; the server's answer follows.
          const gone = new Set(succeeded.map((r) => memberKey(r)))
          setConversation((previous) =>
            previous === null ? previous : { ...previous, members: previous.members.filter((member) => !gone.has(memberKey(member))) },
          )
          setMembersChanged((n) => n + 1)
          onMembersChanged?.()
        }
        onFoldersChanged?.()
      }
      const restorable = succeeded.every((r) => r.newUid != null)
      const move: ConversationMove | null =
        succeeded.length > 0 && restorable
          ? {
              single: !whole,
              sourceFolder,
              destFolder,
              spam: kind === 'spam',
              moves: succeeded.map((r) => ({ uid: r.uid, newUid: r.newUid ?? 0, destUidValidity: r.uidValidity })),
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
      if (whole) setMoving(false)
    }
  }

  /** Moves a move's messages back where they were read. */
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
      if (move.single) {
        // Back in the conversation: it joins again under its new UID.
        setMembersChanged((n) => n + 1)
        onMembersChanged?.()
      } else {
        onRestored?.(
          results.flatMap((r) => {
            const moved = move.moves.find((m) => m.newUid === r.uid)
            return r.error !== null || r.newUid == null || moved === undefined
              ? []
              : [{ uid: moved.uid, newUid: r.newUid, uidValidity: r.uidValidity }]
          }),
        )
      }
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

  /** Read state and flags take every member, Sent included. True when at least one changed. */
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

  /** Mute or Unmute: `$Muted` on every member, Sent included. Shown at once; a failure puts
   * back what didn't change and says so. Success says so with an Undo, unless this is that Undo. */
  async function setMuted(mute: boolean, undoing = false) {
    const add = mute ? [MUTED] : []
    const remove = mute ? [] : [MUTED]
    const keys = members.map(memberKey)
    // An Undo runs from the render that muted, whose members still hold the flags from before:
    // what it puts back on failure is what that Mute or Unmute left, every member alike.
    const before = undoing
      ? new Set(mute ? [] : keys)
      : new Set(members.filter((member) => hasKeyword(member.flags, MUTED)).map(memberKey))
    const targets = members.map((member) => ({ folder: member.folder, uid: member.uid, uidValidity: member.uidValidity }))
    if (targets.length === 0) return
    applyFlags(keys, add, remove)
    setActionPending(true)
    const startedAt = Date.now()
    /** Puts `missed` back as they were before. */
    const revert = (missed: string[]) => {
      const had = missed.filter((key) => before.has(key))
      const hadNot = missed.filter((key) => !before.has(key))
      if (had.length > 0) applyFlags(had, [MUTED], [])
      if (hadNot.length > 0) applyFlags(hadNot, [], [MUTED])
    }
    try {
      const { results } = await bulkMessageAction(accountId, { action: 'set_flags', targets, add, remove })
      const failed = results.filter((r) => r.error !== null)
      if (failed.some(isUidValidityChangedResult)) onUidValidityChanged?.()
      if (failed.length > 0) {
        revert(failed.map((r) => memberKey(r)))
        report({ tone: 'danger', text: describeMuteFailures(mute, failed.length), startedAt })
      } else if (!undoing) {
        report({
          tone: 'neutral',
          text: mute ? t('list.notices.muted') : t('list.notices.unmuted'),
          startedAt,
          action: { label: t('notices.undo'), onAction: () => setMuted(!mute, true) },
          duration: undoSeconds * 1000,
        })
      }
    } catch (err) {
      revert(keys)
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
    } finally {
      setActionPending(false)
    }
  }

  /** Reply and forward from a message of the conversation carry it, so compose can offer Send
   * and archive. Not in Archive, where there is nowhere further to file it. */
  function replyFromConversation(values: ComposeInitialValues) {
    if (!onReply) return
    if (alone || !known || values.origin === undefined || !specialFolders || isViewingArchive) {
      onReply(values)
      return
    }
    onReply({
      ...values,
      conversation: {
        accountId,
        folder,
        members: members.map((member) => ({ folder: member.folder, uid: member.uid, uidValidity: member.uidValidity })),
      },
    })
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
    await moveMembers(inFolder, destFolder, isViewingArchive ? 'unarchived' : 'archived', true)
  }

  /** Deletes the conversation, or one message of it alone. */
  async function deleteMembers(target: 'conversation' | ShownMember) {
    const trash = specialFolders?.trash ?? (await folderFor('trash', null))
    if (!trash) return
    if (target === 'conversation') await moveMembers(inFolder, trash, 'deleted', true)
    else await moveMembers([target], trash, 'deleted', false)
  }

  function requestDelete(target: 'conversation' | ShownMember) {
    if (!specialFolders) return
    if (confirmDelete === 'always') {
      setConfirmingDelete(target)
      return
    }
    void deleteMembers(target)
  }

  /** Spam / Not spam: only with a Spam folder; in Spam (or Rejects) it is Not spam. */
  const spamFolder = junkFolderName(folders)
  const isViewingSpam = holdsSpam(folder, spamFolder, specialFolders)
  // In Spam without an Inbox, Not spam has nowhere to go: it shows, disabled, with why.
  const notSpamNoInbox = isViewingSpam && inboxFolderName(folders) === null
  const spamMove: { destFolder: string; kind: 'spam' | 'not_spam' } | null = notSpamNoInbox
    ? null
    : isViewingSpam
      ? { destFolder: 'INBOX', kind: 'not_spam' }
      : spamFolder === null
        ? null
        : { destFolder: spamFolder, kind: 'spam' }

  /** Report spam with no Spam folder makes one first. */
  async function markSpam() {
    if (notSpamNoInbox) return
    if (spamMove) {
      await moveMembers(inFolder, spamMove.destFolder, spamMove.kind, true)
      return
    }
    const junk = await folderFor('junk', null)
    if (junk) await moveMembers(inFolder, junk, 'spam', true)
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

  // A line just toggled, revealed or stepped to takes the focus: its toggle, or the line itself.
  // Kept until the line is there: a render can come before a revealed one mounts, and focus
  // would land nowhere. At commit, never later: a run left over from the previous render would
  // otherwise take the request before the toggle is swapped, focus the old one, and lose focus
  // when it goes.
  useLayoutEffect(() => {
    const key = focusMessage.current
    if (key === null) return
    const item = messageItems.current.get(key)
    if (!item) return
    focusMessage.current = null
    const toggle = item.querySelector<HTMLElement>('[data-message-toggle]') ?? item
    toggle.focus()
  })

  // Once per conversation opened, not on refreshes: the first unread message scrolls to the top
  // of the pane; without one the pane stays at its top. At once, never smoothly.
  useEffect(() => {
    const scroller = scrollerRef.current
    // The row's one message is at the top already; the members decide once they are in.
    if (open === null || open.source === 'row' || scroller === null || scrolledFor.current === open.key) return
    scrolledFor.current = open.key
    const target = newestFirst.find(isUnread)
    // The newest is in view already, under the subject; scrolling to it would hide the
    // subject for nothing.
    if (target === undefined || target === newestFirst[0]) return
    const item = messageItems.current.get(memberKey(target))
    if (item === undefined) return
    scroller.scrollTop += item.getBoundingClientRect().top - scroller.getBoundingClientRect().top
  })

  const moveDestinations = (from: string) =>
    (folders ?? [])
      .filter((candidate) => candidate.name !== from && !refusesMovedMail(candidate))
      .map((candidate) => ({
        value: candidate.name,
        label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
      }))

  // The conversation's actions. Archive, Delete and Spam show once the account's folders are
  // known; one it lacks is made on first use.
  const disabled = actionPending || !known
  const conversationBar: PaneAction[] = needingServer(
    [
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
        ? paneCommand('delete', t('reading.actions.delete'), <Trash2Icon />, () => requestDelete('conversation'), {
            disabled,
            fold: 'delete',
            labelled: 'actions',
          })
        : null,
      showsReadState
        ? anyUnread
          ? paneCommand('markRead', t('reading.actions.markRead'), <MailOpenIcon />, () => setRead(true), { disabled, fold: 'unread' })
          : paneCommand('markUnread', t('reading.actions.markUnread'), <MailIcon />, () => setRead(false), { disabled, fold: 'unread' })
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
    ].filter((action) => action !== null),
    offlineReason,
  )
  const conversationDestinations = moveDestinations(folder)
  const conversationMore: PaneAction[][] = (
    [
      [
        paneCommand(
          'mute',
          anyMuted ? t('reading.actions.unmute') : t('reading.actions.mute'),
          anyMuted ? <BellIcon /> : <BellOffIcon />,
          () => void setMuted(!anyMuted),
          { disabled: disabled || muteUnavailable !== undefined, unavailableReason: muteUnavailable },
        ),
      ],
      ...(conversationDestinations.length > 0
        ? [
            [
              {
                kind: 'folders' as const,
                id: 'move',
                label: t('reading.actions.moveTo'),
                icon: <FolderInputIcon />,
                disabled,
                destinations: conversationDestinations,
                onPick: (destFolder: string) => void moveMembers(inFolder, destFolder, 'moved', true),
              },
            ],
          ]
        : []),
      // A phone has no windows to open.
      ...(onOpenInWindow && anchor !== null && !compact
        ? [
            [
              paneCommand('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, () =>
                onOpenInWindow(anchor),
              ),
            ],
          ]
        : []),
    ] satisfies PaneAction[][]
  ).map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))
  // On a phone the bottom bar holds what is done to conversation after conversation, in the
  // thumb's reach: Archive, Read or Unread, then Reply. Delete waits in More, where a stray tap
  // can't reach it, with Move, Flag and Spam.
  const conversationAll = [...conversationBar, ...conversationMore.flat()]
  const pick = (ids: string[]) => ids.flatMap((id) => conversationAll.filter((action) => action.id === id))
  const conversationActions: ItemActions = {
    label: t('reading.actions.conversationActions'),
    bar: conversationBar,
    more: conversationMore,
    bottom: [...pick(['archive', 'markRead']), ...pick(['markUnread']).map((action) => ({ ...action, short: t('list.row.unread') }))],
    bottomMore: [pick(['delete', 'move', 'flag', 'mute', 'spam'])].filter((group) => group.length > 0),
    keys: {
      archive: () => {
        if (acts) void archiveToggle()
      },
      delete: () => {
        if (acts) requestDelete('conversation')
      },
      markUnread: () => {
        if (acts && showsReadState) setRead(false)
      },
      spam: () => {
        if (acts) void markSpam()
      },
      toggleMute: () => {
        if (acts && muteUnavailable === undefined) void setMuted(!anyMuted)
      },
    },
    moving,
    dialogs: (
      <ConfirmDeleteDialog
        open={confirmingDelete !== null}
        onCancel={() => setConfirmingDelete(null)}
        onConfirm={() => {
          const target = confirmingDelete
          setConfirmingDelete(null)
          if (target !== null) void deleteMembers(target)
        }}
      />
    ),
  }
  const items = single?.actions ?? conversationActions
  const isGone = gone && !items.moving
  // The keys act once the members are known, nothing is ticked and nothing is in flight.
  const acts = known && !isGone && !listSelecting && !actionPending

  async function archiveMember(member: ShownMember) {
    const destFolder = specialFolders?.archive ?? (await folderFor('archive', null))
    if (destFolder) await moveMembers([member], destFolder, 'archived', false)
  }

  /** An earlier message's own Move to, Archive and Delete: it leaves the conversation alone. */
  function memberActions(member: ShownMember): PaneAction[] {
    if (single !== undefined || !several || !known || listSelecting || anchor === null) return []
    if (member.folder === anchor.folder && member.uid === anchor.uid) return []
    const destinations = moveDestinations(member.folder)
    const inArchive = specialFolders?.archive != null && member.folder === specialFolders.archive
    const inTrash = specialFolders?.trash != null && member.folder === specialFolders.trash
    const actions: PaneAction[] = [
      ...(destinations.length > 0
        ? [
            {
              kind: 'folders' as const,
              id: 'move',
              label: t('reading.actions.moveTo'),
              icon: <FolderInputIcon />,
              disabled: actionPending,
              destinations,
              onPick: (destFolder: string) => void moveMembers([member], destFolder, 'moved', false),
            },
          ]
        : []),
      ...(specialFolders && !inArchive && !inTrash
        ? [
            paneCommand('archive', t('reading.actions.archive'), <ArchiveIcon />, () => void archiveMember(member), {
              disabled: actionPending,
            }),
          ]
        : []),
      ...(specialFolders && !inTrash
        ? [paneCommand('delete', t('reading.actions.delete'), <Trash2Icon />, () => requestDelete(member), { disabled: actionPending })]
        : []),
    ]
    return needingServer(actions, offlineReason)
  }

  // Here, above the early returns, as hooks must be.
  useImperativeHandle(ref, () => ({
    reply: () => targetMessage()?.reply() ?? false,
    replyAll: () => targetMessage()?.replyAll() ?? false,
    forward: () => targetMessage()?.forward() ?? false,
    archive: items.keys.archive,
    delete: items.keys.delete,
    markUnread: items.keys.markUnread,
    spam: items.keys.spam,
    toggleMute: () => items.keys.toggleMute?.(),
    nextMessage: () => stepMessage(1),
    previousMessage: () => stepMessage(-1),
    toggleMessage: toggleCurrent,
  }))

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
      // A phone never shows an empty reading pane: this only ever flashed behind the list while the
      // message slid away on Back.
      <div className="flex h-full flex-col max-md:hidden">
        {/* A bar only to keep the side panel's toggle in the corner, lined up with the list's. */}
        {barEnd !== undefined && (
          <div className="flex h-pane-bar shrink-0 items-center justify-end border-b px-3">{barEnd}</div>
        )}
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 p-6 text-muted-foreground">
          <MailIcon aria-hidden className="size-9" strokeWidth={1.5} />
          <p className="text-sm">{t('reading.message.noneSelected')}</p>
        </div>
      </div>
    )
  }

  // The subject as sent; a conversation of several is titled by what its messages share, without
  // their Re: and Fwd:. Until the members arrive, the list's row says how many there are.
  const singleKey = singleMember === null ? null : memberKey(singleMember)
  const sentSubject =
    single !== undefined
      ? (envelope?.subject ?? (loadedSubject !== null && loadedSubject.key === singleKey ? loadedSubject.subject : ''))
      : (members[0]?.envelope?.subject ?? envelope?.subject ?? '')
  const titled = known ? several : (memberCount ?? 1) > 1
  const decodedSubject = decodeEncodedWords(sentSubject)
  const subject = (titled ? baseSubject(decodedSubject) : decodedSubject) || t('reading.message.noSubject')

  const [bottomReply] = needingServer(
    [
      paneCommand(
        'reply',
        t('reading.actions.reply'),
        <ReplyIcon className="rtl:-scale-x-100" />,
        () => {
          // The message the screen shows, else the one R answers.
          const inView = messageInView()
          void (inView === null ? targetMessage() : messageHandles.current.get(inView))?.reply()
        },
        { disabled: targetKey === null },
      ),
    ],
    offlineReason,
  )
  // A message read alone takes the bar's actions in its right-click menu too.
  const paneActions = single !== undefined && !listSelecting ? [...items.bar, ...items.more.flat()] : []

  return (
    <div className="flex h-full min-w-0 flex-col">
      {/* The pane bar. Also the container the toolbar folds by: the pane's own width, not
          the viewport's. A tile at the top of the reading area trims it, so its line stays level
          with the list's. */}
      <div className="@container flex h-[calc(var(--pane-bar)-var(--tile-bar-trim,0px))] shrink-0 flex-col justify-center border-b px-3">
        <PaneToolbar
          onBack={onBack !== undefined && (singlePane || backLabel !== undefined) ? onBack : undefined}
          backLabel={backLabel}
          showNavigation={showNavigation}
          navigationAtEnd={compact}
          onPrevious={onPrevious}
          onNext={onNext}
          hasPrevious={hasPrevious}
          hasNext={hasNext}
          positionLabel={positionLabel}
          listSelecting={listSelecting}
          label={items.label}
          groups={listSelecting || compact ? [] : [items.bar]}
          menuGroups={listSelecting || compact || items.more.length === 0 ? null : items.more}
          onClose={onClose}
          end={barEnd}
        />
      </div>

      <div ref={scrollerRef} className="@container min-h-0 flex-1 overflow-auto">
        {/* Starts as far below the bar as the list's search does, and scrolls with the messages.
            Expand all sits on the subject's first line, however tall its button. */}
        <MessageSubject
          subject={subject}
          compact={compact}
          // The list row's mark, after the title: new mail here arrives read and unannounced.
          mark={
            anyMuted ? (
              <BellOffIcon role="img" aria-label={t('reading.conversationView.muted')} className="size-[0.7em] text-muted-foreground" />
            ) : undefined
          }
        >
          {several &&
            (anyCollapsed ? (
              <Button type="button" variant="ghost" size="sm" onClick={expandAll} className="shrink-0 text-muted-foreground">
                {t('reading.conversationView.expandAll')}
              </Button>
            ) : (
              <Button type="button" variant="ghost" size="sm" onClick={collapseAll} className="shrink-0 text-muted-foreground">
                {t('reading.conversationView.collapseAll')}
              </Button>
            ))}
        </MessageSubject>
        {members.length === 0 ? (
          <div className={cn('flex items-center px-3', compact ? 'gap-2.5 pt-2' : 'gap-3 pt-3')} role="status">
            <span className="sr-only">{t('reading.message.loading')}</span>
            <Skeleton className={cn('shrink-0 rounded-full', compact ? 'size-8' : 'size-10')} />
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <Skeleton className="h-3.5 w-40 max-w-full" />
              <Skeleton className="h-3 w-24 max-w-full" />
            </div>
          </div>
        ) : (
          // One hairline between messages.
          <ol aria-label={subject} className="flex flex-col divide-y">
            {slots.map((slot, index) => {
              const key = slotKeys[index]!
              const line = (item: HTMLLIElement | null) => {
                if (item) messageItems.current.set(key, item)
                else messageItems.current.delete(key)
              }
              // N and P land on a line; a click or focus inside one makes it the current one.
              const choose = () => {
                if (anchorKey !== null && currentKey !== key) setCurrent({ anchor: anchorKey, key })
              }
              if (slot.kind === 'fold') {
                const keys = slot.members.map(memberKey)
                return (
                  <li key={key} ref={line} tabIndex={-1} onFocus={choose} className="outline-none">
                    <EarlierMessages count={slot.members.length} compact={compact} onReveal={() => reveal(keys)} />
                  </li>
                )
              }
              const { member } = slot
              return (
                <li key={key} ref={line} tabIndex={-1} onFocus={choose} onPointerDown={choose} className="outline-none">
                  {expanded.has(key) ? (
                    <OpenMessage
                      accountId={accountId}
                      member={member}
                      folder={folder}
                      folders={folders}
                      ownAddresses={ownAddresses}
                      messageIds={messageIds}
                      compact={compact}
                      several={several}
                      target={key === targetKey && openCount > 1}
                      replyInBar={key === newestKey}
                      ownActions={memberActions(member)}
                      paneActions={paneActions}
                      onCollapse={several && key !== newestKey ? () => toggleMessage(key) : undefined}
                      onReply={onReply && replyFromConversation}
                      report={report}
                      onLoaded={() => handleMessageLoaded(member)}
                      onNotFound={single?.onNotFound && (() => single.onNotFound?.(member.folder, member.uid))}
                      onUidValidityChanged={onUidValidityChanged}
                      register={registerMessage}
                      composeOnLoad={key === newestKey ? composeOnLoad : undefined}
                      onComposeStarted={onComposeStarted}
                      onOpenInWindow={onOpenInWindow && (() => onOpenInWindow(member))}
                      onFoldersChanged={onFoldersChanged}
                      onScheduledLeft={single?.onScheduledLeft}
                      onSubject={
                        single !== undefined && envelope === undefined
                          ? (shown) => setLoadedSubject({ key, subject: shown })
                          : undefined
                      }
                    />
                  ) : (
                    <FoldedMessage
                      member={member}
                      ownAddresses={ownAddresses}
                      unread={isUnread(member)}
                      compact={compact}
                      onExpand={() => toggleMessage(key)}
                    />
                  )}
                </li>
              )
            })}
          </ol>
        )}
      </div>
      {compact && (
        <PaneBottomBar
          label={items.label}
          actions={listSelecting ? [] : [...items.bottom, bottomReply!]}
          menuGroups={listSelecting || items.bottomMore.length === 0 ? null : items.bottomMore}
        />
      )}

      {items.dialogs}
    </div>
  )
}
