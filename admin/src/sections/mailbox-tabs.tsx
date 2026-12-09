/**
 * The tabs of a mailbox's page. Addresses: its extra addresses. Delivery: its storage and daily sending
 * limits, saved together, and the addresses its mail isn't sent to, each with why in words before the
 * server's own reply. Access: its password actions, its recent sign-ins, its second factors with their reset,
 * its app passwords, then whether it is a system mailbox and its send keys.
 */
import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { addMailboxAddress, patchMailbox, removeMailboxAddress, removeSuppressed } from '@eigenpost/api'
import type { AdminMailbox, AdminMailboxDetail, MailboxLimits } from '@eigenpost/api/types'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { AtSignIcon, MailXIcon } from 'lucide-react'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { AdminListSkeleton, AdminLoadError, ConfirmDialog, EmptyLine, SectionHeading, Time } from '@/sections/admin-shared'
import { EntryField, EntryList, EntryName, type ListEntry } from '@/sections/access-rows'
import { useResetReason, type MailboxAction, type MailboxFacts } from '@/sections/mailbox-state'
import { SystemMailbox } from '@/sections/mailbox-system'
import { MailboxAppPasswords } from '@/sections/mailbox-app-passwords'
import { MailboxFactors } from '@/sections/mailbox-factors'
import { SaveButton, SettingCard } from '@/sections/settings-card'
import { SignInTable } from '@/sections/sign-ins-section'
import { Pager } from '@/data-table'
import { usePaged } from '@/list-state'
import { suppressedReason } from '@/suppressed-reason'
import { adminErrorText, mailChangeErrorText } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { isPattern } from '@/patterns'
import { formatCount, formatSize } from '@/format'
import { useT } from '@/i18n'

export interface MailboxTabProps {
  mailbox: AdminMailboxDetail
  facts: MailboxFacts
  /** Why a set-password link can't be sent, or undefined when it can. */
  linkReason: string | undefined
  onChanged: () => void
  onAct: (action: MailboxAction) => void
  onSendLink: () => void
}

function summaryOf(mailbox: AdminMailboxDetail): AdminMailbox {
  return { address: mailbox.address, addresses: mailbox.addresses, disabled: mailbox.disabled, system: mailbox.system }
}

export function MailboxAddressesTab({ mailbox, onChanged }: MailboxTabProps) {
  return <ExtraAddresses mailbox={mailbox} onChanged={onChanged} />
}

export function MailboxDeliveryTab({ mailbox, facts }: MailboxTabProps) {
  return (
    <div className="flex flex-col gap-10">
      <LimitsForm mailbox={mailbox} onSaved={facts.setSaved} />
      <SuppressedAddresses address={mailbox.address} facts={facts} />
    </div>
  )
}

export function MailboxAccessTab({ mailbox, facts, linkReason, onChanged, onAct, onSendLink }: MailboxTabProps) {
  // A second factor's reset also removes the app passwords: their list loads again after one.
  const [resets, setResets] = useState(0)
  return (
    <div className="flex flex-col gap-10">
      <Password mailbox={mailbox} linkReason={linkReason} onAct={onAct} onSendLink={onSendLink} />
      <SignIns facts={facts} />
      <MailboxFactors address={mailbox.address} onReset={() => setResets((n) => n + 1)} />
      <MailboxAppPasswords key={resets} address={mailbox.address} />
      <SystemMailbox
        address={mailbox.address}
        system={mailbox.system}
        onChanged={(system) => {
          facts.setSaved({ ...mailbox, system })
          onChanged()
        }}
      />
    </div>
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
    <section className="flex max-w-3xl flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading id={`${id}-title`} title={title} description={t('admin.extra.description')} />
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
            placeholder={t('admin.extra.placeholder', { domain })}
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
    </section>
  )
}

type SizeUnit = 'MB' | 'GB'
const UNIT_BYTES: Record<SizeUnit, number> = { MB: 1000 ** 2, GB: 1000 ** 3 }
const UNITS: ReadonlyArray<{ value: SizeUnit; label: string }> = [
  { value: 'MB', label: 'MB' },
  { value: 'GB', label: 'GB' },
]

/** A storage limit as the form shows it: whole gigabytes when it divides, else megabytes; 0 is none. */
function splitSize(bytes: number): { amount: string; unit: SizeUnit } {
  if (bytes <= 0) return { amount: '', unit: 'GB' }
  if (bytes % UNIT_BYTES.GB === 0) return { amount: String(bytes / UNIT_BYTES.GB), unit: 'GB' }
  return { amount: String(Math.round(bytes / UNIT_BYTES.MB)), unit: 'MB' }
}

/** A number of at least 0 from a field; empty is 0 (no limit), anything else is invalid. */
function parseLimit(text: string, whole: boolean): number | null {
  const trimmed = text.trim()
  if (trimmed === '') return 0
  if (!(whole ? /^\d+$/ : /^\d+(\.\d+)?$/).test(trimmed)) return null
  return Number(trimmed)
}

type LimitField = 'storage' | 'send' | 'recipients'

function LimitsForm({ mailbox, onSaved }: { mailbox: AdminMailboxDetail; onSaved: (mailbox: AdminMailboxDetail) => void }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const initialSize = splitSize(mailbox.storageLimit)
  const [storage, setStorage] = useState(initialSize.amount)
  const [unit, setUnit] = useState<SizeUnit>(initialSize.unit)
  const [send, setSend] = useState(mailbox.sendLimit > 0 ? String(mailbox.sendLimit) : '')
  const [recipients, setRecipients] = useState(mailbox.newRecipientLimit > 0 ? String(mailbox.newRecipientLimit) : '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // Each field is checked as typed, so only the one that is wrong is marked.
  const storageAmount = parseLimit(storage, false)
  const sendLimit = parseLimit(send, true)
  const recipientLimit = parseLimit(recipients, true)
  const invalid: Record<LimitField, boolean> = { storage: storageAmount === null, send: sendLimit === null, recipients: recipientLimit === null }
  const changes: MailboxLimits = {}
  if (storageAmount !== null) {
    const storageLimit = Math.round(storageAmount * UNIT_BYTES[unit])
    if (storageLimit !== mailbox.storageLimit) changes.storageLimit = storageLimit
  }
  if (sendLimit !== null && sendLimit !== mailbox.sendLimit) changes.sendLimit = sendLimit
  if (recipientLimit !== null && recipientLimit !== mailbox.newRecipientLimit) changes.newRecipientLimit = recipientLimit
  const dirty = Object.keys(changes).length > 0

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const wrong = (['storage', 'send', 'recipients'] as const).find((field) => invalid[field])
    if (wrong !== undefined) {
      // The field says what is wrong under it already; Save takes you there.
      document.getElementById(`${id}-${wrong}`)?.focus()
      return
    }
    if (!dirty) return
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

  const fieldError = (field: LimitField) =>
    invalid[field] ? (
      <p id={`${id}-${field}-error`} className="text-[0.8rem] text-destructive">
        {t('admin.mailboxes.limitInvalid')}
      </p>
    ) : null
  const describe = (field: LimitField, ...more: string[]) => [...more, invalid[field] ? `${id}-${field}-error` : ''].filter(Boolean).join(' ') || undefined

  return (
    <form className="max-w-3xl" noValidate onSubmit={(event) => void handleSubmit(event)}>
      <SettingCard
        id={`${id}-limits`}
        title={t('admin.mailboxes.limits')}
        description={t('admin.mailboxes.limitsDescription')}
        error={error}
        footer={<SaveButton busy={busy} dirty={dirty} />}
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-storage`}>{t('admin.mailboxes.storageLimit')}</Label>
          <div className="flex max-w-sm gap-2">
            <Input
              id={`${id}-storage`}
              inputMode="decimal"
              autoComplete="off"
              placeholder={t('admin.mailboxes.noLimit')}
              className="min-w-0 flex-1"
              value={storage}
              aria-invalid={invalid.storage}
              aria-describedby={describe('storage', `${id}-used`)}
              onChange={(event) => setStorage(event.target.value)}
            />
            <Select
              value={unit}
              onValueChange={(value) => {
                if (value === 'MB' || value === 'GB') setUnit(value)
              }}
              items={UNITS}
            >
              <SelectTrigger aria-label={t('admin.mailboxes.unit')} className="w-20">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {UNITS.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <p id={`${id}-used`} className="text-[0.8rem] text-muted-foreground tabular-nums">
            {t('admin.mailboxes.storageInUse', { used: formatSize(mailbox.storageUsed) })}
          </p>
          {fieldError('storage')}
        </div>
        <div className="grid max-w-xl gap-4 sm:grid-cols-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-send`}>{t('admin.mailboxes.sendLimit')}</Label>
            <Input
              id={`${id}-send`}
              inputMode="numeric"
              autoComplete="off"
              placeholder={t('admin.mailboxes.noLimit')}
              value={send}
              aria-invalid={invalid.send}
              aria-describedby={describe('send')}
              onChange={(event) => setSend(event.target.value)}
            />
            {fieldError('send')}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-recipients`}>{t('admin.mailboxes.newRecipientLimit')}</Label>
            <Input
              id={`${id}-recipients`}
              inputMode="numeric"
              autoComplete="off"
              placeholder={t('admin.mailboxes.noLimit')}
              value={recipients}
              aria-invalid={invalid.recipients}
              aria-describedby={describe('recipients')}
              onChange={(event) => setRecipients(event.target.value)}
            />
            {fieldError('recipients')}
          </div>
        </div>
      </SettingCard>
    </form>
  )
}

/** Addresses this mailbox's mail isn't sent to, after a bounce or complaint or by hand; Remove sends to it again. */
function SuppressedAddresses({ address, facts }: { address: string; facts: MailboxFacts }) {
  const t = useT()
  const id = useId()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const { data, error, reload } = facts.suppressed
  const [busy, setBusy] = useState(false)
  const [removeError, setRemoveError] = useState<string | null>(null)

  const entries = (data ?? []).map((item): ListEntry => {
    const reply = item.reason.trim()
    return {
      key: item.address,
      label: item.address,
      name: <EntryName match={item.address} />,
      detail: (
        <>
          {t(suppressedReason(item))}
          {' · '}
          <Time at={item.at} />
          {reply !== '' && (
            <span dir="ltr" className="block text-xs break-words">
              {reply}
            </span>
          )}
        </>
      ),
      icon: MailXIcon,
    }
  })

  async function remove(suppressed: string) {
    const startedAt = Date.now()
    setBusy(true)
    setRemoveError(null)
    try {
      await removeSuppressed(address, suppressed)
      notify({ tone: 'success', text: t('admin.suppressed.removed', { address: suppressed }), startedAt })
    } catch (err) {
      setRemoveError(mailChangeErrorText(err, 'admin.suppressed.removeFailed'))
    } finally {
      setBusy(false)
      reload()
    }
  }

  return (
    <section className="flex max-w-3xl flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading
        id={`${id}-title`}
        title={t('admin.suppressed.title')}
        count={data === null || data.length === 0 ? undefined : formatCount(data.length)}
        description={t('admin.suppressed.description')}
      />
      {error !== null && <AdminLoadError error={error} fallback="admin.suppressed.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={2} />}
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

function Password({
  mailbox,
  linkReason,
  onAct,
  onSendLink,
}: {
  mailbox: AdminMailboxDetail
  linkReason: string | undefined
  onAct: (action: MailboxAction) => void
  onSendLink: () => void
}) {
  const t = useT()
  const id = useId()
  const resetReason = useResetReason(mailbox)
  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading id={`${id}-title`} title={t('admin.mailboxes.password')} description={t('admin.mailboxes.passwordDescription')} />
      <div className="flex flex-wrap gap-2">
        <UnavailableIf reason={resetReason}>
          <Button type="button" variant="outline" onClick={() => onAct({ kind: 'reset', mailbox: summaryOf(mailbox) })}>
            {t('admin.mailboxes.resetPassword')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={linkReason}>
          <Button type="button" variant="outline" onClick={onSendLink}>
            {t('admin.mailboxes.sendLink')}
          </Button>
        </UnavailableIf>
      </div>
    </section>
  )
}

function SignIns({ facts }: { facts: MailboxFacts }) {
  const t = useT()
  const id = useId()
  const { data, error, reload } = facts.signIns
  const { page, pager } = usePaged(data ?? [], '')
  return (
    <section className="flex flex-col gap-3" aria-labelledby={`${id}-title`}>
      <SectionHeading
        id={`${id}-title`}
        title={t('admin.section.signIns')}
        count={data === null || data.length === 0 ? undefined : formatCount(data.length)}
        description={t('admin.mailboxes.signInsDescription')}
      >
        <Link to="/sign-ins?show=all" className={buttonVariants({ variant: 'link', size: 'sm', className: 'px-0' })}>
          {t('admin.mailboxes.allSignIns')}
        </Link>
      </SectionHeading>
      {error !== null && <AdminLoadError error={error} fallback="admin.signIns.loadFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.signIns.none')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <div className="flex flex-col gap-3">
          <SignInTable signIns={page} />
          <Pager state={pager} />
        </div>
      )}
    </section>
  )
}
