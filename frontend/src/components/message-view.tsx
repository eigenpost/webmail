/**
 * `MessageView` streams the raw message body directly from the backend rather than
 * buffering it into a JS string first (Constitution Principle I, applied at the UI
 * layer per plan.md's Frontend Slice amendment), then parses it client-side with
 * `lib/mime.ts` before rendering — the backend has no endpoint that returns a parsed
 * `BODYSTRUCTURE`, only `GET .../parts/-` streaming the whole `message/rfc822` byte
 * stream (contracts/rest-api.md), so turning that into a readable message (decoded
 * text/HTML body, a real header block, a listed set of attachments) is this
 * component's job, not the backend's.
 *
 * Streaming is read as raw bytes (`Uint8Array` chunks), not decoded to UTF-8 text as
 * they arrive: the previous implementation decoded every chunk as UTF-8 immediately,
 * which silently corrupted non-UTF-8 bodies (ISO-8859-1, Windows-1252, base64
 * attachment bytes, ...) and rendered literal MIME boundaries/headers as if they were
 * the message. Bytes are concatenated and, once the stream completes, decoded once as
 * a byte-safe binary string for `parseMimeMessage` to work with (see lib/mime.ts's
 * module doc for why that's necessary) — there is no meaningful "progressive parse"
 * of a MIME tree, so the skeleton stays up for the whole fetch instead of streaming
 * partial (and structurally meaningless) parsed output.
 *
 * An `<iframe src=...>` pointed straight at the endpoint was tried first (simpler,
 * zero JS buffering) but does not work at all: the backend serves
 * `Content-Type: message/rfc822`, which browsers never render inline in a frame — the
 * pane stayed blank despite a successful 200 response, and it couldn't observe the
 * per-`ApiErrorCode` error states FolderList/MessageList already have either.
 */
import { Fragment, useEffect, useEffectEvent, useMemo, useRef, useState, type ReactNode, type Ref } from 'react'
import DOMPurify from 'dompurify'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ArrowLeftIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  DownloadIcon,
  FileArchiveIcon,
  FileIcon,
  FileTextIcon,
  FolderInputIcon,
  ForwardIcon,
  ImageIcon,
  MailIcon,
  MoreVerticalIcon,
  PrinterIcon,
  ReplyAllIcon,
  ReplyIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import {
  ApiError,
  authorizedFetch,
  downloadAuthorizedFile,
  fetchBodyPartUrl,
  isUidValidityChanged,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
  throwApiError,
} from '@/lib/api'
import {
  bytesToBinaryString,
  decodeEncodedWords,
  formatBytes,
  headerText,
  parseMimeMessage,
  type ParsedMessage,
} from '@/lib/mime'
import { formatAddressListWithEmail } from '@/lib/format-address'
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
import { cn } from '@/lib/utils'
import { CopyToFolderDialog } from '@/components/copy-to-folder-dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { ComposeInitialValues } from '@/components/compose-view'
import type { ApiErrorCode, Envelope, Folder, SpecialFolders } from '@/lib/api-types'
import { folderIgnoresReadState } from '@/lib/folder-role'
import { rowKey } from '@/components/message-list/list-state'
import { describeActionError, describeMove, isComposeOnlyFolder } from '@/components/message-list/helpers'
import type { MoveKind } from '@/components/message-list/types'
import { useNotify, type NotifyInput } from '@/context/notify-context'
import { useLayoutMode } from '@/hooks/use-layout-mode'

/** Icon-only header button + its tooltip, in one place — the toolbar below has seven
 * of these and every one needs the same label to double as both the tooltip text and
 * the accessible name (there's no visible text otherwise). */
function ToolbarIconButton({
  label,
  onClick,
  disabled,
  className,
  buttonRef,
  children,
}: {
  label: string
  onClick?: () => void
  disabled?: boolean
  className?: string
  buttonRef?: Ref<HTMLButtonElement>
  children: React.ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            ref={buttonRef}
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={onClick}
            disabled={disabled}
            aria-label={label}
            className={className}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

export interface MessageViewProps {
  accountId: string
  /** The folder the open message lives in (a search result's own folder, which may
   * differ from the folder open in the list). */
  folder: string | null
  uid: number | null
  /** `folder`'s UIDVALIDITY when `uid` was listed: sent with every action here
   * (specs/012). */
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
   * (FR-015 — never offered outside Trash). */
  specialFolders?: SpecialFolders | null
  /**
   * The full account-wide folder list (User Story 4, `copy-to-folder-dialog.tsx`'s
   * destination picker, research.md §8) — the same `Folder[]` `App.tsx`'s one shared
   * `useFolders` call already fetches, passed down rather than re-fetched here.
   *
   * Optional (defaults to `null`, under which the copy dialog shows a "no
   * destinations available" state rather than failing to render) so this component
   * degrades gracefully if ever rendered without it — `App.tsx` already passes its
   * own already-fetched `folders` through, so "Copy to folder" is fully live with
   * real destinations in the running app.
   */
  folders?: Folder[] | null
  /**
   * The logged-in account's own IMAP login identity (`AccountListItem.imapUsername`,
   * from `App.tsx`'s existing `useAccounts()` data) — used only for Reply-All's
   * best-effort self-exclusion match (specs/008-message-actions-frontend, research.md
   * §1). Not necessarily the account's actual email address, just the closest signal
   * available; when it doesn't match any original recipient, Reply-All includes
   * everyone rather than guessing wrong.
   */
  imapUsername?: string
  /** Called with pre-filled `to`/`cc`/`subject`/`body`/`attachments` when Reply,
   * Reply-All, or Forward is clicked — `App.tsx` forwards this straight into
   * `ComposeView`'s `initialValues`. */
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
   * so `App.tsx` can note the message to open next while the list still has it (F10). */
  onMoveStart?: (folder: string, uid: number) => void
  /** Called after a successful "Mark unread" — `App.tsx` uses this to sync
   * `message-list.tsx`'s accumulated row state, which this action has no other way
   * to reach (unlike the row's own mark-read/unread toggle, which updates that state
   * directly). Without this, the row keeps showing read/no-dot indefinitely, and a
   * stale row flowing back through `onSelectMessage` could re-trigger auto-mark-read
   * and silently undo the very thing this button just did. */
  onMarkedUnread?: (folder: string, uid: number) => void
  /** The body request for `folder:uid` succeeded (the message exists): `App.tsx`
   * marks it read then, so a missing message sends no flag request. */
  onLoaded?: (folder: string, uid: number) => void
  /** The body request for `folder:uid` returned 404: the message is gone. */
  onNotFound?: (folder: string, uid: number) => void
  /** Called after any successful mark-unread/archive/delete — these can change a
   * folder's unseen count or message membership, which `App.tsx`'s shared
   * `useFolders` call (and so the sidebar rail's unseen badges) has no other way to
   * learn about. */
  onFoldersChanged?: () => void
  /** The open message was deleted or moved elsewhere while it was shown (a live
   * update, specs/010 US5): show that instead of the message. */
  gone?: boolean
  /** "Back to the list" in the `gone` state. */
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
   * (below 1024 px, spec 015). */
  onBack?: () => void
  /** The phone's menu button, at the start of the header. */
  menuButton?: ReactNode
}

/** A header action, defined once and rendered as an icon button or a More item. */
interface PaneAction {
  label: string
  icon?: ReactNode
  onSelect: () => void
  disabled?: boolean
  destructive?: boolean
}

/** Folding buttons show while the header is wide enough for the three-track layout
 * and move into More below that (spec 015, contracts/layout.md): 32rem with a fine
 * pointer, 45rem with a coarse one, whose 44px buttons need that room. */
const FOLDING_BUTTON =
  'hidden not-pointer-coarse:@min-[32rem]:inline-flex pointer-coarse:@min-[45rem]:inline-flex'

/** The header row: a plain row when narrow, three tracks when wide (same widths as
 * `FOLDING_BUTTON`). */
const HEADER_ROW =
  'flex items-center gap-2 not-pointer-coarse:@min-[32rem]:grid not-pointer-coarse:@min-[32rem]:grid-cols-[1fr_auto_1fr] pointer-coarse:@min-[45rem]:grid pointer-coarse:@min-[45rem]:grid-cols-[1fr_auto_1fr]'

/** The action group: pushed right in the plain row, its own track when wide. */
const HEADER_ACTIONS =
  'ml-auto flex shrink-0 items-center justify-self-end gap-0.5 not-pointer-coarse:@min-[32rem]:ml-0 pointer-coarse:@min-[45rem]:ml-0'

/** Previous/Next and the position fold into More below 28rem with a coarse pointer:
 * Back, the menu and four 44px actions fill a phone's header. */
const NAV_FOLDS = 'pointer-coarse:@max-[28rem]:hidden'

function isHidden(element: HTMLElement | null): boolean {
  return element !== null && window.getComputedStyle(element).display === 'none'
}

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

type ViewState =
  | { status: 'loading' }
  | { status: 'done'; parsed: ParsedMessage; raw: string }
  | { status: 'error'; code: ApiErrorCode | undefined; message: string }

function concatChunks(chunks: Uint8Array[]): Uint8Array {
  const total = chunks.reduce((sum, chunk) => sum + chunk.length, 0)
  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.length
  }
  return out
}

/** Forces mail-body links to open in a new tab rather than trying to navigate the
 * sandboxed iframe itself (which has no `allow-top-navigation`). */
function hardenLinkAttributes(node: Element) {
  if (node.tagName === 'A') {
    node.setAttribute('target', '_blank')
    node.setAttribute('rel', 'noopener noreferrer')
  }
}

DOMPurify.addHook('afterSanitizeAttributes', hardenLinkAttributes)

/** Maps an attachment's MIME type/filename to a file-type icon and a solid badge
 * color for the attachment preview cards below — a colored, at-a-glance file-type
 * cue (matching common webmail conventions, e.g. Outlook/Gmail) reads far better
 * than one flat paperclip glyph repeated for every attachment regardless of type. */
function attachmentBadge(mimeType: string, filename: string | null): { Icon: typeof FileIcon; className: string } {
  const name = (filename ?? '').toLowerCase()
  if (mimeType === 'application/pdf' || name.endsWith('.pdf')) {
    return { Icon: FileTextIcon, className: 'bg-red-500' }
  }
  if (
    mimeType.includes('zip') ||
    mimeType.includes('compressed') ||
    mimeType.includes('tar') ||
    /\.(zip|rar|7z|tar|gz)$/.test(name)
  ) {
    return { Icon: FileArchiveIcon, className: 'bg-emerald-500' }
  }
  if (mimeType.startsWith('image/')) {
    return { Icon: ImageIcon, className: 'bg-violet-500' }
  }
  if (mimeType.startsWith('text/') || mimeType.includes('word') || mimeType.includes('document')) {
    return { Icon: FileTextIcon, className: 'bg-sky-500' }
  }
  return { Icon: FileIcon, className: 'bg-muted-foreground/70' }
}

function SandboxedHtml({ html }: { html: string }) {
  const sanitized = useMemo(
    () =>
      DOMPurify.sanitize(html, {
        // `true` here, not `false`: DOMPurify's fragment mode always drops <style>
        // elements outright regardless of FORBID_TAGS (they're only kept in a real
        // <head>). WHOLE_DOCUMENT wraps a bare fragment in html/head/body (harmless —
        // the iframe below is a full document context anyway) and, for mail that's
        // already a full document, sanitizes it as one — either way <style> blocks and
        // inline `style` attributes survive, which real HTML mail (newsletters,
        // receipts, notifications) relies on for layout almost universally. The
        // sandboxed iframe gives that CSS its own isolated document, so there's no
        // reason to make every styled email render as unstyled tag soup.
        WHOLE_DOCUMENT: true,
        FORBID_TAGS: ['script'],
      }),
    [html],
  )

  return (
    <iframe
      title="Message content"
      srcDoc={sanitized}
      // No `allow-scripts`, even though DOMPurify already strips <script>/handlers —
      // this is the second, independent layer of defense a sanitizer bypass can't get
      // past. `allow-popups` only lets the forced target="_blank" links above open a
      // normal new tab; `allow-popups-to-escape-sandbox` keeps that new tab from
      // inheriting this iframe's own restrictions (without it, every link in a mail
      // body would open a script-disabled, sandboxed copy of the destination page —
      // that flag is what makes the opened tab behave like any other normal tab).
      sandbox="allow-popups allow-popups-to-escape-sandbox"
      // Fills the pane's full available height immediately on render — no
      // measure-then-resize step (there used to be one, driven by reading
      // `contentDocument.body.scrollHeight` after `onLoad`): that started
      // every message at a small fixed height and visibly jumped to the
      // measured size once content loaded, which read as the pane
      // "expanding" after opening a message. `h-full` on an `<iframe>`
      // resolves against this element's own parent (the `flex-1 min-h-0`
      // wrapper in the JSX below), which already has a definite height from
      // the surrounding flex column, so this takes the maximum space
      // available from the very first paint. A message taller than that
      // scrolls inside the iframe itself (a browser's own default overflow
      // behavior for its document) rather than the outer pane growing to
      // fit; a shorter message simply leaves blank space below it, the same
      // way every other webmail reading pane behaves.
      className="h-full w-full border-0"
    />
  )
}

export function MessageView({
  accountId,
  folder,
  uid,
  uidValidity,
  onUidValidityChanged,
  envelope,
  specialFolders,
  folders = null,
  imapUsername,
  onReply,
  onMessageMoved,
  onMessageRestored,
  onMoveStart,
  onMarkedUnread,
  onLoaded,
  onNotFound,
  onFoldersChanged,
  onPrevious,
  onNext,
  hasPrevious,
  hasNext,
  positionLabel,
  gone = false,
  onBackToList,
  onBack,
  menuButton,
}: MessageViewProps) {
  // The body and the message (`rowKey(folder, uid)`) it was fetched for: a body is
  // shown only while its message is the open one, never for a later message (R5).
  const [body, setBody] = useState<{ key: string | null; view: ViewState }>({ key: null, view: { status: 'loading' } })
  const openKey = folder === null || uid === null ? null : rowKey(folder, uid)
  const state: ViewState = body.key !== null && body.key === openKey ? body.view : { status: 'loading' }
  const reportLoaded = useEffectEvent((loadedFolder: string, loadedUid: number) => onLoaded?.(loadedFolder, loadedUid))
  const reportNotFound = useEffectEvent((loadedFolder: string, loadedUid: number) =>
    onNotFound?.(loadedFolder, loadedUid),
  )
  const [showRaw, setShowRaw] = useState(false)
  const [actionPending, setActionPending] = useState(false)
  const [copyDialogOpen, setCopyDialogOpen] = useState(false)
  const [permanentDeleteOpen, setPermanentDeleteOpen] = useState(false)
  const [permanentDeletePending, setPermanentDeletePending] = useState(false)
  const [permanentDeleteError, setPermanentDeleteError] = useState<string | null>(null)
  // The message whose archive/delete is in flight: its own move answers a live
  // "removed" for it, so `gone` is not shown meanwhile (F10).
  const [movingKey, setMovingKey] = useState<string | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  // Back is for the one-pane layout only (below 1024 px, spec 015).
  const layoutMode = useLayoutMode()
  const showBack = onBack !== undefined && layoutMode !== 'desktop'
  // Whether the header was narrow when More last opened: its folding buttons are
  // hidden by the container query, so More lists them instead.
  const foldProbeRef = useRef<HTMLButtonElement>(null)
  const [folded, setFolded] = useState(false)
  // The same for Previous/Next.
  const navProbeRef = useRef<HTMLDivElement>(null)
  const [navFolded, setNavFolded] = useState(false)

  // Results go to the bottom message (spec 014). The pane's last message, and its
  // Undo, close when the pane unmounts (the mailbox remounts per account).
  const notify = useNotify()
  const lastNotice = useRef<(() => void) | null>(null)
  function report(input: NotifyInput) {
    lastNotice.current = notify(input)
  }
  useEffect(() => {
    const notices = lastNotice
    return () => notices.current?.()
  }, [])

  useEffect(() => {
    abortRef.current?.abort()
    setShowRaw(false)
    setActionPending(false)
    setCopyDialogOpen(false)
    setPermanentDeleteOpen(false)
    setPermanentDeletePending(false)
    setPermanentDeleteError(null)

    if (uid === null || folder === null) return
    const requestFolder = folder
    const requestUid = uid
    const key = rowKey(requestFolder, requestUid)

    const controller = new AbortController()
    abortRef.current = controller
    setBody({ key, view: { status: 'loading' } })

    async function run() {
      try {
        const url = fetchBodyPartUrl(accountId, requestFolder, requestUid, '')
        const response = await authorizedFetch(url, { signal: controller.signal })

        // A non-JSON error body becomes an ApiError with an undefined code; the
        // catch below drops it if the pane has moved on mid-read (F18).
        if (!response.ok) await throwApiError(response)
        if (controller.signal.aborted) return
        reportLoaded(requestFolder, requestUid)

        const chunks: Uint8Array[] = []
        if (response.body) {
          const reader = response.body.getReader()
          for (;;) {
            const { done, value } = await reader.read()
            if (done) break
            if (value) chunks.push(value)
          }
        } else {
          chunks.push(new Uint8Array(await response.arrayBuffer()))
        }

        const bytes = concatChunks(chunks)
        // Byte-safe binary string: see lib/mime.ts's module doc comment.
        const raw = bytesToBinaryString(bytes)
        if (controller.signal.aborted) return
        setBody({ key, view: { status: 'done', parsed: parseMimeMessage(raw), raw } })
      } catch (err) {
        if (controller.signal.aborted) return
        const code = err instanceof ApiError ? err.code : undefined
        setBody({
          key,
          view: {
            status: 'error',
            code,
            message: err instanceof Error ? err.message : 'Failed to load message body.',
          },
        })
        if (code === 'not_found') reportNotFound(requestFolder, requestUid)
      }
    }

    void run()

    return () => {
      controller.abort()
    }
  }, [accountId, folder, uid])

  if (gone && movingKey !== openKey) {
    return (
      <div role="status" className="flex flex-col items-start gap-1 p-3 text-sm text-muted-foreground">
        <span>Message removed</span>
        {onBackToList && (
          <Button type="button" variant="link" size="sm" onClick={onBackToList} className="h-auto p-0">
            Back to the list
          </Button>
        )}
      </div>
    )
  }

  if (uid === null || folder === null) {
    return <div className="p-3 text-sm text-muted-foreground">Select a message to view</div>
  }

  // The header/toolbar below renders regardless of `state.status` — it only needs
  // `folder`/`uid` (always non-null here) and `envelope` (already fetched by
  // `message-list.tsx` before this component ever mounts), not the raw body fetch
  // this effect is doing. Previously the whole pane — toolbar included — was
  // replaced by a skeleton/error block while that fetch was in flight, which hid
  // Reply/Archive/Delete/Previous/Next for no reason tied to their own readiness.
  const currentFolder = folder as string
  const currentUid = uid as number

  const parsedHeaders = state.status === 'done' ? state.parsed.headers : null
  const subject = envelope?.subject || (parsedHeaders && headerText(parsedHeaders, 'subject')) || '(no subject)'
  const from = envelope
    ? formatAddressListWithEmail(envelope.from)
    : ((parsedHeaders && headerText(parsedHeaders, 'from')) ?? '(unknown sender)')
  const to = envelope ? formatAddressListWithEmail(envelope.to) : (parsedHeaders && headerText(parsedHeaders, 'to'))
  let dateLabel = envelope?.date ?? (parsedHeaders && headerText(parsedHeaders, 'date')) ?? ''
  const parsedDate = new Date(dateLabel)
  if (dateLabel && !Number.isNaN(parsedDate.getTime())) {
    dateLabel = parsedDate.toLocaleString()
  }

  // A message in the Archive folder itself: Archive becomes Unarchive (move back to
  // INBOX) — archiving an already-archived message isn't a real action.
  const isViewingArchive = specialFolders?.archive !== undefined && currentFolder === specialFolders.archive
  // Sent and Drafts: no "Mark unread".
  const showsReadState = !folderIgnoresReadState(currentFolder, folders)

  // FR-015: "Permanently delete" is only ever offered for a message in Trash itself —
  // determined by comparing its folder against specialFolders.trash, same
  // resolved-name source every other Archive/Delete affordance in this component
  // already reads from (research.md §3's "derive from the server, don't guess").
  const isViewingTrash = specialFolders?.trash != null && currentFolder === specialFolders.trash

  async function handleArchiveToggle() {
    const destFolder = isViewingArchive ? 'INBOX' : specialFolders?.archive
    if (!destFolder) return
    await moveOpenMessage(destFolder, isViewingArchive ? 'unarchived' : 'archived')
  }

  /** Moves the open message to `destFolder` (archive, unarchive, delete) and reports
   * it with an Undo, as the list does. */
  async function moveOpenMessage(destFolder: string, kind: MoveKind) {
    beginMove()
    setActionPending(true)
    const startedAt = Date.now()
    try {
      const moved = await moveMessage(accountId, currentFolder, currentUid, destFolder, uidValidity)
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
      )
    } catch (err) {
      showActionError(err, startedAt)
    } finally {
      setActionPending(false)
      endMove()
    }
  }

  /** No Undo without a destination UID (the server lacks UIDPLUS). */
  function reportMoved(move: PaneMove, startedAt: number) {
    report({
      tone: 'neutral',
      text: describeMove(move.kind, move.destFolder),
      startedAt,
      action: move.newUid === null ? undefined : { label: 'Undo', onAction: () => void undoMove(move) },
    })
  }

  /** Moves `move`'s message back. Runs from its message's Undo (or a failed Undo's
   * Retry), so only while that message shows. */
  async function undoMove(move: PaneMove) {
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
      onMessageRestored?.(move.sourceFolder, move.uid, restored.newUid, restored.uidValidity)
      onFoldersChanged?.()
    } catch (err) {
      // Retry only while the message can still be at `newUid`.
      const retry = isUndoTargetGone(err) ? undefined : () => void undoMove(move)
      report({
        tone: 'danger',
        text: describeActionError(err),
        startedAt,
        action: retry && { label: 'Retry', onAction: retry },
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

  async function handleDelete() {
    if (!specialFolders?.trash) return
    await moveOpenMessage(specialFolders.trash, 'deleted')
  }

  /** Permanently removes the open message from Trash (FR-014/FR-015) — distinct from
   * `handleDelete` above, which only ever moves a message *into* Trash. The caller
   * (the AlertDialog confirmation below) is responsible for the confirmation step
   * BEFORE this runs; this function performs no confirmation of its own, matching
   * `deleteFolder`/`renameFolder`'s existing convention. Uses its own pending/error
   * state (rather than the header's shared `actionPending` and the bottom message) so the
   * confirmation dialog can show "Deleting…" and surface a failure inline, without
   * closing over an unrelated action's state. */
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

  /** Shared by Reply and Reply-All: the "Re:"-prefixed subject and quoted original
   * body neither action's recipient-list logic differs on. */
  function buildReplySubjectAndBody() {
    const replySubject = /^re:/i.test(subject) ? subject : `Re: ${subject}`
    // Quoting needs the decoded body, so it's only available once the fetch above
    // has actually finished — clicking Reply while still loading (or on error) just
    // pre-fills To/Subject with no quoted text, same as a text-less message today.
    const textPart = state.status === 'done' ? state.parsed.textPart : null
    const quotedBody = textPart
      ? `On ${dateLabel || 'an earlier date'}, ${decodeEncodedWords(from)} wrote:\n${(textPart.text ?? '')
          .split(/\r?\n/)
          .map((line) => `> ${line}`)
          .join('\n')}`
      : ''
    return { replySubject, body: quotedBody ? `\n\n${quotedBody}` : '' }
  }

  function handleReply() {
    const replyTo = envelope?.from[0]?.email ?? (parsedHeaders && headerText(parsedHeaders, 'from')) ?? ''
    const { replySubject, body } = buildReplySubjectAndBody()
    onReply?.({ to: replyTo, subject: replySubject, body })
  }

  /** Reply-All (specs/008-message-actions-frontend, FR-001/FR-002): same subject/body
   * as Reply, plus a Cc built from the original message's To + Cc, deduped by email
   * and minus the account's own address whenever `imapUsername` confidently matches
   * one of them (research.md §1 — no match means no exclusion, not a guess). */
  function handleReplyAll() {
    const replyTo = envelope?.from[0]?.email ?? (parsedHeaders && headerText(parsedHeaders, 'from')) ?? ''
    const { replySubject, body } = buildReplySubjectAndBody()

    const originalRecipients = [...(envelope?.to ?? []), ...(envelope?.cc ?? [])]
    const seenEmails = new Set<string>()
    const ownEmail = imapUsername?.toLowerCase()
    const ccRecipients = originalRecipients.filter((addr) => {
      const key = addr.email.toLowerCase()
      if (seenEmails.has(key)) return false
      seenEmails.add(key)
      return key !== ownEmail
    })

    onReply?.({
      to: replyTo,
      cc: ccRecipients.length > 0 ? formatAddressListWithEmail(ccRecipients) : undefined,
      subject: replySubject,
      body,
    })
  }

  /** Forward (FR-003/FR-004): "Fwd:" subject, the original content quoted, and every
   * attachment refetched through the same `fetchBodyPartUrl` the attachment-download
   * links already use, repackaged as `File`s so `ComposeView`'s existing attachments
   * state can carry them exactly like a manually-picked file (research.md §2). An
   * attachment that fails to fetch is left out; one warning covers the forward. */
  async function handleForward() {
    if (state.status !== 'done' || folder === null || uid === null) return

    const forwardSubject = /^fwd:/i.test(subject) ? subject : `Fwd: ${subject}`
    const originalText = state.parsed.textPart?.text ?? ''
    const quotedBody = `\n\n---------- Forwarded message ----------\nFrom: ${decodeEncodedWords(from)}\n${
      dateLabel ? `Date: ${dateLabel}\n` : ''
    }Subject: ${decodeEncodedWords(subject)}\n\n${originalText}`

    const startedAt = Date.now()
    const attachments: File[] = []
    const missing: string[] = []
    for (const attachment of state.parsed.attachments) {
      const label = attachment.filename ?? `Attachment (${attachment.mimeType})`
      try {
        const response = await authorizedFetch(fetchBodyPartUrl(accountId, folder, uid, attachment.partPath))
        if (!response.ok) throw new Error(`request failed with status ${response.status}`)
        const blob = await response.blob()
        attachments.push(new File([blob], attachment.filename ?? 'attachment', { type: attachment.mimeType }))
      } catch (err) {
        console.warn(`forward: could not fetch attachment ${attachment.partPath}`, err)
        missing.push(label)
      }
    }

    onReply?.({ subject: forwardSubject, body: quotedBody, attachments })
    if (missing.length > 0) {
      report({
        tone: 'warning',
        text: missing.length === 1 ? `Couldn't include "${missing[0]}"` : `Couldn't include ${missing.length} attachments`,
        startedAt,
      })
    }
  }

  /** Download (FR-005): fetches the whole-message endpoint through
   * `downloadAuthorizedFile` — NOT a plain `<a href download>`, which cannot carry the
   * `Authorization` header this endpoint requires (see that function's doc comment). */
  async function handleDownload() {
    if (folder === null || uid === null) return
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(
        fetchBodyPartUrl(accountId, folder, uid, ''),
        `${decodeEncodedWords(subject) || 'message'}.eml`,
      )
    } catch (err) {
      console.warn('download message failed', err)
      report({ tone: 'danger', text: "Couldn't download this message", startedAt })
    }
  }

  async function handleAttachmentDownload(partPath: string, filename: string | null, label: string) {
    if (folder === null || uid === null) return
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(fetchBodyPartUrl(accountId, folder, uid, partPath), filename ?? `attachment-${partPath}`)
    } catch (err) {
      console.warn(`download attachment ${partPath} failed`, err)
      report({ tone: 'danger', text: `Couldn't download "${label}"`, startedAt })
    }
  }

  /** Print (FR-006, F7): writes only this message (never the app shell) into a hidden
   * iframe in this page and prints that frame, so no pop-up is needed. The frame is
   * removed after printing. Header text goes in through `textContent`, never
   * `innerHTML`; an HTML body gets the same sandboxed iframe + `DOMPurify.sanitize`
   * treatment `SandboxedHtml` gives it on screen. */
  function handlePrint() {
    if (state.status !== 'done') return
    const parsed = state.parsed

    document.querySelector('iframe[data-print-frame]')?.remove()
    const frame = document.createElement('iframe')
    frame.setAttribute('data-print-frame', '')
    frame.setAttribute('aria-hidden', 'true')
    frame.tabIndex = -1
    Object.assign(frame.style, { position: 'fixed', right: '0', bottom: '0', width: '0', height: '0', border: '0' })
    document.body.appendChild(frame)

    const frameWindow = frame.contentWindow
    const frameDocument = frame.contentDocument
    if (!frameWindow || !frameDocument) {
      frame.remove()
      report({ tone: 'danger', text: "Couldn't print this message" })
      return
    }
    // Non-null rebinds: the guard's narrowing doesn't reach the nested functions below.
    const win: Window = frameWindow
    const doc: Document = frameDocument
    win.addEventListener('afterprint', () => frame.remove(), { once: true })
    doc.title = decodeEncodedWords(subject) || 'Message'

    function addLine(label: string | null, value: string) {
      const p = doc.createElement('p')
      if (label) {
        const strong = doc.createElement('strong')
        strong.textContent = `${label}: `
        p.appendChild(strong)
      }
      p.appendChild(doc.createTextNode(value))
      doc.body.appendChild(p)
    }

    const h1 = doc.createElement('h1')
    h1.textContent = decodeEncodedWords(subject)
    doc.body.appendChild(h1)
    addLine('From', decodeEncodedWords(from))
    if (to) addLine('To', decodeEncodedWords(to))
    if (dateLabel) addLine(null, dateLabel)
    doc.body.appendChild(doc.createElement('hr'))

    function appendAttachmentListing() {
      if (parsed.attachments.length === 0) return
      const h2 = doc.createElement('h2')
      h2.textContent = 'Attachments'
      doc.body.appendChild(h2)
      const ul = doc.createElement('ul')
      for (const attachment of parsed.attachments) {
        const li = doc.createElement('li')
        li.textContent = `${attachment.filename ?? `Attachment (${attachment.mimeType})`} (${formatBytes(attachment.approxSize)})`
        ul.appendChild(li)
      }
      doc.body.appendChild(ul)
    }

    function finishAndPrint() {
      appendAttachmentListing()
      win.focus()
      win.print()
    }

    if (parsed.htmlPart) {
      const body = doc.createElement('iframe')
      body.setAttribute('sandbox', 'allow-popups allow-popups-to-escape-sandbox')
      body.style.width = '100%'
      body.style.border = '0'
      // Print once the sanitized HTML has loaded, not before.
      body.addEventListener('load', finishAndPrint, { once: true })
      doc.body.appendChild(body)
      body.srcdoc = DOMPurify.sanitize(parsed.htmlPart.text ?? '', {
        WHOLE_DOCUMENT: true,
        FORBID_TAGS: ['script'],
      })
    } else {
      const pre = doc.createElement('pre')
      pre.style.whiteSpace = 'pre-wrap'
      pre.style.fontFamily = 'inherit'
      pre.textContent = parsed.textPart?.text ?? ''
      doc.body.appendChild(pre)
      finishAndPrint()
    }
  }

  const loaded = state.status === 'done'
  const replyAction: PaneAction = { label: 'Reply', icon: <ReplyIcon />, onSelect: handleReply }
  const replyAllAction: PaneAction = { label: 'Reply All', icon: <ReplyAllIcon />, onSelect: handleReplyAll }
  const archiveAction: PaneAction | null = specialFolders?.archive
    ? {
        label: isViewingArchive ? 'Unarchive' : 'Archive',
        icon: isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
        onSelect: () => void handleArchiveToggle(),
        disabled: actionPending,
      }
    : null
  const deleteAction: PaneAction | null = specialFolders?.trash
    ? { label: 'Delete', icon: <Trash2Icon />, onSelect: () => void handleDelete(), disabled: actionPending }
    : null
  const markUnreadAction: PaneAction | null = showsReadState
    ? { label: 'Mark unread', icon: <MailIcon />, onSelect: () => void handleMarkUnread(), disabled: actionPending }
    : null
  // Buttons while the header is wide, the top of More while it is narrow.
  const foldingActions = [replyAllAction, markUnreadAction].filter((action) => action !== null)
  // Always in More.
  const menuGroups: PaneAction[][] = [
    [
      { label: 'Forward', icon: <ForwardIcon />, onSelect: () => void handleForward(), disabled: !loaded },
      { label: 'Download', icon: <DownloadIcon />, onSelect: () => void handleDownload(), disabled: !loaded },
      { label: 'Print', icon: <PrinterIcon />, onSelect: handlePrint, disabled: !loaded },
    ],
    [{ label: 'View raw source', onSelect: () => setShowRaw(true) }],
    [{ label: 'Copy to folder', icon: <CopyIcon />, onSelect: () => setCopyDialogOpen(true) }],
  ]
  const moveDestinations = (folders ?? []).filter(
    (candidate) => candidate.name !== currentFolder && !isComposeOnlyFolder(candidate),
  )
  const permanentDeleteAction: PaneAction | null = isViewingTrash
    ? {
        label: 'Permanently delete',
        icon: <Trash2Icon />,
        onSelect: () => setPermanentDeleteOpen(true),
        destructive: true,
      }
    : null

  function actionButton(action: PaneAction, options: { folds?: boolean; ref?: Ref<HTMLButtonElement> } = {}) {
    return (
      <ToolbarIconButton
        label={action.label}
        onClick={action.onSelect}
        disabled={action.disabled}
        className={options.folds ? FOLDING_BUTTON : undefined}
        buttonRef={options.ref}
      >
        {action.icon}
      </ToolbarIconButton>
    )
  }

  function actionItem(action: PaneAction) {
    return (
      <DropdownMenuItem
        key={action.label}
        variant={action.destructive ? 'destructive' : 'default'}
        onClick={action.onSelect}
        disabled={action.disabled}
      >
        {action.icon}
        {action.label}
      </DropdownMenuItem>
    )
  }

  return (
    <div className="flex h-full min-w-0 flex-col overflow-auto">
      {/* The container the toolbar folds by: the pane's own width, not the viewport's. */}
      <div className="@container flex flex-col gap-1 border-b p-3">
        {/* Narrow: a plain row (Back and the menu first, actions pushed right). Wide:
            three tracks, the outer two pinned to equal `1fr` widths so the nav cluster
            in the middle sits truly centered on the bar's full width, regardless of how
            wide the action-icon group on the right ends up being. */}
        <div className={HEADER_ROW}>
          <div className="flex items-center gap-0.5">
            {showBack && (
              <ToolbarIconButton label="Back" onClick={onBack}>
                <ArrowLeftIcon />
              </ToolbarIconButton>
            )}
            {menuButton}
          </div>
          <div ref={navProbeRef} className={cn('flex shrink-0 items-center justify-self-center gap-0.5', NAV_FOLDS)}>
            <ToolbarIconButton label="Previous message" onClick={onPrevious} disabled={!hasPrevious}>
              <ChevronLeftIcon />
            </ToolbarIconButton>
            {positionLabel && (
              <span className="px-0.5 text-xs whitespace-nowrap text-muted-foreground">{positionLabel}</span>
            )}
            <ToolbarIconButton label="Next message" onClick={onNext} disabled={!hasNext}>
              <ChevronRightIcon />
            </ToolbarIconButton>
          </div>
          <div className={HEADER_ACTIONS}>
            {actionButton(replyAction)}
            {actionButton(replyAllAction, { folds: true, ref: foldProbeRef })}
            {archiveAction && actionButton(archiveAction)}
            {deleteAction && actionButton(deleteAction)}
            {markUnreadAction && actionButton(markUnreadAction, { folds: true })}
            <DropdownMenu
              onOpenChange={(open) => {
                if (!open) return
                setFolded(isHidden(foldProbeRef.current))
                setNavFolded(isHidden(navProbeRef.current))
              }}
            >
              <Tooltip>
                <TooltipTrigger
                  render={
                    <DropdownMenuTrigger
                      render={<Button type="button" variant="ghost" size="icon-sm" aria-label="More" />}
                    />
                  }
                >
                  <MoreVerticalIcon />
                </TooltipTrigger>
                <TooltipContent>More</TooltipContent>
              </Tooltip>
              <DropdownMenuContent align="end" className="w-auto">
                {navFolded && (
                  <>
                    <DropdownMenuItem onClick={onPrevious} disabled={!hasPrevious}>
                      <ChevronLeftIcon />
                      Previous message
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={onNext} disabled={!hasNext}>
                      <ChevronRightIcon />
                      Next message
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                  </>
                )}
                {folded && (
                  <>
                    {foldingActions.map(actionItem)}
                    <DropdownMenuSeparator />
                  </>
                )}
                {menuGroups.map((group, index) => (
                  <Fragment key={group[0].label}>
                    {index > 0 && <DropdownMenuSeparator />}
                    {group.map(actionItem)}
                  </Fragment>
                ))}
                {moveDestinations.length > 0 && (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger disabled={actionPending}>
                      <FolderInputIcon />
                      Move to
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent>
                      {moveDestinations.map((candidate) => (
                        <DropdownMenuItem
                          key={candidate.name}
                          onClick={() => void moveOpenMessage(candidate.name, 'moved')}
                        >
                          <span className="truncate">{candidate.name}</span>
                        </DropdownMenuItem>
                      ))}
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                )}
                {permanentDeleteAction && (
                  <>
                    <DropdownMenuSeparator />
                    {actionItem(permanentDeleteAction)}
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
        <h1 className="text-base font-semibold wrap-break-word">{decodeEncodedWords(subject)}</h1>
        <div className="flex min-w-0 flex-col gap-0.5 text-xs text-muted-foreground">
          <span className="truncate" title={decodeEncodedWords(from)}>
            <span className="font-medium text-foreground">From:</span> {decodeEncodedWords(from)}
          </span>
          {to && (
            <span className="truncate" title={decodeEncodedWords(to)}>
              <span className="font-medium text-foreground">To:</span> {decodeEncodedWords(to)}
            </span>
          )}
          {dateLabel && <span>{dateLabel}</span>}
        </div>
      </div>

      {state.status === 'loading' && (
        <div className="flex min-h-0 flex-1 flex-col gap-4 p-3" role="status">
          <span className="sr-only">Loading message…</span>
          {/* Two loose "paragraphs" of varied-width bars — reads as body text still
              streaming in, rather than the old single uniform block that made sense
              when this replaced the whole pane (header/subject were skeletons too
              back then) but just looks like leftover filler now that the header
              renders for real above this immediately. */}
          <div className="flex flex-col gap-2">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-5/6" />
            <Skeleton className="h-3 w-full" />
          </div>
          <div className="flex flex-col gap-2">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        </div>
      )}

      {state.status === 'error' && (
        <div className="min-h-0 flex-1 p-3 text-sm text-destructive" role="alert">
          {state.code === 'imap_unavailable'
            ? 'Server unreachable'
            : state.code === 'reauth_required'
              ? 'Sign in again'
              : state.code === 'not_found'
                ? 'Message not found'
                : 'Something went wrong loading this message.'}
        </div>
      )}

      {state.status === 'done' && (
        <>
          {/* HTML fills the pane and scrolls in its frame; text keeps its height so the
              pane scrolls instead of the text running under the attachments. */}
          <div className={cn('flex-1 p-3', state.parsed.htmlPart && 'min-h-0')}>
            {state.parsed.htmlPart ? (
              <SandboxedHtml html={state.parsed.htmlPart.text ?? ''} />
            ) : state.parsed.textPart ? (
              <div className="text-sm whitespace-pre-wrap wrap-break-word">{state.parsed.textPart.text}</div>
            ) : state.parsed.attachments.length > 0 ? null : (
              <p className="text-sm text-muted-foreground">No content</p>
            )}
          </div>

          {state.parsed.attachments.length > 0 && (
            <div className="flex flex-col gap-1.5 border-t p-3">
              <h2 className="text-xs font-medium text-muted-foreground">
                {state.parsed.attachments.length} attachment{state.parsed.attachments.length > 1 ? 's' : ''}
              </h2>
              <ul className="flex flex-wrap gap-2">
                {state.parsed.attachments.map((attachment) => {
                  const { Icon, className: badgeClassName } = attachmentBadge(attachment.mimeType, attachment.filename)
                  const label = attachment.filename ?? `Attachment (${attachment.mimeType})`
                  return (
                    <li key={attachment.partPath}>
                      {/* A button, not an `<a href download>` — that pattern cannot carry
                          the `Authorization` header this endpoint requires (see
                          `downloadAuthorizedFile`'s doc comment in lib/api.ts); this is
                          also why this element isn't a real link (no valid `href` to
                          offer for "open in new tab" either, for the same reason). */}
                      <button
                        type="button"
                        onClick={() => void handleAttachmentDownload(attachment.partPath, attachment.filename, label)}
                        className="flex w-56 items-center gap-2.5 rounded-lg border bg-muted/40 p-2 text-left hover:bg-muted/70"
                      >
                        <span
                          className={`flex size-9 shrink-0 items-center justify-center rounded-md text-white ${badgeClassName}`}
                        >
                          <Icon className="size-4" aria-hidden="true" />
                        </span>
                        <span className="flex min-w-0 flex-1 flex-col">
                          <span className="truncate text-sm font-medium text-foreground">{label}</span>
                          <span className="text-xs text-muted-foreground">{formatBytes(attachment.approxSize)}</span>
                        </span>
                        <DownloadIcon
                          className="size-3.5 shrink-0 text-muted-foreground/70"
                          aria-hidden="true"
                        />
                      </button>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}

          {showRaw && (
            <div className="border-t">
              <div className="flex items-center justify-between gap-2 border-b p-1.5 pl-3">
                <span className="text-xs font-medium text-muted-foreground">Raw source</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => setShowRaw(false)}
                  aria-label="Close raw source"
                >
                  <XIcon />
                </Button>
              </div>
              <pre className="max-h-96 overflow-auto p-3 text-xs whitespace-pre-wrap wrap-break-word">{state.raw}</pre>
            </div>
          )}
        </>
      )}

      <CopyToFolderDialog
        open={copyDialogOpen}
        onOpenChange={setCopyDialogOpen}
        accountId={accountId}
        folder={currentFolder}
        uid={currentUid}
        uidValidity={uidValidity}
        onUidValidityChanged={onUidValidityChanged}
        folders={folders}
      />

      <AlertDialog open={permanentDeleteOpen} onOpenChange={handlePermanentDeleteOpenChange}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Permanently delete this message?</AlertDialogTitle>
            <AlertDialogDescription>This can&apos;t be undone.</AlertDialogDescription>
          </AlertDialogHeader>
          {permanentDeleteError && (
            <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {permanentDeleteError}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={permanentDeletePending}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={permanentDeletePending}
              onClick={() => void handlePermanentDeleteConfirm()}
            >
              {permanentDeletePending ? 'Deleting…' : 'Permanently delete'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
