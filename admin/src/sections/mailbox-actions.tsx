/**
 * What a mailbox's actions share wherever they are offered (its row, its quick look, its page): its state
 * as badges, the dialogs that ask before an action, and the set-password link's dialog.
 */
import { useId, useState, type FormEvent } from 'react'
import { ApiError, deleteMailbox, sendSetPasswordLink, setMailboxDisabled, setMailboxPassword } from '@eigenpost/api'
import type { AdminMailbox } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { CancelButton, ConfirmDialog, StatusBadge, TypeToConfirmDialog } from '@/sections/admin-shared'
import { adminErrorText } from '@/use-admin'
import type { MailboxAction } from '@/sections/mailbox-state'
import { useT } from '@/i18n'

/** The mailbox's state as badges: Active or Off, and System. */
export function MailboxBadges({ mailbox }: { mailbox: AdminMailbox }) {
  const t = useT()
  return (
    <>
      {mailbox.disabled ? (
        <StatusBadge tone="warning">{t('admin.mailboxes.off')}</StatusBadge>
      ) : (
        <StatusBadge tone="good">{t('admin.mailboxes.active')}</StatusBadge>
      )}
      {mailbox.system && <StatusBadge tone="neutral">{t('admin.mailboxes.system')}</StatusBadge>}
    </>
  )
}

/** The dialogs behind a mailbox's actions, from its row, its quick look, its page or the bar over the ticked rows. */
export function MailboxDialogs({
  action,
  onClose,
  onDone,
  onDeleted,
  reportMany,
}: {
  action: MailboxAction | null
  onClose: () => void
  onDone: () => void
  onDeleted?: (address: string) => void
  reportMany?: (results: PromiseSettledResult<unknown>[], startedAt: number) => void
}) {
  const t = useT()
  const mailbox = action !== null && action.kind !== 'turnOffMany' ? action.mailbox : null
  const many = action?.kind === 'turnOffMany' ? action.addresses : []
  return (
    <>
      <ResetPasswordDialog mailbox={action?.kind === 'reset' ? mailbox : null} onClose={onClose} />
      <ConfirmDialog
        open={action?.kind === 'turnOff'}
        title={t('admin.mailboxes.turnOffTitle', { address: mailbox?.address ?? '' })}
        body={t('admin.mailboxes.turnOffWarning')}
        confirm={t('admin.turnOff')}
        failed="admin.mailboxes.updateFailed"
        onConfirm={async () => {
          if (mailbox === null) return
          await setMailboxDisabled(mailbox.address, true)
          onDone()
        }}
        onClose={onClose}
      />
      <ConfirmDialog
        open={action?.kind === 'turnOffMany'}
        title={t('admin.mailboxes.turnOffManyTitle', { count: many.length })}
        body={t('admin.mailboxes.turnOffWarning')}
        confirm={t('admin.turnOff')}
        failed="admin.mailboxes.updateFailed"
        onConfirm={async () => {
          const startedAt = Date.now()
          const results = await Promise.allSettled(many.map((address) => setMailboxDisabled(address, true)))
          reportMany?.(results, startedAt)
          onDone()
        }}
        onClose={onClose}
      />
      <TypeToConfirmDialog
        open={action?.kind === 'delete'}
        title={t('admin.deleteConfirm', { name: mailbox?.address ?? '' })}
        body={t('admin.mailboxes.deleteWarning')}
        expected={mailbox?.address ?? ''}
        typeLabel={t('admin.mailboxes.typeAddress')}
        confirm={t('admin.mailboxes.delete')}
        failed="admin.mailboxes.deleteFailed"
        onConfirm={async (typed) => {
          if (mailbox === null) return
          await deleteMailbox(mailbox.address, typed)
          onDeleted?.(mailbox.address)
          onDone()
        }}
        onClose={onClose}
      />
    </>
  )
}

/** Mails a link to an address outside the mailbox, where its owner chooses the password; the administrator never sees it. */
export function SetPasswordLinkDialog({
  open,
  address,
  onUnsupported,
  onClose,
}: {
  open: boolean
  address: string
  onUnsupported: () => void
  onClose: () => void
}) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const [sendTo, setSendTo] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ field: boolean; text: string } | null>(null)

  function close() {
    if (busy) return
    setSendTo('')
    setError(null)
    onClose()
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const to = sendTo.trim()
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      await sendSetPasswordLink(address, to)
      setSendTo('')
      onClose()
      notify({ tone: 'success', text: t('admin.mailboxes.sendLinkSent', { address: to }), startedAt })
    } catch (err) {
      const code = err instanceof ApiError ? err.code : undefined
      if (code === 'unsupported') {
        onUnsupported()
        setError({ field: false, text: t('admin.mailboxes.linkNoSystemMail') })
      } else if (code === 'system_mailbox') {
        setError({ field: false, text: t('admin.mailboxes.linkSystem') })
      } else {
        setError({ field: code === 'invalid_address', text: adminErrorText(err, 'admin.mailboxes.sendLinkFailed') })
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) close()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="break-all">{t('admin.mailboxes.sendLinkTitle', { address })}</DialogTitle>
        </DialogHeader>
        {error !== null && !error.field && <Notice tone="danger">{error.text}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
          <Label htmlFor={`${id}-to`}>{t('admin.mailboxes.sendLinkTo')}</Label>
          <Input
            id={`${id}-to`}
            type="email"
            required
            autoFocus
            autoComplete="off"
            spellCheck={false}
            value={sendTo}
            disabled={busy}
            aria-invalid={error?.field === true}
            aria-describedby={error?.field === true ? `${id}-error` : undefined}
            onChange={(event) => setSendTo(event.target.value)}
          />
          {error?.field === true && (
            <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
              {error.text}
            </p>
          )}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {t('admin.mailboxes.sendLinkSubmit')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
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
      notify({ tone: 'success', text: t('admin.mailboxes.passwordReset'), startedAt })
    } catch (err) {
      setError(adminErrorText(err, 'admin.mailboxes.resetFailed'))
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
          <DialogTitle className="break-all">{t('admin.mailboxes.resetTitle', { address: kept?.address ?? '' })}</DialogTitle>
        </DialogHeader>
        {error && <Notice tone="danger">{error}</Notice>}
        <form id={`${id}-form`} className="flex flex-col gap-1.5" onSubmit={(event) => void handleSubmit(event)}>
          <Label htmlFor={`${id}-password`}>{t('admin.mailboxes.newPassword')}</Label>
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
        </form>
        <DialogFooter>
          <CancelButton disabled={pending} />
          <Button type="submit" form={`${id}-form`} disabled={pending}>
            {t('admin.mailboxes.reset')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
