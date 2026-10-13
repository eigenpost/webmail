/**
 * `ComposeView` is a plain-text-only compose form (per plan.md's Frontend Slice
 * amendment: no rich-text/HTML body, no drafts/autosave, no address-book/autocomplete)
 * rendered as a full pane in the mailbox's main content area — the same slot
 * `MessageView` occupies when a message is open — rather than a modal dialog, so
 * composing feels like reading: one page, not a popup on top of one. Submitting calls
 * `useSendMessage`'s `send()`, and the four outcome states the backend distinguishes
 * (full success / partial success / send-specific error / validation error) are each
 * rendered with their own copy rather than collapsed into one generic message.
 *
 * Reply/Reply-All/Forward pre-fill (specs/008-message-actions-frontend):
 * `initialValues` seeds `to`/`cc`/`subject`/`body`/`attachments` when opened from
 * `message-view.tsx`'s Reply/Reply-All/Forward buttons — `App.tsx` keys `ComposeView`
 * by a fresh compose id per compose/reply/forward action, so this only needs to read
 * `initialValues` once via lazy `useState` initialization, not react to it changing
 * post-mount. `onDirtyChange` reports whether the draft differs from those values, so
 * App can ask before navigating away from it.
 */
import { useEffect, useId, useRef, useState } from 'react'
import {
  FileArchiveIcon,
  FileIcon,
  FileTextIcon,
  ImageIcon,
  Maximize2Icon,
  Minimize2Icon,
  PaperclipIcon,
  SendIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { useSendMessage } from '@/hooks/use-send-message'
import type { OutgoingComposeMessage } from '@/lib/api'

/** Reply/Reply-All/Forward pre-fill seed (specs/008-message-actions-frontend) —
 * `message-view.tsx` builds this from the open message's envelope/decoded text
 * body/attachments and passes it through `App.tsx`. `cc` is Reply-All-only (Reply and
 * Forward leave it unset); `attachments` is Forward-only, seeded from the original
 * message's attachments fetched client-side — Reply/Reply-All leave it unset (empty
 * draft attachments, as before). */
export interface ComposeInitialValues {
  to?: string
  cc?: string
  subject?: string
  body?: string
  attachments?: File[]
}

export interface ComposeViewProps {
  accountId: string
  /** The active account's address: shown read-only and sent as From. */
  fromAddress: string
  onClose: () => void
  initialValues?: ComposeInitialValues
  /** Whether this instance is currently expanded to fill the whole window — only
   * meaningful when `onToggleFullScreen` is also passed. `App.tsx`'s docked (split
   * below `MessageView`) composer passes both; the full-pane compose (no message
   * open) passes neither, since it has nothing smaller to expand from. */
  isFullScreen?: boolean
  onToggleFullScreen?: () => void
  /** Called with whether the unsent draft differs from its initial values. */
  onDirtyChange?: (dirty: boolean) => void
}

/** Splits a comma-or-newline-separated address field into a trimmed, non-empty list. */
function parseAddressList(value: string): string[] {
  return value
    .split(/[,\n]/)
    .map((address) => address.trim())
    .filter((address) => address.length > 0)
}

const initialFormState = {
  to: '',
  cc: '',
  bcc: '',
  subject: '',
  body: '',
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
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

function initialForm(initialValues: ComposeInitialValues | undefined) {
  return {
    ...initialFormState,
    to: initialValues?.to ?? initialFormState.to,
    cc: initialValues?.cc ?? initialFormState.cc,
    subject: initialValues?.subject ?? initialFormState.subject,
    body: initialValues?.body ?? initialFormState.body,
  }
}

export function ComposeView({
  accountId,
  fromAddress,
  onClose,
  initialValues,
  isFullScreen,
  onToggleFullScreen,
  onDirtyChange,
}: ComposeViewProps) {
  const { status, result, error, send, reset } = useSendMessage(accountId)
  // The values this instance started from, kept to tell an edited draft from an
  // untouched one (a new key, not a prop change, starts a new draft).
  const [initial] = useState(() => ({
    form: initialForm(initialValues),
    attachments: initialValues?.attachments ?? [],
  }))
  const [form, setForm] = useState(initial.form)
  const [attachments, setAttachments] = useState<File[]>(initial.attachments)
  // Reply-All pre-fills `cc`, so the field should already be visible rather than
  // hidden behind the manual "Cc" toggle the user would otherwise have to click.
  const [showCc, setShowCc] = useState(() => Boolean(initialValues?.cc))
  const [showBcc, setShowBcc] = useState(false)
  const formId = useId()
  const fileInputRef = useRef<HTMLInputElement>(null)

  const sending = status === 'sending'
  const fullySent = status === 'sent' && result !== null && Object.keys(result.rejected).length === 0
  const partiallySent = status === 'sent' && result !== null && Object.keys(result.rejected).length > 0

  const edited =
    form.to !== initial.form.to ||
    form.cc !== initial.form.cc ||
    form.bcc !== initial.form.bcc ||
    form.subject !== initial.form.subject ||
    form.body !== initial.form.body ||
    attachments.length !== initial.attachments.length ||
    attachments.some((file, index) => file !== initial.attachments[index])
  const dirty = status !== 'sent' && edited

  useEffect(() => {
    onDirtyChange?.(dirty)
  }, [dirty, onDirtyChange])

  function handleDiscard() {
    reset()
    setForm(initialFormState)
    setAttachments([])
    onClose()
  }

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const message: OutgoingComposeMessage = {
      from: fromAddress,
      to: parseAddressList(form.to),
      cc: parseAddressList(form.cc),
      bcc: parseAddressList(form.bcc),
      subject: form.subject,
      textBody: form.body,
      attachments: attachments.map((file) => ({
        filename: file.name,
        mimeType: file.type || 'application/octet-stream',
        content: file,
      })),
    }

    await send(message)
  }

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

  let errorMessage: string | null = null
  let errorRejected: Record<string, string> | null = null
  if (status === 'error' && error) {
    switch (error.code) {
      case 'imap_unavailable':
        errorMessage = 'Server unreachable'
        break
      case 'reauth_required':
        errorMessage = 'Sign in again'
        break
      case 'send_rejected':
        // contracts/rest-api.md's 422 body carries a `rejected` map (address ->
        // reason) for the all-recipients-rejected case; ApiError surfaces it as
        // `error.rejected`, shown in addition to the server's message.
        errorMessage = error.message
        errorRejected = error.rejected ?? null
        break
      case 'invalid_request':
      default:
        errorMessage = error.message
        break
    }
  }

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col">
      {/* Header toolbar: the pane's primary actions, mirroring where a mail client
          puts send/discard when a message occupies the whole reading pane. */}
      <div className="flex items-center justify-between gap-2 border-b bg-muted/30 p-3">
        <h1 className="text-sm font-semibold">New message</h1>
        <div className="flex items-center gap-2">
          {onToggleFullScreen && (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={onToggleFullScreen}
              aria-label={isFullScreen ? 'Exit full screen' : 'Full screen'}
            >
              {isFullScreen ? <Minimize2Icon /> : <Maximize2Icon />}
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={handleDiscard}
            aria-label="Discard"
            className="text-muted-foreground hover:text-destructive"
          >
            <Trash2Icon />
          </Button>
          <Button type="submit" form={formId} size="sm" className="rounded-full px-4" disabled={sending || fullySent}>
            <SendIcon />
            {sending ? 'Sending…' : 'Send'}
          </Button>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {fullySent && (
          <div role="status" className="mb-3 bg-primary/10 p-3 text-sm text-primary">
            Sent
          </div>
        )}

        {partiallySent && (
          <div role="alert" className="mb-3 bg-amber-500/10 p-3 text-sm text-amber-700 dark:text-amber-400">
            <p className="font-medium">Message sent, but not to everyone.</p>
            {result && result.accepted.length > 0 && <p>Accepted: {result.accepted.join(', ')}</p>}
            {result && (
              <ul className="mt-1 list-inside list-disc">
                {Object.entries(result.rejected).map(([address, reason]) => (
                  <li key={address}>
                    {address}: {reason}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {errorMessage && (
          <div role="alert" className="mb-3 bg-destructive/10 p-3 text-sm text-destructive">
            <p>{errorMessage}</p>
            {errorRejected && (
              <ul className="mt-1 list-inside list-disc">
                {Object.entries(errorRejected).map(([address, reason]) => (
                  <li key={address}>
                    {address}: {reason}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {fullySent ? (
          <Button type="button" onClick={handleDiscard}>
            Close
          </Button>
        ) : (
          <form id={formId} className="flex h-full flex-col gap-2" onSubmit={handleSubmit}>
            <div className="flex items-center gap-3">
              <Label htmlFor={`${formId}-from`} className="w-12 shrink-0 text-xs text-muted-foreground">
                From
              </Label>
              <Input
                id={`${formId}-from`}
                readOnly
                value={fromAddress}
                className="h-auto border-transparent bg-transparent px-0 shadow-none focus-visible:border-transparent focus-visible:ring-0 dark:bg-transparent"
              />
            </div>
            <div className="flex items-center gap-3">
              <Label htmlFor={`${formId}-to`} className="w-12 shrink-0 text-xs text-muted-foreground">
                To
              </Label>
              <Input
                id={`${formId}-to`}
                value={form.to}
                onChange={(event) => setForm((prev) => ({ ...prev, to: event.target.value }))}
                disabled={sending}
                className="flex-1"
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
                    Cc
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
                    Bcc
                  </Button>
                )}
              </div>
            </div>
            {showCc && (
              <div className="flex items-center gap-3">
                <Label htmlFor={`${formId}-cc`} className="w-12 shrink-0 text-xs text-muted-foreground">
                  Cc
                </Label>
                <Input
                  id={`${formId}-cc`}
                  value={form.cc}
                  onChange={(event) => setForm((prev) => ({ ...prev, cc: event.target.value }))}
                  disabled={sending}
                />
              </div>
            )}
            {showBcc && (
              <div className="flex items-center gap-3">
                <Label htmlFor={`${formId}-bcc`} className="w-12 shrink-0 text-xs text-muted-foreground">
                  Bcc
                </Label>
                <Input
                  id={`${formId}-bcc`}
                  value={form.bcc}
                  onChange={(event) => setForm((prev) => ({ ...prev, bcc: event.target.value }))}
                  disabled={sending}
                />
              </div>
            )}
            <div className="flex items-center gap-3 border-t pt-2">
              <Label htmlFor={`${formId}-subject`} className="w-12 shrink-0 text-xs text-muted-foreground">
                Subject
              </Label>
              <Input
                id={`${formId}-subject`}
                value={form.subject}
                onChange={(event) => setForm((prev) => ({ ...prev, subject: event.target.value }))}
                disabled={sending}
                className="font-medium"
              />
            </div>
            <div className="min-h-0 flex-1 pt-1">
              <Textarea
                id={`${formId}-body`}
                aria-label="Message"
                value={form.body}
                onChange={(event) => setForm((prev) => ({ ...prev, body: event.target.value }))}
                disabled={sending}
                className="h-full min-h-48 resize-none"
              />
            </div>

            {attachments.length > 0 && (
              <ul className="flex flex-wrap gap-2 pt-1" aria-label="Attachments">
                {attachments.map((file, index) => {
                  const Icon = fileIcon(file)
                  return (
                    <li
                      key={`${file.name}-${index}`}
                      className="flex items-center gap-2 rounded-lg border bg-muted/30 py-1.5 pl-2 pr-1.5"
                    >
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
                        <Icon className="size-4" aria-hidden="true" />
                      </span>
                      <span className="flex flex-col leading-tight">
                        <span className="max-w-36 truncate text-xs font-medium">{file.name}</span>
                        <span className="text-[11px] text-muted-foreground">{formatFileSize(file.size)}</span>
                      </span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        onClick={() => handleRemoveAttachment(index)}
                        aria-label={`Remove ${file.name}`}
                        className="ml-1 shrink-0 rounded-full text-muted-foreground hover:text-foreground"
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
              aria-label="Attachments"
            />
          </form>
        )}
      </div>

      {/* Bottom toolbar: attachment and other message-actions, kept separate from the
          header's send/discard so it reads as a mail client's compose toolbar. */}
      {!fullySent && (
        <div className="flex items-center gap-1 border-t bg-muted/20 p-2">
          <div className="flex items-center gap-0.5 rounded-full border bg-background p-0.5">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="rounded-full"
              onClick={handleAttachClick}
              disabled={sending}
              aria-label="Attach files"
            >
              <PaperclipIcon />
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
