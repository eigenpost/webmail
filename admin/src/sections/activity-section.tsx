/**
 * The admin app's Activity page: every change made here, two-factor turned off for a locked-out person
 * included, who made it, to what and when, newest first, filterable by person and by the domain chosen
 * in the top bar. Fifty to a page; the next hundred are fetched when the pages run out. Kept 90 days
 * by the server.
 */
import { useEffect, useState } from 'react'
import { listActivity, listUsers } from '@imapio/api'
import type { ActivityEntry } from '@imapio/api/types'
import { Notice } from '@imapio/ui/components/notice'
import { AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, SearchableSelect, Time } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager, SearchField } from '@/data-table'
import { matches, usePaged } from '@/list-state'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { useScope } from '@/scope-state'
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
  'import.start': 'admin.activity.import.start',
  'import.stop': 'admin.activity.import.stop',
}

const COLUMNS = '@3xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1.2fr)_minmax(0,1.4fr)_8rem]'

/** Everyone, as the person filter's first choice; not an id, so it can't clash with one. */
const EVERYONE = '*'

export function ActivitySection() {
  const t = useT()
  const { domain } = useScope()
  const users = useAdminLoad(listUsers)
  const [person, setPerson] = useState(EVERYONE)
  const [search, setSearch] = useState('')
  const [entries, setEntries] = useState<ActivityEntry[] | null>(null)
  const [next, setNext] = useState<string | number | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [moreError, setMoreError] = useState<unknown>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [round, setRound] = useState(0)
  const user = person === EVERYONE ? undefined : person

  // The first page, again whenever a filter changes; an answer a newer request overtook is dropped.
  useEffect(() => {
    let current = true
    setEntries(null)
    setError(null)
    setMoreError(null)
    listActivity({ user, domain: domain ?? undefined })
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
  }, [user, domain, round])

  async function loadMore(): Promise<boolean> {
    if (next === null) return false
    setLoadingMore(true)
    setMoreError(null)
    try {
      const page = await listActivity({ user, domain: domain ?? undefined, before: next })
      setEntries((previous) => [...(previous ?? []), ...page.entries])
      setNext(page.next)
      return page.entries.length > 0
    } catch (err) {
      console.warn('Loading more activity failed', err)
      setMoreError(err)
      return false
    } finally {
      setLoadingMore(false)
    }
  }

  const actionText = (entry: ActivityEntry) => (ACTIONS[entry.action] === undefined ? entry.action : t(ACTIONS[entry.action]))
  const rows = (entries ?? []).filter((entry) => matches(search, entry.target, entry.user.address, actionText(entry)))
  const { page, pager } = usePaged(rows, `${person}|${domain}|${search}`)
  // Past the last page loaded, Next fetches the following hundred.
  const pagerState = {
    ...pager,
    more: next !== null,
    hasNext: pager.hasNext || (next !== null && !loadingMore),
    next: () => {
      if (pager.hasNext) pager.next()
      else
        void loadMore().then((added) => {
          if (added) pager.next()
        })
    },
  }

  const people = [
    { value: EVERYONE, label: t('admin.activity.everyone') },
    ...(users.data ?? []).map((item) => ({ value: item.id, label: item.address })),
  ]

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.activity')} />

      <div className="flex flex-wrap items-center gap-2">
        <SearchField label={t('admin.activity.search')} value={search} onChange={setSearch} />
        <div className="w-full sm:w-64">
          <SearchableSelect
            label={t('admin.activity.person')}
            choices={people}
            value={person}
            disabled={users.data === null}
            searchLabel={t('admin.users.search')}
            noMatch={t('admin.noMatch')}
            onChange={setPerson}
          />
        </div>
        {users.error !== null && <p className="text-xs text-destructive">{adminErrorText(users.error, 'admin.users.loadFailed')}</p>}
      </div>

      {error !== null && <AdminLoadError error={error} fallback="admin.activity.loadFailed" onRetry={() => setRound((value) => value + 1)} />}
      {entries === null && error === null && <AdminListSkeleton rows={4} />}
      {entries !== null && rows.length === 0 && <EmptyLine>{search ? t('admin.noMatch') : t('admin.activity.none')}</EmptyLine>}
      {rows.length > 0 && (
        <div className="flex flex-col gap-3">
          <DataTable
            label={t('admin.section.activity')}
            columns={COLUMNS}
            heads={[t('admin.activity.what'), t('admin.activity.target'), t('admin.activity.who'), t('admin.activity.when')]}
          >
            {page.map((entry) => (
              <DataRow key={entry.id} columns={COLUMNS}>
                <DataCell kind="main">
                  <span className="font-medium">{actionText(entry)}</span>
                </DataCell>
                <DataCell label={t('admin.activity.target')}>
                  <span className="break-all">{entry.target}</span>
                </DataCell>
                <DataCell label={t('admin.activity.who')}>
                  <span className="break-all text-muted-foreground">{entry.user.address}</span>
                </DataCell>
                <DataCell label={t('admin.activity.when')}>
                  <Time at={entry.at} className="text-xs" />
                </DataCell>
              </DataRow>
            ))}
          </DataTable>
          {moreError !== null && <Notice tone="danger">{adminErrorText(moreError, 'admin.activity.loadFailed')}</Notice>}
          <Pager state={pagerState} />
        </div>
      )}
    </Page>
  )
}
