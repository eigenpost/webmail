/**
 * `MessageView` shows one message from its structure (spec 017): it fetches
 * `GET .../structure`, then only the part to show (the HTML body, else the text body)
 * and the embedded images that HTML references. Attachments are listed from the
 * structure and fetched one at a time when opened or saved; "Download original" and
 * "View raw source" fetch the whole message (`parts/-`).
 *
 * HTML goes through `lib/sanitize-mail.ts` and into a sandboxed `srcdoc` frame without
 * scripts or same-origin, under a CSP that blocks remote loads until "Load images".
 */
import {
  Fragment,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from 'react'
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ArrowLeftIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  DownloadIcon,
  FileArchiveIcon,
  FileCodeIcon,
  FileIcon,
  FileTextIcon,
  FlagIcon,
  FlagOffIcon,
  FolderInputIcon,
  ForwardIcon,
  PaperclipIcon,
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
  downloadAuthorizedFile,
  fetchMessagePart,
  fetchStructure,
  isUidValidityChanged,
  messagePartUrl,
  moveMessage,
  permanentlyDeleteMessage,
  setMessageFlags,
} from '@/lib/api'
import { charsetOf, decodeEncodedWords, decodePartText, formatBytes } from '@/lib/mime'
import { buildMailDocument, findCidReferences, normalizeCid, sanitizeMail } from '@/lib/sanitize-mail'
import {
  INLINE_CONCURRENCY,
  approxDecodedSize,
  attachmentName,
  eachLimited,
  imageDataUrl,
  listedAttachments,
  pickInlineImages,
  viewableType,
} from '@/lib/message-parts'
import { formatAddressListWithEmail } from '@/lib/format-address'
import { formatFullDate } from '@/lib/format-date'
import { useClock } from '@/hooks/use-clock'
import { usePreference } from '@/hooks/use-preference'
import { MessageHeader, type HeaderAddress } from '@/components/message-header'
import {
  attributionLine,
  conversationReferences,
  forwardHeaderBlock,
  forwardSubject,
  formatAddressList,
  parseAddressList,
  replyRecipients,
  replySubject,
  type ReplyMode,
  type ReplyOriginal,
} from '@/lib/reply'
import { linkify } from '@/lib/linkify'
import { quoteBlocks, type QuoteBlock } from '@/lib/quote-blocks'
import { foldQuotedHtml, parseAttribution, type Attribution } from '@/lib/quote-collapse'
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
import { Notice } from '@/components/ui/notice'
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
import type { ComposeInitialValues, ComposeQuote } from '@/components/compose-view'
import { htmlToText as formattedText } from '@/lib/html-to-text'
import type {
  ApiErrorCode,
  Envelope,
  EnvelopeAddress,
  Folder,
  MessagePart,
  MessageStructure,
  OriginAction,
  SpecialFolders,
} from '@/lib/api-types'
import { folderDisplayName, folderIgnoresReadState, folderRole } from '@/lib/folder-role'
import { rowKey } from '@/components/message-list/list-state'
import { ConfirmDeleteDialog } from '@/components/message-list/bulk-actions'
import { describeActionError, describeMove, isComposeOnlyFolder } from '@/components/message-list/helpers'
import type { MoveKind } from '@/components/message-list/types'
import { useNotify, useUndoKey, type NotifyInput } from '@/context/notify-context'
import { isTrusted, useTrustedSenders } from '@/context/trusted-senders-context'
import { senderAddress } from '@/lib/sender-address'
import { useLayoutMode, useSinglePane } from '@/hooks/use-layout-mode'

/** Icon-only header button + its tooltip, in one place — the toolbar below has seven
 * of these and every one needs the same label to double as both the tooltip text and
 * the accessible name (there's no visible text otherwise). */
function ToolbarIconButton({
  label,
  onClick,
  disabled,
  className,
  buttonRef,
  labelled,
  children,
}: {
  label: string
  onClick?: () => void
  disabled?: boolean
  className?: string
  buttonRef?: Ref<HTMLButtonElement>
  /** Shows `label` beside the icon when the header has this much room. */
  labelled?: LabelRoom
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
            className={cn(labelled && LABELLED[labelled].button, className)}
          />
        }
      >
        {children}
        {labelled && <span className={LABELLED[labelled].text}>{label}</span>}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** The toolbar's actions for `App.tsx`'s keyboard shortcuts (spec 020 R6, R13): its
 * own handlers, doing nothing while the toolbar has the action disabled or hidden. */
export interface MessageViewHandle {
  reply: () => void
  replyAll: () => void
  forward: () => void
  /** E: Archive (Unarchive in Archive). */
  archive: () => void
  /** #: Delete, asking first when confirm delete says so. */
  delete: () => void
  /** U, when the message is read: Mark unread. */
  markUnread: () => void
}

export interface MessageViewProps {
  ref?: Ref<MessageViewHandle>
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
  /** Every connected mailbox's address, lower-cased: a reply never goes to these
   * (specs/018 research R3). */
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
   * so `App.tsx` can note the message to open next while the list still has it (F10). */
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
  /** The message a URL names couldn't be opened (not found, or the folder's numbering
   * changed): this text shows instead, with "Back to the list" (spec 020 R9). */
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
   * (below 1024 px, spec 015). */
  onBack?: () => void
  /** Rows are ticked in the list: the selection bar owns the message actions, so the
   * toolbar keeps only Back, Previous/Next and the reply group (019 R12). */
  listSelecting?: boolean
}

/** The message fills the pane (019 R13, as Gmail): toolbar, header, body and attachments
 * span its width; an HTML mail centres itself on its own background, plain text keeps 72ch. */
const READING_COLUMN = 'flex w-full flex-1 flex-col'

/** Where a toolbar action folds into More as the header narrows. */
type FoldSlot = 'replyAll' | 'forward' | 'archive' | 'delete' | 'flag'

/** A header action, defined once and rendered as a toolbar button or a More item: a
 * command, or a folder menu (Move). */
type PaneAction = {
  id: string
  label: string
  icon?: ReactNode
  disabled?: boolean
  destructive?: boolean
  /** A toolbar action that folds into More below its width; absent on Reply (never
   * folds) and on actions that live in More. */
  fold?: FoldSlot
  /** Shows the label beside the icon when the header has room (Reply, Archive, Delete). */
  labelled?: LabelRoom
} & (
  | { kind: 'command'; onSelect: () => void }
  | { kind: 'folders'; destinations: { value: string; label: string }[]; onPick: (value: string) => void }
)

/** The pane width each folding action needs (spec 015: the header's own width, not the
 * viewport's), so actions fold from the right end: Flag first, Reply all last; Reply
 * never folds. Fine pointers use 28px buttons; coarse ones 44px, which need more room. */
const FOLDS: Record<FoldSlot, string> = {
  replyAll: 'hidden not-pointer-coarse:@min-[18rem]:inline-flex pointer-coarse:@min-[16rem]:inline-flex',
  forward: 'hidden not-pointer-coarse:@min-[21rem]:inline-flex pointer-coarse:@min-[19rem]:inline-flex',
  archive: 'hidden not-pointer-coarse:@min-[33rem]:inline-flex pointer-coarse:@min-[33rem]:inline-flex',
  delete: 'hidden not-pointer-coarse:@min-[37rem]:inline-flex pointer-coarse:@min-[48rem]:inline-flex',
  flag: 'hidden not-pointer-coarse:@min-[41rem]:inline-flex pointer-coarse:@min-[53rem]:inline-flex',
}

/** Which labels a toolbar button shows when the header has room: Reply's first, once
 * every toolbar action shows, plus the label's own room; then Archive's and Delete's
 * (019 R19), so as the header narrows they go before Reply's. Coarse pointers' 44px
 * buttons need more room. */
type LabelRoom = 'reply' | 'actions'

const LABELLED: Record<LabelRoom, { button: string; text: string }> = {
  reply: {
    button:
      'not-pointer-coarse:@min-[45rem]:w-auto not-pointer-coarse:@min-[45rem]:gap-1.5 not-pointer-coarse:@min-[45rem]:px-2.5 pointer-coarse:@min-[57rem]:w-auto pointer-coarse:@min-[57rem]:gap-1.5 pointer-coarse:@min-[57rem]:px-3',
    text: 'hidden not-pointer-coarse:@min-[45rem]:inline pointer-coarse:@min-[57rem]:inline',
  },
  actions: {
    button:
      'not-pointer-coarse:@min-[56rem]:w-auto not-pointer-coarse:@min-[56rem]:gap-1.5 not-pointer-coarse:@min-[56rem]:px-2.5 pointer-coarse:@min-[68rem]:w-auto pointer-coarse:@min-[68rem]:gap-1.5 pointer-coarse:@min-[68rem]:px-3',
    text: 'hidden not-pointer-coarse:@min-[56rem]:inline pointer-coarse:@min-[68rem]:inline',
  },
}

/** The line between toolbar groups. */
const GROUP_DIVIDER = 'mx-1 h-4 w-px shrink-0 bg-border'

/** Previous/Next and the position fold into More below 28rem with a coarse pointer:
 * Back and four 44px actions fill a phone's header. */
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

/** An envelope address as the header shows it, its name decoded. */
function envelopeAddress(address: EnvelopeAddress): HeaderAddress {
  return { name: address.name ? decodeEncodedWords(address.name) : '', email: address.email }
}

/** The structure headers `lib/reply.ts` reads. */
const REPLY_HEADERS = ['from', 'to', 'cc', 'replyTo', 'subject', 'date', 'messageId', 'references'] as const

/** The shown body: decoded HTML with its embedded images as `data:` URLs, or text. */
type MailBody =
  | {
      kind: 'html'
      html: string
      /** Normalized Content-ID → `data:` URL, for the images that were fetched. */
      cidImages: Map<string, string>
      /** Every Content-ID the HTML references (fetched or not). */
      referenced: Set<string>
    }
  | { kind: 'text'; text: string }
  | { kind: 'none' }

type ViewState =
  | { status: 'loading' }
  | { status: 'done'; structure: MessageStructure; body: MailBody }
  | { status: 'error'; code: ApiErrorCode | undefined; message: string }

/** How long a `blob:` URL opened in a tab stays valid. */
const OPEN_URL_LIFETIME_MS = 60_000

/** Fetches the part `structure` names to show (HTML, else text), decoded with its
 * charset, and for HTML the embedded images it references (research R2, R4). A
 * missing or failing image stays blank. */
async function loadBody(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number | undefined,
  structure: MessageStructure,
  signal: AbortSignal,
): Promise<MailBody> {
  const path = structure.html ?? structure.text
  if (path === undefined) return { kind: 'none' }
  const part = structure.parts.find((candidate) => candidate.path === path)
  const fetched = await fetchMessagePart(accountId, folder, uid, path, uidValidity, { signal })
  const text = decodePartText(fetched.bytes, part?.charset ?? charsetOf(fetched.contentType))
  if (path !== structure.html) return { kind: 'text', text }

  const referenced = findCidReferences(text)
  const cidImages = new Map<string, string>()
  await eachLimited(pickInlineImages(structure.parts, referenced), INLINE_CONCURRENCY, async (image) => {
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, image.path, uidValidity, { signal })
      cidImages.set(normalizeCid(image.contentId ?? ''), await imageDataUrl(bytes, image.type))
    } catch (err) {
      if (signal.aborted) return
      console.warn(`embedded image ${image.path} failed`, err)
    }
  })
  return { kind: 'html', html: text, cidImages, referenced: new Set(referenced) }
}

/** The bytes of a base64 `data:` URL (an embedded image already fetched for display). */
function dataUrlBytes(dataUrl: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(dataUrl.slice(dataUrl.indexOf(',') + 1)), (c) => c.charCodeAt(0))
}

/** Plain text of an HTML body, for quoting when the message has no text part (lists,
 * links and quotes kept as text, specs/021 R2). */
function htmlToText(html: string): string {
  return formattedText(sanitizeMail(html).html)
}

/** A plain-text body with its URLs and addresses as links opening a new tab. */
function PlainTextBody({ text }: { text: string }) {
  const { shown, folded } = useMemo(() => splitTrailingQuote(quoteBlocks(text)), [text])
  const [open, setOpen] = useState(false)
  const font = usePreference('plainTextFont')
  return (
    // 15 px in rem so the text size preference scales it (spec 020 R11).
    <div
      className={cn(
        'max-w-[72ch] text-[0.9375rem] leading-relaxed whitespace-pre-wrap wrap-break-word',
        font === 'monospace' && 'font-mono',
      )}
    >
      {shown.map((block, index) => (
        <QuotedRun key={index} depth={block.depth} text={block.text} />
      ))}
      {folded.length > 0 && (
        <>
          <Button
            type="button"
            variant="secondary"
            size="xs"
            aria-label={open ? 'Hide quoted text' : 'Show quoted text'}
            aria-expanded={open}
            onClick={() => setOpen((was) => !was)}
            className="my-2 block h-4 rounded-full px-2 font-sans tracking-widest pointer-coarse:h-11"
          >
            •••
          </Button>
          {open &&
            folded.map((block, index) => <QuotedRun key={`q${index}`} depth={block.depth} text={block.text} />)}
        </>
      )}
    </div>
  )
}

/** `blocks` split where the trailing quoted history starts (with the "wrote:" line just
 * above it): `folded` is what hides behind "•••". Nothing folds when an answer follows a
 * quote (inline replies). */
function splitTrailingQuote(blocks: QuoteBlock[]): { shown: QuoteBlock[]; folded: QuoteBlock[] } {
  const first = blocks.findIndex(
    (block, index) =>
      block.depth > 0 && blocks.slice(index + 1).every((later) => later.depth > 0 || later.text.trim() === ''),
  )
  if (first === -1) return { shown: blocks, folded: [] }
  const shown = blocks.slice(0, first)
  const folded = blocks.slice(first)
  const before = shown[shown.length - 1]
  if (before !== undefined && before.depth === 0) {
    const lines = before.text.replace(/\n+$/, '').split('\n')
    const last = lines[lines.length - 1]
    if (parseAttribution(last) !== null) {
      const rest = lines.slice(0, -1).join('\n').replace(/\n+$/, '')
      shown[shown.length - 1] = { depth: 0, text: rest }
      folded.unshift({ depth: 0, text: last })
    }
  }
  return { shown, folded }
}

/** One run of lines at `depth`: inside one bar per quote level (specs/021), its links
 * live, and "On …, Bob wrote:" lines read as a compact "Bob · date" header. */
function QuotedRun({ depth, text }: { depth: number; text: string }) {
  const parts = useMemo(() => attributionParts(text), [text])
  let content: ReactNode = (
    <>
      {parts.map((part, index) =>
        part.kind === 'attribution' ? (
          <span key={index} className="block font-sans text-xs text-muted-foreground">
            <span className="font-semibold text-foreground">{part.name}</span> · {part.date}
          </span>
        ) : (
          <LinkedText key={index} pieces={linkify(part.text)} />
        ),
      )}
    </>
  )
  for (let level = 0; level < depth; level++) {
    content = <div className="border-l-2 border-border pl-3 text-muted-foreground">{content}</div>
  }
  // Unquoted text flows in the body itself; quoted runs are blocks of their own.
  return content
}

type RunPart = { kind: 'text'; text: string } | ({ kind: 'attribution' } & Attribution)

/** `text` split into plain text and attribution lines. */
function attributionParts(text: string): RunPart[] {
  const parts: RunPart[] = []
  let pending: string[] = []
  const flush = () => {
    const joined = pending.join('\n').replace(/^\n+|\n+$/g, '')
    if (joined !== '') parts.push({ kind: 'text', text: joined })
    pending = []
  }
  for (const line of text.split('\n')) {
    const attribution = parseAttribution(line)
    if (attribution === null) {
      pending.push(line)
      continue
    }
    flush()
    parts.push({ kind: 'attribution', ...attribution })
  }
  flush()
  return parts
}

function LinkedText({ pieces }: { pieces: ReturnType<typeof linkify> }) {
  return (
    <>
      {pieces.map((piece, index) =>
        piece.kind === 'text' ? (
          <Fragment key={index}>{piece.text}</Fragment>
        ) : (
          <a
            key={index}
            href={piece.href}
            target="_blank"
            rel="noopener noreferrer"
            className="text-primary underline underline-offset-2"
          >
            {piece.text}
          </a>
        ),
      )}
    </>
  )
}

/** A `text/plain` blob type with the part's charset, when it is a plain label. */
function viewBlobType(type: string, charset: string | undefined): string {
  if (type === 'text/plain' && charset && /^[a-z0-9._-]+$/i.test(charset)) return `text/plain;charset=${charset}`
  return type
}

/** The icon for an attachment's type, shown on a neutral tile: the icon alone tells
 * the type. */
function attachmentIcon(mimeType: string, filename: string | null): typeof FileIcon {
  const name = (filename ?? '').toLowerCase()
  if (mimeType === 'application/pdf' || name.endsWith('.pdf')) return FileTextIcon
  if (
    mimeType.includes('zip') ||
    mimeType.includes('compressed') ||
    mimeType.includes('tar') ||
    /\.(zip|rar|7z|tar|gz)$/.test(name)
  ) {
    return FileArchiveIcon
  }
  if (mimeType.startsWith('image/')) return ImageIcon
  if (mimeType.startsWith('text/') || mimeType.includes('word') || mimeType.includes('document')) return FileTextIcon
  return FileIcon
}

/** The message's HTML in a frame without scripts or same-origin: links (forced to
 * `target="_blank"`) open a normal tab through `allow-popups-to-escape-sandbox`. The
 * frame fills the reading column and scrolls inside. Its canvas is transparent: the mail's white sheet
 * ends where the mail ends. The light scheme matches the frame document's (`BASE_STYLE`); a
 * mismatch makes browsers paint an opaque canvas behind the frame. */
function MailFrame({ srcDoc }: { srcDoc: string }) {
  return (
    <iframe
      title="Message content"
      srcDoc={srcDoc}
      sandbox="allow-popups allow-popups-to-escape-sandbox"
      className="h-full w-full border-0 bg-transparent scheme-light"
    />
  )
}

/** Shown when the sanitizer held back remote content. `trustAction` is the slot for
 * "Always from <sender>" (spec 017 T010). */
function RemoteContentBar({ onLoad, trustAction }: { onLoad: () => void; trustAction?: ReactNode }) {
  return (
    <Notice
      tone="neutral"
      className="mx-3 mt-3 py-2"
      action={
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
          <Button type="button" variant="outline" size="xs" onClick={onLoad}>
            Load images
          </Button>
          {trustAction}
        </div>
      }
    >
      Remote images hidden.
    </Notice>
  )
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
  listSelecting = false,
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
  const reportUidValidityChanged = useEffectEvent(() => onUidValidityChanged?.())
  const [showRaw, setShowRaw] = useState(false)
  // The whole message as text for "View raw source", fetched only when asked.
  const [raw, setRaw] = useState<{ key: string; text: string | null; failed: boolean } | null>(null)
  // The message whose remote content the user chose to load ("Load images", or
  // "Always from" once saved); a trusted sender's mail loads it at once (017 FR-008).
  const [remoteFor, setRemoteFor] = useState<string | null>(null)
  const trustedSenders = useTrustedSenders()
  const sender = state.status === 'done' ? senderAddress(state.structure.headers.from) : null
  const senderTrusted = isTrusted(trustedSenders.state, sender)
  // Remote images "always" (spec 020 R11) loads them for every sender, as "Load images" does.
  const remoteImages = usePreference('remoteImages')
  const confirmDelete = usePreference('confirmDelete')
  const undoSeconds = usePreference('undoSeconds')
  const allowRemote = remoteImages === 'always' || (remoteFor !== null && remoteFor === openKey) || senderTrusted
  // The message whose "Always from" is being saved.
  const [trustingFor, setTrustingFor] = useState<string | null>(null)
  const [actionPending, setActionPending] = useState(false)
  const [copyDialogOpen, setCopyDialogOpen] = useState(false)
  const [permanentDeleteOpen, setPermanentDeleteOpen] = useState(false)
  // Delete waiting on "Delete message?" (confirm delete "always", spec 020 R11).
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)
  const [permanentDeletePending, setPermanentDeletePending] = useState(false)
  const [permanentDeleteError, setPermanentDeleteError] = useState<string | null>(null)
  // The message whose archive/delete is in flight: its own move answers a live
  // "removed" for it, so `gone` is not shown meanwhile (F10).
  const [movingKey, setMovingKey] = useState<string | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  // Back is for the one-pane layout only (below 1024 px, spec 015; or the reading pane
  // off, spec 020 R11).
  const layoutMode = useLayoutMode()
  const singlePane = useSinglePane()
  const clock = useClock()
  const showBack = onBack !== undefined && singlePane
  // Phones get the compact header (019 R15): the mail keeps most of the screen.
  const compact = layoutMode === 'phone'
  // The toolbar's folding buttons, and which of them the container query hid when
  // More last opened: More lists those instead.
  const foldingRefs = useRef(new Map<string, HTMLElement>())
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set())
  // Flag/Unflag's result for a message, until another message opens.
  const [flagOverride, setFlagOverride] = useState<{ key: string; flagged: boolean } | null>(null)
  // The same for Previous/Next.
  const navProbeRef = useRef<HTMLDivElement>(null)
  const [navFolded, setNavFolded] = useState(false)

  // Results go to the bottom message (spec 014). The pane's last message, and its
  // Undo, close when the pane unmounts (the mailbox remounts per account).
  const notify = useNotify()
  // Z pressed while a move is in flight undoes it once its reply arrives (R14).
  const undoKey = useUndoKey()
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
    setRaw(null)
    setRemoteFor(null)
    setActionPending(false)
    setCopyDialogOpen(false)
    setPermanentDeleteOpen(false)
    setPermanentDeletePending(false)
    setPermanentDeleteError(null)
    setConfirmDeleteOpen(false)

    if (uid === null || folder === null) return
    const requestFolder = folder
    const requestUid = uid
    const key = rowKey(requestFolder, requestUid)

    const controller = new AbortController()
    const signal = controller.signal
    abortRef.current = controller
    setBody({ key, view: { status: 'loading' } })

    async function run() {
      try {
        const structure = await fetchStructure(accountId, requestFolder, requestUid, uidValidity, { signal })
        if (signal.aborted) return
        // The message exists: App marks it read.
        reportLoaded(requestFolder, requestUid)
        const mailBody = await loadBody(accountId, requestFolder, requestUid, uidValidity, structure, signal)
        if (signal.aborted) return
        setBody({ key, view: { status: 'done', structure, body: mailBody } })
      } catch (err) {
        if (signal.aborted) return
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
        if (isUidValidityChanged(err)) reportUidValidityChanged()
      }
    }

    void run()

    return () => {
      controller.abort()
    }
  }, [accountId, folder, uid, uidValidity])

  // The sanitized document for the frame (and Print); "Load images" re-sanitizes the
  // same HTML with remote content allowed, without refetching.
  const htmlBody = state.status === 'done' && state.body.kind === 'html' ? state.body : null
  const sanitized = useMemo(() => {
    if (htmlBody === null) return null
    const result = sanitizeMail(htmlBody.html, { allowRemote, cidImages: htmlBody.cidImages })
    // Trailing quoted history folds behind "•••" (owner 2026-10-26).
    const html = foldQuotedHtml(result.html)
    return { blockedCount: result.blockedCount, document: buildMailDocument(html, { remote: allowRemote }) }
  }, [htmlBody, allowRemote])

  // Here, above the early returns, as hooks must be. `ready` is exactly the render that
  // shows the toolbar with Reply enabled, so the handlers below never run for a render
  // that returned early.
  useImperativeHandle(ref, () => {
    const ready = state.status === 'done' && openKey !== null && !(gone && movingKey !== openKey)
    // The toolbar's message group: shown once a message is open and no rows are ticked.
    const acts = openKey !== null && !(gone && movingKey !== openKey) && !listSelecting && !actionPending
    return {
      reply: () => {
        if (ready) void handleReply('reply')
      },
      replyAll: () => {
        if (ready) void handleReply('replyAll')
      },
      forward: () => {
        if (ready) void handleForward()
      },
      archive: () => {
        if (acts) void handleArchiveToggle()
      },
      delete: () => {
        if (acts) requestDelete()
      },
      markUnread: () => {
        if (acts && !folderIgnoresReadState(folder ?? '', folders)) void handleMarkUnread()
      },
    }
  })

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

  if (missing !== undefined && (uid === null || folder === null)) {
    return (
      <div role="status" className="flex flex-col items-start gap-1 p-3 text-sm text-muted-foreground">
        <span>{missing}</span>
        {onBackToList && (
          <Button type="button" variant="link" size="sm" onClick={onBackToList} className="h-auto p-0">
            Back to the list
          </Button>
        )}
      </div>
    )
  }

  if (uid === null || folder === null) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-muted-foreground">
        <MailIcon aria-hidden className="size-9" strokeWidth={1.5} />
        <p className="text-sm">No message selected</p>
      </div>
    )
  }

  // The header/toolbar below renders regardless of `state.status` — it only needs
  // `folder`/`uid` (always non-null here) and `envelope` (already fetched by
  // `message-list.tsx` before this component ever mounts), not the raw body fetch
  // this effect is doing. Previously the whole pane — toolbar included — was
  // replaced by a skeleton/error block while that fetch was in flight, which hid
  // Reply/Archive/Delete/Previous/Next for no reason tied to their own readiness.
  const currentFolder = folder as string
  const currentUid = uid as number

  const headers = state.status === 'done' ? state.structure.headers : null
  const subject = envelope?.subject || headers?.subject || '(no subject)'
  const from = envelope ? formatAddressListWithEmail(envelope.from) : (headers?.from ?? '(unknown sender)')
  const to = envelope ? formatAddressListWithEmail(envelope.to) : headers?.to
  const rawDate = envelope?.date ?? headers?.date ?? ''
  // formatFullDate returns unparseable input unchanged.
  const dateLabel = rawDate ? formatFullDate(rawDate, undefined, clock) : ''
  const headerFrom = envelope ? envelope.from.map(envelopeAddress) : headers ? parseAddressList(headers.from) : null
  const headerTo = envelope ? envelope.to.map(envelopeAddress) : parseAddressList(headers?.to)
  const headerCc = envelope ? (envelope.cc ?? []).map(envelopeAddress) : parseAddressList(headers?.cc)
  const attachments =
    state.status === 'done'
      ? listedAttachments(state.structure, state.body.kind === 'html' ? state.body.referenced : new Set())
      : []
  // Not while the trusted list is still loading, so a trusted sender's mail doesn't
  // flash the bar.
  const showRemoteBar =
    sanitized !== null &&
    sanitized.blockedCount > 0 &&
    !allowRemote &&
    !(sender !== null && trustedSenders.state.status === 'loading')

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
    const undoable = undoKey?.startUndoable()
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
      text: describeMove(move.kind, move.destFolder),
      startedAt,
      action: move.newUid === null ? undefined : { label: 'Undo', onAction: () => undoMove(move) },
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
      onMessageRestored?.(move.sourceFolder, move.uid, restored.newUid, restored.uidValidity)
      onFoldersChanged?.()
    } catch (err) {
      // Retry only while the message can still be at `newUid`.
      const retry = isUndoTargetGone(err) ? undefined : () => undoMove(move)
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

  /** Delete (to Trash): asks first with confirm delete "always". */
  function requestDelete() {
    if (!specialFolders?.trash) return
    if (confirmDelete === 'always') {
      setConfirmDeleteOpen(true)
      return
    }
    void handleDelete()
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

  /** The original's text for quoting: the text body (fetched now when HTML is
   * shown), else the HTML's text. Null while loading or with no body. */
  async function originalText(): Promise<string | null> {
    if (state.status !== 'done' || folder === null || uid === null) return null
    const { structure, body } = state
    if (body.kind === 'text') return body.text
    if (body.kind === 'none') return null
    const textPath = structure.text
    if (textPath !== undefined) {
      try {
        const fetched = await fetchMessagePart(accountId, folder, uid, textPath, uidValidity)
        const part = structure.parts.find((candidate) => candidate.path === textPath)
        return decodePartText(fetched.bytes, part?.charset ?? charsetOf(fetched.contentType))
      } catch (err) {
        console.warn(`quote: could not fetch text part ${textPath}`, err)
      }
    }
    return htmlToText(body.html)
  }

  /** The original's headers for `lib/reply.ts`: the 017 structure headers, with the
   * list envelope filling what they lack. */
  function replyOriginal(): ReplyOriginal {
    const fromEnvelope: ReplyOriginal = envelope
      ? {
          from: formatAddressListWithEmail(envelope.from),
          to: formatAddressListWithEmail(envelope.to),
          cc: envelope.cc && envelope.cc.length > 0 ? formatAddressListWithEmail(envelope.cc) : undefined,
          subject: decodeEncodedWords(envelope.subject),
          date: envelope.date,
        }
      : {}
    const merged: ReplyOriginal = { ...fromEnvelope }
    for (const name of REPLY_HEADERS) {
      const value = headers?.[name]
      if (value) merged[name] = value
    }
    return merged
  }

  /** The thread headers and the 012 identity of the open message, for `action`. Without
   * the folder's UIDVALIDITY the original isn't named (nothing to mark). */
  function threadValues(original: ReplyOriginal, action: OriginAction): ComposeInitialValues {
    return {
      ...conversationReferences(original),
      origin: uidValidity === undefined ? undefined : { folder: currentFolder, uid: currentUid, uidValidity, action },
    }
  }

  /** The HTML original for formatted compose to quote (specs/021 R3) with `header` above
   * it, and its shown embedded pictures as files to send inline; null for a text body. */
  async function htmlQuote(header: string): Promise<ComposeQuote | null> {
    if (state.status !== 'done' || state.body.kind !== 'html') return null
    const { body, structure } = state
    const inlineFiles: ComposeQuote['inlineFiles'] = []
    for (const part of structure.parts) {
      if (part.role !== 'inline' || !part.contentId) continue
      const dataUrl = body.cidImages.get(normalizeCid(part.contentId))
      if (dataUrl === undefined) continue
      try {
        inlineFiles.push({ file: new File([dataUrlBytes(dataUrl)], attachmentName(part), { type: part.type }), contentId: part.contentId })
      } catch (err) {
        console.warn(`quote: could not include embedded image ${part.path}`, err)
      }
    }
    return { html: body.html, allowRemote, cidImages: body.cidImages, header, inlineFiles }
  }

  /** Reply and Reply all (specs/018 R3/R4): recipients from `lib/reply.ts`, the
   * attribution line in the browser's locale and time zone, the text quoted. */
  async function handleReply(mode: ReplyMode) {
    const original = replyOriginal()
    const { to: replyTo, cc } = replyRecipients(original, mode, ownAddresses)
    const text = await originalText()
    const attribution = attributionLine(original.date, original.from, undefined, undefined, clock)
    const quoted =
      text === null
        ? ''
        : `\n\n${attribution}\n${text
            .split(/\r?\n/)
            .map((line) => `> ${line}`)
            .join('\n')}`
    const quote = await htmlQuote(attribution)
    onReply?.({
      to: formatAddressList(replyTo),
      cc: cc.length > 0 ? formatAddressList(cc) : undefined,
      subject: replySubject(original.subject),
      body: quoted,
      ...(quote ? { quote } : {}),
      ...threadValues(original, 'reply'),
    })
  }

  /** Forward (FR-003/FR-004): the forward header block, the original text, and each
   * listed attachment fetched by its part path, repackaged as `File`s for
   * `ComposeView`'s attachments (research R6). An attachment that fails to fetch is
   * left out; one warning covers the forward. */
  async function handleForward() {
    if (state.status !== 'done' || folder === null || uid === null) return

    const original = replyOriginal()
    const startedAt = Date.now()
    const originalBody = (await originalText()) ?? ''
    const header = forwardHeaderBlock(original)
    const body = `\n\n${header}\n\n${originalBody}`
    const quote = await htmlQuote(header)

    const files: File[] = []
    const missing: string[] = []
    for (const part of attachments) {
      const name = attachmentName(part)
      try {
        const { bytes } = await fetchMessagePart(accountId, folder, uid, part.path, uidValidity)
        files.push(new File([bytes], name, { type: part.type }))
      } catch (err) {
        console.warn(`forward: could not fetch attachment ${part.path}`, err)
        missing.push(name)
      }
    }

    onReply?.({
      subject: forwardSubject(original.subject),
      body,
      attachments: files,
      ...(quote ? { quote } : {}),
      ...threadValues(original, 'forward'),
    })
    if (missing.length > 0) {
      report({
        tone: 'warning',
        text: missing.length === 1 ? `Couldn't include "${missing[0]}"` : `Couldn't include ${missing.length} attachments`,
        startedAt,
      })
    }
  }

  /** Forward as attachment (specs/018 R5): the server attaches the original whole, so
   * nothing is fetched here; compose starts empty but for the subject. */
  function handleForwardAsAttachment() {
    if (state.status !== 'done' || uidValidity === undefined) return
    const original = replyOriginal()
    onReply?.({
      subject: forwardSubject(original.subject),
      body: '',
      ...threadValues(original, 'forward'),
      attachOriginal: {
        folder: currentFolder,
        uid: currentUid,
        uidValidity,
        filename: `${original.subject?.trim() || 'message'}.eml`,
      },
    })
  }

  /** Download (FR-005): the whole message, through `downloadAuthorizedFile` (a bare
   * `<a href download>` can't carry the `Authorization` header). */
  async function handleDownload() {
    if (folder === null || uid === null) return
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(
        messagePartUrl(accountId, folder, uid, '', uidValidity),
        `${decodeEncodedWords(subject) || 'message'}.eml`,
      )
    } catch (err) {
      console.warn('download message failed', err)
      report({ tone: 'danger', text: "Couldn't download this message", startedAt })
    }
  }

  /** Saves one attachment: fetches only its part. */
  async function handleAttachmentSave(part: MessagePart) {
    if (folder === null || uid === null) return
    const name = attachmentName(part)
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(messagePartUrl(accountId, folder, uid, part.path, uidValidity), name)
    } catch (err) {
      console.warn(`download attachment ${part.path} failed`, err)
      report({ tone: 'danger', text: `Couldn't download "${name}"`, startedAt })
    }
  }

  /** Opens one attachment in a new tab when its type can't run as Imapio, else saves
   * it (research R6b). The tab opens on the click (no pop-up block) and is pointed at
   * a `blob:` carrying the safe type, never the part's own. */
  async function handleAttachmentOpen(part: MessagePart) {
    const type = viewableType(part.type)
    if (type === null || folder === null || uid === null) return handleAttachmentSave(part)
    const tab = window.open('', '_blank')
    if (tab === null) return handleAttachmentSave(part)
    tab.opener = null
    const name = attachmentName(part)
    const startedAt = Date.now()
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, part.path, uidValidity)
      const url = URL.createObjectURL(new Blob([bytes], { type: viewBlobType(type, part.charset) }))
      tab.location.href = url
      setTimeout(() => URL.revokeObjectURL(url), OPEN_URL_LIFETIME_MS)
    } catch (err) {
      tab.close()
      console.warn(`open attachment ${part.path} failed`, err)
      report({ tone: 'danger', text: `Couldn't open "${name}"`, startedAt })
    }
  }

  /** "View raw source": fetches the whole message once per opening. */
  async function handleTrustSender(address: string) {
    const key = currentKey
    setTrustingFor(key)
    try {
      await trustedSenders.trust(address)
      setRemoteFor(key)
    } catch (err) {
      console.warn('Saving trusted sender failed', err)
      report({ tone: 'danger', text: "Couldn't save" })
    } finally {
      setTrustingFor((trusting) => (trusting === key ? null : trusting))
    }
  }

  async function handleViewRaw() {
    setShowRaw(true)
    if (folder === null || uid === null || raw?.key === currentKey) return
    const key = currentKey
    setRaw({ key, text: null, failed: false })
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, '', uidValidity)
      setRaw((current) => (current?.key === key ? { key, text: decodePartText(bytes, undefined), failed: false } : current))
    } catch (err) {
      console.warn('raw source failed', err)
      setRaw((current) => (current?.key === key ? { key, text: null, failed: true } : current))
    }
  }

  /** Print (FR-006, F7): writes only this message (never the app shell) into a hidden
   * iframe in this page and prints that frame, so no pop-up is needed. The frame is
   * removed after printing. Header text goes in through `textContent`, never
   * `innerHTML`; an HTML body gets the same sanitized document and sandboxed frame
   * as on screen. */
  function handlePrint() {
    if (state.status !== 'done') return
    const shown = state.body
    const mailDocument = sanitized?.document ?? null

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
      if (attachments.length === 0) return
      const h2 = doc.createElement('h2')
      h2.textContent = 'Attachments'
      doc.body.appendChild(h2)
      const ul = doc.createElement('ul')
      for (const part of attachments) {
        const li = doc.createElement('li')
        li.textContent = `${attachmentName(part)} (${formatBytes(approxDecodedSize(part))})`
        ul.appendChild(li)
      }
      doc.body.appendChild(ul)
    }

    function finishAndPrint() {
      appendAttachmentListing()
      win.focus()
      win.print()
    }

    if (mailDocument !== null) {
      const body = doc.createElement('iframe')
      body.setAttribute('sandbox', 'allow-popups allow-popups-to-escape-sandbox')
      body.style.width = '100%'
      body.style.border = '0'
      // Print once the sanitized HTML has loaded, not before.
      body.addEventListener('load', finishAndPrint, { once: true })
      doc.body.appendChild(body)
      body.srcdoc = mailDocument
    } else {
      const pre = doc.createElement('pre')
      pre.style.whiteSpace = 'pre-wrap'
      pre.style.fontFamily = 'inherit'
      pre.textContent = shown.kind === 'text' ? shown.text : ''
      doc.body.appendChild(pre)
      finishAndPrint()
    }
  }

  const loaded = state.status === 'done'
  const moveDestinations = (folders ?? [])
    .filter((candidate) => candidate.name !== currentFolder && !isComposeOnlyFolder(candidate))
    .map((candidate) => ({
      value: candidate.name,
      label: folderDisplayName(candidate.name, folderRole(candidate.name, candidate.attributes)),
    }))
  const command = (
    id: string,
    label: string,
    icon: ReactNode,
    onSelect: () => void,
    options: { disabled?: boolean; fold?: FoldSlot; destructive?: boolean; labelled?: LabelRoom } = {},
  ): PaneAction => ({ kind: 'command', id, label, icon, onSelect, ...options })

  const moveAction: PaneAction | null =
    moveDestinations.length > 0
      ? {
          kind: 'folders',
          id: 'move',
          label: 'Move',
          icon: <FolderInputIcon />,
          disabled: actionPending,
          destinations: moveDestinations,
          onPick: (destFolder) => void moveOpenMessage(destFolder, 'moved'),
        }
      : null

  // The toolbar, in groups, left to right (019 R14). `fold` actions move into the top of
  // More as the header narrows, from the right end; Reply stays. While rows are ticked
  // in the list only the reply group shows, unfolded, since More is gone (019 R12).
  const replyGroup: PaneAction[] = [
    command('reply', 'Reply', <ReplyIcon />, () => void handleReply('reply'), { disabled: !loaded, labelled: 'reply' }),
    command('replyAll', 'Reply all', <ReplyAllIcon />, () => void handleReply('replyAll'), {
      disabled: !loaded,
      fold: 'replyAll',
    }),
    command('forward', 'Forward', <ForwardIcon />, () => void handleForward(), { disabled: !loaded, fold: 'forward' }),
  ]
  const messageGroup: PaneAction[] = [
    specialFolders?.archive
      ? command(
          'archive',
          isViewingArchive ? 'Unarchive' : 'Archive',
          isViewingArchive ? <ArchiveRestoreIcon /> : <ArchiveIcon />,
          () => void handleArchiveToggle(),
          { disabled: actionPending, fold: 'archive', labelled: 'actions' },
        )
      : null,
    specialFolders?.trash
      ? command('delete', 'Delete', <Trash2Icon />, requestDelete, {
          disabled: actionPending,
          fold: 'delete',
          labelled: 'actions',
        })
      : null,
    command('flag', flagged ? 'Unflag' : 'Flag', flagged ? <FlagOffIcon /> : <FlagIcon />, () => void handleToggleFlag(), {
      disabled: actionPending,
      fold: 'flag',
    }),
  ].filter((action) => action !== null)
  const toolbarGroups: PaneAction[][] = listSelecting
    ? [replyGroup.map((action) => ({ ...action, fold: undefined }))]
    : [replyGroup, messageGroup]
  const toolbarActions = toolbarGroups.flat()
  // Always in More; Move and Copy to folder first, side by side (spec 020 R13).
  const copyAction = command('copy', 'Copy to folder', <CopyIcon />, () => setCopyDialogOpen(true))
  const menuGroups: PaneAction[][] = [
    moveAction ? [moveAction, copyAction] : [copyAction],
    [
      command('forwardAttachment', 'Forward as attachment', <PaperclipIcon />, handleForwardAsAttachment, {
        disabled: !loaded || uidValidity === undefined,
      }),
      ...(showsReadState
        ? [command('markUnread', 'Mark unread', <MailIcon />, () => void handleMarkUnread(), { disabled: actionPending })]
        : []),
    ],
    [
      command('download', 'Download', <DownloadIcon />, () => void handleDownload(), { disabled: !loaded }),
      command('print', 'Print', <PrinterIcon />, handlePrint, { disabled: !loaded }),
      command('raw', 'View raw source', <FileCodeIcon />, () => void handleViewRaw()),
    ],
    ...(isViewingTrash
      ? [
          [
            command('permanentDelete', 'Permanently delete', <Trash2Icon />, () => setPermanentDeleteOpen(true), {
              destructive: true,
            }),
          ],
        ]
      : []),
  ]
  const foldedActions = toolbarActions.filter((action) => folded.has(action.id))

  /** Keeps a folding button's element, to tell when the container query hid it. */
  function foldingRef(action: PaneAction) {
    if (action.fold === undefined) return undefined
    return (element: HTMLElement | null) => {
      if (element) foldingRefs.current.set(action.id, element)
      else foldingRefs.current.delete(action.id)
    }
  }

  function actionButton(action: PaneAction) {
    const className = action.fold ? FOLDS[action.fold] : undefined
    if (action.kind === 'command') {
      return (
        <ToolbarIconButton
          key={action.id}
          label={action.label}
          onClick={action.onSelect}
          disabled={action.disabled}
          className={className}
          buttonRef={foldingRef(action)}
          labelled={action.labelled}
        >
          {action.icon}
        </ToolbarIconButton>
      )
    }
    return (
      <DropdownMenu key={action.id}>
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button
                    ref={foldingRef(action)}
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={action.label}
                    disabled={action.disabled}
                    className={className}
                  />
                }
              />
            }
          >
            {action.icon}
          </TooltipTrigger>
          <TooltipContent>{action.label}</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto max-w-72">
          {destinationItems(action)}
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  function destinationItems(action: Extract<PaneAction, { kind: 'folders' }>) {
    return action.destinations.map((destination) => (
      <DropdownMenuItem
        key={destination.value}
        title={destination.value}
        onClick={() => action.onPick(destination.value)}
      >
        <span className="truncate">{destination.label}</span>
      </DropdownMenuItem>
    ))
  }

  function actionItem(action: PaneAction) {
    if (action.kind === 'folders') {
      return (
        <DropdownMenuSub key={action.id}>
          <DropdownMenuSubTrigger disabled={action.disabled}>
            {action.icon}
            {action.label}
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent className="max-w-72">{destinationItems(action)}</DropdownMenuSubContent>
        </DropdownMenuSub>
      )
    }
    return (
      <DropdownMenuItem
        key={action.id}
        variant={action.destructive ? 'destructive' : 'default'}
        onClick={action.onSelect}
        disabled={action.disabled}
      >
        {action.icon}
        {action.label}
      </DropdownMenuItem>
    )
  }

  /** The line before a group, shown while the group's first button is. */
  function groupDivider(group: PaneAction[]) {
    const first = group[0]
    if (first === undefined) return null
    return <span aria-hidden="true" className={cn(GROUP_DIVIDER, first.fold && FOLDS[first.fold])} />
  }

  return (
    <div className="flex h-full min-w-0 flex-col overflow-auto">
      <div className={READING_COLUMN}>
        {/* The container the toolbar folds by: the pane's own width, not the viewport's. */}
        <div className={cn('@container flex flex-col gap-1 border-b', compact ? 'px-3 pt-1 pb-2' : 'p-3')}>
          {/* Navigation on the left (Back, Previous, "N of M", Next), actions pushed right. */}
          <div className="flex items-center gap-2">
            <div className="flex min-w-0 items-center gap-0.5">
              {showBack && (
                <ToolbarIconButton label="Back" onClick={onBack}>
                  <ArrowLeftIcon />
                </ToolbarIconButton>
              )}
              <div
                ref={navProbeRef}
                className={cn('flex shrink-0 items-center gap-0.5', !listSelecting && NAV_FOLDS)}
              >
                <ToolbarIconButton label="Previous message" onClick={onPrevious} disabled={!hasPrevious}>
                  <ChevronLeftIcon />
                </ToolbarIconButton>
                {positionLabel && (
                  <span className="px-0.5 text-xs whitespace-nowrap text-muted-foreground tabular-nums">
                    {positionLabel}
                  </span>
                )}
                <ToolbarIconButton label="Next message" onClick={onNext} disabled={!hasNext}>
                  <ChevronRightIcon />
                </ToolbarIconButton>
              </div>
            </div>
            <div role="toolbar" aria-label="Message actions" className="ml-auto flex shrink-0 items-center gap-0.5">
              {toolbarGroups.map((group, index) => (
                <Fragment key={group[0]?.id ?? index}>
                  {index > 0 && groupDivider(group)}
                  {group.map(actionButton)}
                </Fragment>
              ))}
              {/* Before More while the whole reply group shows. */}
              {!listSelecting && <span aria-hidden="true" className={cn(GROUP_DIVIDER, FOLDS.forward)} />}
              {!listSelecting && (
                <DropdownMenu
                  onOpenChange={(open) => {
                    if (!open) return
                    const hidden = new Set<string>()
                    for (const [id, element] of foldingRefs.current) if (isHidden(element)) hidden.add(id)
                    setFolded(hidden)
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
                    {foldedActions.length > 0 && (
                      <>
                        {foldedActions.map(actionItem)}
                        <DropdownMenuSeparator />
                      </>
                    )}
                    {menuGroups.map((group, index) => (
                      <Fragment key={group[0].id}>
                        {index > 0 && <DropdownMenuSeparator />}
                        {group.map(actionItem)}
                      </Fragment>
                    ))}
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </div>
          </div>
          <MessageHeader
            key={currentKey}
            subject={subject}
            from={headerFrom}
            to={headerTo}
            cc={headerCc}
            date={rawDate}
            ownAddresses={ownAddresses}
            compact={compact}
          />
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
            {showRemoteBar && (
              <RemoteContentBar
                onLoad={() => setRemoteFor(currentKey)}
                trustAction={
                  sender !== null && (
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      className="max-w-56"
                      disabled={trustingFor === currentKey}
                      onClick={() => void handleTrustSender(sender)}
                    >
                      <span className="truncate">{`Always from ${sender}`}</span>
                    </Button>
                  )
                }
              />
            )}
            {/* HTML fills the column and scrolls in its frame, whose 8px body padding plus
                `px-1` lines its text up with the header's; text keeps its height so the pane
                scrolls instead of the text running under the attachments. */}
            <div className={cn('flex-1', state.body.kind === 'html' && sanitized !== null ? 'min-h-0 p-1' : 'p-3')}>
              {state.body.kind === 'html' && sanitized !== null ? (
                <MailFrame srcDoc={sanitized.document} />
              ) : state.body.kind === 'text' ? (
                <PlainTextBody text={state.body.text} />
              ) : attachments.length > 0 ? null : (
                <p className="text-sm text-muted-foreground">No content</p>
              )}
            </div>

            {attachments.length > 0 && (
              <div className="flex flex-col gap-1.5 border-t p-3">
                <h2 className="text-xs font-medium text-muted-foreground">
                  {attachments.length} attachment{attachments.length > 1 ? 's' : ''}
                </h2>
                <ul className="flex flex-wrap gap-2">
                  {attachments.map((part) => {
                    const Icon = attachmentIcon(part.type, part.filename ?? null)
                    const name = attachmentName(part)
                    // Safe types open in a tab (with a separate Download); the rest download.
                    const opens = viewableType(part.type) !== null
                    return (
                      <li
                        key={part.path}
                        className="flex w-56 items-center rounded-lg border bg-muted/40 hover:bg-muted/70"
                      >
                        {/* Buttons, not links: the part URL needs the `Authorization`
                            header (see `downloadAuthorizedFile` in lib/api.ts). */}
                        <button
                          type="button"
                          onClick={() => void (opens ? handleAttachmentOpen(part) : handleAttachmentSave(part))}
                          aria-label={opens ? `Open ${name}` : `Download ${name}`}
                          className="flex min-w-0 flex-1 items-center gap-2.5 p-2 text-left"
                        >
                          <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-foreground">
                            <Icon className="size-4" aria-hidden="true" />
                          </span>
                          <span className="flex min-w-0 flex-1 flex-col">
                            <span className="truncate text-sm font-medium text-foreground">{name}</span>
                            <span className="text-xs text-muted-foreground">
                              {formatBytes(approxDecodedSize(part))}
                            </span>
                          </span>
                          {!opens && (
                            <DownloadIcon className="size-3.5 shrink-0 text-muted-foreground/70" aria-hidden="true" />
                          )}
                        </button>
                        {opens && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label={`Download ${name}`}
                            onClick={() => void handleAttachmentSave(part)}
                            className="mr-1.5 text-muted-foreground"
                          >
                            <DownloadIcon />
                          </Button>
                        )}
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
                {raw?.key === currentKey && raw.text !== null ? (
                  <pre className="max-h-96 overflow-auto p-3 text-xs whitespace-pre-wrap wrap-break-word">{raw.text}</pre>
                ) : raw?.key === currentKey && raw.failed ? (
                  <p role="alert" className="p-3 text-sm text-destructive">
                    Couldn&apos;t load the source
                  </p>
                ) : (
                  <div role="status" className="p-3">
                    <span className="sr-only">Loading source…</span>
                    <Skeleton className="h-3 w-2/3" />
                  </div>
                )}
              </div>
            )}
          </>
        )}
      </div>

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
