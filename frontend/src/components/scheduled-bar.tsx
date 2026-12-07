/**
 * The line above a message waiting in Scheduled: when it goes, or why it didn't, with Send now,
 * Edit and Cancel schedule. Edit and Cancel both take it out of the schedule into Drafts; Edit then
 * opens it in compose. Send now hands it to the server's sender, whose result shows here once the
 * schedule is read again.
 */
import { useState } from 'react'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import type { ComposeInitialValues } from '@/components/compose-view'
import { describeActionError } from '@/components/message-list/helpers'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useClock } from '@/hooks/use-clock'
import { useScheduled } from '@/hooks/use-scheduled'
import { useTimePassed } from '@/hooks/use-time-passed'
import { useT, type TranslationKey } from '@/i18n'
import { cancelScheduled, sendScheduledNow } from '@/lib/api'
import type { Folder, ScheduledFailure, ScheduledItem } from '@eigenpost/api/types'
import { formatSendTime } from '@eigenpost/i18n/format-date'
import { readsAsSending } from '@/lib/schedule-times'
import { loadCancelledDraft } from '@/lib/scheduled-draft'

const FAILURE_TEXT: Record<ScheduledFailure, TranslationKey> = {
  rejected: 'reading.scheduled.failure.rejected',
  auth: 'reading.scheduled.failure.auth',
  unreachable: 'reading.scheduled.failure.unreachable',
  uncertain: 'reading.scheduled.failure.uncertain',
}

export interface ScheduledBarProps {
  accountId: string
  /** The Scheduled folder the message is in. */
  folder: string
  uid: number
  uidValidity?: number
  /** The account's folders, to find Drafts. */
  folders: Folder[] | null
  /** Edit: the message, a draft again, opens in compose with these. */
  onEdit?: (values: ComposeInitialValues) => void
  /** Edit or Cancel schedule took the message out of `folder`. */
  onLeft?: () => void
  /** Folder counts changed (a message into Drafts, or on its way to Sent). */
  onFoldersChanged?: () => void
  className?: string
}

export function ScheduledBar({
  accountId,
  folder,
  uid,
  uidValidity,
  folders,
  onEdit,
  onLeft,
  onFoldersChanged,
  className,
}: ScheduledBarProps) {
  const t = useT()
  const clock = useClock()
  const notify = useNotify()
  const offlineReason = useOfflineReason()
  const { data, refetch } = useScheduled(accountId, true, `${folder}:${uid}`)
  const [pending, setPending] = useState(false)

  const item: ScheduledItem | undefined =
    data?.folder === folder
      ? data.items.find((candidate) => candidate.uid === uid && (uidValidity === undefined || candidate.uidValidity === uidValidity))
      : undefined
  const sendTimePassed = useTimePassed(item?.sendAt)
  // A message put in Scheduled by another mail app has no schedule; there is nothing to say.
  if (item === undefined) return null

  const failed = item.state === 'failed'
  const text = failed
    ? item.failure === null
      ? t('reading.scheduled.notSent')
      : t('reading.scheduled.notSentReason', { reason: t(FAILURE_TEXT[item.failure]) })
    : readsAsSending(item.state, sendTimePassed)
      ? t('reading.scheduled.sending')
      : t('reading.scheduled.sends', { time: formatSendTime(item.sendAt, new Date(), undefined, clock) })
  // The server refuses all three while it is sending the message.
  const busy = pending || item.state === 'sending'

  async function run(action: () => Promise<void>) {
    const startedAt = Date.now()
    setPending(true)
    try {
      await action()
    } catch (err) {
      notify({ tone: 'danger', text: describeActionError(err), startedAt })
      refetch()
    } finally {
      setPending(false)
    }
  }

  const sendNow = () =>
    run(async () => {
      await sendScheduledNow(accountId, uid)
      refetch()
      onFoldersChanged?.()
    })

  const edit = () =>
    run(async () => {
      const { draftUid } = await cancelScheduled(accountId, uid)
      onLeft?.()
      onFoldersChanged?.()
      try {
        onEdit?.(await loadCancelledDraft(accountId, draftUid, folders))
      } catch (err) {
        // Out of the schedule already; only opening it failed, and it waits in Drafts.
        console.warn('Opening the cancelled schedule as a draft failed', err)
        notify({ tone: 'danger', text: t('shell.mailbox.draftNotOpened') })
      }
    })

  const cancel = () =>
    run(async () => {
      await cancelScheduled(accountId, uid)
      notify({ tone: 'success', text: t('reading.scheduled.movedToDrafts') })
      onLeft?.()
      onFoldersChanged?.()
    })

  const actions = [
    { id: 'sendNow', label: t('reading.scheduled.sendNow'), run: sendNow },
    { id: 'edit', label: t('reading.scheduled.edit'), run: edit },
    { id: 'cancel', label: t('reading.scheduled.cancel'), run: cancel },
  ]

  return (
    <Notice
      tone={failed ? 'danger' : 'neutral'}
      className={className ?? 'py-2'}
      action={
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
          {actions.map((action) => (
            <UnavailableIf key={action.id} reason={offlineReason}>
              <Button type="button" variant="outline" size="xs" disabled={busy} onClick={() => void action.run()}>
                {action.label}
              </Button>
            </UnavailableIf>
          ))}
        </div>
      }
    >
      {text}
    </Notice>
  )
}
