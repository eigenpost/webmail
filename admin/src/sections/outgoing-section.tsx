/**
 * The admin app's Outgoing mail page: the messages waiting to leave, each with its recipient,
 * attempts, next try and last error, to retry now, hold, release or remove; below, the deliveries
 * that finished in the last days, failed ones first with the reason.
 */
import { useCallback, useState } from 'react'
import { listQueue, listQueueHistory, removeQueued, retryQueued, setQueuedHeld } from '@imapio/api'
import type { FinishedDelivery, QueuedMessage } from '@imapio/api/types'
import { formatFullDate, formatMessageDate, formatSendTime } from '@imapio/i18n/format-date'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@imapio/ui/components/alert-dialog'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useNotify } from '@imapio/ui/lib/notify'
import { AdminHeader, AdminListSkeleton, AdminLoadError, Cell, ColumnHeads, EmptyLine, Segmented, StatusBadge } from '@/sections/admin-shared'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useOfflineReason } from '@/offline'
import { formatSize } from '@/format'
import { useT } from '@/i18n'

// The actions take a line of their own under the cells, so the heads line up with the rows.
const QUEUE_COLUMNS = '@3xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1.4fr)_6rem_8rem]'
const HISTORY_COLUMNS = '@3xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1.4fr)_7rem_8rem]'

function Time({ at }: { at: string }) {
  return (
    <time dateTime={at} title={formatFullDate(at)} className="tabular-nums">
      {formatMessageDate(at)}
    </time>
  )
}

/** "(no subject)" for an empty one, so a row never has a blank where its subject goes. */
function Subject({ text }: { text: string }) {
  const t = useT()
  return text ? (
    <span className="break-words">{text}</span>
  ) : (
    <span className="text-muted-foreground italic">{t('admin.outgoing.noSubject')}</span>
  )
}

export function OutgoingSection() {
  const t = useT()
  const queue = useAdminLoad(listQueue)
  const [removing, setRemoving] = useState<QueuedMessage | null>(null)

  return (
    <div className="flex max-w-5xl flex-col gap-6">
      <AdminHeader title="admin.section.outgoing" />
      <section className="flex flex-col gap-3" aria-labelledby="outgoing-waiting">
        <h3 id="outgoing-waiting" className="text-sm font-medium">
          {t('admin.outgoing.waiting')}
        </h3>
        {queue.error !== null && <AdminLoadError error={queue.error} fallback="admin.outgoing.loadFailed" onRetry={queue.reload} />}
        {queue.data === null && queue.error === null && <AdminListSkeleton rows={3} />}
        {queue.data !== null && queue.data.length === 0 && <EmptyLine>{t('admin.outgoing.none')}</EmptyLine>}
        {queue.data !== null && queue.data.length > 0 && (
          <div className="flex flex-col gap-1">
            <ColumnHeads
              className={QUEUE_COLUMNS}
              columns={[t('admin.outgoing.to'), t('admin.outgoing.subject'), t('admin.outgoing.attempts'), t('admin.outgoing.nextTry')]}
            />
            <ul className="flex flex-col gap-1">
              {queue.data.map((message) => (
                <QueueRow key={message.id} message={message} onChanged={queue.reload} onRemove={() => setRemoving(message)} />
              ))}
            </ul>
          </div>
        )}
      </section>

      <History />

      <RemoveDialog message={removing} onClose={() => setRemoving(null)} onRemoved={queue.reload} />
    </div>
  )
}

function QueueRow({ message, onChanged, onRemove }: { message: QueuedMessage; onChanged: () => void; onRemove: () => void }) {
  const t = useT()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const [busy, setBusy] = useState(false)

  async function act(action: () => Promise<void>, done: string) {
    const startedAt = Date.now()
    setBusy(true)
    try {
      await action()
      notify({ tone: 'success', text: done, startedAt })
      onChanged()
    } catch (err) {
      notify({ tone: 'danger', text: adminErrorText(err, 'admin.outgoing.actionFailed'), startedAt })
      // Gone meanwhile (delivered or removed elsewhere): the list catches up.
      onChanged()
    } finally {
      setBusy(false)
    }
  }

  return (
    <li className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-start ${QUEUE_COLUMNS}`}>
      <Cell label={t('admin.outgoing.to')} className="col-span-2 @3xl:col-span-1">
        <span className="flex flex-col gap-0.5">
          <span className="break-all">{message.to}</span>
          <span className="text-xs break-all text-muted-foreground">{t('admin.outgoing.fromAddress', { address: message.from })}</span>
        </span>
      </Cell>
      <Cell label={t('admin.outgoing.subject')} className="col-span-2 @3xl:col-span-1">
        <span className="flex flex-col gap-1">
          <Subject text={message.subject} />
          <span className="text-xs text-muted-foreground tabular-nums">{formatSize(message.size)}</span>
          {message.lastError && (
            <span className="text-xs break-words text-destructive">
              <span className="sr-only">{t('admin.outgoing.lastError')}: </span>
              {message.lastError}
            </span>
          )}
        </span>
      </Cell>
      <Cell label={t('admin.outgoing.attempts')}>
        <span className="tabular-nums">{t('admin.outgoing.attemptsOf', { count: message.attempts, max: message.maxAttempts })}</span>
      </Cell>
      <Cell label={t('admin.outgoing.nextTry')}>
        {message.held ? (
          <StatusBadge tone="warning">{t('admin.outgoing.held')}</StatusBadge>
        ) : (
          <time dateTime={message.nextAttemptAt} title={formatFullDate(message.nextAttemptAt)} className="tabular-nums">
            {formatSendTime(message.nextAttemptAt)}
          </time>
        )}
      </Cell>
      <div className="col-span-2 flex flex-wrap gap-2 @3xl:col-span-4">
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={busy || message.held}
            onClick={() => void act(() => retryQueued(message.id), t('admin.outgoing.retrying'))}
          >
            {t('admin.outgoing.retryNow')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() =>
              void act(
                () => setQueuedHeld(message.id, !message.held),
                message.held ? t('admin.outgoing.released') : t('admin.outgoing.heldDone'),
              )
            }
          >
            {message.held ? t('admin.outgoing.release') : t('admin.outgoing.hold')}
          </Button>
        </UnavailableIf>
        <UnavailableIf reason={offlineReason}>
          <Button type="button" variant="ghost" size="sm" className="hover:text-destructive" disabled={busy} onClick={onRemove}>
            {t('admin.outgoing.remove')}
          </Button>
        </UnavailableIf>
      </div>
    </li>
  )
}

const DAY_CHOICES = [1, 7, 30] as const

function History() {
  const t = useT()
  const [days, setDays] = useState<number>(7)
  const load = useCallback(() => listQueueHistory(days), [days])
  const { data, error, reload } = useAdminLoad(load)

  return (
    <section className="mt-4 flex flex-col gap-3" aria-labelledby="outgoing-history">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h3 id="outgoing-history" className="text-sm font-medium">
          {t('admin.outgoing.finished')}
        </h3>
        <Segmented
          label={t('admin.outgoing.period')}
          value={days}
          options={DAY_CHOICES.map((value) => ({ value, label: t('admin.outgoing.days', { count: value }) }))}
          onChange={setDays}
        />
      </div>
      {error !== null && <AdminLoadError error={error} fallback="admin.outgoing.historyFailed" onRetry={reload} />}
      {data === null && error === null && <AdminListSkeleton rows={3} />}
      {data !== null && data.length === 0 && <EmptyLine>{t('admin.outgoing.noneFinished')}</EmptyLine>}
      {data !== null && data.length > 0 && (
        <div className="flex flex-col gap-1">
          <ColumnHeads
            className={HISTORY_COLUMNS}
            columns={[t('admin.outgoing.to'), t('admin.outgoing.subject'), t('admin.outgoing.result'), t('admin.outgoing.finishedAt')]}
          />
          <ul className="flex flex-col gap-1">
            {data.map((delivery) => (
              <HistoryRow key={delivery.id} delivery={delivery} />
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}

function HistoryRow({ delivery }: { delivery: FinishedDelivery }) {
  const t = useT()
  return (
    <li className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-start ${HISTORY_COLUMNS}`}>
      <Cell label={t('admin.outgoing.to')} className="col-span-2 @3xl:col-span-1">
        <span className="flex flex-col gap-0.5">
          <span className="break-all">{delivery.to}</span>
          <span className="text-xs break-all text-muted-foreground">{t('admin.outgoing.fromAddress', { address: delivery.from })}</span>
        </span>
      </Cell>
      <Cell label={t('admin.outgoing.subject')} className="col-span-2 @3xl:col-span-1">
        <span className="flex flex-col gap-1">
          <Subject text={delivery.subject} />
          {!delivery.delivered && delivery.lastError && (
            <span className="text-xs break-words text-destructive">
              <span className="sr-only">{t('admin.outgoing.reason')}: </span>
              {delivery.lastError}
            </span>
          )}
        </span>
      </Cell>
      <Cell label={t('admin.outgoing.result')}>
        <span className="flex flex-col gap-0.5">
          {delivery.delivered ? (
            <StatusBadge tone="good">{t('admin.outgoing.delivered')}</StatusBadge>
          ) : (
            <StatusBadge tone="bad">{t('admin.outgoing.failed')}</StatusBadge>
          )}
          <span className="text-xs text-muted-foreground tabular-nums">{t('admin.outgoing.attemptCount', { count: delivery.attempts })}</span>
        </span>
      </Cell>
      <Cell label={t('admin.outgoing.finishedAt')}>
        <Time at={delivery.finishedAt} />
      </Cell>
    </li>
  )
}

function RemoveDialog({ message, onClose, onRemoved }: { message: QueuedMessage | null; onClose: () => void; onRemoved: () => void }) {
  const t = useT()
  const notify = useNotify()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [kept, setKept] = useState(message)
  if (message !== null && message !== kept) {
    setKept(message)
    setError(null)
  }

  async function handleConfirm() {
    if (message === null) return
    const startedAt = Date.now()
    setPending(true)
    setError(null)
    try {
      await removeQueued(message.id)
      onClose()
      onRemoved()
      notify({ tone: 'success', text: t('admin.outgoing.removed'), startedAt })
    } catch (err) {
      setError(adminErrorText(err, 'admin.outgoing.actionFailed'))
    } finally {
      setPending(false)
    }
  }

  return (
    <AlertDialog
      open={message !== null}
      onOpenChange={(next) => {
        if (!next && !pending) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-all">{t('admin.outgoing.removeTitle', { address: kept?.to ?? '' })}</AlertDialogTitle>
        </AlertDialogHeader>
        <p className="text-sm text-muted-foreground">{t('admin.outgoing.removeWarning')}</p>
        {error && <Notice tone="danger">{error}</Notice>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={pending} focusableWhenDisabled onClick={() => void handleConfirm()}>
            {t('admin.outgoing.removeConfirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
