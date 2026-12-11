/**
 * How one mailbox stands, as a band of four facts (storage, sign-ins, suppressed addresses, send limits),
 * each linking to the tab of the mailbox's page that deals with it.
 */
import { useState } from 'react'
import type { AdminSignIn } from '@eigenpost/api/types'
import { Age, StatusBadge } from '@/sections/admin-shared'
import { StatusBand, StatusFact } from '@/sections/page-parts'
import type { MailboxFacts } from '@/sections/mailbox-state'
import { mailboxPath } from '@/domains-state'
import { formatCount, formatSize } from '@/format'
import { useT } from '@/i18n'
import { signInFailed } from '@/sign-in-result'

const DAY = 24 * 60 * 60 * 1000

/** The newest successful sign-in, and the failed attempts in the last day (a group counts whole when its last one is). */
function signInSummary(signIns: readonly AdminSignIn[], now: number): { last: string | null; failed: number } {
  const last = signIns.find((signIn) => signIn.result === 'ok')?.at ?? null
  const failed = signIns
    .filter((signIn) => signInFailed(signIn.result) && now - Date.parse(signIn.at) <= DAY)
    .reduce((sum, signIn) => sum + Math.max(signIn.count, 1), 0)
  return { last, failed }
}

/** The four facts: storage, sign-ins, suppressed addresses, send limits. */
export function MailboxStatusBand({ address, facts }: { address: string; facts: MailboxFacts }) {
  const t = useT()
  const [now] = useState(() => Date.now())
  const { mailbox, detail, signIns, suppressed } = facts
  const notLoaded = t('admin.mailboxes.status.notLoaded')
  const mailboxLoading = mailbox === null && detail.error === null
  const summary = signIns.data === null ? null : signInSummary(signIns.data, now)

  const storage =
    mailbox === null
      ? null
      : mailbox.storageLimit > 0
        ? t('admin.mailboxes.storageOf', { used: formatSize(mailbox.storageUsed), limit: formatSize(mailbox.storageLimit) })
        : formatSize(mailbox.storageUsed)

  const sending =
    mailbox === null
      ? null
      : mailbox.sendLimit === 0 && mailbox.newRecipientLimit === 0
        ? t('admin.mailboxes.status.noLimits')
        : mailbox.sendLimit > 0
          ? t('admin.mailboxes.status.perDay', { count: mailbox.sendLimit, value: formatCount(mailbox.sendLimit) })
          : t('admin.mailboxes.status.noMessageLimit')

  return (
    <StatusBand label={t('admin.mailboxes.status.label')}>
      <StatusFact
        label={t('admin.mailboxes.storage')}
        to={mailboxPath(address, 'delivery')}
        loading={mailboxLoading}
        value={storage}
        meter={mailbox === null ? undefined : { used: mailbox.storageUsed, limit: mailbox.storageLimit }}
        detail={mailbox === null ? notLoaded : mailbox.storageLimit > 0 ? undefined : t('admin.mailboxes.noLimit')}
      />
      <StatusFact
        label={t('admin.mailboxes.status.lastSignIn')}
        to={mailboxPath(address, 'access')}
        loading={signIns.data === null && signIns.error === null}
        value={summary === null ? null : summary.last === null ? t('admin.mailboxes.status.noSignIn') : <Age at={summary.last} />}
        detail={
          summary === null ? (
            notLoaded
          ) : summary.failed > 0 ? (
            <StatusBadge tone="warning">{t('admin.mailboxes.status.failed', { count: summary.failed, value: formatCount(summary.failed) })}</StatusBadge>
          ) : (
            t('admin.mailboxes.status.noneFailed')
          )
        }
      />
      <StatusFact
        label={t('admin.suppressed.title')}
        to={mailboxPath(address, 'delivery')}
        loading={suppressed.data === null && suppressed.error === null}
        value={
          suppressed.data === null
            ? null
            : suppressed.data.length === 0
              ? t('admin.mailboxes.status.none')
              : t('admin.mailboxes.status.addresses', { count: suppressed.data.length, value: formatCount(suppressed.data.length) })
        }
        detail={suppressed.data === null ? notLoaded : undefined}
      />
      <StatusFact
        label={t('admin.mailboxes.status.sendLimits')}
        to={mailboxPath(address, 'delivery')}
        loading={mailboxLoading}
        value={sending}
        detail={
          mailbox === null
            ? notLoaded
            : mailbox.newRecipientLimit > 0
              ? t('admin.mailboxes.status.newPerDay', { count: mailbox.newRecipientLimit, value: formatCount(mailbox.newRecipientLimit) })
              : undefined
        }
      />
    </StatusBand>
  )
}
