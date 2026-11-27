/**
 * `ComposeView` is the compose form: formatted (specs/021, the lazily loaded
 * `compose/rich-editor`, sending HTML plus its `html-to-text` alternative) or plain text
 * when the person chose that (`composeFormat`), rendered as a full pane in the mailbox's main content area — the same slot
 * `MessageView` occupies when a message is open — rather than a modal dialog, so
 * composing feels like reading: one page, not a popup on top of one. Submitting calls
 * `useSendMessage`'s `send()`. Outcomes: sent and
 * partially sent are bottom messages, as are send failures (the draft stays open); a
 * full send closes compose;
 * `send_rejected` (every recipient refused) and `invalid_request` stay inline, where the
 * user fixes the fields. `smtp_not_configured` offers the account's settings.
 *
 * Reply/Reply-All/Forward pre-fill:
 * `initialValues` seeds `to`/`cc`/`subject`/`body`/`attachments` when opened from
 * `message-view.tsx`'s Reply/Reply-All/Forward buttons — `App.tsx` keys `ComposeView`
 * by a fresh compose id per compose/reply/forward action, so this only needs to read
 * `initialValues` once via lazy `useState` initialization, not react to it changing
 * post-mount. `onDirtyChange` reports whether the draft differs from those values, so
 * App can ask before navigating away from it. The header's Close asks "Save draft?"
 * through App, whose Save calls this instance's `saveDraft` handle.
 */
import { Suspense, lazy, useCallback, useEffect, useEffectEvent, useId, useImperativeHandle, useMemo, useRef, useState, type Ref } from 'react'
import type { Editor } from '@tiptap/react'
import { useNavigate } from 'react-router'
import {
  FileArchiveIcon,
  FileIcon,
  FileTextIcon,
  ImageIcon,
  MailIcon,
  PaperclipIcon,
  SignatureIcon,
  SaveIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ActionMenu } from '@/components/action-menu'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Label } from '@/components/ui/label'
import { Notice } from '@/components/ui/notice'
import { Textarea } from '@/components/ui/textarea'
import { useNotify } from '@/context/notify-context'
import { getLanguage, useT, type Translate, type TranslationKey } from '@/i18n'
import { usePreference } from '@/hooks/use-preference'
import { useSendMessage } from '@/hooks/use-send-message'
import { useScheduleMessage } from '@/hooks/use-schedule-message'
import { useClock } from '@/hooks/use-clock'
import { useOfflineReason } from '@/context/connection-context'
import { SendButton } from '@/components/compose/send-button'
import { formatSendTime } from '@/lib/format-date'
import { useCorrespondents } from '@/hooks/use-correspondents'
import { useContacts, withContactsFirst } from '@/hooks/use-contacts'
import { AddressField } from '@/components/compose/address-field'
import type { ComposeChrome } from '@/components/compose/compose-window'
import { useDraftAutosave, type DraftAttachmentItem, type DraftContent } from '@/hooks/use-draft-autosave'
import { cancelScheduled, deleteDraft, type ApiError, type OutgoingComposeMessage } from '@/lib/api'
import type { MessageOrigin, MessageRef, Signature } from '@/lib/api-types'
import { htmlToText, SIGNATURE_CLASS } from '@/lib/html-to-text'
import { dataUrlBytes } from '@/lib/mime'
import { plainToHtml } from '@/lib/plain-to-html'
import { EditorBoundary } from '@/components/compose/editor-boundary'
import { quoteForSending } from '@/lib/sanitize-mail'
import {
  QUOTE_CLASS,
  QUOTE_PLACEHOLDER_ATTR,
  QuoteContext,
  type QuotedOriginal,
} from '@/components/compose/quote-context'

const RichEditor = lazy(() => import('@/components/compose/rich-editor'))

/** Reply/Reply-All/Forward pre-fill seed —
 * `message-view.tsx` builds this from the open message's envelope/decoded text
 * body/attachments and passes it through `App.tsx`. `cc` is Reply-All-only (Reply and
 * Forward leave it unset); `attachments` is Forward-only, seeded from the original
 * message's attachments fetched client-side — Reply/Reply-All leave it unset (empty
 * draft attachments, as before). */
export interface ComposeInitialValues {
  to?: string
  cc?: string
  /** A reopened draft's Bcc. */
  bcc?: string
  subject?: string
  body?: string
  attachments?: File[]
  /** Thread headers of a reply or forward: sent and saved with the draft. */
  inReplyTo?: string
  references?: string[]
  /** The message this compose answers or forwards: sent with Send only, never with
   * Save draft. */
  origin?: MessageOrigin
  /** Forward as attachment: the original, attached server-side (never downloaded).
   * Shown as a chip named `filename`; removing the chip drops it. */
  attachOriginal?: OriginalAttachment
  /** Which button on `origin`'s message opened this compose: that message and button open
   * it only once. */
  openedAs?: 'reply' | 'replyAll' | 'forward' | 'forwardAttachment'
  /** The original to quote in formatted compose, folded (specs/021 R3; a plain-text one
   * since specs/022); `body` keeps the plain-text quote for plain compose. */
  quote?: ComposeQuote
  /** A reopened draft's formatted body, with the quote placeholder where its quote was. */
  html?: string
  /** The draft this compose reopens: saves replace it, and its attachments stay by path. */
  draft?: { uid: number; folder: string; kept: DraftAttachmentItem[] }
}

/** A reply's or forward's original: HTML shown framed and sent as `blockquote.imapio-quote`;
 * plain text (`text`) sent as the editor HTML its plain-text quote makes. */
export interface ComposeQuote extends QuotedOriginal {
  /** The attribution line (reply) or forward header block, written above the quote. */
  header: string
  /** The original's embedded pictures the quote references, sent as inline parts. */
  inlineFiles: { file: File; contentId: string }[]
}

/** `html` with the editor's quote placeholder replaced by the original as it is sent;
 * null when the person removed the quote. */
function withQuote(html: string, quote: ComposeQuote): string | null {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const placeholder = doc.body.querySelector(`[${QUOTE_PLACEHOLDER_ATTR}]`)
  if (placeholder === null) return null
  if (quote.text !== undefined) {
    const holder = doc.createElement('div')
    holder.innerHTML = plainToHtml(quote.text)
    placeholder.replaceWith(...Array.from(holder.childNodes))
    return doc.body.innerHTML
  }
  const blockquote = doc.createElement('blockquote')
  blockquote.setAttribute('type', 'cite')
  blockquote.className = QUOTE_CLASS
  // The bar other mail apps draw for a quote, inline so every reader shows it.
  blockquote.setAttribute('style', 'margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex')
  blockquote.innerHTML = quoteForSending(quote.html)
  placeholder.replaceWith(blockquote)
  return doc.body.innerHTML
}

/** The original attached whole, as compose shows it. */
export interface OriginalAttachment extends MessageRef {
  filename: string
}

/** An account compose can send from (specs/021: the From picker). */
export interface FromAccount {
  id: string
  address: string
  /** Its default signatures, `null` for none. */
  newSignatureId?: string | null
  replySignatureId?: string | null
}

/** Value of the None choice in the signature picker. */
const NO_SIGNATURE = 'none'

/** FNV-1a of `text` as 8 hex digits: a picture's Content-ID, the same for the same picture. */
function hashText(text: string): string {
  let hash = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193)
  }
  return (hash >>> 0).toString(16).padStart(8, '0')
}

export interface ComposeViewProps {
  /** The account compose starts from (the open mailbox's). */
  accountId: string
  /** That account's address, sent as From. */
  fromAddress: string
  /** The person's signatures; `null` while they load. Each account's
   * defaults are on `fromAccounts`. */
  signatures?: Signature[] | null
  /** Every account; with more than one, From is a picker. */
  fromAccounts?: FromAccount[]
  onClose: () => void
  initialValues?: ComposeInitialValues
  /** In a desktop compose window: the header is its title bar, with the
   * window's controls in place of Close. */
  chrome?: ComposeChrome
  /** Called with the title (subject, else "New message") and the save status. */
  onSummaryChange?: (summary: { title: string; status?: string }) => void
  /** Called with whether the draft has changes not yet saved to Drafts. */
  onDirtyChange?: (dirty: boolean) => void
  /** Close in the header; App saves the draft first. Without it, Close
   * closes. */
  onRequestClose?: () => void
  /** Discard of a saved draft: App offers Undo before deleting it. Without it, Discard
   * deletes at once. */
  onDiscard?: (draft: { accountId: string; uid: number }) => void
  /** A scheduled message's Undo put it back in `accountId`'s Drafts as `uid`: open it in
   * compose again. Without it, Undo only takes it out of the schedule. */
  onReopenDraft?: (draft: { accountId: string; uid: number }) => void
  ref?: Ref<ComposeHandle>
}

/** What App can ask of the open compose. */
export interface ComposeHandle {
  /** Saves unsaved changes to Drafts now; resolves false when that failed. `untouched` saves what it
   * was opened with too, even with no edit since. */
  flush: (options?: { untouched?: boolean }) => Promise<boolean>
  /** The UID of the draft this compose last saved, if any. */
  draftUid: () => number | undefined
  /** Every UID its draft has had, the latest included. */
  draftUids: () => number[]
  /** The account the saved draft is in, if any: From can move it to another. */
  draftAccount: () => string | undefined
}

const SAVE_STATUS: Partial<Record<string, TranslationKey>> = {
  saving: 'compose.draft.saving',
  saved: 'compose.draft.saved',
  failed: 'compose.draft.notSaved',
}

/**
 * Splits a comma-or-newline-separated address field into a trimmed, non-empty list. A comma inside a
 * quoted name ("Doe, Alice" <alice@example.com>) or inside angle brackets doesn't split. Entries are
 * kept as typed, even unparseable ones, so the server refuses a bad recipient rather than it vanishing.
 */
function parseAddressList(value: string): string[] {
  const out: string[] = []
  let current = ''
  let quoted = false
  let angled = false
  for (let i = 0; i < value.length; i++) {
    const char = value[i]!
    if (quoted && char === '\\' && i + 1 < value.length) {
      current += char + value[++i]
      continue
    }
    if (char === '"') quoted = !quoted
    else if (!quoted && char === '<') angled = true
    else if (!quoted && char === '>') angled = false
    if (!quoted && !angled && (char === ',' || char === '\n')) {
      out.push(current)
      current = ''
      continue
    }
    current += char
  }
  out.push(current)
  return out.map((address) => address.trim()).filter((address) => address.length > 0)
}

const initialFormState = {
  to: '',
  cc: '',
  bcc: '',
  subject: '',
  body: '',
}

function formatFileSize(t: Translate, bytes: number): string {
  // In the language's own digits, without grouping ("1000 B") and with one decimal always ("2.0 KB").
  if (bytes < 1024) return t('compose.size.bytes', { size: new Intl.NumberFormat(getLanguage(), { useGrouping: false }).format(bytes) })
  const oneDecimal = new Intl.NumberFormat(getLanguage(), { minimumFractionDigits: 1, maximumFractionDigits: 1 })
  if (bytes < 1024 * 1024) return t('compose.size.kilobytes', { size: oneDecimal.format(bytes / 1024) })
  return t('compose.size.megabytes', { size: oneDecimal.format(bytes / (1024 * 1024)) })
}

/** Picks a file-type icon from a `File`'s MIME type/extension for the staged-attachment
 * cards below — a quick visual sort (image vs archive vs document) beats the same flat
 * paperclip glyph repeated for every attachment. */
function fileIcon(file: File) {
  const type = file.type
  const name = file.name.toLowerCase()
  if (type.startsWith('image/')) return ImageIcon
  if (type.includes('zip') || type.includes('tar') || type.includes('compressed') || /\.(zip|rar|7z|tar|gz)$/.test(name))
    return FileArchiveIcon
  if (type.startsWith('text/') || type === 'application/pdf' || /\.(pdf|doc|docx|txt|md)$/.test(name))
    return FileTextIcon
  return FileIcon
}

/** "Not delivered to {a}, {b}, {c} +{n}": the first three refused addresses, no reasons. */
function notDeliveredText(t: Translate, rejected: Record<string, string>): string {
  const addresses = Object.keys(rejected)
  const rest = addresses.length - 3
  const first = addresses.slice(0, 3).join(', ')
  return rest > 0
    ? t('compose.status.notDeliveredMore', { addresses: first, more: rest })
    : t('compose.status.notDelivered', { addresses: first })
}

/** The bottom message for a send failure, or `null` when it stays inline in compose. */
function sendErrorText(t: Translate, error: ApiError): string | null {
  switch (error.code) {
    case 'send_rejected':
    case 'invalid_request':
      return null
    case 'imap_unavailable':
      return t('compose.error.serverUnreachable')
    case 'reauth_required':
      return t('compose.error.passwordChanged')
    case 'smtp_not_configured':
      return t('compose.error.noOutgoingServer')
    default:
      return error.message
  }
}

/** The starting formatted body: an empty line, the signature, then the quote (or the
 * reply's plain-text quote); a reopened draft starts from its own body. */
function initialHtml(initialValues: ComposeInitialValues | undefined, body: string, signature: string): string {
  if (initialValues?.html !== undefined) return initialValues.html
  const sig = signature ? `<div class="${SIGNATURE_CLASS}">${signature}</div>` : ''
  if (initialValues?.quote) {
    return `<p></p>${sig}${plainToHtml(initialValues.quote.header)}<div ${QUOTE_PLACEHOLDER_ATTR}></div>`
  }
  if (!sig) return plainToHtml(body)
  return body.trim() === '' ? `<p></p>${sig}` : `<p></p>${sig}${plainToHtml(body)}`
}

/** `body` with the plain-text signature `before` swapped for `after`, when it is there as
 * inserted (unedited); `force` adds `after` at the top when `before` isn't found. */
function swapPlainSignature(body: string, before: string, after: string, force = false): string {
  const text = (html: string) => (html ? htmlToText(`<div class="${SIGNATURE_CLASS}">${html}</div>`) : '')
  const old = text(before)
  if (old && body.includes(old)) return body.replace(old, text(after))
  if ((!old || force) && text(after)) return `\n\n${text(after)}${body.startsWith('\n') ? body : body ? `\n\n${body}` : ''}`
  return body
}

/** The starting plain-text body: the signature after `-- `, above the quote. */
function initialPlainBody(initialValues: ComposeInitialValues | undefined, signature: string): string {
  const body = initialValues?.body ?? ''
  if (!signature || initialValues?.draft) return body
  const text = htmlToText(`<div class="${SIGNATURE_CLASS}">${signature}</div>`)
  return `\n\n${text}${body.startsWith('\n') ? body : body ? `\n\n${body}` : ''}`
}

function initialForm(initialValues: ComposeInitialValues | undefined) {
  return {
    ...initialFormState,
    to: initialValues?.to ?? initialFormState.to,
    cc: initialValues?.cc ?? initialFormState.cc,
    bcc: initialValues?.bcc ?? initialFormState.bcc,
    subject: initialValues?.subject ?? initialFormState.subject,
    body: initialValues?.body ?? initialFormState.body,
  }
}

/** One header row: label, field, actions, and a hairline below. */
const HEADER_ROW = 'flex min-h-10 items-center gap-3 border-b px-3 py-1 transition-colors focus-within:bg-muted/30'
const HEADER_LABEL = 'w-14 shrink-0 text-xs text-muted-foreground'

export function ComposeView({
  accountId,
  fromAddress,
  signatures = null,
  fromAccounts = [],
  onClose,
  initialValues,
  chrome,
  onSummaryChange,
  onDirtyChange,
  onRequestClose,
  onDiscard,
  onReopenDraft,
  ref,
}: ComposeViewProps) {
  // The sending account: From's choice. The draft, signature and suggestions follow it.
  const [sender, setSender] = useState(accountId)
  const senderAccount = fromAccounts.find((account) => account.id === sender)
  const senderAddress = senderAccount?.address ?? fromAddress
  const { status, result, error, send, reset } = useSendMessage(sender)
  const scheduling = useScheduleMessage(sender)
  const { status: scheduleStatus, result: scheduleResult, error: scheduleError } = scheduling
  const clock = useClock()
  const offlineReason = useOfflineReason()
  const notify = useNotify()
  const t = useT()
  // Chosen once per compose: changing the setting mid-message doesn't swap the editor.
  const composeFormat = usePreference('composeFormat')
  const [rich] = useState(() => composeFormat === 'rich')
  const navigate = useNavigate()
  const recent = useCorrespondents(sender)
  const contacts = useContacts()
  const correspondents = useMemo(() => withContactsFirst(contacts, recent), [contacts, recent])
  // When the current send began, so a later success doesn't hide an older error.
  const sendStartedAt = useRef<number | undefined>(undefined)
  // The signature in the message: the From account's default for this kind
  // of message until the person picks one. A reopened draft keeps what it has.
  const kind = initialValues?.origin ? 'reply' : 'new'
  const [signatureId, setSignatureId] = useState<string | null>(() =>
    initialValues?.draft || signatures === null ? null : defaultSignatureFor(accountId),
  )
  const signaturePicked = useRef(initialValues?.draft !== undefined)
  // The values this instance started from, kept to tell an edited draft from an
  // untouched one (a new key, not a prop change, starts a new draft).
  const [initial] = useState(() => {
    const signature = signatureHtmlOf(signatureId)
    const form = { ...initialForm(initialValues), body: rich ? (initialValues?.body ?? '') : initialPlainBody(initialValues, signature) }
    return {
      form,
      attachments: initialValues?.attachments ?? [],
      // Where the cursor starts: a reply's body, above the quote; else
      // To while it is empty (new, forward, a draft without recipients), else the body.
      focus: initialValues?.origin?.action === 'reply' || form.to.trim() !== '' ? ('body' as const) : ('to' as const),
      html: initialHtml(initialValues, form.body, signature),
    }
  })
  // Formatted body: the editor's HTML, and whether the person changed it.
  const [bodyHtml, setBodyHtml] = useState(initial.html)
  const [bodyEdited, setBodyEdited] = useState(false)
  const editorRef = useRef<Editor | null>(null)
  const [toolbarHost, setToolbarHost] = useState<HTMLDivElement | null>(null)
  const toRef = useRef<HTMLInputElement>(null)
  const bodyRef = useRef<HTMLTextAreaElement>(null)
  // Once, on opening; without scrolling the page.
  useEffect(() => {
    if (initial.focus === 'to') {
      toRef.current?.focus({ preventScroll: true })
      return
    }
    // The formatted editor focuses itself once it has loaded (`autoFocus`).
    if (rich) return
    const body = bodyRef.current
    if (!body) return
    body.focus({ preventScroll: true })
    body.setSelectionRange(0, 0)
    body.scrollTop = 0
  }, [initial, rich])
  const [form, setForm] = useState(initial.form)
  const [attachments, setAttachments] = useState<File[]>(initial.attachments)
  // A reopened draft's attachments, kept on the server by part path.
  const [kept, setKept] = useState<DraftAttachmentItem[]>(() => initialValues?.draft?.kept ?? [])
  const [original, setOriginal] = useState<OriginalAttachment | null>(initialValues?.attachOriginal ?? null)
  // Reply-All pre-fills `cc`, so the field should already be visible rather than
  // hidden behind the manual "Cc" toggle the user would otherwise have to click.
  const [showCc, setShowCc] = useState(() => Boolean(initialValues?.cc))
  const [showBcc, setShowBcc] = useState(() => Boolean(initialValues?.bcc))
  const formId = useId()
  const fileInputRef = useRef<HTMLInputElement>(null)

  // Scheduling locks the form as sending does: both carry the message as it stands.
  const sending = status === 'sending' || scheduleStatus === 'scheduling'
  const scheduled = scheduleStatus === 'scheduled'
  const fullySent = status === 'sent' && result !== null && Object.keys(result.rejected).length === 0

  const edited =
    form.to !== initial.form.to ||
    form.cc !== initial.form.cc ||
    form.bcc !== initial.form.bcc ||
    form.subject !== initial.form.subject ||
    (rich ? bodyEdited : form.body !== initial.form.body) ||
    attachments.length !== initial.attachments.length ||
    attachments.some((file, index) => file !== initial.attachments[index]) ||
    kept.length !== (initialValues?.draft?.kept.length ?? 0) ||
    original !== (initialValues?.attachOriginal ?? null)
  // Each attached file as one stable autosave item (the hook keys part paths by it).
  const fileItems = useRef(new WeakMap<File, DraftAttachmentItem>())
  // Each embedded picture as one file and Content-ID, reused while it stays in the body.
  const pictureParts = useRef(new Map<string, { file: File; contentId: string }>())
  function itemFor(file: File, contentId?: string): DraftAttachmentItem {
    let item = fileItems.current.get(file)
    if (item === undefined) {
      item = { filename: file.name, mimeType: file.type || 'application/octet-stream', file, contentId }
      fileItems.current.set(file, item)
    }
    return item
  }

  const autosave = useDraftAutosave({
    accountId: sender,
    content: draftContent,
    items: attachmentItems,
    keep: worthKeeping,
    enabled: !sending && status !== 'sent' && !scheduled,
    initialDraftUid: initialValues?.draft?.uid,
    initialDraftFolder: initialValues?.draft?.folder,
  })

  // Every edit after the first render starts the autosave timer; an untouched compose
  // never saves.
  const firstRender = useRef(true)
  const markChanged = autosave.changed
  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false
      return
    }
    if (edited) markChanged()
  }, [form, bodyHtml, attachments, kept, original, edited, markChanged])

  const title = form.subject.trim() || t('compose.newMessage')
  const saveStatusKey = SAVE_STATUS[autosave.state]
  const saveStatus = saveStatusKey === undefined ? undefined : t(saveStatusKey)
  // The latest report callbacks: App passes new ones each render, and a report is due
  // only when what it says changes.
  const reports = useRef({ onSummaryChange, onDirtyChange })
  useEffect(() => {
    reports.current = { onSummaryChange, onDirtyChange }
  })
  useEffect(() => {
    reports.current.onSummaryChange?.({ title, status: saveStatus })
  }, [title, saveStatus])

  const dirty = status !== 'sent' && !scheduled && (autosave.state === 'dirty' || autosave.state === 'saving' || autosave.state === 'failed')

  useEffect(() => {
    reports.current.onDirtyChange?.(dirty)
  }, [dirty])

  /** A failed send or schedule: a bottom message, unless it stays inline in compose. */
  const reportFailure = useCallback(
    (failure: ApiError, startedAt: number | undefined) => {
      const text = sendErrorText(t, failure)
      if (text === null) return
      const action =
        failure.code === 'smtp_not_configured'
          ? { label: t('compose.error.settings'), onAction: () => navigate(`/settings/accounts/${encodeURIComponent(sender)}`) }
          : undefined
      notify({ tone: 'danger', text, action, startedAt })
    },
    [t, navigate, sender, notify],
  )

  // Each outcome is reported once: `result`/`error` are new objects per send, and
  // `reported` keeps a new `onClose` identity from reporting the same one again.
  const reported = useRef<object | null>(null)
  useEffect(() => {
    const outcome = status === 'sent' ? result : status === 'error' ? error : null
    if (outcome === null || reported.current === outcome) return
    reported.current = outcome
    const startedAt = sendStartedAt.current
    if (result !== null && outcome === result) {
      if (Object.keys(result.rejected).length > 0) {
        // Outranks a lost Sent copy: one slot, and the draft stays open to resend.
        notify({ tone: 'warning', text: notDeliveredText(t, result.rejected), startedAt })
        return
      }
      if (result.sentCopy === 'failed' || result.sentCopyError !== undefined) {
        notify({ tone: 'warning', text: t('compose.status.sentNoCopy'), startedAt })
      } else if (result.draftRemoved === false) {
        // specs/021: the send carried the saved draft, which is still in Drafts.
        notify({ tone: 'warning', text: t('compose.status.sentDraftKept'), startedAt })
      } else {
        notify({ tone: 'success', text: t('compose.status.sent'), startedAt })
      }
      onClose()
    } else if (error !== null) {
      reportFailure(error, startedAt)
    }
  }, [status, result, error, notify, onClose, reportFailure, t])

  // A schedule's outcome, reported once as a send's is. Compose has closed by the time its Undo
  // runs: that takes the message out of the schedule, back to Drafts, and opens it again.
  const scheduleReported = useRef<object | null>(null)
  useEffect(() => {
    const outcome = scheduleStatus === 'scheduled' ? scheduleResult : scheduleStatus === 'error' ? scheduleError : null
    if (outcome === null || scheduleReported.current === outcome) return
    scheduleReported.current = outcome
    const startedAt = sendStartedAt.current
    if (scheduleResult === null || outcome !== scheduleResult) {
      if (scheduleError !== null) reportFailure(scheduleError, startedAt)
      return
    }
    const time = formatSendTime(scheduleResult.sendAt, new Date(), undefined, clock)
    const account = sender
    const uid = scheduleResult.uid
    // The draft it was written in is still in Drafts: sending that too would send it twice.
    const draftKept = scheduleResult.draftRemoved === false
    notify({
      tone: draftKept ? 'warning' : 'success',
      text: draftKept ? t('compose.schedule.scheduledDraftKept', { time }) : t('compose.schedule.scheduled', { time }),
      startedAt,
      action: {
        label: t('notices.undo'),
        onAction: async () => {
          try {
            const { draftUid } = await cancelScheduled(account, uid)
            onReopenDraft?.({ accountId: account, uid: draftUid })
          } catch (err) {
            notify({ tone: 'danger', text: err instanceof Error ? err.message : String(err) })
          }
        },
      },
    })
    onClose()
  }, [scheduleStatus, scheduleResult, scheduleError, notify, onClose, onReopenDraft, reportFailure, sender, clock, t])

  /** `account`'s default signature for this kind of message, if it still exists. */
  function defaultSignatureFor(account: string): string | null {
    const from = fromAccounts.find((candidate) => candidate.id === account)
    const id = (kind === 'reply' ? from?.replySignatureId : from?.newSignatureId) ?? null
    return id !== null && signatures?.some((signature) => signature.id === id) ? id : null
  }

  function signatureHtmlOf(id: string | null): string {
    return signatures?.find((signature) => signature.id === id)?.html ?? ''
  }

  // Signatures that arrive after compose opened (or before its editor loaded): the default
  // goes in, as it would have.
  const signaturesLoaded = signatures !== null
  const [editorReady, setEditorReady] = useState(false)
  const insertLateDefault = useEffectEvent(() => {
    if (!signaturesLoaded || signaturePicked.current || signatureId !== null) return
    const next = defaultSignatureFor(sender)
    if (next !== null && swapSignature('', signatureHtmlOf(next), false)) setSignatureId(next)
  })
  useEffect(() => {
    if (signaturesLoaded && (editorReady || !rich)) insertLateDefault()
  }, [signaturesLoaded, editorReady, rich])

  /** From changed: the new account's default replaces the signature unless the person
   * picked or edited it, and the draft saves to the new account (the autosave moves it). */
  function changeSender(next: string) {
    if (next === sender) return
    setSender(next)
    if (!signaturePicked.current) {
      const after = defaultSignatureFor(next)
      if (swapSignature(signatureHtmlOf(signatureId), signatureHtmlOf(after), false)) setSignatureId(after)
    }
    autosave.changed()
  }

  /** The picker: `id`'s signature (or none) replaces the one in the message, edited or not. */
  function pickSignature(id: string | null) {
    signaturePicked.current = true
    if (id === signatureId) return
    swapSignature(signatureHtmlOf(signatureId), signatureHtmlOf(id), true)
    setSignatureId(id)
  }

  /** Puts `after` where the signature `before` is; `force` replaces it even when edited.
   * Whether the message now has `after`. */
  function swapSignature(before: string, after: string, force: boolean): boolean {
    if (rich) return swapRichSignature(before, after, force)
    const body = swapPlainSignature(form.body, before, after, force)
    setForm((prev) => ({ ...prev, body: swapPlainSignature(prev.body, before, after, force) }))
    return body !== form.body || before === after || force
  }

  /** Replaces the editor's signature block when it still reads as `before` (or `force`). */
  function swapRichSignature(before: string, after: string, force: boolean): boolean {
    const editor = editorRef.current
    if (editor === null) return false
    const hit: { found?: { from: number; to: number; text: string } } = {}
    editor.state.doc.descendants((node, pos) => {
      if (hit.found !== undefined) return false
      if (node.type.name !== 'signature') return true
      hit.found = { from: pos, to: pos + node.nodeSize, text: node.textContent }
      return false
    })
    const found = hit.found ?? null
    const next = after ? `<div class="${SIGNATURE_CLASS}">${after}</div>` : ''
    const plain = (html: string) => (new DOMParser().parseFromString(html, 'text/html').body.textContent ?? '').replace(/\s+/g, '')
    if (found === null) {
      // No signature yet: the new one goes after the first line, where it would have started.
      if (!after || (before !== '' && !force)) return after === ''
      editor.commands.insertContentAt(editor.state.doc.firstChild?.nodeSize ?? 0, next)
      return true
    }
    const { from, to, text } = found
    if (!force && text.replace(/\s+/g, '') !== plain(before)) return false
    if (next) editor.chain().insertContentAt({ from, to }, next).run()
    else editor.chain().deleteRange({ from, to }).run()
    return true
  }

  /** Closes compose once it is done with (sent, or nothing to keep). */
  function handleClosed() {
    reset()
    setForm(initialFormState)
    setAttachments([])
    setOriginal(null)
    onClose()
  }

  /** Discard: closes and removes the saved draft, if any (specs/021 US3-3). With
   * `onDiscard`, App deletes it only once its Undo has passed. */
  async function handleDiscard() {
    const saving = autosave.pending()
    if (saving) await saving
    const uid = autosave.draftUid()
    const draftAccount = autosave.draftAccount() ?? sender
    if (uid !== undefined && onDiscard) {
      handleClosed()
      onDiscard({ accountId: draftAccount, uid })
      return
    }
    if (uid !== undefined) {
      try {
        await deleteDraft(draftAccount, uid)
      } catch (err) {
        console.warn('discard: draft not deleted', err)
      }
    }
    handleClosed()
  }

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    sendStartedAt.current = Date.now()
    scheduling.reset()
    await deliver(send)
  }

  /** Send's path with a time: the same message waits in Scheduled until `sendAt`. */
  async function handleSchedule(sendAt: Date) {
    sendStartedAt.current = Date.now()
    reset()
    await deliver((message) => scheduling.schedule({ ...message, sendAt }))
  }

  /** Hands the message as Send carries it to `carry`, unless a draft still in the previous From's
   * account couldn't move first. Nothing waits before `carry` when no save is in flight. */
  async function deliver(carry: (message: OutgoingComposeMessage) => Promise<void>): Promise<void> {
    // A save in flight finishes first, so the send names the draft it removes; a draft
    // still in the previous From's account moves to this one first.
    const saving = autosave.pending()
    if (saving) await saving
    const draftAccount = autosave.draftAccount()
    if (draftAccount !== undefined && draftAccount !== sender && !(await autosave.flush())) return
    const { keepAttachments, uploads } = autosave.attachmentsForSend()
    const draftUid = autosave.draftUid()
    await carry({
      ...draftContent(),
      attachments: uploads.map((item) => ({
        filename: item.filename,
        mimeType: item.mimeType,
        content: item.file as File,
        contentId: item.contentId,
      })),
      keepAttachments: draftUid === undefined ? undefined : keepAttachments,
      draftUid,
      // The original is in the account it was opened from; only that account marks it.
      origin: sender === accountId ? initialValues?.origin : undefined,
    })
  }

  /** `html` with its `data:` pictures pointing at inline parts (`cid:`): a reopened
   * draft's picture keeps its part, any other becomes a new one in `pictures`. */
  function embedPictures(html: string): { html: string; pictures: { file: File; contentId: string }[] } {
    if (!html.includes('<img')) return { html, pictures: [] }
    const doc = new DOMParser().parseFromString(html, 'text/html')
    const pictures: { file: File; contentId: string }[] = []
    for (const img of Array.from(doc.body.querySelectorAll('img'))) {
      const src = img.getAttribute('src') ?? ''
      const keptCid = img.getAttribute('data-cid')
      img.removeAttribute('data-cid')
      if (keptCid !== null && kept.some((item) => item.contentId === keptCid)) {
        img.setAttribute('src', `cid:${keptCid}`)
        continue
      }
      const match = /^data:(image\/(png|jpeg|gif));base64,/.exec(src)
      if (match === null) continue
      let part = pictureParts.current.get(src)
      if (part === undefined) {
        const name = `picture-${hashText(src)}`
        part = {
          file: new File([dataUrlBytes(src)], `${name}.${match[2] === 'jpeg' ? 'jpg' : match[2]}`, { type: match[1] }),
          contentId: `${name}@imapio`,
        }
        pictureParts.current.set(src, part)
      }
      img.setAttribute('src', `cid:${part.contentId}`)
      if (!pictures.includes(part)) pictures.push(part)
    }
    return { html: doc.body.innerHTML, pictures }
  }

  /** The formatted body as it is sent: pictures as inline parts and the quote put back,
   * unless removed. */
  function outgoingHtml(): { html: string; quoted: boolean; pictures: { file: File; contentId: string }[] } {
    const quote = rich ? initialValues?.quote : undefined
    const { html, pictures } = rich ? embedPictures(bodyHtml) : { html: bodyHtml, pictures: [] }
    const quoted = quote ? withQuote(html, quote) : null
    return { html: quoted ?? html, quoted: quoted !== null, pictures }
  }

  /** The compose as it stands, without attachments (drafts and send add those). */
  /** Anything a person would want back from Drafts: a recipient, a subject, an attachment,
   * or text of their own in the body (not just the signature or quote it started with). */
  function worthKeeping(): boolean {
    if (form.to.trim() || form.cc.trim() || form.bcc.trim() || form.subject.trim()) return true
    if (attachments.length > 0 || kept.length > 0 || original !== null) return true
    const words = (value: string) => value.replace(/\s+/g, ' ').trim()
    const now = words(rich ? htmlToText(bodyHtml) : form.body)
    return now !== '' && now !== words(rich ? htmlToText(initial.html) : initial.form.body)
  }

  function draftContent(): DraftContent {
    const { html } = outgoingHtml()
    return {
      from: senderAddress,
      to: parseAddressList(form.to),
      cc: parseAddressList(form.cc),
      bcc: parseAddressList(form.bcc),
      subject: form.subject,
      ...(rich ? { htmlBody: html, textBody: htmlToText(html) } : { textBody: form.body }),
      inReplyTo: initialValues?.inReplyTo,
      references: initialValues?.references,
      attachOriginal:
        original === null ? undefined : { folder: original.folder, uid: original.uid, uidValidity: original.uidValidity },
    }
  }

  /** Every attachment as an autosave item: the files, a reopened draft's kept parts,
   * and inline pictures only while the body still shows them (`cid:`). */
  function attachmentItems(): DraftAttachmentItem[] {
    const { html, quoted, pictures } = outgoingHtml()
    const shows = (item: DraftAttachmentItem) =>
      item.contentId === undefined || (rich && html.includes(`cid:${item.contentId}`))
    const inline = quoted ? (initialValues?.quote?.inlineFiles ?? []) : []
    return [
      ...attachments.map((file) => itemFor(file)),
      ...kept.filter(shows),
      ...inline.map(({ file, contentId }) => itemFor(file, contentId)),
      ...pictures.map(({ file, contentId }) => itemFor(file, contentId)),
    ]
  }

  useImperativeHandle(ref, () => ({
    flush: (options) => {
      if (options?.untouched) autosave.changed()
      return autosave.flush()
    },
    draftUid: autosave.draftUid,
    draftUids: autosave.draftUids,
    draftAccount: autosave.draftAccount,
  }))

  function handleAttachClick() {
    fileInputRef.current?.click()
  }

  function handleFilesSelected(event: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(event.target.files ?? [])
    setAttachments((prev) => [...prev, ...files])
    event.target.value = ''
  }

  function handleRemoveAttachment(index: number) {
    setAttachments((prev) => prev.filter((_, i) => i !== index))
  }

  // Inline: every recipient refused (fixed in the address fields) and field validation.
  // Starting a send clears the schedule's error and the other way round, so at most one is here.
  const failure = status === 'error' ? error : scheduleStatus === 'error' ? scheduleError : null
  const rejectedError = failure?.code === 'send_rejected' ? failure : null
  const invalidError = failure?.code === 'invalid_request' ? failure : null
  // There is no asking the server ahead whether the account can send; a refusal for that reason
  // says so in the menu until the next try.
  const scheduleUnavailable =
    offlineReason ?? (failure?.code === 'smtp_not_configured' ? t('compose.error.noOutgoingServer') : undefined)

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col">
      {/* Header toolbar: the pane's primary actions, mirroring where a mail client
          puts send/discard when a message occupies the whole reading pane. */}
      <ActionMenu
        groups={[
          chrome?.windowActions ?? [],
          [
            { id: 'save', label: t('compose.draft.save'), icon: <SaveIcon />, run: () => void autosave.flush() },
            { id: 'discard', label: t('compose.draft.discard'), icon: <Trash2Icon />, run: () => void handleDiscard() },
          ],
        ]}
      >
      <div
        {...chrome?.titleBarProps}
        className={cn('flex items-center justify-between gap-2 border-b bg-muted/30 p-3', chrome?.titleBarProps.className)}
      >
        {/* h2: the page keeps one h1, and several composes can be open beside a message. */}
        <h2 dir="auto" className="min-w-0 truncate text-sm font-semibold">{title}</h2>
        <div className="flex shrink-0 items-center gap-1">
          {saveStatus && (
            <span role="status" className="me-1 text-xs text-muted-foreground">
              {saveStatus}
            </span>
          )}
          {chrome ? (
            chrome.controls
          ) : (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={onRequestClose ?? handleClosed}
              aria-label={t('common.close')}
              className="text-muted-foreground hover:text-foreground"
            >
              <XIcon />
            </Button>
          )}
          {/* Keeps Close from being the button right beside Send. */}
          <span aria-hidden className="mx-1 h-5 w-px bg-border" />
          <SendButton
            formId={formId}
            busy={status === 'sending' ? 'sending' : scheduleStatus === 'scheduling' ? 'scheduling' : null}
            disabled={sending || fullySent || scheduled}
            scheduleUnavailable={scheduleUnavailable}
            onSchedule={(sendAt) => void handleSchedule(sendAt)}
          />
        </div>
      </div>
      </ActionMenu>

      <div data-compose-body className="min-h-0 flex-1 overflow-y-auto p-3">
        {invalidError && (
          <Notice tone="danger" className="mb-3">
            {invalidError.message}
          </Notice>
        )}

        {fullySent ? (
          <Button type="button" onClick={handleClosed}>
            {t('common.close')}
          </Button>
        ) : (
          <form
            id={formId}
            className="flex h-full flex-col gap-2"
            onSubmit={handleSubmit}
            onKeyDown={(event) => {
              // Ctrl/⌘ + Enter sends from any field.
              if ((event.ctrlKey || event.metaKey) && event.key === 'Enter' && !sending) {
                event.preventDefault()
                event.currentTarget.requestSubmit()
              }
            }}
          >
            {/* The header reads as rows, like an open message's, not a stack of boxes. */}
            <div className="-mx-3 flex flex-col">
            <div className={HEADER_ROW}>
              <Label htmlFor={`${formId}-from`} className={HEADER_LABEL}>
                {t('compose.from')}
              </Label>
              {fromAccounts.length > 1 ? (
                <Select
                  value={sender}
                  onValueChange={(next) => {
                    if (typeof next === 'string') changeSender(next)
                  }}
                  // A forward-as-attachment's original lives in this account.
                  disabled={sending || original !== null}
                >
                  <SelectTrigger
                    id={`${formId}-from`}
                    size="sm"
                    // A plain line like the other rows; it shows it can change only on hover.
                    className="min-w-0 border-0 bg-transparent px-1 shadow-none hover:bg-muted/50 dark:bg-transparent dark:hover:bg-muted/50"
                  >
                    <SelectValue>{() => senderAddress}</SelectValue>
                  </SelectTrigger>
                  <SelectContent className="w-auto min-w-64">
                    {fromAccounts.map((account) => (
                      <SelectItem key={account.id} value={account.id}>
                        {account.address}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : (
                // Read-only text, kept out of the Tab order: it has no focus ring to show.
                <Input
                  id={`${formId}-from`}
                  readOnly
                  tabIndex={-1}
                  value={senderAddress}
                  dir="auto"
                  className="h-8 border-0 bg-transparent px-1 text-sm shadow-none focus-visible:ring-0 dark:bg-transparent"
                />
              )}
            </div>
            <div className={HEADER_ROW}>
              <Label htmlFor={`${formId}-to`} className={HEADER_LABEL}>
                {t('compose.to')}
              </Label>
              <AddressField
                inputRef={toRef}
                id={`${formId}-to`}
                contacts={contacts}
                label={t('compose.to')}
                defaultValue={initial.form.to}
                onChange={(to) => setForm((prev) => ({ ...prev, to }))}
                correspondents={correspondents}
                disabled={sending}
              />
              <div className="flex shrink-0 gap-0.5">
                {!showCc && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => setShowCc(true)}
                    className="text-muted-foreground hover:text-foreground"
                  >
                    {t('compose.cc')}
                  </Button>
                )}
                {!showBcc && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => setShowBcc(true)}
                    className="text-muted-foreground hover:text-foreground"
                  >
                    {t('compose.bcc')}
                  </Button>
                )}
              </div>
            </div>
            {showCc && (
              <div className={HEADER_ROW}>
                <Label htmlFor={`${formId}-cc`} className={HEADER_LABEL}>
                  {t('compose.cc')}
                </Label>
                <AddressField
                  id={`${formId}-cc`}
                contacts={contacts}
                label={t('compose.cc')}
                  defaultValue={initial.form.cc}
                  onChange={(cc) => setForm((prev) => ({ ...prev, cc }))}
                  correspondents={correspondents}
                  disabled={sending}
                />
              </div>
            )}
            {showBcc && (
              <div className={HEADER_ROW}>
                <Label htmlFor={`${formId}-bcc`} className={HEADER_LABEL}>
                  {t('compose.bcc')}
                </Label>
                <AddressField
                  id={`${formId}-bcc`}
                contacts={contacts}
                label={t('compose.bcc')}
                  defaultValue={initial.form.bcc}
                  onChange={(bcc) => setForm((prev) => ({ ...prev, bcc }))}
                  correspondents={correspondents}
                  disabled={sending}
                />
              </div>
            )}
            {rejectedError && (
              <Notice tone="danger">
                <p>{rejectedError.message}</p>
                {rejectedError.rejected && (
                  <ul className="mt-1 list-inside list-disc break-all">
                    {Object.entries(rejectedError.rejected).map(([address, reason]) => (
                      <li key={address}>
                        {address}: {reason}
                      </li>
                    ))}
                  </ul>
                )}
              </Notice>
            )}
            <div className={HEADER_ROW}>
              <Label htmlFor={`${formId}-subject`} className={HEADER_LABEL}>
                {t('compose.subject')}
              </Label>
              <Input
                id={`${formId}-subject`}
                value={form.subject}
                dir="auto"
                onChange={(event) => setForm((prev) => ({ ...prev, subject: event.target.value }))}
                disabled={sending}
                className="h-8 border-0 bg-transparent px-1 text-base font-medium shadow-none focus-visible:ring-0 dark:bg-transparent"
              />
            </div>
            </div>
            <div className="min-h-0 flex-1 pt-1">
              {rich ? (
                <EditorBoundary>
                  <Suspense fallback={<div className="min-h-48" />}>
                    <QuoteContext.Provider value={initialValues?.quote ?? null}>
                      <RichEditor
                        initialHtml={initial.html}
                        onChange={(html) => {
                          setBodyHtml(html)
                          setBodyEdited(true)
                        }}
                        autoFocus={initial.focus === 'body'}
                        editable={!sending}
                        toolbarHost={toolbarHost}
                        onReady={(editor) => {
                          editorRef.current = editor
                          setEditorReady(true)
                        }}
                      />
                    </QuoteContext.Provider>
                  </Suspense>
                </EditorBoundary>
              ) : (
                <Textarea
                  ref={bodyRef}
                  id={`${formId}-body`}
                  aria-label={t('compose.message')}
                  value={form.body}
                  // Each line in the direction of its own first letter.
                  dir="auto"
                  onChange={(event) => setForm((prev) => ({ ...prev, body: event.target.value }))}
                  disabled={sending}
                  className="h-full min-h-48 resize-none [unicode-bidi:plaintext]"
                />
              )}
            </div>

            {(attachments.length > 0 || original !== null || kept.some((item) => item.contentId === undefined)) && (
              <ul className="flex flex-wrap gap-2 pt-1" aria-label={t('compose.attachments')}>
                {original !== null && (
                  <li className="flex items-center gap-2 rounded-lg border bg-muted/30 py-1.5 ps-2 pe-1.5">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-brand-text">
                      <MailIcon className="size-4" aria-hidden="true" />
                    </span>
                    <span dir="auto" className="max-w-36 truncate text-xs font-medium" title={original.filename}>
                      {original.filename}
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => setOriginal(null)}
                      disabled={sending}
                      aria-label={t('compose.removeAttachment', { name: original.filename })}
                      className="ms-1 shrink-0 rounded-full text-muted-foreground hover:text-foreground"
                    >
                      <XIcon />
                    </Button>
                  </li>
                )}
                {kept
                  .filter((item) => item.contentId === undefined)
                  .map((item) => (
                    <li
                      key={`kept-${item.kept?.path}`}
                      className="flex items-center gap-2 rounded-lg border bg-muted/30 py-1.5 ps-2 pe-1.5"
                    >
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-brand-text">
                        <FileIcon className="size-4" aria-hidden="true" />
                      </span>
                      <span className="flex flex-col leading-tight">
                        <span dir="auto" className="max-w-36 truncate text-xs font-medium">{item.filename}</span>
                        {item.kept && (
                          <span className="text-xs text-muted-foreground">{formatFileSize(t, item.kept.size)}</span>
                        )}
                      </span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        onClick={() => setKept((prev) => prev.filter((other) => other !== item))}
                        aria-label={t('compose.removeAttachment', { name: item.filename })}
                        className="ms-1 shrink-0 rounded-full text-muted-foreground hover:text-foreground"
                      >
                        <XIcon />
                      </Button>
                    </li>
                  ))}
                {attachments.map((file, index) => {
                  const Icon = fileIcon(file)
                  return (
                    <li
                      key={`${file.name}-${index}`}
                      className="flex items-center gap-2 rounded-lg border bg-muted/30 py-1.5 ps-2 pe-1.5"
                    >
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-brand-text">
                        <Icon className="size-4" aria-hidden="true" />
                      </span>
                      <span className="flex flex-col leading-tight">
                        <span dir="auto" className="max-w-36 truncate text-xs font-medium">{file.name}</span>
                        <span className="text-xs text-muted-foreground">{formatFileSize(t, file.size)}</span>
                      </span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        onClick={() => handleRemoveAttachment(index)}
                        aria-label={t('compose.removeAttachment', { name: file.name })}
                        className="ms-1 shrink-0 rounded-full text-muted-foreground hover:text-foreground"
                      >
                        <XIcon />
                      </Button>
                    </li>
                  )
                })}
              </ul>
            )}

            <input
              ref={fileInputRef}
              id={`${formId}-attachments`}
              type="file"
              multiple
              disabled={sending}
              onChange={handleFilesSelected}
              className="hidden"
              aria-label={t('compose.attachments')}
            />
          </form>
        )}
      </div>

      {/* Bottom toolbar: attachment and other message-actions, kept separate from the
          header's send/discard so it reads as a mail client's compose toolbar. */}
      {!fullySent && (
        <div className="@container flex items-center gap-1 border-t bg-muted/20 p-2">
          {rich && <div ref={setToolbarHost} className="flex min-w-0 items-center" />}
          <div className="flex items-center gap-0.5 rounded-full border bg-background p-0.5">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="rounded-full"
              onClick={handleAttachClick}
              disabled={sending}
              aria-label={t('compose.attachFiles')}
            >
              <PaperclipIcon />
            </Button>
            {signatures !== null && signatures.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      className="rounded-full"
                      disabled={sending}
                      aria-label={t('compose.signature.label')}
                    />
                  }
                >
                  <SignatureIcon />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-auto min-w-40">
                  <DropdownMenuRadioGroup
                    aria-label={t('compose.signature.label')}
                    value={signatureId ?? NO_SIGNATURE}
                    onValueChange={(next) => {
                      if (typeof next === 'string') pickSignature(next === NO_SIGNATURE ? null : next)
                    }}
                  >
                    {signatures.map((signature) => (
                      <DropdownMenuRadioItem key={signature.id} value={signature.id}>
                        {signature.name}
                      </DropdownMenuRadioItem>
                    ))}
                    <DropdownMenuRadioItem value={NO_SIGNATURE}>{t('compose.signature.none')}</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => void handleDiscard()}
            disabled={sending}
            className="ms-auto text-muted-foreground hover:text-foreground"
          >
            <Trash2Icon />
            {t('compose.draft.discard')}
          </Button>
        </div>
      )}
    </div>
  )
}
