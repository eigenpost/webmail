/**
 * `CredentialUpdateDialog` collects corrected connection details for an account
 * already flagged `credentialStatus: 'needs_update'` (FR-014) and calls
 * `updateAccountCredentials`, mirroring `add-account-dialog.tsx`'s `Dialog` pattern
 * closely — IMAP is required; SMTP and Sieve are each optional, toggled by their own
 * checkbox, matching `AccountConfigRequest`'s shape. Unlike `add-account-dialog.tsx`,
 * this dialog is pre-scoped to one existing `accountId` (PUT, not POST) rather than
 * creating a new account.
 *
 * On `422 invalid_account` or `404 not_found`, the dialog surfaces a clear error and
 * stays open (FR-015: "MUST leave the account flagged if the corrected details still
 * fail live verification") — it does not close, and the caller's flag remains until a
 * successful submission. A successful update closes the dialog and reports
 * "Credentials updated" in the bottom message (spec 014).
 *
 * No secret (IMAP/SMTP/Sieve password) is ever logged to the console; each is held
 * only in this component's local form state and included solely in the outgoing
 * `updateAccountCredentials` request body — never persisted beyond submission.
 */
import { useId, useState, type FormEvent } from 'react'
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useNotify } from '@/context/notify-context'
import { ApiError, updateAccountCredentials } from '@/lib/api'
import type { AccountConfigRequest } from '@/lib/api-types'

export interface CredentialUpdateDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** The flagged account whose stored credentials are being corrected. */
  accountId: string
  /** The account's mailbox address, shown in the dialog for context. */
  imapUsername: string
  /** Called after a successful update (204), before the dialog closes. */
  onUpdated?: () => void
}

type TlsMode = 'none' | 'starttls' | 'tls'

const TLS_MODE_LABELS: Record<TlsMode, string> = {
  tls: 'TLS',
  starttls: 'STARTTLS',
  none: 'None',
}

interface ProtocolFormState {
  host: string
  port: string
  tlsMode: TlsMode
  username: string
  secret: string
}

const emptyProtocol: ProtocolFormState = { host: '', port: '', tlsMode: 'tls', username: '', secret: '' }

const initialFormState = {
  imap: { host: '', port: '993', tlsMode: 'tls' as TlsMode, username: '', secret: '' },
  smtpEnabled: false,
  smtp: emptyProtocol,
  sieveEnabled: false,
  sieve: emptyProtocol,
}

/** Shared by the IMAP/SMTP/Sieve fieldsets — identical control, different id/value. */
function TlsModeSelect({
  id,
  value,
  onValueChange,
  disabled,
}: {
  id: string
  value: TlsMode
  onValueChange: (value: TlsMode) => void
  disabled: boolean
}) {
  return (
    <Select value={value} onValueChange={(next) => onValueChange(next as TlsMode)} disabled={disabled}>
      <SelectTrigger id={id} className="w-full">
        <SelectValue>{(v: TlsMode) => TLS_MODE_LABELS[v]}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="tls">TLS</SelectItem>
        <SelectItem value="starttls">STARTTLS</SelectItem>
        <SelectItem value="none">None</SelectItem>
      </SelectContent>
    </Select>
  )
}

function toConfig(protocol: ProtocolFormState): AccountConfigRequest['imap'] {
  return {
    host: protocol.host.trim(),
    port: Number(protocol.port),
    tlsMode: protocol.tlsMode,
    username: protocol.username.trim(),
    secret: protocol.secret,
  }
}

export function CredentialUpdateDialog({
  open,
  onOpenChange,
  accountId,
  imapUsername,
  onUpdated,
}: CredentialUpdateDialogProps) {
  const [form, setForm] = useState(initialFormState)
  const [submitting, setSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const formId = useId()
  const notify = useNotify()

  function handleOpenChange(nextOpen: boolean) {
    if (!nextOpen) {
      setForm(initialFormState)
      setErrorMessage(null)
    }
    onOpenChange(nextOpen)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    setErrorMessage(null)
    setSubmitting(true)

    const cfg: AccountConfigRequest = {
      imap: toConfig(form.imap),
      smtp: form.smtpEnabled ? toConfig(form.smtp) : null,
      sieve: form.sieveEnabled ? toConfig(form.sieve) : null,
    }

    try {
      await updateAccountCredentials(accountId, cfg)
      onUpdated?.()
      handleOpenChange(false)
      notify({ tone: 'success', text: 'Credentials updated', startedAt })
    } catch (err) {
      if (err instanceof ApiError) {
        // FR-015: a clear error, and the account remains flagged — this dialog stays
        // open (no handleOpenChange(false) call) regardless of error code.
        setErrorMessage(err.message || 'Those connection details could not be verified.')
      } else {
        setErrorMessage('Could not update this account. Please try again.')
      }
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Update credentials</DialogTitle>
          <DialogDescription className="break-all">{imapUsername}</DialogDescription>
        </DialogHeader>

        {errorMessage && (
          <div role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {errorMessage}
          </div>
        )}

        <form id={formId} className="flex max-h-[60vh] flex-col gap-4 overflow-y-auto" onSubmit={handleSubmit}>
          <fieldset className="flex flex-col gap-3">
            <legend className="text-sm font-medium">IMAP</legend>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-imap-host`}>Host</Label>
              <Input
                id={`${formId}-imap-host`}
                required
                value={form.imap.host}
                onChange={(event) =>
                  setForm((prev) => ({ ...prev, imap: { ...prev.imap, host: event.target.value } }))
                }
                disabled={submitting}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-imap-port`}>Port</Label>
              <Input
                id={`${formId}-imap-port`}
                type="number"
                required
                value={form.imap.port}
                onChange={(event) =>
                  setForm((prev) => ({ ...prev, imap: { ...prev.imap, port: event.target.value } }))
                }
                disabled={submitting}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-imap-tls-mode`}>Security</Label>
              <TlsModeSelect
                id={`${formId}-imap-tls-mode`}
                value={form.imap.tlsMode}
                onValueChange={(value) => setForm((prev) => ({ ...prev, imap: { ...prev.imap, tlsMode: value } }))}
                disabled={submitting}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-imap-username`}>Username</Label>
              <Input
                id={`${formId}-imap-username`}
                required
                value={form.imap.username}
                onChange={(event) =>
                  setForm((prev) => ({ ...prev, imap: { ...prev.imap, username: event.target.value } }))
                }
                disabled={submitting}
                autoComplete="username"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={`${formId}-imap-password`}>Password</Label>
              <Input
                id={`${formId}-imap-password`}
                type="password"
                required
                value={form.imap.secret}
                onChange={(event) =>
                  setForm((prev) => ({ ...prev, imap: { ...prev.imap, secret: event.target.value } }))
                }
                disabled={submitting}
                autoComplete="new-password"
              />
            </div>
          </fieldset>

          <fieldset className="flex flex-col gap-3">
            <div className="flex items-center gap-2">
              <input
                type="checkbox"
                id={`${formId}-smtp-enabled`}
                checked={form.smtpEnabled}
                onChange={(event) => setForm((prev) => ({ ...prev, smtpEnabled: event.target.checked }))}
                disabled={submitting}
              />
              <Label htmlFor={`${formId}-smtp-enabled`}>SMTP (optional)</Label>
            </div>
            {form.smtpEnabled && (
              <>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-smtp-host`}>Host</Label>
                  <Input
                    id={`${formId}-smtp-host`}
                    required
                    value={form.smtp.host}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, smtp: { ...prev.smtp, host: event.target.value } }))
                    }
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-smtp-port`}>Port</Label>
                  <Input
                    id={`${formId}-smtp-port`}
                    type="number"
                    required
                    value={form.smtp.port}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, smtp: { ...prev.smtp, port: event.target.value } }))
                    }
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-smtp-tls-mode`}>Security</Label>
                  <TlsModeSelect
                    id={`${formId}-smtp-tls-mode`}
                    value={form.smtp.tlsMode}
                    onValueChange={(value) => setForm((prev) => ({ ...prev, smtp: { ...prev.smtp, tlsMode: value } }))}
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-smtp-username`}>Username</Label>
                  <Input
                    id={`${formId}-smtp-username`}
                    required
                    value={form.smtp.username}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, smtp: { ...prev.smtp, username: event.target.value } }))
                    }
                    disabled={submitting}
                    autoComplete="username"
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-smtp-password`}>Password</Label>
                  <Input
                    id={`${formId}-smtp-password`}
                    type="password"
                    required
                    value={form.smtp.secret}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, smtp: { ...prev.smtp, secret: event.target.value } }))
                    }
                    disabled={submitting}
                    autoComplete="new-password"
                  />
                </div>
              </>
            )}
          </fieldset>

          <fieldset className="flex flex-col gap-3">
            <div className="flex items-center gap-2">
              <input
                type="checkbox"
                id={`${formId}-sieve-enabled`}
                checked={form.sieveEnabled}
                onChange={(event) => setForm((prev) => ({ ...prev, sieveEnabled: event.target.checked }))}
                disabled={submitting}
              />
              <Label htmlFor={`${formId}-sieve-enabled`}>Sieve filtering (optional)</Label>
            </div>
            {form.sieveEnabled && (
              <>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-sieve-host`}>Host</Label>
                  <Input
                    id={`${formId}-sieve-host`}
                    required
                    value={form.sieve.host}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, sieve: { ...prev.sieve, host: event.target.value } }))
                    }
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-sieve-port`}>Port</Label>
                  <Input
                    id={`${formId}-sieve-port`}
                    type="number"
                    required
                    value={form.sieve.port}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, sieve: { ...prev.sieve, port: event.target.value } }))
                    }
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-sieve-tls-mode`}>Security</Label>
                  <TlsModeSelect
                    id={`${formId}-sieve-tls-mode`}
                    value={form.sieve.tlsMode}
                    onValueChange={(value) =>
                      setForm((prev) => ({ ...prev, sieve: { ...prev.sieve, tlsMode: value } }))
                    }
                    disabled={submitting}
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-sieve-username`}>Username</Label>
                  <Input
                    id={`${formId}-sieve-username`}
                    required
                    value={form.sieve.username}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, sieve: { ...prev.sieve, username: event.target.value } }))
                    }
                    disabled={submitting}
                    autoComplete="username"
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor={`${formId}-sieve-password`}>Password</Label>
                  <Input
                    id={`${formId}-sieve-password`}
                    type="password"
                    required
                    value={form.sieve.secret}
                    onChange={(event) =>
                      setForm((prev) => ({ ...prev, sieve: { ...prev.sieve, secret: event.target.value } }))
                    }
                    disabled={submitting}
                    autoComplete="new-password"
                  />
                </div>
              </>
            )}
          </fieldset>
        </form>

        <DialogFooter>
          <Button type="submit" form={formId} disabled={submitting}>
            {submitting ? 'Updating…' : 'Update credentials'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
