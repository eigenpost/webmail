/**
 * The admin app's Outgoing mail page: the messages waiting to leave, to retry now, hold, release or
 * remove, one at a time or ticked together; below, the deliveries that finished in the last days,
 * failed ones first with the reason. The mail server's reasons are put in plain words where they are
 * known. With a domain chosen in the top bar, only messages from or to it.
 */
import { useCallback, useState } from 'react'
import { useSearchParams } from 'react-router'
import { listQueue, listQueueHistory, queueAction, removeQueued, retryQueued, setQueuedHeld } from '@imapio/api'
import type { FinishedDelivery, QueueAction, QueuedMessage } from '@imapio/api/types'
import { formatFullDate, formatSendTime } from '@imapio/i18n/format-date'
import { Button } from '@imapio/ui/components/button'
import { Checkbox } from '@imapio/ui/components/checkbox'
import { DropdownMenuItem, DropdownMenuSeparator } from '@imapio/ui/components/dropdown-menu'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import {
  AdminListSkeleton,
  AdminLoadError,
  ConfirmDialog,
  EmptyLine,
  Page,
  PageHeader,
  SectionHeading,
  Segmented,
  StatusBadge,
  Time,
} from '@/sections/admin-shared'
import { BulkBar, DataCell, DataRow, DataTable, Pager, RefreshButton, RowMenu, SearchField, SelectAll } from '@/data-table'
import { matches, usePaged, useSelection } from '@/list-state'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useScope } from '@/scope-state'
import { useOfflineReason } from '@/offline'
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
  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.outgoing')} />
      <Queue />
      <History />
    </Page>
  )
}

const QUEUE_COLUMNS = '@3xl:grid-cols-[1.25rem_minmax(0,1.4fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1.4fr)_7rem_2.25rem]'

type PendingRemove = { ids: string[]; to: string | null } | null

function Queue() {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const { domain } = useScope()
  const load = useCallback(() => listQueue(domain ?? undefined), [domain])
  const queue = useAdminLoad(load)
  const [search, setSearch] = useState('')
  const [removing, setRemoving] = useState<PendingRemove>(null)
  const [busy, setBusy] = useState(false)
  const rows = (queue.data ?? []).filter((message) => matches(search, message.to, message.from, message.subject))
  const { page, pager } = usePaged(rows, `${domain}|${search}`)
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

const DAY_CHOICES = [1, 7, 30] as const
const HISTORY_COLUMNS = '@3xl:grid-cols-[minmax(0,1.4fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1.6fr)_8rem]'

function History() {
  const t = useT()
  const { domain } = useScope()
  const [params, setParams] = useSearchParams()
  const asked = Number(params.get('days'))
  const days = DAY_CHOICES.find((value) => value === asked) ?? 7
  const [search, setSearch] = useState('')
  const load = useCallback(() => listQueueHistory(days, domain ?? undefined), [days, domain])
  const { data, error, reload } = useAdminLoad(load)
  const rows = (data ?? []).filter((delivery) => matches(search, delivery.to, delivery.from, delivery.subject))
  const { page, pager } = usePaged(rows, `${days}|${domain}|${search}`)
  const failed = (data ?? []).filter((delivery) => !delivery.delivered).length

  return (
    <section className="mt-4 flex flex-col gap-3" aria-labelledby="outgoing-history">
      <SectionHeading
        id="outgoing-history"
        title={t('admin.outgoing.finished')}
        count={data !== null ? t('admin.outgoing.finishedCount', { total: formatCount(data.length), failed: formatCount(failed) }) : undefined}
      />
      <div className="flex flex-wrap items-center gap-2">
        <SearchField label={t('admin.outgoing.search')} value={search} onChange={setSearch} />
        <Segmented
          label={t('admin.outgoing.period')}
          value={days}
          options={DAY_CHOICES.map((value) => ({ value, label: t('admin.outgoing.days', { count: value }) }))}
          onChange={(value) =>
            setParams((previous) => {
              const next = new URLSearchParams(previous)
              if (value === 7) next.delete('days')
              else next.set('days', String(value))
              return next
            })
          }
        />
      </div>
      {error !== null && <AdminLoadError error={error} fallback="admin.outgoing.historyFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && rows.length === 0 && <EmptyLine>{search ? t('admin.noMatch') : t('admin.outgoing.noneFinished')}</EmptyLine>}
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
