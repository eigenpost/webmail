/**
 * Settings → Mailboxes, administrators only: one domain's mailboxes on the bundled mail server
 * (`?domain=`). A mailbox is added with a password, or by an invitation mailed to the person's
 * current address; each can have its password reset, be disabled and enabled, or be deleted once
 * its address is typed.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { AdminHeader, AdminListSkeleton, AdminLoadError, DomainPicker } from '@/components/admin/admin-shared'
import { adminErrorText, isNoServer, useAdminDomains, useAdminLoad, useDomainParam } from '@/hooks/use-admin'
import { Button } from '@imapio/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@imapio/ui/components/dialog'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { UnavailableIf } from '@/components/unavailable'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@/context/notify-context'
import { ApiError, addMailbox, deleteMailbox, inviteMailbox, listMailboxes, setMailboxDisabled, setMailboxPassword } from '@/lib/api'
import type { AdminMailbox } from '@imapio/api/types'
import { useT } from '@/i18n'

// A dot-atom local part: the characters an address may carry unquoted, dots only between them.
const LOCAL_PART = /^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/

function validLocalPart(name: string): boolean {
  return name.length <= 64 && LOCAL_PART.test(name)
}

export function MailboxesSection() {
  const t = useT()
  const domains = useAdminDomains()
  const [domain, setDomain] = useDomainParam(domains.data)
  const load = useCallback(() => listMailboxes(domain), [domain])
  const mailboxes = useAdminLoad(domain ? load : null)
  const [resetting, setResetting] = useState<AdminMailbox | null>(null)
  const [deleting, setDeleting] = useState<AdminMailbox | null>(null)

  const error = domains.error ?? mailboxes.error
  const retry = domains.error !== null ? domains.reload : mailboxes.reload

  return (
    <div className="flex flex-col gap-6">
      <AdminHeader title="settings.section.mailboxes" />

      {domains.data !== null && <DomainPicker domains={domains.data} value={domain} onChange={setDomain} />}

      {domain && !isNoServer(error) && <AddMailboxForm domain={domain} onAdded={mailboxes.reload} />}

      {error !== null && (
        <AdminLoadError
          error={error}
          fallback={domains.error !== null ? 'settings.admin.domains.loadFailed' : 'settings.admin.mailboxes.loadFailed'}
          onRetry={retry}
        />
      )}

      {domains.data !== null && domains.data.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.admin.domains.none')}</p>
      )}

      {error === null && (domains.data === null || (domain && mailboxes.data === null)) && <AdminListSkeleton />}

      {mailboxes.data !== null && mailboxes.data.length === 0 && (
        <p className="text-sm text-muted-foreground">{t('settings.admin.mailboxes.none')}</p>
      )}

      {mailboxes.data !== null && mailboxes.data.length > 0 && (
        <ul className="flex max-w-2xl flex-col gap-1">
          {mailboxes.data.map((mailbox) => (
            <MailboxRow
              key={mailbox.address}
              mailbox={mailbox}
              onChanged={mailboxes.reload}
              onReset={() => setResetting(mailbox)}
              onDelete={() => setDeleting(mailbox)}
            />
          ))}
        </ul>
      )}

      <ResetPasswordDialog mailbox={resetting} onClose={() => setResetting(null)} />
      <DeleteMailboxDialog
        mailbox={deleting}
        onClose={() => setDeleting(null)}
        onDeleted={() => {
          mailboxes.reload()
          domains.reload()
        }}
      />
    </div>
  )
}

function MailboxRow({
  mailbox,
  onChanged,
  onReset,
  onDelete,
}: {
  mailbox: AdminMailbox
  onChanged: () => void
  onReset: () => void
  onDelete: () => void
}) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [busy, setBusy] = useState(false)

  async function toggleDisabled() {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await setMailboxDisabled(mailbox.address, !mailbox.disabled)
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'settings.admin.mailboxes.updateFailed'), startedAt })
    } finally {
      setBusy(false)
    }
  }

  return (
    <li className="flex flex-col gap-2 rounded-lg border p-3 text-sm sm:flex-row sm:items-center sm:gap-3">
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex flex-wrap items-center gap-2">
          <span className={mailbox.disabled ? 'break-all text-muted-foreground' : 'break-all'}>{mailbox.address}</span>
          {mailbox.disabled && (
            <span className="rounded-md bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground">
              {t('settings.admin.mailboxes.disabled')}
            </span>
          )}
        </span>
        {mailbox.addresses.length > 0 && (
          <span className="text-xs break-all text-muted-foreground">{mailbox.addresses.join(', ')}</span>
        )}
      </span>
      <span className="flex flex-wrap gap-2">
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" onClick={onReset}>
            {t('settings.admin.mailboxes.resetPassword')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void toggleDisabled()}>
            {mailbox.disabled ? t('settings.admin.mailboxes.enable') : t('settings.admin.mailboxes.disable')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="ghost" size="sm" className="hover:text-destructive" onClick={onDelete}>
            {t('settings.shared.deleteEllipsis')}
          </Button>
        </UnavailableIf>
      </span>
    </li>
  )
}

type SignIn = 'password' | 'invitation'

function AddMailboxForm({ domain, onAdded }: { domain: string; onAdded: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [name, setName] = useState('')
  const [signIn, setSignIn] = useState<SignIn>('password')
  const [password, setPassword] = useState('')
  const [invite, setInvite] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ field: 'address' | 'secret'; text: string } | null>(null)

  const trimmedName = name.trim()
  const address = trimmedName ? `${trimmedName}@${domain}` : ''

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const startedAt = Date.now()
    if (!validLocalPart(trimmedName)) {
      setError({ field: 'address', text: t('settings.invitations.invalidName') })
      return
    }
    setError(null)
    setBusy(true)
    try {
      if (signIn === 'password') {
        await addMailbox(address, password)
      } else {
        await inviteMailbox(address, invite.trim())
        notify({ tone: 'success', text: t('settings.invitations.sent', { address: invite.trim() }), startedAt })
      }
      setName('')
      setPassword('')
      setInvite('')
      onAdded()
    } catch (err) {
      const text = adminErrorText(err, 'settings.admin.mailboxes.addFailed')
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'exists' || code === 'address_taken' || code === 'domain_not_allowed') setError({ field: 'address', text })
      else if (code === 'invalid_password' || code === 'password_rejected' || code === 'invalid_address') setError({ field: 'secret', text })
      else setError({ field: 'address', text })
    } finally {
      setBusy(false)
    }
  }

  const choices: Array<{ value: SignIn; label: string }> = [
    { value: 'password', label: t('settings.admin.mailboxes.byPassword') },
    { value: 'invitation', label: t('settings.admin.mailboxes.byInvitation') },
  ]

  return (
    <form className="flex max-w-sm flex-col gap-3" onSubmit={(event) => void handleSubmit(event)}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-name`}>{t('settings.admin.mailboxes.new')}</Label>
        <div className="flex items-center gap-1.5">
          <Input
            id={`${id}-name`}
            required
            autoComplete="off"
            spellCheck={false}
            className="min-w-0 flex-1"
            value={name}
            aria-invalid={error?.field === 'address'}
            aria-describedby={error?.field === 'address' ? `${id}-address-error` : undefined}
            onChange={(event) => setName(event.target.value)}
          />
          <span className="max-w-[60%] truncate text-sm text-muted-foreground">@{domain}</span>
        </div>
        {error?.field === 'address' && (
          <p id={`${id}-address-error`} role="alert" className="text-sm text-destructive">
            {error.text}
          </p>
        )}
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-sign-in`}>{t('settings.admin.mailboxes.signIn')}</Label>
        <Select
          value={signIn}
          onValueChange={(value) => {
            if (value === 'password' || value === 'invitation') {
              setSignIn(value)
              setError(null)
            }
          }}
          items={choices}
        >
          <SelectTrigger id={`${id}-sign-in`} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {choices.map((choice) => (
              <SelectItem key={choice.value} value={choice.value}>
                {choice.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {signIn === 'password' ? (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-password`}>{t('settings.admin.password')}</Label>
          <Input
            id={`${id}-password`}
            type="password"
            required
            autoComplete="new-password"
            value={password}
            aria-invalid={error?.field === 'secret'}
            aria-describedby={error?.field === 'secret' ? `${id}-secret-error` : undefined}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>
      ) : (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-invite`}>{t('settings.invitations.currentEmail')}</Label>
          <Input
            id={`${id}-invite`}
            type="email"
            required
            value={invite}
            aria-invalid={error?.field === 'secret'}
            aria-describedby={error?.field === 'secret' ? `${id}-secret-error` : undefined}
            onChange={(event) => setInvite(event.target.value)}
          />
        </div>
      )}
      {error?.field === 'secret' && (
        <p id={`${id}-secret-error`} role="alert" className="-mt-1.5 text-sm text-destructive">
          {error.text}
        </p>
      )}

      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy} className="self-start">
          {signIn === 'password' ? t('settings.admin.mailboxes.add') : t('settings.invitations.send')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

function ResetPasswordDialog({ mailbox, onClose }: { mailbox: AdminMailbox | null; onClose: () => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(mailbox)
  if (mailbox !== null && mailbox !== kept) {
    setKept(mailbox)
    setPassword('')
    setError(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (mailbox === null) return
    const startedAt = Date.now()
    setPending(true)
    setError(null)
    try {
      await setMailboxPassword(mailbox.address, password)
      onClose()
      notify({ tone: 'success', text: t('settings.admin.mailboxes.passwordReset'), startedAt })
    } catch (err) {
      setError(adminErrorText(err, 'settings.admin.mailboxes.resetFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="break-all">{t('settings.admin.mailboxes.resetTitle', { address: kept?.address ?? '' })}</DialogTitle>
        </DialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-password`}>{t('settings.security.password.new')}</Label>
            <Input
              id={`${id}-password`}
              type="password"
              required
              autoFocus
              autoComplete="new-password"
              value={password}
              disabled={pending}
              onChange={(event) => setPassword(event.target.value)}
            />
          </div>
        </form>
        <DialogFooter>
          <Button type="submit" form={`${id}-form`} disabled={pending}>
            {t('settings.admin.mailboxes.reset')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function DeleteMailboxDialog({
  mailbox,
  onClose,
  onDeleted,
}: {
  mailbox: AdminMailbox | null
  onClose: () => void
  onDeleted: () => void
}) {
  const t = useT()
  const id = useId()
  const [typed, setTyped] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(mailbox)
  if (mailbox !== null && mailbox !== kept) {
    setKept(mailbox)
    setTyped('')
    setError(null)
  }
  const matches = kept !== null && typed.trim().toLowerCase() === kept.address.toLowerCase()

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (mailbox === null || !matches) return
    setPending(true)
    setError(null)
    try {
      await deleteMailbox(mailbox.address, typed.trim())
      onClose()
      onDeleted()
    } catch (err) {
      setError(adminErrorText(err, 'settings.admin.mailboxes.deleteFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="break-all">{t('settings.shared.deleteConfirm', { name: kept?.address ?? '' })}</DialogTitle>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">{t('settings.admin.mailboxes.deleteWarning')}</p>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-confirm`}>{t('settings.admin.mailboxes.typeAddress')}</Label>
            <Input
              id={`${id}-confirm`}
              required
              autoFocus
              autoComplete="off"
              spellCheck={false}
              value={typed}
              disabled={pending}
              onChange={(event) => setTyped(event.target.value)}
            />
          </div>
        </form>
        <DialogFooter>
          <Button type="submit" form={`${id}-form`} variant="destructive" disabled={pending || !matches}>
            {t('settings.admin.mailboxes.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
