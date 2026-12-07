/**
 * The admin app's Outgoing mail page: the messages waiting to leave, to retry now, hold, release or
 * remove, one at a time or ticked together; the rules that hold new mail as it is queued; below, the
 * deliveries that finished in the last days, failed ones first with the reason, narrowed to a mailbox or
 * a result. The mail server's reasons are put in plain words where they are known.
 */
import { useCallback, useEffect, useId, useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { PauseIcon } from 'lucide-react'
import {
  ApiError,
  addHoldRule,
  listHoldRules,
  listMailboxes,
  listQueue,
  listQueueHistory,
  queueAction,
  removeHoldRule,
  removeQueued,
  retryQueued,
  setQueuedHeld,
} from '@eigenpost/api'
import type { FinishedDelivery, HistoryResult, HoldRule, HoldRuleFields, QueueAction, QueuedMessage } from '@eigenpost/api/types'
import { formatFullDate, formatSendTime } from '@eigenpost/i18n/format-date'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { DropdownMenuItem, DropdownMenuSeparator } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import {
  AdminListSkeleton,
  AdminLoadError,
  CancelButton,
  ConfirmDialog,
  EmptyLine,
  Page,
  PageHeader,
  SearchableSelect,
  SectionHeading,
  Segmented,
  StatusBadge,
  Time,
} from '@/sections/admin-shared'
import { EntryList, EntryName, type ListEntry } from '@/sections/access-rows'
import { BulkBar, DataCell, DataRow, DataTable, Pager, RefreshButton, RowMenu, SearchField, SelectAll } from '@/data-table'
import { matches, usePaged, useSelection } from '@/list-state'
import { adminErrorText, mailChangeErrorText, useAdminLoad, type Loaded } from '@/use-admin'
import { useDomains } from '@/domains-state'
import { useOfflineReason } from '@/offline'
import { isHostName } from '@/patterns'
import { formatCount, formatSize } from '@/format'
import { useT, type Translate, type TranslationKey } from '@/i18n'

// Removed from the queue here: not a delivery that failed.
const REMOVED = /canceled by admin|cancelled by admin/i

/** The mail server's delivery errors people meet most, in their words; first match wins. */
const REASONS: ReadonlyArray<{ pattern: RegExp; key: TranslationKey }> = [
  { pattern: REMOVED, key: 'admin.outgoing.reason.removed' },
  { pattern: /user unknown|no such user|mailbox (unavailable|not found|does not exist)|recipient (address )?rejected|unknown recipient/i, key: 'admin.outgoing.reason.noRecipient' },
  { pattern: /no such host|nxdomain|no mx|domain not found/i, key: 'admin.outgoing.reason.noDomain' },
  { pattern: /connection refused/i, key: 'admin.outgoing.reason.refused' },
  { pattern: /timeout|timed out|deadline exceeded/i, key: 'admin.outgoing.reason.timeout' },
  { pattern: /tls|certificate|x509/i, key: 'admin.outgoing.reason.tls' },
  { pattern: /\b(mailbox|quota).*(full|exceeded)|over quota/i, key: 'admin.outgoing.reason.full' },
  { pattern: /spam|blocked|blacklist|blocklist|policy/i, key: 'admin.outgoing.reason.blocked' },
  { pattern: /\b5\d\d\b/, key: 'admin.outgoing.reason.rejected' },
  { pattern: /\b4\d\d\b/, key: 'admin.outgoing.reason.deferred' },
]

/** The reason in plain words, and the server's own text when the words are ours. */
function reason(text: string, t: Translate): { plain: string; raw: string | null } {
  const known = REASONS.find((item) => item.pattern.test(text))
  return known === undefined ? { plain: text, raw: null } : { plain: t(known.key), raw: text }
}

function Reason({ text, className }: { text: string; className?: string }) {
  const t = useT()
  const { plain, raw } = reason(text, t)
  return (
    <span className={className} title={raw ?? undefined} aria-description={raw ?? undefined}>
      {plain}
    </span>
  )
}

/** "(no subject)" for an empty one, so a row never has a blank where its subject goes. */
function Subject({ text }: { text: string }) {
  const t = useT()
  return text ? <span className="break-words">{text}</span> : <span className="text-muted-foreground italic">{t('admin.outgoing.noSubject')}</span>
}

export function OutgoingSection() {
  const t = useT()
  const mailboxes = useInstallMailboxes()
  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.outgoing')} lead={t('admin.outgoing.leadWithRules')} />
      <Queue />
      <HoldRules mailboxes={mailboxes} />
      <History mailboxes={mailboxes} />
    </Page>
  )
}

/** Every mailbox on the install, across its domains, for the pickers on this page. */
function useInstallMailboxes(): Loaded<string[]> {
  const domains = useDomains()
  const key = (domains.data ?? []).map((domain) => domain.domain).join(',')
  const load = useCallback(
    () =>
      Promise.all(key.split(',').map((domain) => listMailboxes(domain))).then((lists) =>
        lists
          .flat()
          .map((mailbox) => mailbox.address)
          .sort((a, b) => a.localeCompare(b)),
      ),
    [key],
  )
  // No domains yet means no mailboxes to ask for.
  const none = useCallback(() => Promise.resolve<string[]>([]), [])
  return useAdminLoad(domains.data === null ? null : key === '' ? none : load)
}

const QUEUE_COLUMNS = '@3xl:grid-cols-[1.25rem_minmax(0,1.4fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1.4fr)_7rem_2.25rem]'

type PendingRemove = { ids: string[]; to: string | null } | null

function Queue() {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listQueue(), [])
  const queue = useAdminLoad(load)
  const [search, setSearch] = useState('')
  const [removing, setRemoving] = useState<PendingRemove>(null)
  const [busy, setBusy] = useState(false)
  const rows = (queue.data ?? []).filter((message) => matches(search, message.to, message.from, message.subject))
  const { page, pager } = usePaged(rows, search)
  const selection = useSelection(rows.map((message) => message.id))
  const selected = [...selection.selected]

  const DONE: Record<QueueAction, TranslationKey> = {
    retry: 'admin.outgoing.retrying',
    hold: 'admin.outgoing.heldDone',
    release: 'admin.outgoing.released',
    remove: 'admin.outgoing.removed',
  }

  /** One action on several messages; those gone meanwhile are said, not an error. */
  async function act(action: QueueAction, ids: string[]) {
    const startedAt = Date.now()
    setBusy(true)
    try {
      const result = ids.length === 1 ? await single(action, ids[0]!) : await queueAction(action, ids)
      const text =
        result.gone.length > 0
          ? t('admin.outgoing.someGone', { done: t(DONE[action]), count: result.gone.length })
          : t(DONE[action])
      notify({ tone: result.gone.length > 0 ? 'neutral' : 'success', text, startedAt })
      selection.clear()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.outgoing.actionFailed'), startedAt })
    } finally {
      setBusy(false)
      // Delivered or removed elsewhere meanwhile: the list catches up either way.
      queue.reload()
    }
  }

  async function single(action: QueueAction, id: string): Promise<{ done: string[]; gone: string[] }> {
    if (action === 'retry') await retryQueued(id)
    else if (action === 'hold' || action === 'release') await setQueuedHeld(id, action === 'hold')
    else await removeQueued(id)
    return { done: [id], gone: [] }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby="outgoing-waiting">
      <SectionHeading id="outgoing-waiting" title={t('admin.outgoing.waiting')} count={queue.data !== null ? formatCount(queue.data.length) : undefined}>
        <RefreshButton loadedAt={queue.loadedAt} loading={queue.loading} onRefresh={queue.reload} />
      </SectionHeading>
      {queue.error !== null && <AdminLoadError error={queue.error} fallback="admin.outgoing.loadFailed" onRetry={queue.reload} />}
      {queue.data === null && queue.error === null && <AdminListSkeleton rows={3} />}
      {queue.data !== null && queue.data.length === 0 && <EmptyLine>{t('admin.outgoing.none')}</EmptyLine>}
      {queue.data !== null && queue.data.length > 0 && (
        <>
          <SearchField label={t('admin.outgoing.search')} value={search} onChange={setSearch} />
          <BulkBar count={selected.length} onClear={selection.clear}>
            {(['retry', 'hold', 'release'] as const).map((action) => (
              <UnavailableIf key={action} reason={offlineReason}>
                <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => void act(action, selected)}>
                  {t(`admin.outgoing.${action}`)}
                </Button>
              </UnavailableIf>
            ))}
            <UnavailableIf reason={offlineReason}>
              <Button type="button" variant="outline" size="sm" disabled={busy} className="text-destructive hover:text-destructive" onClick={() => setRemoving({ ids: selected, to: null })}>
                {t('admin.removeEllipsis')}
              </Button>
            </UnavailableIf>
          </BulkBar>
          {rows.length === 0 ? (
            <EmptyLine>{t('admin.noMatch')}</EmptyLine>
          ) : (
            <DataTable
              label={t('admin.outgoing.waiting')}
              columns={QUEUE_COLUMNS}
              heads={[
                <SelectAll key="select" ids={page.map((message) => message.id)} selected={selection.selected} onChange={selection.setAll} />,
                t('admin.outgoing.to'),
                t('admin.outgoing.from'),
                t('admin.outgoing.subject'),
                t('admin.status'),
                t('admin.outgoing.nextTry'),
                <span key="actions" className="sr-only">{t('admin.actions')}</span>,
              ]}
            >
              {page.map((message) => (
                <QueueRow
                  key={message.id}
                  message={message}
                  busy={busy}
                  selected={selection.selected.has(message.id)}
                  onSelect={(on) => selection.toggle(message.id, on)}
                  onAct={(action) => (action === 'remove' ? setRemoving({ ids: [message.id], to: message.to }) : void act(action, [message.id]))}
                />
              ))}
            </DataTable>
          )}
          <Pager state={pager} />
        </>
      )}
      <ConfirmDialog
        open={removing !== null}
        title={
          removing?.to != null
            ? t('admin.outgoing.removeTitle', { address: removing.to })
            : t('admin.outgoing.removeManyTitle', { count: removing?.ids.length ?? 0 })
        }
        body={t('admin.outgoing.removeWarning')}
        confirm={t('admin.remove')}
        failed="admin.outgoing.actionFailed"
        onConfirm={async () => {
          if (removing !== null) await act('remove', removing.ids)
        }}
        onClose={() => setRemoving(null)}
      />
    </section>
  )
}

function QueueRow({
  message,
  busy,
  selected,
  onSelect,
  onAct,
}: {
  message: QueuedMessage
  busy: boolean
  selected: boolean
  onSelect: (on: boolean) => void
  onAct: (action: QueueAction) => void
}) {
  const t = useT()
  const offlineReason = useOfflineReason()
  return (
    <DataRow columns={QUEUE_COLUMNS} selected={selected}>
      <DataCell kind="select">
        <Checkbox aria-label={t('admin.selectRow', { name: message.to })} checked={selected} onCheckedChange={(on) => onSelect(on)} />
      </DataCell>
      <DataCell kind="main">
        <span className="font-medium break-all">{message.to}</span>
      </DataCell>
      <DataCell label={t('admin.outgoing.from')}>
        <span className="break-all text-muted-foreground">{message.from}</span>
      </DataCell>
      <DataCell label={t('admin.outgoing.subject')}>
        <span className="flex flex-col">
          <Subject text={message.subject} />
          <span className="text-xs text-muted-foreground tabular-nums">{formatSize(message.size)}</span>
        </span>
      </DataCell>
      <DataCell label={t('admin.status')}>
        <span className="flex flex-col items-start gap-1">
          {message.held ? (
            <StatusBadge tone="warning">{t('admin.outgoing.held')}</StatusBadge>
          ) : message.lastError ? (
            <StatusBadge tone="bad">{t('admin.outgoing.attemptsOf', { count: message.attempts, max: message.maxAttempts })}</StatusBadge>
          ) : (
            <StatusBadge tone="neutral">{t('admin.outgoing.queued')}</StatusBadge>
          )}
          {message.lastError && <Reason text={message.lastError} className="text-xs break-words" />}
        </span>
      </DataCell>
      <DataCell label={t('admin.outgoing.nextTry')}>
        {message.held ? (
          <span className="text-muted-foreground">–</span>
        ) : (
          <time dateTime={message.nextAttemptAt} title={formatFullDate(message.nextAttemptAt)} className="text-xs tabular-nums">
            {formatSendTime(message.nextAttemptAt)}
          </time>
        )}
      </DataCell>
      <DataCell kind="actions">
        <RowMenu label={t('admin.actionsFor', { name: message.to })}>
          {offlineReason !== undefined ? (
            <DropdownMenuItem disabled>{offlineReason}</DropdownMenuItem>
          ) : (
            <>
              <DropdownMenuItem disabled={busy || message.held} onClick={() => onAct('retry')}>
                {t('admin.outgoing.retry')}
              </DropdownMenuItem>
              <DropdownMenuItem disabled={busy} onClick={() => onAct(message.held ? 'release' : 'hold')}>
                {message.held ? t('admin.outgoing.release') : t('admin.outgoing.hold')}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" disabled={busy} onClick={() => onAct('remove')}>
                {t('admin.removeEllipsis')}
              </DropdownMenuItem>
            </>
          )}
        </RowMenu>
      </DataCell>
    </DataRow>
  )
}

/** The rule in words: its mailbox, the domain mail is from, the domain it goes to; the first leads. */
function ruleParts(rule: HoldRule, t: Translate): string[] {
  const parts: string[] = []
  if (rule.mailbox) parts.push(rule.mailbox)
  if (rule.senderDomain) parts.push(t('admin.outgoing.holdFrom', { domain: rule.senderDomain }))
  if (rule.recipientDomain) parts.push(t('admin.outgoing.holdTo', { domain: rule.recipientDomain }))
  return parts
}

function HoldRules({ mailboxes }: { mailboxes: Loaded<string[]> }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const load = useCallback(() => listHoldRules(), [])
  const rules = useAdminLoad(load)
  const [adding, setAdding] = useState(false)
  const [busy, setBusy] = useState(false)

  const entries = (rules.data ?? []).map((rule): ListEntry => {
    const [first = '', ...rest] = ruleParts(rule, t)
    return {
      key: rule.id,
      label: [first, ...rest].join(', '),
      // An address reads left to right in every language; "From example.com" follows the page.
      name: rule.mailbox ? <EntryName match={first} /> : first,
      detail: rest.length > 0 ? rest.join(' · ') : undefined,
      icon: PauseIcon,
    }
  })

  async function remove(id: string) {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await removeHoldRule(id)
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.outgoing.holdRuleRemoveFailed'), startedAt })
    } finally {
      setBusy(false)
      rules.reload()
    }
  }

  return (
    <section className="flex flex-col gap-3" aria-labelledby="outgoing-hold-rules">
      <SectionHeading id="outgoing-hold-rules" title={t('admin.outgoing.holdRules')} count={rules.data !== null ? formatCount(rules.data.length) : undefined}>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="outline" size="sm" onClick={() => setAdding(true)}>
            {t('admin.outgoing.addHoldRule')}
          </Button>
        </UnavailableIf>
      </SectionHeading>
      {rules.error !== null && <AdminLoadError error={rules.error} fallback="admin.outgoing.holdRulesFailed" onRetry={rules.reload} />}
      {rules.data === null && rules.error === null && <AdminListSkeleton rows={2} />}
      {rules.data !== null && rules.data.length === 0 && <EmptyLine>{t('admin.access.list.empty')}</EmptyLine>}
      {rules.data !== null && rules.data.length > 0 && (
        <EntryList
          title={t('admin.outgoing.holdRules')}
          labelledBy="outgoing-hold-rules"
          entries={entries}
          disabled={busy || offlineReason !== undefined}
          onRemove={(id) => void remove(id)}
        />
      )}
      <HoldRuleDialog open={adding} mailboxes={mailboxes} onClose={() => setAdding(false)} onAdded={rules.reload} />
    </section>
  )
}

// Not an address, so it can't clash with a mailbox.
const ANY_MAILBOX = '*'

type RuleField = keyof HoldRuleFields

function HoldRuleDialog({
  open,
  mailboxes,
  onClose,
  onAdded,
}: {
  open: boolean
  mailboxes: Loaded<string[]>
  onClose: () => void
  onAdded: () => void
}) {
  const t = useT()
  const id = useId()
  const [mailbox, setMailbox] = useState('')
  const [senderDomain, setSenderDomain] = useState('')
  const [recipientDomain, setRecipientDomain] = useState('')
  const [busy, setBusy] = useState(false)
  // A refusal of one field shows under it; anything else above the fields.
  const [error, setError] = useState<{ field: RuleField | null; text: string } | null>(null)

  // Once per refusal, after the fields are enabled again: focus goes to the field it names.
  useEffect(() => {
    if (error?.field != null && !busy) document.getElementById(`${id}-${error.field}`)?.focus()
  }, [error, busy, id])

  const choices = [
    { value: ANY_MAILBOX, label: t('admin.outgoing.anyMailbox') },
    ...(mailboxes.data ?? []).map((address) => ({ value: address, label: address })),
  ]

  function reset() {
    setMailbox('')
    setSenderDomain('')
    setRecipientDomain('')
    setError(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const rule: HoldRuleFields = { mailbox, senderDomain: senderDomain.trim().toLowerCase(), recipientDomain: recipientDomain.trim().toLowerCase() }
    if (!rule.mailbox && !rule.senderDomain && !rule.recipientDomain) {
      setError({ field: null, text: t('admin.outgoing.holdRuleChooseOne') })
      return
    }
    const badDomain = (['senderDomain', 'recipientDomain'] as const).find((field) => rule[field] !== '' && !isDomainName(rule[field]))
    if (badDomain !== undefined) {
      setError({ field: badDomain, text: t('admin.outgoing.domainInvalid') })
      return
    }
    setBusy(true)
    setError(null)
    try {
      await addHoldRule(rule)
      reset()
      onClose()
      onAdded()
    } catch (err) {
      // A refusal naming a field shows under it; the server's field names are the request's.
      const field = err instanceof ApiError && (err.field === 'mailbox' || err.field === 'senderDomain' || err.field === 'recipientDomain') ? err.field : null
      setError({ field, text: mailChangeErrorText(err, 'admin.outgoing.holdRuleAddFailed') })
    } finally {
      setBusy(false)
    }
  }

  const fieldError = (field: RuleField) =>
    error?.field === field ? (
      <p id={`${id}-${field}-error`} role="alert" className="text-sm text-destructive">
        {error.text}
      </p>
    ) : null
  const describedBy = (field: RuleField) => (error?.field === field ? `${id}-${field}-error` : undefined)

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) {
          reset()
          onClose()
        }
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('admin.outgoing.addHoldRuleTitle')}</DialogTitle>
        </DialogHeader>
        {error !== null && error.field === null && (
          <Notice tone="danger">{error.text}</Notice>
        )}
        <form id={`${id}-form`} className="flex flex-col gap-4" onSubmit={(event) => void handleSubmit(event)}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${id}-mailbox`}>{t('admin.outgoing.holdMailbox')}</Label>
            <SearchableSelect
              id={`${id}-mailbox`}
              choices={choices}
              value={mailbox || ANY_MAILBOX}
              disabled={busy}
              searchLabel={t('admin.mailboxes.search')}
              noMatch={t('admin.noMatch')}
              onChange={(value) => {
                setMailbox(value === ANY_MAILBOX ? '' : value)
                setError(null)
              }}
              errorId={describedBy('mailbox')}
            />
            {mailboxes.error !== null && <p className="text-sm text-destructive">{adminErrorText(mailboxes.error, 'admin.mailboxes.loadFailed')}</p>}
            {fieldError('mailbox')}
          </div>
          {(['senderDomain', 'recipientDomain'] as const).map((field) => (
            <div key={field} className="flex flex-col gap-1.5">
              <Label htmlFor={`${id}-${field}`}>{t(`admin.outgoing.${field}`)}</Label>
              <Input
                id={`${id}-${field}`}
                dir="ltr"
                autoComplete="off"
                spellCheck={false}
                placeholder={t('admin.outgoing.anyDomain')}
                value={field === 'senderDomain' ? senderDomain : recipientDomain}
                disabled={busy}
                aria-invalid={error?.field === field}
                aria-describedby={describedBy(field)}
                onChange={(event) => {
                  if (field === 'senderDomain') setSenderDomain(event.target.value)
                  else setRecipientDomain(event.target.value)
                  setError(null)
                }}
              />
              {fieldError(field)}
            </div>
          ))}
        </form>
        <DialogFooter>
          <CancelButton disabled={busy} />
          <Button type="submit" form={`${id}-form`} disabled={busy}>
            {t('admin.outgoing.addHoldRuleSubmit')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** A domain as typed: no spaces, every label valid, international names allowed (checked in their ASCII form). */
function isDomainName(value: string): boolean {
  if (/[\s/\\:@?#%]/.test(value) || !URL.canParse(`http://${value}`)) return false
  return isHostName(new URL(`http://${value}`).hostname)
}

const DAY_CHOICES = [1, 7, 30] as const
// The history's two filters are one size.
const FILTER_WIDTH = 'w-full sm:w-56'
const RESULT_CHOICES: readonly HistoryResult[] = ['all', 'delivered', 'failed']
const HISTORY_COLUMNS = '@3xl:grid-cols-[minmax(0,1.4fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1.6fr)_8rem]'

function History({ mailboxes }: { mailboxes: Loaded<string[]> }) {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const asked = Number(params.get('days'))
  const days = DAY_CHOICES.find((value) => value === asked) ?? 7
  const mailbox = params.get('mailbox') ?? ''
  const result = RESULT_CHOICES.find((value) => value === params.get('result')) ?? 'all'
  const [search, setSearch] = useState('')
  const load = useCallback(
    () => listQueueHistory(days, { ...(mailbox ? { mailbox } : {}), ...(result !== 'all' ? { result } : {}) }),
    [days, mailbox, result],
  )
  const { data, error, reload } = useAdminLoad(load)
  const rows = (data ?? []).filter((delivery) => matches(search, delivery.to, delivery.from, delivery.subject))
  const { page, pager } = usePaged(rows, `${days}|${mailbox}|${result}|${search}`)
  const failed = (data ?? []).filter((delivery) => !delivery.delivered).length
  const narrowed = search !== '' || mailbox !== '' || result !== 'all'

  /** One filter into the address, its default left out so a plain link stays plain. */
  function setParam(name: string, value: string, fallback: string) {
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      if (value === fallback) next.delete(name)
      else next.set(name, value)
      return next
    })
  }

  // A mailbox in the address that isn't on the list (gone, or typed) still shows as chosen.
  const known = mailboxes.data ?? []
  const mailboxChoices = [
    { value: ANY_MAILBOX, label: t('admin.outgoing.allMailboxes') },
    ...(mailbox !== '' && !known.includes(mailbox) ? [mailbox] : []).concat(known).map((address) => ({ value: address, label: address })),
  ]
  const resultChoices = RESULT_CHOICES.map((value) => ({
    value,
    // The server's "failed" covers mail removed from the queue too, so it is said as not delivered.
    label: value === 'all' ? t('admin.outgoing.allResults') : value === 'delivered' ? t('admin.outgoing.delivered') : t('admin.outgoing.notDelivered'),
  }))

  return (
    <section className="flex flex-col gap-3" aria-labelledby="outgoing-history">
      <SectionHeading
        id="outgoing-history"
        title={t('admin.outgoing.finished')}
        count={data === null ? undefined : failed > 0 ? t('admin.outgoing.finishedCount', { total: formatCount(data.length), failed: formatCount(failed) }) : formatCount(data.length)}
      />
      <div className="flex flex-wrap items-center gap-2">
        <SearchField label={t('admin.outgoing.search')} value={search} onChange={setSearch} />
        <div className={FILTER_WIDTH}>
          <SearchableSelect
            label={t('admin.outgoing.filterMailbox')}
            choices={mailboxChoices}
            value={mailbox || ANY_MAILBOX}
            disabled={mailboxes.data === null && mailbox === ''}
            searchLabel={t('admin.mailboxes.search')}
            noMatch={t('admin.noMatch')}
            onChange={(value) => setParam('mailbox', value === ANY_MAILBOX ? '' : value, '')}
          />
        </div>
        <div className={FILTER_WIDTH}>
          <SearchableSelect
            label={t('admin.outgoing.result')}
            choices={resultChoices}
            value={result}
            searchLabel={t('admin.outgoing.result')}
            noMatch={t('admin.noMatch')}
            onChange={(value) => {
              const picked = RESULT_CHOICES.find((choice) => choice === value)
              if (picked !== undefined) setParam('result', picked, 'all')
            }}
          />
        </div>
        <Segmented
          label={t('admin.outgoing.period')}
          value={days}
          options={DAY_CHOICES.map((value) => ({ value, label: t('admin.outgoing.days', { count: value }) }))}
          onChange={(value) => setParam('days', String(value), '7')}
        />
        {mailboxes.error !== null && <p className="text-xs text-destructive">{adminErrorText(mailboxes.error, 'admin.mailboxes.loadFailed')}</p>}
      </div>
      {error !== null && <AdminLoadError error={error} fallback="admin.outgoing.historyFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && rows.length === 0 && <EmptyLine>{narrowed ? t('admin.noMatch') : t('admin.outgoing.noneFinished')}</EmptyLine>}
      {rows.length > 0 && (
        <>
          <DataTable
            label={t('admin.outgoing.finished')}
            columns={HISTORY_COLUMNS}
            heads={[t('admin.outgoing.to'), t('admin.outgoing.from'), t('admin.outgoing.subject'), t('admin.outgoing.result'), t('admin.outgoing.finishedAt')]}
          >
            {page.map((delivery) => (
              <HistoryRow key={delivery.id} delivery={delivery} />
            ))}
          </DataTable>
          <Pager state={pager} />
        </>
      )}
    </section>
  )
}

function HistoryRow({ delivery }: { delivery: FinishedDelivery }) {
  const t = useT()
  return (
    <DataRow columns={HISTORY_COLUMNS}>
      <DataCell kind="main">
        <span className="font-medium break-all">{delivery.to}</span>
      </DataCell>
      <DataCell label={t('admin.outgoing.from')}>
        <span className="break-all text-muted-foreground">{delivery.from}</span>
      </DataCell>
      <DataCell label={t('admin.outgoing.subject')}>
        <Subject text={delivery.subject} />
      </DataCell>
      <DataCell label={t('admin.outgoing.result')}>
        <span className="flex flex-col items-start gap-1">
          <span className="flex flex-wrap items-center gap-1.5">
            {delivery.delivered ? (
              <StatusBadge tone="good">{t('admin.outgoing.delivered')}</StatusBadge>
            ) : delivery.lastError !== null && REMOVED.test(delivery.lastError) ? (
              <StatusBadge tone="neutral">{t('admin.outgoing.removedWord')}</StatusBadge>
            ) : (
              <StatusBadge tone="bad">{t('admin.outgoing.failed')}</StatusBadge>
            )}
            <span className="text-xs text-muted-foreground tabular-nums">{t('admin.outgoing.attemptCount', { count: delivery.attempts })}</span>
          </span>
          {!delivery.delivered && delivery.lastError && <Reason text={delivery.lastError} className="text-xs break-words" />}
        </span>
      </DataCell>
      <DataCell label={t('admin.outgoing.finishedAt')}>
        <Time at={delivery.finishedAt} className="text-xs" />
      </DataCell>
    </DataRow>
  )
}
