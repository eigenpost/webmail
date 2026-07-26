/**
 * `ComposeDialog` is a plain-text-only compose form (per plan.md's Frontend Slice
 * amendment: no rich-text/HTML body, no drafts/autosave, no reply/forward pre-fill, no
 * address-book/autocomplete). Submitting calls `useSendMessage`'s `send()`, and the four
 * outcome states the backend distinguishes (full success / partial success /
 * send-specific error / validation error) are each rendered with their own copy rather
 * than collapsed into one generic message.
 */
import { useId, useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { useSendMessage } from '@/hooks/use-send-message'
import type { OutgoingComposeMessage } from '@/lib/api'

export interface ComposeDialogProps {
  accountId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Splits a comma-or-newline-separated address field into a trimmed, non-empty list. */
function parseAddressList(value: string): string[] {
  return value
    .split(/[,\n]/)
    .map((address) => address.trim())
    .filter((address) => address.length > 0)
}

const initialFormState = {
  from: '',
  to: '',
  cc: '',
  bcc: '',
  subject: '',
  body: '',
}

export function ComposeDialog({ accountId, open, onOpenChange }: ComposeDialogProps) {
  const { status, result, error, send, reset } = useSendMessage(accountId)
  const [form, setForm] = useState(initialFormState)
  const [attachments, setAttachments] = useState<File[]>([])
  const formId = useId()

  const sending = status === 'sending'
  const fullySent = status === 'sent' && result !== null && Object.keys(result.rejected).length === 0
  const partiallySent = status === 'sent' && result !== null && Object.keys(result.rejected).length > 0

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      reset()
      setForm(initialFormState)
      setAttachments([])
    }
    onOpenChange(nextOpen)
  }

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const message: OutgoingComposeMessage = {
      from: form.from.trim(),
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

  let errorMessage: string | null = null
  let errorRejected: Record<string, string> | null = null
  if (status === 'error' && error) {
    switch (error.code) {
      case 'imap_unavailable':
        errorMessage = 'Could not send: the mail server is unreachable right now.'
        break
      case 'reauth_required':
        errorMessage = 'Could not send: please sign in again.'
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
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>New message</DialogTitle>
          <DialogDescription>Plain-text messages only.</DialogDescription>
        </DialogHeader>

        {fullySent && (
          <div role="status" className="rounded-lg bg-primary/10 p-3 text-sm text-primary">
            Message sent successfully to {result?.accepted.join(', ')}.
          </div>
        )}

        {partiallySent && (
          <div role="alert" className="rounded-lg bg-amber-500/10 p-3 text-sm text-amber-700 dark:text-amber-400">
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
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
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

        {!fullySent && (
          <form id={formId} className="flex flex-col gap-3" onSubmit={handleSubmit}>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-from`}>From</Label>
              <Input
                id={`${formId}-from`}
                type="email"
                required
                value={form.from}
                onChange={(event) => setForm((prev) => ({ ...prev, from: event.target.value }))}
                disabled={sending}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-to`}>To</Label>
              <Input
                id={`${formId}-to`}
                value={form.to}
                onChange={(event) => setForm((prev) => ({ ...prev, to: event.target.value }))}
                disabled={sending}
                placeholder="comma or newline separated"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-cc`}>Cc</Label>
              <Input
                id={`${formId}-cc`}
                value={form.cc}
                onChange={(event) => setForm((prev) => ({ ...prev, cc: event.target.value }))}
                disabled={sending}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-bcc`}>Bcc</Label>
              <Input
                id={`${formId}-bcc`}
                value={form.bcc}
                onChange={(event) => setForm((prev) => ({ ...prev, bcc: event.target.value }))}
                disabled={sending}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-subject`}>Subject</Label>
              <Input
                id={`${formId}-subject`}
                value={form.subject}
                onChange={(event) => setForm((prev) => ({ ...prev, subject: event.target.value }))}
                disabled={sending}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-body`}>Message</Label>
              <Textarea
                id={`${formId}-body`}
                rows={8}
                value={form.body}
                onChange={(event) => setForm((prev) => ({ ...prev, body: event.target.value }))}
                disabled={sending}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-attachments`}>Attachments</Label>
              <input
                id={`${formId}-attachments`}
                type="file"
                multiple
                disabled={sending}
                onChange={(event) => setAttachments(Array.from(event.target.files ?? []))}
              />
            </div>
          </form>
        )}

        <DialogFooter>
          {fullySent ? (
            <Button type="button" onClick={() => handleOpenChange(false)}>
              Close
            </Button>
          ) : (
            <Button type="submit" form={formId} disabled={sending}>
              {sending ? 'Sending…' : 'Send'}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
