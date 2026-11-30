/**
 * One mailbox in a panel at the side (the whole screen on a phone): its name, storage used against
 * its limit, the storage and daily sending limits to change, its extra addresses and its recent
 * sign-ins. Extra addresses are changed on the Addresses page.
 */
import { useCallback, useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { getMailbox, listMailboxSignIns, patchMailbox } from '@imapio/api'
import type { AdminMailboxDetail, MailboxLimits } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import { Input } from '@imapio/ui/components/input'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@imapio/ui/components/sheet'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { cn } from '@imapio/ui/lib/utils'
import { AdminLoadError, EmptyLine, StatusBadge } from '@/sections/admin-shared'
import { SignInRows } from '@/sections/sign-ins-section'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatSize } from '@/format'
import { useT } from '@/i18n'

export function MailboxDetailSheet({
  address,
  onClose,
  onChanged,
}: {
  address: string | null
  onClose: () => void
  onChanged: () => void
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
      <SheetContent
        side="end"
        className="gap-0 overflow-y-auto data-[side=end]:w-full data-[side=end]:sm:max-w-lg"
      >
        {kept !== null && <MailboxDetail key={kept} address={kept} onChanged={onChanged} />}
      </SheetContent>
    </Sheet>
  )
}

function MailboxDetail({ address, onChanged }: { address: string; onChanged: () => void }) {
  const t = useT()
  const load = useCallback(() => getMailbox(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  const [saved, setSaved] = useState<AdminMailboxDetail | null>(null)
  const mailbox = saved ?? data

  return (
    <>
      <SheetHeader className="border-b pe-12">
        <SheetTitle className="break-all">{address}</SheetTitle>
        <SheetDescription className={cn(!mailbox?.name && 'sr-only')}>{mailbox?.name || t('admin.mailboxes.detail')}</SheetDescription>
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
            {mailbox.disabled && (
              <StatusBadge tone="neutral">{t('admin.mailboxes.disabled')}</StatusBadge>
            )}
            <StorageMeter used={mailbox.storageUsed} limit={mailbox.storageLimit} />
            <LimitsForm
              mailbox={mailbox}
              onSaved={(next) => {
                setSaved(next)
                onChanged()
              }}
            />
            <section className="flex flex-col gap-2" aria-labelledby="mailbox-extra">
              <div className="flex items-center justify-between gap-2">
                <h3 id="mailbox-extra" className="text-sm font-medium">
                  {t('admin.extra.title')}
                </h3>
                <Button
                  variant="link"
                  size="sm"
                  className="h-auto px-0"
                  nativeButton={false}
                  render={<Link to={`/addresses?domain=${encodeURIComponent(address.split('@')[1] ?? '')}`} />}
                >
                  {t('admin.mailboxes.manageAddresses')}
                </Button>
              </div>
              {mailbox.addresses.length === 0 ? (
                <EmptyLine>{t('admin.extra.none')}</EmptyLine>
              ) : (
                <ul className="flex flex-col gap-1 text-sm">
                  {mailbox.addresses.map((extra) => (
                    <li key={extra} className="break-all">
                      {extra}
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </>
        )}
        <RecentSignIns address={address} />
      </div>
    </>
  )
}

function StorageMeter({ used, limit }: { used: number; limit: number }) {
  const t = useT()
  const share = limit > 0 ? Math.min(used / limit, 1) : 0
  const text = limit > 0 ? t('admin.mailboxes.storageOf', { used: formatSize(used), limit: formatSize(limit) }) : t('admin.mailboxes.storageUsed', { used: formatSize(used) })
  return (
    <section className="flex flex-col gap-2" aria-labelledby="mailbox-storage">
      <h3 id="mailbox-storage" className="text-sm font-medium">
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
            className={cn('h-full rounded-full', share >= 0.9 ? 'bg-destructive' : share >= 0.75 ? 'bg-amber-500' : 'bg-primary')}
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
      <h3 id={`${id}-title`} className="text-sm font-medium">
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
      <UnavailableIf reason={offlineReason}>
        <Button type="submit" disabled={busy} className="self-start">
          {busy ? t('admin.saving') : t('admin.aliases.save')}
        </Button>
      </UnavailableIf>
    </form>
  )
}

function RecentSignIns({ address }: { address: string }) {
  const t = useT()
  const load = useCallback(() => listMailboxSignIns(address), [address])
  const { data, error, reload } = useAdminLoad(load)
  return (
    <section className="flex flex-col gap-2" aria-labelledby="mailbox-sign-ins">
      <h3 id="mailbox-sign-ins" className="text-sm font-medium">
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
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.signIns.none')}</EmptyLine>}
      {/* The panel is narrow at any width, so the rows stay stacked. */}
      {data !== null && data.length > 0 && <SignInRows signIns={data} showAddress={false} stacked />}
    </section>
  )
}
