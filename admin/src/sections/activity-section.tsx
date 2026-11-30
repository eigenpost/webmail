/**
 * The admin app's Activity page: every change made here, who made it, to what and when, newest first,
 * a hundred at a time with Load more, filterable by person. Kept 90 days by the server.
 */
import { useEffect, useId, useState } from 'react'
import { listActivity, listUsers } from '@imapio/api'
import type { ActivityEntry } from '@imapio/api/types'
import { formatFullDate, formatMessageDate } from '@imapio/i18n/format-date'
import { Button } from '@imapio/ui/components/button'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { AdminHeader, AdminListSkeleton, AdminLoadError, Cell, ColumnHeads, EmptyLine } from '@/sections/admin-shared'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useT, type TranslationKey } from '@/i18n'

const ACTIONS: Record<string, TranslationKey> = {
  'domain.add': 'admin.activity.domain.add',
  'domain.remove': 'admin.activity.domain.remove',
  'domain.disable': 'admin.activity.domain.disable',
  'domain.enable': 'admin.activity.domain.enable',
  'domain.catch_all': 'admin.activity.domain.catchAll',
  'mailbox.add': 'admin.activity.mailbox.add',
  'mailbox.invite': 'admin.activity.mailbox.invite',
  'mailbox.password': 'admin.activity.mailbox.password',
  'mailbox.disable': 'admin.activity.mailbox.disable',
  'mailbox.enable': 'admin.activity.mailbox.enable',
  'mailbox.remove': 'admin.activity.mailbox.remove',
  'mailbox.limits': 'admin.activity.mailbox.limits',
  'address.add': 'admin.activity.address.add',
  'address.remove': 'admin.activity.address.remove',
  'alias.add': 'admin.activity.alias.add',
  'alias.update': 'admin.activity.alias.update',
  'alias.remove': 'admin.activity.alias.remove',
  'brand.set': 'admin.activity.brand.set',
  'brand.remove': 'admin.activity.brand.remove',
  'provider.set': 'admin.activity.provider.set',
  'provider.remove': 'admin.activity.provider.remove',
  'queue.retry': 'admin.activity.queue.retry',
  'queue.hold': 'admin.activity.queue.hold',
  'queue.release': 'admin.activity.queue.release',
  'queue.remove': 'admin.activity.queue.remove',
  'user.grant_admin': 'admin.activity.user.grantAdmin',
  'user.revoke_admin': 'admin.activity.user.revokeAdmin',
  'user.disable_2fa': 'admin.activity.user.disable2fa',
  'user.sign_out': 'admin.activity.user.signOut',
  'invitation.add': 'admin.activity.invitation.add',
  'invitation.resend': 'admin.activity.invitation.resend',
  'invitation.remove': 'admin.activity.invitation.remove',
}

const COLUMNS = '@3xl:grid-cols-[8rem_minmax(0,1.4fr)_minmax(0,1.2fr)_minmax(0,1.6fr)]'

/** Everyone, as the person filter's first choice; not an id, so it can't clash with one. */
const EVERYONE = '*'

export function ActivitySection() {
  const t = useT()
  const id = useId()
  const users = useAdminLoad(listUsers)
  const [person, setPerson] = useState(EVERYONE)
  const [entries, setEntries] = useState<ActivityEntry[] | null>(null)
  const [next, setNext] = useState<string | number | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [moreError, setMoreError] = useState<unknown>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [round, setRound] = useState(0)

  // The first page, again whenever the person changes; an answer a newer request overtook is dropped.
  useEffect(() => {
    let current = true
    setEntries(null)
    setError(null)
    setMoreError(null)
    listActivity({ user: person === EVERYONE ? undefined : person })
      .then((page) => {
        if (!current) return
        setEntries(page.entries)
        setNext(page.next)
      })
      .catch((err: unknown) => {
        console.warn('Loading activity failed', err)
        if (current) setError(err)
      })
    return () => {
      current = false
    }
  }, [person, round])

  async function loadMore() {
    if (next === null) return
    setLoadingMore(true)
    setMoreError(null)
    try {
      const page = await listActivity({ user: person === EVERYONE ? undefined : person, before: next })
      setEntries((previous) => [...(previous ?? []), ...page.entries])
      setNext(page.next)
    } catch (err) {
      console.warn('Loading more activity failed', err)
      setMoreError(err)
    } finally {
      setLoadingMore(false)
    }
  }

  const people = [
    { value: EVERYONE, label: t('admin.activity.everyone') },
    ...(users.data ?? []).map((user) => ({ value: user.id, label: user.address })),
  ]

  return (
    <div className="flex max-w-5xl flex-col gap-6">
      <AdminHeader title="admin.section.activity" />

      <div className="flex max-w-sm flex-col gap-1.5">
        <Label htmlFor={`${id}-person`}>{t('admin.activity.person')}</Label>
        <Select
          value={person}
          disabled={users.data === null}
          onValueChange={(value) => {
            if (typeof value === 'string') setPerson(value)
          }}
          items={people}
        >
          <SelectTrigger id={`${id}-person`} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {people.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                <span className="truncate">{item.label}</span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.people.loadFailed')}</p>}
      </div>

      {error !== null && <AdminLoadError error={error} fallback="admin.activity.loadFailed" onRetry={() => setRound((value) => value + 1)} />}
      {entries === null && error === null && <AdminListSkeleton rows={4} />}
      {entries !== null && entries.length === 0 && <EmptyLine>{t('admin.activity.none')}</EmptyLine>}
      {entries !== null && entries.length > 0 && (
        <div className="flex flex-col gap-1">
          <ColumnHeads
            className={COLUMNS}
            columns={[t('admin.activity.when'), t('admin.activity.who'), t('admin.activity.what'), t('admin.activity.target')]}
          />
          <ul className="flex flex-col gap-1">
            {entries.map((entry) => (
              <li key={entry.id} className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-center ${COLUMNS}`}>
                <Cell label={t('admin.activity.when')}>
                  <time dateTime={entry.at} title={formatFullDate(entry.at)} className="tabular-nums">
                    {formatMessageDate(entry.at)}
                  </time>
                </Cell>
                <Cell label={t('admin.activity.who')}>
                  <span className="break-all">{entry.user.address}</span>
                </Cell>
                <Cell label={t('admin.activity.what')}>
                  <span>{ACTIONS[entry.action] === undefined ? entry.action : t(ACTIONS[entry.action])}</span>
                </Cell>
                <Cell label={t('admin.activity.target')} className="col-span-2 @3xl:col-span-1">
                  <span className="break-all">{entry.target}</span>
                </Cell>
              </li>
            ))}
          </ul>
          {moreError !== null && (
            <Notice tone="danger" className="mt-2 max-w-2xl">
              {adminErrorText(moreError, 'admin.activity.loadFailed')}
            </Notice>
          )}
          {next !== null && (
            <Button type="button" variant="outline" className="mt-2 self-start" disabled={loadingMore} onClick={() => void loadMore()}>
              {loadingMore ? t('admin.loading') : t('admin.activity.loadMore')}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
