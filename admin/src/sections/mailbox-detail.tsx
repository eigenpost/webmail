/**
 * One mailbox in a panel at the side (the whole screen on a phone), opened from the Mailboxes page and
 * kept in the address (`?mailbox=`): its actions, its name, storage used against its limit, the
 * storage and daily sending limits, the addresses its mail isn't sent to, its extra addresses to add and
 * remove, and its recent sign-ins.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import {
  ApiError,
  addMailboxAddress,
  getMailbox,
  listMailboxSignIns,
  listSuppressed,
  patchMailbox,
  removeMailboxAddress,
  removeSuppressed,
  sendSetPasswordLink,
  setMailboxDisabled,
} from '@eigenpost/api'
import type { AdminMailbox, AdminMailboxDetail, MailboxLimits } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@eigenpost/ui/components/sheet'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AtSignIcon, MailXIcon } from 'lucide-react'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { AdminLoadError, CancelButton, ConfirmDialog, EmptyLine, StatusBadge, Time } from '@/sections/admin-shared'
import { SystemMailbox } from '@/sections/mailbox-system'
import type { MailboxAction } from '@/sections/mailboxes-section'
import { SignInList } from '@/sections/sign-ins-section'
import { adminErrorText, mailChangeErrorText, useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { SaveBar } from '@/sections/settings-card'
import { EntryField, EntryList, EntryName, type ListEntry } from '@/sections/access-rows'
import { isPattern } from '@/patterns'
import { formatSize } from '@/format'
import { useT } from '@/i18n'

export function MailboxDetailSheet({
  address,
  round,
  onClose,
  onChanged,
  onAct,
}: {
  address: string | null
  /** Changes after anything changed the mailbox, so the panel loads it again. */
  round: number
  onClose: () => void
  onChanged: () => void
  onAct: (action: MailboxAction) => void
}) {
  // The address stays while the panel animates closed.
  const [kept, setKept] = useState(address)
  if (address !== null && address !== kept) setKept(address)

  return (
    <Sheet
      open={address !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <SheetContent side="end" className="gap-0 overflow-y-auto data-[side=end]:w-full data-[side=end]:sm:max-w-lg">
        {kept !== null && <MailboxDetail key={`${kept}-${round}`} address={kept} onChanged={onChanged} onAct={onAct} />}
      </SheetContent>
    </Sheet>
  )
}

function MailboxDetail({ address, onChanged, onAct }: { address: string; onChanged: () => void; onAct: (action: MailboxAction) => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => getMailbox(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  const [saved, setSaved] = useState<AdminMailboxDetail | null>(null)
  const mailbox = saved ?? data
  const summary: AdminMailbox | null =
    mailbox === null ? null : { address: mailbox.address, addresses: mailbox.addresses, disabled: mailbox.disabled, system: mailbox.system }
  const [sendingLink, setSendingLink] = useState(false)
  // The mailbox says whether a link can go; the link's own `404 unsupported` still counts, should that change meanwhile.
  const [noSystemMail, setNoSystemMail] = useState(false)
  const linkReason =
    offlineReason ??
    (mailbox === null
      ? undefined
      : mailbox.system
        ? t('admin.mailboxes.linkSystem')
        : noSystemMail || !mailbox.setPasswordLinks
          ? t('admin.mailboxes.linkNoSystemMail')
          : undefined)

  function changed() {
    onChanged()
  }

  async function turnOn() {
    const startedAt = Date.now()
    try {
      await setMailboxDisabled(address, false)
      changed()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.mailboxes.updateFailed'), startedAt })
    }
  }

  return (
    <>
      <SheetHeader className="gap-2 border-b pe-12">
        <SheetTitle className="break-all">{address}</SheetTitle>
        <SheetDescription className={cn(!mailbox?.name && 'sr-only')}>{mailbox?.name || t('admin.mailboxes.detail')}</SheetDescription>
        {summary !== null && (
          <div className="flex flex-wrap items-center gap-2 pt-1">
            {summary.disabled ? (
              <StatusBadge tone="warning">{t('admin.mailboxes.off')}</StatusBadge>
            ) : (
              <StatusBadge tone="good">{t('admin.mailboxes.active')}</StatusBadge>
            )}
            {summary.system && <StatusBadge tone="neutral">{t('admin.mailboxes.system')}</StatusBadge>}
            <span className="ms-auto flex flex-wrap gap-1.5">
              <UnavailableIf reason={offlineReason}>
                <Button type="button" variant="outline" size="sm" onClick={() => onAct({ kind: 'reset', mailbox: summary })}>
                  {t('admin.mailboxes.resetPassword')}
                </Button>
              </UnavailableIf>
              <UnavailableIf reason={linkReason}>
                <Button type="button" variant="outline" size="sm" onClick={() => setSendingLink(true)}>
                  {t('admin.mailboxes.sendLink')}
                </Button>
              </UnavailableIf>
              <UnavailableIf reason={offlineReason}>
                {summary.disabled ? (
                  <Button type="button" variant="outline" size="sm" onClick={() => void turnOn()}>
                    {t('admin.turnOn')}
                  </Button>
                ) : (
                  <Button type="button" variant="outline" size="sm" onClick={() => onAct({ kind: 'turnOff', mailbox: summary })}>
                    {t('admin.turnOffEllipsis')}
                  </Button>
                )}
              </UnavailableIf>
              <UnavailableIf reason={offlineReason}>
                <Button type="button" variant="ghost" size="sm" className="text-destructive hover:bg-destructive/10 hover:text-destructive" onClick={() => onAct({ kind: 'delete', mailbox: summary })}>
                  {t('admin.deleteEllipsis')}
                </Button>
              </UnavailableIf>
            </span>
          </div>
        )}
      </SheetHeader>
      <div className="flex flex-col gap-8 p-4">
        {error !== null && <AdminLoadError error={error} fallback="admin.mailboxes.detailFailed" onRetry={reload} />}
        {mailbox === null && error === null && (
          <div className="flex flex-col gap-3" role="status">
            <span className="sr-only">{t('admin.loading')}</span>
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-32 w-full" />
          </div>
        )}
        {mailbox !== null && (
          <>
            <StorageMeter used={mailbox.storageUsed} limit={mailbox.storageLimit} />
            <LimitsForm
              mailbox={mailbox}
              onSaved={(next) => {
                setSaved(next)
                onChanged()
              }}
            />
            <SystemMailbox
              address={mailbox.address}
              system={mailbox.system}
              onChanged={(system) => {
                setSaved({ ...mailbox, system })
                onChanged()
              }}
            />
            <SuppressedAddresses address={mailbox.address} />
            <ExtraAddresses mailbox={mailbox} onChanged={changed} />
          </>
        )}
        <RecentSignIns address={address} />
      </div>
      <SetPasswordLinkDialog
        open={sendingLink}
        address={address}
        onUnsupported={() => setNoSystemMail(true)}
        onClose={() => setSendingLink(false)}
      />
    </>
  )
}

/** Mails a link to an address outside the mailbox, where its owner chooses the password; the administrator never sees it. */
function SetPasswordLinkDialog({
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

/** Addresses this mailbox's mail isn't sent to, after a bounce or complaint or by hand; Remove sends to it again. */
function SuppressedAddresses({ address }: { address: string }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listSuppressed(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  const [busy, setBusy] = useState(false)
  const [removeError, setRemoveError] = useState<string | null>(null)

  const entries = (data ?? []).map(
    (item): ListEntry => ({
      key: item.address,
      label: item.address,
      name: <EntryName match={item.address} />,
      detail: (
        <>
          {item.manual && !item.reason ? t('admin.suppressed.manual') : item.reason}
          {' · '}
          <Time at={item.at} />
        </>
      ),
      icon: MailXIcon,
    }),
  )

  async function remove(suppressed: string) {
    setBusy(true)
    setRemoveError(null)
    try {
      await removeSuppressed(address, suppressed)
    } catch (err) {
      setRemoveError(mailChangeErrorText(err, 'admin.suppressed.removeFailed'))
    } finally {
      setBusy(false)
      reload()
    }
  }

  return (
    <section className="flex flex-col gap-2" aria-labelledby={`${id}-title`}>
      <h3 id={`${id}-title`} className="text-sm font-semibold">
        {t('admin.suppressed.title')}
      </h3>
      {error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.suppressed.loadFailed')}
        </Notice>
      )}
      {data === null && error === null && <Skeleton className="h-16 w-full" />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.access.list.empty')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <EntryList
          title={t('admin.suppressed.title')}
          labelledBy={`${id}-title`}
          entries={entries}
          disabled={busy || offlineReason !== undefined}
          describedBy={offlineReason !== undefined ? `${id}-unavailable` : undefined}
          onRemove={(suppressed) => void remove(suppressed)}
        />
      )}
      {data !== null && data.length > 0 && offlineReason !== undefined && (
        <p id={`${id}-unavailable`} className="text-[0.8rem] text-muted-foreground">
          {offlineReason}
        </p>
      )}
      {removeError !== null && <Notice tone="danger">{removeError}</Notice>}
    </section>
  )
}

function ExtraAddresses({ mailbox, onChanged }: { mailbox: AdminMailboxDetail; onChanged: () => void }) {
  const t = useT()
  const id = useId()
  const offlineReason = useOfflineReason()
  const domain = mailbox.address.split('@')[1] ?? ''
  const [extra, setExtra] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const title = t('admin.extra.title')

  // A name alone is taken at this mailbox's domain.
  const typed = extra.trim().toLowerCase()
  const address = typed === '' ? '' : typed.includes('@') ? typed : `${typed}@${domain}`
  const taken = mailbox.addresses.includes(address) || address === mailbox.address
  const valid = address !== '' && !address.startsWith('*') && address.includes('@') && isPattern(address)
  const entry = (value: string): ListEntry => ({ key: value, label: value, name: <EntryName match={value} />, icon: AtSignIcon })

  async function add(value: string) {
    setBusy(true)
    setError(null)
    try {
      await addMailboxAddress(mailbox.address, value)
      onChanged()
    } catch (err) {
      setError(adminErrorText(err, 'admin.extra.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <h3 id={`${id}-title`} className="text-sm font-semibold">
        {title}
      </h3>
      <EntryList
        title={title}
        labelledBy={`${id}-title`}
        entries={mailbox.addresses.map(entry)}
        empty={t('admin.access.list.empty')}
        disabled={busy || offlineReason !== undefined}
        onRemove={setRemoving}
        field={
          <EntryField
            label={t('admin.extra.new')}
            placeholder={`hello@${domain}`}
            value={extra}
            choices={valid && !taken ? [entry(address)] : []}
            none={t(taken ? 'admin.access.duplicate' : 'admin.extra.invalid')}
            disabled={busy || offlineReason !== undefined}
            describedBy={offlineReason === undefined ? undefined : `${id}-offline`}
            onChange={(value) => {
              setExtra(value)
              setError(null)
            }}
            onPick={(value) => void add(value)}
          />
        }
      />
      {offlineReason !== undefined && (
        <p id={`${id}-offline`} className="text-[0.8rem] text-muted-foreground">
          {offlineReason}
        </p>
      )}
      {error !== null && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <ConfirmDialog
        open={removing !== null}
        title={t('admin.extra.removeTitle', { address: removing ?? '' })}
        body={t('admin.extra.removeWarning')}
        confirm={t('admin.remove')}
        failed="admin.extra.removeFailed"
        onConfirm={async () => {
          if (removing === null) return
          await removeMailboxAddress(mailbox.address, removing)
          onChanged()
        }}
        onClose={() => setRemoving(null)}
      />
    </div>
  )
}

function StorageMeter({ used, limit }: { used: number; limit: number }) {
  const t = useT()
  const share = limit > 0 ? Math.min(used / limit, 1) : 0
  const text = limit > 0 ? t('admin.mailboxes.storageOf', { used: formatSize(used), limit: formatSize(limit) }) : t('admin.mailboxes.storageUsed', { used: formatSize(used) })
  return (
    <section className="flex flex-col gap-2" aria-labelledby="mailbox-storage">
      <h3 id="mailbox-storage" className="text-sm font-semibold">
        {t('admin.mailboxes.storage')}
      </h3>
      <p className="text-sm tabular-nums">{text}</p>
      {limit > 0 && (
        <div
          role="meter"
          aria-labelledby="mailbox-storage"
          aria-valuemin={0}
          aria-valuemax={limit}
          aria-valuenow={Math.min(used, limit)}
          aria-valuetext={text}
          className="h-2 w-full overflow-hidden rounded-full bg-muted"
        >
          <div
            className={cn('h-full rounded-full', share >= 0.9 ? 'bg-destructive' : share >= 0.75 ? 'bg-warning' : 'bg-primary')}
            style={{ width: `${share * 100}%` }}
          />
        </div>
      )}
    </section>
  )
}

type SizeUnit = 'MB' | 'GB'
const UNIT_BYTES: Record<SizeUnit, number> = { MB: 1000 ** 2, GB: 1000 ** 3 }

/** A storage limit as the form shows it: whole gigabytes when it divides, else megabytes; 0 is none. */
function splitSize(bytes: number): { amount: string; unit: SizeUnit } {
  if (bytes <= 0) return { amount: '', unit: 'GB' }
  if (bytes % UNIT_BYTES.GB === 0) return { amount: String(bytes / UNIT_BYTES.GB), unit: 'GB' }
  return { amount: String(Math.round(bytes / UNIT_BYTES.MB)), unit: 'MB' }
}

/** A whole number of at least 0 from a field; empty is 0 (no limit), anything else is invalid. */
function parseLimit(text: string): number | null {
  const trimmed = text.trim()
  if (trimmed === '') return 0
  if (!/^\d+(\.\d+)?$/.test(trimmed)) return null
  return Number(trimmed)
}

function LimitsForm({ mailbox, onSaved }: { mailbox: AdminMailboxDetail; onSaved: (mailbox: AdminMailboxDetail) => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const initialSize = splitSize(mailbox.storageLimit)
  const [storage, setStorage] = useState(initialSize.amount)
  const [unit, setUnit] = useState<SizeUnit>(initialSize.unit)
  const [send, setSend] = useState(mailbox.sendLimit > 0 ? String(mailbox.sendLimit) : '')
  const [recipients, setRecipients] = useState(mailbox.newRecipientLimit > 0 ? String(mailbox.newRecipientLimit) : '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const storageAmount = parseLimit(storage)
    const sendLimit = parseLimit(send)
    const recipientLimit = parseLimit(recipients)
    if (storageAmount === null || sendLimit === null || recipientLimit === null || !Number.isInteger(sendLimit) || !Number.isInteger(recipientLimit)) {
      setError(t('admin.mailboxes.limitInvalid'))
      return
    }
    const storageLimit = Math.round(storageAmount * UNIT_BYTES[unit])
    const changes: MailboxLimits = {}
    if (storageLimit !== mailbox.storageLimit) changes.storageLimit = storageLimit
    if (sendLimit !== mailbox.sendLimit) changes.sendLimit = sendLimit
    if (recipientLimit !== mailbox.newRecipientLimit) changes.newRecipientLimit = recipientLimit
    if (Object.keys(changes).length === 0) return
    const startedAt = Date.now()
    setBusy(true)
    setError(null)
    try {
      const next = await patchMailbox(mailbox.address, changes)
      onSaved(next)
      notify({ tone: 'success', text: t('admin.mailboxes.limitsSaved'), startedAt })
    } catch (err) {
      setError(adminErrorText(err, 'admin.mailboxes.limitsFailed'))
    } finally {
      setBusy(false)
    }
  }

  const units: Array<{ value: SizeUnit; label: string }> = [
    { value: 'MB', label: 'MB' },
    { value: 'GB', label: 'GB' },
  ]

  return (
    <form className="flex flex-col gap-4" aria-labelledby={`${id}-title`} onSubmit={(event) => void handleSubmit(event)}>
      <h3 id={`${id}-title`} className="text-sm font-semibold">
        {t('admin.mailboxes.limits')}
      </h3>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-storage`}>{t('admin.mailboxes.storageLimit')}</Label>
        <div className="flex gap-2">
          <Input
            id={`${id}-storage`}
            inputMode="decimal"
            autoComplete="off"
            placeholder={t('admin.mailboxes.noLimit')}
            className="min-w-0 flex-1"
            value={storage}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error` : undefined}
            onChange={(event) => setStorage(event.target.value)}
          />
          <Select
            value={unit}
            onValueChange={(value) => {
              if (value === 'MB' || value === 'GB') setUnit(value)
            }}
            items={units}
          >
            <SelectTrigger aria-label={t('admin.mailboxes.unit')} className="w-20">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {units.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-send`}>{t('admin.mailboxes.sendLimit')}</Label>
          <Input
            id={`${id}-send`}
            inputMode="numeric"
            autoComplete="off"
            placeholder={t('admin.mailboxes.noLimit')}
            value={send}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error` : undefined}
            onChange={(event) => setSend(event.target.value)}
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-recipients`}>{t('admin.mailboxes.newRecipientLimit')}</Label>
          <Input
            id={`${id}-recipients`}
            inputMode="numeric"
            autoComplete="off"
            placeholder={t('admin.mailboxes.noLimit')}
            value={recipients}
            aria-invalid={error !== null}
            aria-describedby={error !== null ? `${id}-error` : undefined}
            onChange={(event) => setRecipients(event.target.value)}
          />
        </div>
      </div>
      {error !== null && (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <SaveBar in="drawer">
        <UnavailableIf reason={offlineReason}>
          <Button type="submit" disabled={busy}>
            {busy ? t('admin.saving') : t('admin.mailboxes.saveLimits')}
          </Button>
        </UnavailableIf>
      </SaveBar>
    </form>
  )
}

function RecentSignIns({ address }: { address: string }) {
  const t = useT()
  const load = useCallback(() => listMailboxSignIns(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  return (
    <section className="flex flex-col gap-2" aria-labelledby="mailbox-sign-ins">
      <h3 id="mailbox-sign-ins" className="text-sm font-semibold">
        {t('admin.mailboxes.recentSignIns')}
      </h3>
      {error !== null && (
        <Notice
          tone="danger"
          action={
            <Button type="button" variant="outline" size="sm" onClick={reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {adminErrorText(error, 'admin.signIns.loadFailed')}
        </Notice>
      )}
      {data === null && error === null && <Skeleton className="h-16 w-full" />}
      {data !== null && data.length === 0 && <p className="text-sm text-muted-foreground">{t('admin.signIns.none')}</p>}
      {/* The panel is narrow at any width, so the rows stay stacked. */}
      {data !== null && data.length > 0 && <SignInList signIns={data.slice(0, 10)} />}
    </section>
  )
}
