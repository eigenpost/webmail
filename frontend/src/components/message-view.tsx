/**
 * `MessageView` shows one message from its structure: it fetches
 * `GET .../structure`, then only the part to show (the HTML body, else the text body)
 * and the embedded images that HTML references. Attachments are listed from the
 * structure and fetched one at a time when opened or saved; "Download original" and
 * "View raw source" fetch the whole message (`parts/-`). The content and its
 * per-message actions live in `message-content.tsx`, shared with the conversation's
 * cards; the toolbar in `pane-toolbar.tsx`.
 *
 * HTML goes through `lib/sanitize-mail.ts` and into a sandboxed `srcdoc` frame without
 * scripts or same-origin, under a CSP that blocks remote loads until "Load images".
 */
import { useEffect, useEffectEvent, useImperativeHandle, useRef, useState, type Ref } from 'react'
import type { ComposeMode } from '@/components/message-list/types'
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
  PaperclipIcon,
  MailIcon,
  PrinterIcon,
  ReplyAllIcon,
  ReplyIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
  Undo2Icon,
  MoreVerticalIcon,
} from 'lucide-react'
import { ApiError, isUidValidityChanged, moveMessage, permanentlyDeleteMessage, setMessageFlags } from '@/lib/api'
import { usePreference } from '@/hooks/use-preference'
import { MessageHeader } from '@/components/message-header'
import { MessageBody } from '@/components/message-content'
import { ScheduledBar } from '@/components/scheduled-bar'
import { useMessageContent } from '@/hooks/use-message-content'
import { PaneBottomBar, PaneMenu, PaneToolbar } from '@/components/pane-toolbar'
import { useEnsureFolder, type EnsurableRole } from '@/hooks/use-ensure-folder'
import { FOLDS, LOCAL_MESSAGE_ACTIONS, MESSAGE_MENU_GROUPS, paneCommand, paneMenuGroups, regroup, type PaneAction } from '@/components/pane-action'
import { ActionMenu } from '@/components/action-menu'
import { useFilterLikeThisAction } from '@/components/filter-like-this-action'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { formatAddress } from '@/lib/reply'
import { cn } from '@/lib/utils'
import { useCopyTo } from '@/hooks/use-copy-to'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { useT } from '@/i18n'
import type { ComposeInitialValues } from '@/components/compose-view'
import type { Envelope, Folder, SpecialFolders } from '@/lib/api-types'
import {
  folderDisplayName,
  folderIgnoresReadState,
  folderRole,
  inboxFolderName,
  junkFolderName,
} from '@/lib/folder-role'
import { rowKey } from '@/components/message-list/list-state'
import { ConfirmDeleteDialog } from '@/components/message-list/bulk-actions'
import {
  clearJunkKeyword,
  describeActionError,
  cantUndo,
  describeMove,
  isComposeOnlyFolder,
  markOneSpam,
} from '@/components/message-list/helpers'
import type { MoveKind } from '@/components/message-list/types'
import { useNotify, useUndoKey, type NotifyInput } from '@/context/notify-context'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'

/** The toolbar's actions for `App.tsx`'s keyboard shortcuts: its
 * own handlers, doing nothing while the toolbar has the action disabled or hidden. */
export interface MessageViewHandle {
  /** Each starts compose and says so; false while the message isn't ready. */
  reply: () => boolean
  replyAll: () => boolean
  forward: () => boolean
  /** E: Archive (Unarchive in Archive). */
  archive: () => void
  /** #: Delete, asking first when confirm delete says so. */
  delete: () => void
  /** U, when the message is read: Mark unread. */
  markUnread: () => void
  /** !: Spam (Not spam in Spam), where the account has a Spam folder. */
  spam: () => void
}

export interface MessageViewProps {
  ref?: Ref<MessageViewHandle>
  accountId: string
  /** The folder the open message lives in (a search result's own folder, which may
   * differ from the folder open in the list). */
  folder: string | null
  uid: number | null
  /** `folder`'s UIDVALIDITY when `uid` was listed: sent with every action here, so the
   * server refuses one meant for a renumbered folder. */
  uidValidity?: number
  /** An action was refused with `uid_validity_changed` (the folder's numbering
   * changed): `App.tsx` reloads the list. Called once per refused action, with the
   * folder refused when it is not the open message's (an Undo from the destination). */
  onUidValidityChanged?: (folder?: string) => void
  /**
   * The envelope IMAP already parsed server-side (`MessageSummary.envelope`, threaded
   * down from `use-messages.ts` via `message-list.tsx`). Preferred over re-deriving
   * Subject/From/To/Date from the raw header block below when available, since it's
   * already correctly decoded and doesn't depend on this component's own parsing.
   */
  envelope?: Envelope
  /** Which real folder names "Trash"/"Archive" resolve to for this account (from
   * `App.tsx`'s one shared `useFolders` call) — Archive/Delete only render when the
   * corresponding entry is non-null (hidden, not disabled). Also used to determine
   * whether `folder` *is* Trash, gating "Permanently delete"
   * (never offered outside Trash). */
  specialFolders?: SpecialFolders | null
  /**
   * The full account-wide folder list (the Move to and Copy to pickers) — the same
   * `Folder[]` `App.tsx`'s one shared
   * `useFolders` call already fetches, passed down rather than re-fetched here.
   *
   * Optional (defaults to `null`, under which the copy dialog shows a "no
   * destinations available" state rather than failing to render) so this component
   * degrades gracefully if ever rendered without it — `App.tsx` already passes its
   * own already-fetched `folders` through, so "Copy to folder" is fully live with
   * real destinations in the running app.
   */
  folders?: Folder[] | null
  /** Every connected mailbox's address, lower-cased: a reply never goes to these. */
  ownAddresses?: string[]
  /** Called with the compose's initial values when Reply, Reply all, Forward or
   * Forward as attachment is chosen — `App.tsx` passes them to `ComposeView`. */
  onReply?: (initialValues: ComposeInitialValues) => void
  /** Called after a successful archive/delete of the currently open message, so
   * `App.tsx` can settle the selection on a sensible next message instead of leaving
   * the reading pane pointed at a message that no longer exists in this folder. */
  onMessageMoved?: (folder: string, uid: number) => void
  /** An Undo moved `folder:uid` back from where the pane moved it; it is now
   * `newUid` in `folder` (`null` without UIDPLUS), with `folder`'s `uidValidity`.
   * `App.tsx` puts the row back into the list. */
  onMessageRestored?: (folder: string, uid: number, newUid: number | null, uidValidity?: number) => void
  /** Called just before the archive/delete/permanent-delete request for `folder:uid`,
   * so `App.tsx` can note the message to open next while the list still has it. */
  onMoveStart?: (folder: string, uid: number) => void
  /** Called after a successful "Mark unread" — `App.tsx` uses this to sync
   * `message-list.tsx`'s accumulated row state, which this action has no other way
   * to reach (unlike the row's own mark-read/unread toggle, which updates that state
   * directly). Without this, the row keeps showing read/no-dot indefinitely, and a
   * stale row flowing back through `onSelectMessage` could re-trigger auto-mark-read
   * and silently undo the very thing this button just did. */
  onMarkedUnread?: (folder: string, uid: number) => void
  /** The open message's flags when it was listed; Flag/Unflag starts from these. */
  flags?: string[]
  /** Called after Flag/Unflag succeeds, so the list's row shows the same state. */
  onFlagsChanged?: (folder: string, uid: number, add: string[], remove: string[]) => void
  /** The body request for `folder:uid` succeeded (the message exists): `App.tsx`
   * marks it read then, so a missing message sends no flag request. */
  onLoaded?: (folder: string, uid: number) => void
  /** Reply, Reply all or Forward chosen on this message's row: started once it has loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  /** The body request for `folder:uid` returned 404: the message is gone. */
  onNotFound?: (folder: string, uid: number) => void
  /** Called after any successful mark-unread/archive/delete — these can change a
   * folder's unseen count or message membership, which `App.tsx`'s shared
   * `useFolders` call (and so the sidebar rail's unseen badges) has no other way to
   * learn about. */
  onFoldersChanged?: () => void
  /** The open message was deleted or moved elsewhere while it was shown (a live
   * update): show that instead of the message. */
  gone?: boolean
  /** The message a URL names couldn't be opened (not found, or the folder's numbering
   * changed): this text shows instead, with "Back to the list". */
  missing?: string
  /** "Back to the list" in the `gone` and `missing` states. */
  onBackToList?: () => void
  /** Steps to the previous/next message in `App.tsx`'s current list ordering —
   * `hasPrevious`/`hasNext` (rather than this component checking on its own) are
   * driven by `App.tsx` since it owns that ordering, not this component. */
  onPrevious?: () => void
  onNext?: () => void
  hasPrevious?: boolean
  hasNext?: boolean
  /** "1 of 149"-style readout for the header — pre-formatted by `App.tsx` (it owns
   * the position/total, this component just renders whatever string it's given). */
  positionLabel?: string
  /** Back to the list, shown in the header when the message fills the content area
   * (below 1024 px). */
  onBack?: () => void
  /** Closes the message, shown at the toolbar's end while the list is beside it (owner,
   * 2026-10-27: Esc was the only way to close it). */
  onClose?: () => void
  /** Rows are ticked in the list: the selection bar owns the message actions, so the
   * toolbar keeps only Back, Previous/Next and the reply group. */
  listSelecting?: boolean
  /** "Open in new window" in More and the right-click menu. */
  onOpenInWindow?: () => void
  /** Back's name; when set, Back shows at any width (a window of its own, where Back leaves for the
   * mailbox). */
  backLabel?: string
  /** Previous, Next and the position; off where there is no list to step through. */
  showNavigation?: boolean
}

/** The message fills the pane (as Gmail): toolbar, header, body and attachments
 * span its width; an HTML mail centres itself on its own background, plain text keeps 72ch. */
const READING_COLUMN = 'flex w-full flex-1 flex-col'

/** A move made from the pane, kept only in its bottom message's Undo. */
interface PaneMove {
  accountId: string
  kind: MoveKind
  sourceFolder: string
  uid: number
  destFolder: string
  /** The message's UID in `destFolder`; `null` (no UIDPLUS) means no Undo. */
  newUid: number | null
  destUidValidity?: number
}

/** The Undo can never succeed: the message is no longer at its destination UID. */
function isUndoTargetGone(err: unknown): boolean {
  return (err instanceof ApiError && err.code === 'not_found') || isUidValidityChanged(err)
}

export function MessageView({
  ref,
  accountId,
  folder,
  uid,
  uidValidity,
  onUidValidityChanged,
  envelope,
  specialFolders,
  folders = null,
  ownAddresses = [],
  onReply,
  onMessageMoved,
  onMessageRestored,
  onMoveStart,
  onMarkedUnread,
  flags,
  onFlagsChanged,
  onLoaded,
  composeOnLoad,
  onComposeStarted,
  onNotFound,
  onFoldersChanged,
  onPrevious,
  onNext,
  hasPrevious,
  hasNext,
  positionLabel,
  gone = false,
  missing,
  onBackToList,
  onBack,
  onClose,
  listSelecting = false,
  onOpenInWindow,
  backLabel,
  showNavigation = true,
}: MessageViewProps) {
  // Results go to the bottom message. The pane's last message, and its
  // Undo, close when the pane unmounts (the mailbox remounts per account).
  const notify = useNotify()
  const t = useT()
  const offlineReason = useOfflineReason()
  // Z pressed while a move is in flight undoes it once its reply arrives.
  const undoKey = useUndoKey()
  const ensureFolder = useEnsureFolder(accountId, onFoldersChanged)
  const lastNotice = useRef<(() => void) | null>(null)
  function report(input: NotifyInput) {
    lastNotice.current = notify(input)
  }
  useEffect(() => {
    const notices = lastNotice
    return () => notices.current?.()
  }, [])

  // The message's content and its per-message actions (reply, forward, download, print,
  // raw source, attachments).
  const content = useMessageContent({
    accountId,
    folder,
    uid,
    uidValidity,
    envelope,
    ownAddresses,
    onReply,
    report,
    onLoaded,
    onNotFound,
    onUidValidityChanged: () => onUidValidityChanged?.(),
  })
  const { state, openKey } = content

  const confirmDelete = usePreference('confirmDelete')
  const undoSeconds = usePreference('undoSeconds')
  const [actionPending, setActionPending] = useState(false)
  const [permanentDeleteOpen, setPermanentDeleteOpen] = useState(false)
  // Delete waiting on "Delete message?" (confirm delete "always").
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)
  const [permanentDeletePending, setPermanentDeletePending] = useState(false)
  const [permanentDeleteError, setPermanentDeleteError] = useState<string | null>(null)
  // The message whose archive/delete is in flight: its own move answers a live
  // "removed" for it, so `gone` is not shown meanwhile.
  const [movingKey, setMovingKey] = useState<string | null>(null)
  // Back is for the one-pane layout only (below 1024 px, or the reading pane off).
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()
  const showBack = onBack !== undefined && (singlePane || backLabel !== undefined)
  // Phones get the compact header: the mail keeps most of the screen.
  const compact = layoutMode === 'phone'
  // Flag/Unflag's result for a message, until another message opens.
  const [flagOverride, setFlagOverride] = useState<{ key: string; flagged: boolean } | null>(null)

  useEffect(() => {
    setActionPending(false)
    setPermanentDeleteOpen(false)
    setPermanentDeletePending(false)
    setPermanentDeleteError(null)
    setConfirmDeleteOpen(false)
  }, [accountId, folder, uid, uidValidity])

  // A message waiting in Scheduled isn't received mail: no answering, forwarding or filing it.
  // Its bar takes it out of the schedule instead; Delete stays, and ends the schedule with it.
  const isScheduled =
    folder !== null && folderRole(folder, folders?.find((candidate) => candidate.name === folder)?.attributes ?? []) === 'scheduled'

  // Here, above the early returns, as hooks must be. `ready` is exactly the render that
  // shows the toolbar with Reply enabled, so the handlers below never run for a render
  // that returned early.
  useImperativeHandle(ref, () => {
    const ready = state.status === 'done' && openKey !== null && !(gone && movingKey !== openKey) && !isScheduled
    // The toolbar's message group: shown once a message is open and no rows are ticked.
    const acts = openKey !== null && !(gone && movingKey !== openKey) && !listSelecting && !actionPending
    return {
      reply: () => {
        if (ready) void content.reply('reply')
        return ready
      },
      replyAll: () => {
        if (ready) void content.reply('replyAll')
        return ready
      },
      forward: () => {
        if (ready) void content.forward()
        return ready
      },
      archive: () => {
        if (acts && !isScheduled) void handleArchiveToggle()
      },
      delete: () => {
        if (acts) requestDelete()
      },
      markUnread: () => {
        if (acts && !folderIgnoresReadState(folder ?? '', folders)) void handleMarkUnread()
      },
      spam: () => {
        if (acts && !isScheduled) void handleSpam()
      },
    }
  })
  // A Reply, Reply all or Forward chosen on the row, once this message is ready for it.
  const readyToCompose = state.status === 'done' && openKey !== null && !(gone && movingKey !== openKey)
  const startCompose = useEffectEvent((mode: ComposeMode) => {
    onComposeStarted?.()
    if (mode === 'forward') void content.forward()
    else void content.reply(mode)
  })
  useEffect(() => {
    if (composeOnLoad !== undefined && readyToCompose) startCompose(composeOnLoad)
  }, [composeOnLoad, readyToCompose])

  // Copy to: a folder submenu beside Move to.
  const copyAction = useCopyTo({
    accountId,
    folder,
    uid,
    uidValidity,
    folders,
    icon: <CopyIcon />,
    onUidValidityChanged,
  })

  const filterLikeAction = useFilterLikeThisAction(content.headerFrom?.[0])

  if (gone && movingKey !== openKey) {
    return (
      <div role="status" className="flex flex-col items-start gap-1 p-3 text-sm text-muted-foreground">
        <span>{t('reading.message.removed')}</span>
        {onBackToList && (
          <Button type="button" variant="link" size="sm" onClick={onBackToList} className="h-auto p-0">
            {t('reading.message.backToList')}
          </Button>
        )}
      </div>
    )
  }

  if (missing !== undefined && (uid === null || folder === null)) {
    return (
      <div role="status" className="flex flex-col items-start gap-1 p-3 text-sm text-muted-foreground">
        <span>{missing}</span>
        {onBackToList && (
          <Button type="button" variant="link" size="sm" onClick={onBackToList} className="h-auto p-0">
            {t('reading.message.backToList')}
          </Button>
        )}
      </div>
    )
  }

  if (uid === null || folder === null) {
    return (
      // A phone never shows an empty reading pane: this only ever flashed behind the list while the
      // message slid away on Back.
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-muted-foreground max-md:hidden">
        <MailIcon aria-hidden className="size-9" strokeWidth={1.5} />
        <p className="text-sm">{t('reading.message.noneSelected')}</p>
      </div>
    )
  }

  // The header/toolbar below renders regardless of `state.status` — it only needs
  // `folder`/`uid` (always non-null here) and `envelope` (already fetched by
  // `message-list.tsx` before this component ever mounts), not the body fetch.
  const currentFolder = folder as string
  const currentUid = uid as number

  // A message in the Archive folder itself: Archive becomes Unarchive (move back to
  // INBOX) — archiving an already-archived message isn't a real action.
  const isViewingArchive = specialFolders?.archive !== undefined && currentFolder === specialFolders.archive
  // Sent and Drafts: no "Mark unread".
  const showsReadState = !folderIgnoresReadState(currentFolder, folders)

  // "Permanently delete" is only ever offered for a message in Trash itself —
  // determined by comparing its folder against specialFolders.trash, same
  // resolved-name source every other Archive/Delete affordance in this component
  // already reads from: derived from the server, never guessed.
  const isViewingTrash = specialFolders?.trash != null && currentFolder === specialFolders.trash

  // Spam / Not spam: only with a Spam folder; in Spam it is Not spam, back
  // to Inbox.
  const spamFolder = junkFolderName(folders)
  const isViewingSpam = spamFolder !== null && currentFolder === spamFolder
  // In Spam without an Inbox, Not spam has nowhere to go: it shows, disabled, with why.
  const notSpamNoInbox = isViewingSpam && inboxFolderName(folders) === null
  const spamMove: { destFolder: string; kind: 'spam' | 'not_spam' } | null =
    spamFolder === null || notSpamNoInbox
      ? null
      : isViewingSpam
        ? { destFolder: 'INBOX', kind: 'not_spam' }
        : { destFolder: spamFolder, kind: 'spam' }

  /** Report spam with no Spam folder makes one first. */
  async function handleSpam() {
    if (notSpamNoInbox) return
    if (spamMove) {
      await moveOpenMessage(spamMove.destFolder, spamMove.kind)
      return
    }
    const junk = await folderFor('junk', null)
    if (junk) await moveOpenMessage(junk, 'spam')
  }

  async function handleArchiveToggle() {
    // Straight on when the folder is there; only a missing one waits to be made.
    const destFolder = isViewingArchive ? 'INBOX' : (specialFolders?.archive ?? (await folderFor('archive', null)))
    if (!destFolder) return
    await moveOpenMessage(destFolder, isViewingArchive ? 'unarchived' : 'archived')
  }

  /** The folder for `role`, made first when the account has none; `null` once the
   * reason it couldn't be is shown. */
  async function folderFor(role: EnsurableRole, known: string | null | undefined): Promise<string | null> {
    const startedAt = Date.now()
    try {
      return await ensureFolder(role, known)
    } catch (err) {
      showActionError(err, startedAt)
      return null
    }
  }

  /** Moves the open message to `destFolder` (archive, unarchive, delete) and reports
   * it with an Undo, as the list does. */
  async function moveOpenMessage(destFolder: string, kind: MoveKind) {
    beginMove()
    setActionPending(true)
    const startedAt = Date.now()
    const undoable = undoKey?.startUndoable()
    try {
      // Spam and Not spam go through the bulk route's own actions.
      const moved =
        kind === 'spam' || kind === 'not_spam'
          ? await markOneSpam(accountId, currentFolder, currentUid, uidValidity, kind === 'spam')
          : await moveMessage(accountId, currentFolder, currentUid, destFolder, uidValidity)
      onMessageMoved?.(currentFolder, currentUid)
      onFoldersChanged?.()
      reportMoved(
        {
          accountId,
          kind,
          sourceFolder: currentFolder,
          uid: currentUid,
          destFolder,
          newUid: moved.newUid,
          destUidValidity: moved.uidValidity,
        },
        startedAt,
        undoable?.undoRequested ?? false,
      )
    } catch (err) {
      showActionError(err, startedAt)
    } finally {
      undoable?.done()
      setActionPending(false)
      endMove()
    }
  }

  /** No Undo without a destination UID (the server lacks UIDPLUS). `undoNow`: Z was
   * pressed while the move was in flight. */
  function reportMoved(move: PaneMove, startedAt: number, undoNow: boolean) {
    report({
      tone: 'neutral',
      text: move.newUid === null ? cantUndo(describeMove(move.kind, move.destFolder)) : describeMove(move.kind, move.destFolder),
      startedAt,
      action: move.newUid === null ? undefined : { label: t('notices.undo'), onAction: () => undoMove(move) },
      duration: undoSeconds * 1000,
      runNow: undoNow,
    })
  }

  /** Moves `move`'s message back. Runs from its message's Undo (or a failed Undo's
   * Retry), so only while that message shows; the message stays until it settles. */
  async function undoMove(move: PaneMove): Promise<void> {
    if (move.newUid === null) return
    const startedAt = Date.now()
    try {
      const restored = await moveMessage(
        move.accountId,
        move.destFolder,
        move.newUid,
        move.sourceFolder,
        move.destUidValidity,
      )
      if (move.kind === 'spam' && restored.newUid !== null) {
        clearJunkKeyword(move.accountId, [
          { folder: move.sourceFolder, uid: restored.newUid, uidValidity: restored.uidValidity },
        ])
      }
      onMessageRestored?.(move.sourceFolder, move.uid, restored.newUid, restored.uidValidity)
      onFoldersChanged?.()
    } catch (err) {
      // Retry only while the message can still be at `newUid`.
      const retry = isUndoTargetGone(err) ? undefined : () => undoMove(move)
      report({
        tone: 'danger',
        text: describeActionError(err),
        startedAt,
        action: retry && { label: t('reading.actions.retry'), onAction: retry },
      })
      if (isUidValidityChanged(err)) onUidValidityChanged?.(move.destFolder)
    }
  }

  const currentKey = rowKey(currentFolder, currentUid)

  function showActionError(err: unknown, startedAt: number) {
    report({ tone: 'danger', text: describeActionError(err), startedAt })
    if (isUidValidityChanged(err)) onUidValidityChanged?.()
  }

  function beginMove() {
    onMoveStart?.(currentFolder, currentUid)
    setMovingKey(currentKey)
  }

  function endMove() {
    setMovingKey((moving) => (moving === currentKey ? null : moving))
  }

  /** Delete: to Trash, asking first with confirm delete "always"; already in Trash, for good,
   * always asking, since a move to the same folder is an error and can't be undone anyway. */
  function requestDelete() {
    if (!specialFolders) return
    if (isViewingTrash) {
      setPermanentDeleteOpen(true)
      return
    }
    if (confirmDelete === 'always') {
      setConfirmDeleteOpen(true)
      return
    }
    void handleDelete()
  }

  async function handleDelete() {
    const trash = specialFolders?.trash ?? (await folderFor('trash', null))
    if (trash) await moveOpenMessage(trash, 'deleted')
  }

  /** Permanently removes the open message from Trash — distinct from
   * `handleDelete` above, which only ever moves a message *into* Trash. The caller
   * (the AlertDialog confirmation below) is responsible for the confirmation step
   * BEFORE this runs. Uses its own pending/error state (rather than the header's shared
   * `actionPending` and the bottom message) so the confirmation dialog can show
   * "Deleting…" and surface a failure inline. */
  async function handlePermanentDeleteConfirm() {
    beginMove()
    setPermanentDeletePending(true)
    setPermanentDeleteError(null)
    try {
      await permanentlyDeleteMessage(accountId, currentUid, uidValidity)
      setPermanentDeleteOpen(false)
      onMessageMoved?.(currentFolder, currentUid)
      onFoldersChanged?.()
    } catch (err) {
      setPermanentDeleteError(describeActionError(err))
      if (isUidValidityChanged(err)) onUidValidityChanged?.()
    } finally {
      setPermanentDeletePending(false)
      endMove()
    }
  }

  function handlePermanentDeleteOpenChange(nextOpen: boolean) {
    setPermanentDeleteOpen(nextOpen)
    if (!nextOpen) {
      setPermanentDeleteError(null)
    }
  }

  async function handleMarkUnread() {
    setActionPending(true)
    const startedAt = Date.now()
    try {
      await setMessageFlags(accountId, currentFolder, currentUid, [], ['\\Seen'], uidValidity)
      onMarkedUnread?.(currentFolder, currentUid)
      onFoldersChanged?.()
    } catch (err) {
      showActionError(err, startedAt)
    } finally {
      setActionPending(false)
    }
  }

  const flagged =
    flagOverride !== null && flagOverride.key === currentKey
      ? flagOverride.flagged
      : (flags?.includes('\\Flagged') ?? false)

  /** Flag/Unflag: the same per-message flags call as Mark unread; the list's row
   * follows through `onFlagsChanged`. */
  async function handleToggleFlag() {
    const key = currentKey
    const next = !flagged
    const add = next ? ['\\Flagged'] : []
    const remove = next ? [] : ['\\Flagged']
    setActionPending(true)
    const startedAt = Date.now()
    try {
      await setMessageFlags(accountId, currentFolder, currentUid, add, remove, uidValidity)
      setFlagOverride({ key, flagged: next })
      onFlagsChanged?.(currentFolder, currentUid, add, remove)
    } catch (err) {
      showActionError(err, startedAt)
    } finally {
      setActionPending(false)
    }
  }

  const loaded = content.loaded
  const moveDestinations = (folders ?? [])
    .filter((candidate) => candidate.name !== currentFolder && !isComposeOnlyFolder(candidate))
    .map((candidate) => ({
      value: candidate.name,
      label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
    }))
  const command = paneCommand

  const moveAction: PaneAction | null =
    moveDestinations.length > 0 && !isScheduled
      ? {
          kind: 'folders',
          id: 'move',
          label: t('reading.actions.moveTo'),
          icon: <FolderInputIcon />,
          disabled: actionPending,
          destinations: moveDestinations,
          onPick: (destFolder) => void moveOpenMessage(destFolder, 'moved'),
        }
      : null

  // The toolbar, in groups, left to right. `fold` actions move into the top of
  // More as the header narrows, from the right end; Reply stays. While rows are ticked
  // in the list only the reply group shows, unfolded, since More is gone.
  const replyGroup: PaneAction[] = isScheduled ? [] : [
    command('reply', t('reading.actions.reply'), <ReplyIcon className="rtl:-scale-x-100" />, () => void content.reply('reply'), { disabled: !loaded, labelled: 'reply' }),
    command('replyAll', t('reading.actions.replyAll'), <ReplyAllIcon className="rtl:-scale-x-100" />, () => void content.reply('replyAll'), {
      disabled: !loaded,
      fold: 'replyAll',
    }),
    command('forward', t('reading.actions.forward'), <ForwardIcon className="rtl:-scale-x-100" />, () => void content.forward(), { disabled: !loaded, fold: 'forward' }),
  ]
  // Archive, Delete and Spam show once the account's folders are known; one it lacks is
  // made on first use.
  const messageGroup: PaneAction[] = [
    !isViewingTrash && !isScheduled && specialFolders
      ? command(
          'archive',
          isViewingArchive ? t('reading.actions.unarchive') : t('reading.actions.archive'),
          isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
          () => void handleArchiveToggle(),
          { disabled: actionPending, fold: 'archive', labelled: 'actions' },
        )
      : null,
    // In Trash a message can only come back or go for good: Restore, and Delete forever… in
    // Delete's place, red because it can't be undone.
    isViewingTrash
      ? command('restore', t('reading.actions.restore'), <Undo2Icon className="rtl:-scale-x-100" />, () => void moveOpenMessage('INBOX', 'moved'), {
          disabled: actionPending,
          fold: 'archive',
          labelled: 'actions',
        })
      : null,
    specialFolders
      ? command('delete', isViewingTrash ? t('reading.actions.deleteForeverMenu') : t('reading.actions.delete'), <Trash2Icon />, requestDelete, {
          disabled: actionPending,
          fold: 'delete',
          labelled: 'actions',
          destructive: isViewingTrash,
        })
      : null,
    command('flag', flagged ? t('reading.actions.unflag') : t('reading.actions.flag'), flagged ? <FlagOffIcon /> : <FlagIcon />, () => void handleToggleFlag(), {
      disabled: actionPending,
      fold: 'flag',
    }),
    !isScheduled && (spamMove || notSpamNoInbox || (folders && spamFolder === null))
      ? command(
          'spam',
          isViewingSpam ? t('reading.actions.notSpam') : t('reading.actions.reportSpam'),
          isViewingSpam ? <ShieldCheckIcon /> : <ShieldAlertIcon />,
          () => void handleSpam(),
          {
            disabled: actionPending || notSpamNoInbox,
            unavailableReason: notSpamNoInbox ? t('notices.unavailable.noInbox') : undefined,
            fold: 'spam',
          },
        )
      : null,
  ].filter((action) => action !== null)
  const toolbarGroups: PaneAction[][] = (
    listSelecting ? [replyGroup.map((action) => ({ ...action, fold: undefined }))] : [replyGroup, messageGroup]
  )
    .filter((group) => group.length > 0)
    .map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))
  // Always in More; Move to and Copy to first, side by side.
  const menuGroups: PaneAction[][] = ([
    [moveAction, isScheduled ? null : copyAction, isScheduled ? null : filterLikeAction].filter((action) => action !== null),
    [
      ...(isScheduled
        ? []
        : [
            command('forwardAttachment', t('reading.actions.forwardAttachment'), <PaperclipIcon />, content.forwardAsAttachment, {
              disabled: !loaded || uidValidity === undefined,
            }),
          ]),
      ...(showsReadState
        ? [command('markUnread', t('reading.actions.markUnread'), <MailIcon />, () => void handleMarkUnread(), { disabled: actionPending })]
        : []),
    ],
    [
      // A phone has no windows to open.
      ...(onOpenInWindow && !compact
        ? [command('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, onOpenInWindow)]
        : []),
      command('download', t('reading.actions.download'), <DownloadIcon />, () => void content.download(), { disabled: !loaded }),
      command('print', t('reading.actions.print'), <PrinterIcon />, content.print, { disabled: !loaded }),
      command('raw', t('reading.actions.viewSource'), <FileCodeIcon />, () => void content.viewRaw()),
    ],
  ] satisfies PaneAction[][])
    .filter((group) => group.length > 0)
    .map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))

  // On a phone the bottom bar holds what is done to message after message (Archive or Restore,
  // Delete, Unread, Move) between Previous and Next; Reply sits on the header with everything else
  // in its menu beside it.
  const allActions = [...toolbarGroups.flat(), ...menuGroups.flat()]
  const pick = (ids: string[]) => allActions.filter((action) => ids.includes(action.id))
  const bottomActions = pick(['archive', 'restore', 'delete', 'markUnread', 'move']).map((action) =>
    action.id === 'markUnread' ? { ...action, short: t('list.row.unread') } : action,
  )
  const headerReply = allActions.find((action) => action.id === 'reply')
  const headerMenu = [
    pick(['replyAll', 'forward', 'forwardAttachment']),
    pick(['copy', 'flag', 'spam', 'filterLike']),
    pick(['download', 'print', 'raw']),
  ].filter((group) => group.length > 0)

  return (
    <div className="flex h-full min-w-0 flex-col">
      {/* The pane bar, which stays put while the message scrolls. Also the container the
          toolbar folds by: the pane's own width, not the viewport's. */}
      <div className="@container flex h-pane-bar shrink-0 flex-col justify-center border-b px-3">
        <PaneToolbar
          onBack={showBack ? onBack : undefined}
          backLabel={backLabel}
          showNavigation={showNavigation && !compact}
          onPrevious={onPrevious}
          onNext={onNext}
          hasPrevious={hasPrevious}
          hasNext={hasNext}
          positionLabel={positionLabel}
          listSelecting={listSelecting}
          label={t('reading.actions.messageActions')}
          groups={compact ? [] : toolbarGroups}
          // Before More: the line shows while the whole reply group does.
          menuGroups={listSelecting || compact ? null : menuGroups}
          moreDivider={compact ? undefined : FOLDS.forward}
          onClose={onClose}
        />
      </div>
      <div className="min-h-0 flex-1 overflow-auto">
        <div className={READING_COLUMN}>
          {isScheduled && (
            <ScheduledBar
              accountId={accountId}
              folder={currentFolder}
              uid={currentUid}
              uidValidity={uidValidity}
              folders={folders}
              onEdit={onReply}
              onLeft={() => onMessageMoved?.(currentFolder, currentUid)}
              onFoldersChanged={onFoldersChanged}
              className="mx-3 mt-3 py-2"
            />
          )}
          {/* Starts as far below the bar as the list's search does. */}
          <div className={cn('border-b px-3', compact ? 'pt-2 pb-2' : 'pb-3')}>
            <ActionMenu groups={listSelecting ? [] : paneMenuGroups(regroup([...toolbarGroups, ...menuGroups].flat(), MESSAGE_MENU_GROUPS))}>
              <div>
              <MessageHeader
                personMenu
                onWrite={onReply ? (person) => onReply({ to: formatAddress(person) }) : undefined}
                key={currentKey}
                subject={content.subject}
                from={content.headerFrom}
                to={content.headerTo}
                cc={content.headerCc}
                date={content.rawDate}
                ownAddresses={ownAddresses}
                compact={compact}
                actions={
                  compact && !listSelecting ? (
                    <div className="flex shrink-0 items-center gap-0.5 self-start">
                      {headerReply?.kind === 'command' && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={headerReply.label}
                          disabled={headerReply.disabled}
                          onClick={headerReply.onSelect}
                        >
                          {headerReply.icon}
                        </Button>
                      )}
                      {headerMenu.length > 0 && (
                        <PaneMenu
                          label={t('reading.actions.more')}
                          groups={headerMenu}
                          trigger={(props) => (
                            <Button type="button" variant="ghost" size="icon-sm" aria-label={t('reading.actions.more')} {...props}>
                              <MoreVerticalIcon />
                            </Button>
                          )}
                        />
                      )}
                    </div>
                  ) : undefined
                }
              />
              </div>
            </ActionMenu>
          </div>

          <MessageBody content={content} />
        </div>
      </div>
      {compact && (
        <PaneBottomBar
          label={t('reading.actions.messageActions')}
          actions={listSelecting ? [] : bottomActions}
          onPrevious={showNavigation ? onPrevious : undefined}
          onNext={showNavigation ? onNext : undefined}
          hasPrevious={hasPrevious}
          hasNext={hasNext}
        />
      )}


      <ConfirmDeleteDialog
        open={confirmDeleteOpen}
        onCancel={() => setConfirmDeleteOpen(false)}
        onConfirm={() => {
          setConfirmDeleteOpen(false)
          void handleDelete()
        }}
      />
      <AlertDialog open={permanentDeleteOpen} onOpenChange={handlePermanentDeleteOpenChange}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('reading.messageView.deleteForeverTitle')}</AlertDialogTitle>
            <AlertDialogDescription>{t('reading.messageView.cantUndo')}</AlertDialogDescription>
          </AlertDialogHeader>
          {permanentDeleteError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {permanentDeleteError}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={permanentDeletePending}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={permanentDeletePending}
              onClick={() => void handlePermanentDeleteConfirm()}
            >
              {permanentDeletePending ? t('reading.messageView.deleting') : t('reading.messageView.deleteForever')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
