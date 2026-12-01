/**
 * The admin app's first page: what needs attention, each linking to the page where it's fixed, then
 * the counts, each a link to its page. The server answers from what it already knows, so this never
 * waits on DNS. With a domain chosen in the top bar, the domain items are only that domain's; the rest
 * concern the whole server. An administrator without two-factor is one of them too: the overview
 * doesn't carry it, so it is read from the people list here.
 */
import { Link } from 'react-router'
import { ChevronRightIcon, CircleAlertIcon, CircleCheckIcon } from 'lucide-react'
import { getOverview, listUsers } from '@imapio/api'
import type { AdminOverview } from '@imapio/api/types'
import type { AdminDomain, AttentionItem } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { cn } from '@imapio/ui/lib/utils'
import { AdminLoadError, Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { formatFullDate, formatMessageDate } from '@imapio/i18n/format-date'
import { RefreshButton } from '@/data-table'
import { isNoServer, useAdminLoad } from '@/use-admin'
import { useBundled } from '@/app-info-state'
import { useDomains, useScope, useScopedPath } from '@/scope-state'
import { formatCount } from '@/format'
import { useT, type Translate } from '@/i18n'

const DOMAIN_KINDS = new Set(['domain_not_ready', 'domain_unchecked'])

/**
 * The overview where Imapio runs no mail server: should the server not answer one, the administrators
 * are counted from the people list, and nothing about mail needs attention.
 */
async function overviewWithoutServer(): Promise<AdminOverview> {
  try {
    return await getOverview()
  } catch (err) {
    if (!isNoServer(err)) throw err
    const users = await listUsers()
    return {
      counts: { domains: 0, mailboxes: 0, aliases: 0, administrators: users.filter((user) => user.administrator).length, queued: 0 },
      attention: [],
      version: '',
    }
  }
}

/** The page an item is fixed on, and its line. An unknown kind still links somewhere sensible. */
function describe(item: AttentionItem, t: Translate): { to: string; text: string } {
  const target = item.target ?? ''
  const domainPage = `/domains?domain=${encodeURIComponent(target)}`
  switch (item.kind) {
    case 'domain_not_ready':
      return {
        to: domainPage,
        text: item.count ? t('admin.attention.domainFailing', { domain: target, count: item.count }) : t('admin.attention.domainNotReady', { domain: target }),
      }
    case 'domain_unchecked':
      return {
        to: target ? domainPage : '/domains',
        text: target ? t('admin.attention.domainUnchecked', { domain: target }) : t('admin.attention.domainsUnchecked'),
      }
    case 'queue_failing':
      return { to: '/outgoing', text: t('admin.attention.queueFailing', { count: item.count ?? 0 }) }
    case 'blocklisted':
      return { to: '/deliverability', text: t('admin.attention.blocklisted', { list: target }) }
    case 'sign_in_failures':
      return { to: '/sign-ins?show=failed', text: t('admin.attention.signInFailures', { count: item.count ?? 0 }) }
    default:
      return { to: '/', text: item.kind }
  }
}

export function OverviewSection() {
  const t = useT()
  const bundled = useBundled()
  const overview = useAdminLoad(bundled === undefined ? null : bundled ? getOverview : overviewWithoutServer)
  const { data: domains } = useDomains()
  const { domain } = useScope()
  const scoped = useScopedPath()
  const { data, error, reload } = overview
  // A failed people list only costs this one item; the load logs it.
  const users = useAdminLoad(listUsers)
  const unprotected = (users.data ?? []).filter((user) => user.administrator && !user.twoFactor)

  const attention = (data?.attention ?? []).filter((item) => domain === null || !DOMAIN_KINDS.has(item.kind) || item.target === domain)
  const count = attention.length + unprotected.length
  const failing = data?.attention.find((item) => item.kind === 'queue_failing')?.count ?? 0

  // Without a mail server of its own, only what exists here is counted.
  const counts = data
    ? [
        { label: t('admin.section.domains'), value: data.counts.domains, to: '/domains', mail: true },
        { label: t('admin.section.mailboxes'), value: data.counts.mailboxes, to: '/mailboxes', mail: true },
        { label: t('admin.overview.aliases'), value: data.counts.aliases, to: '/addresses', mail: true },
        { label: t('admin.overview.administrators'), value: data.counts.administrators, to: '/users?role=administrators', mail: false },
        { label: t('admin.overview.waiting'), value: data.counts.queued, to: '/outgoing', failing, mail: true },
      ].filter((count) => bundled !== false || !count.mail)
    : []

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.overview')}>
        <RefreshButton loadedAt={overview.loadedAt} loading={overview.loading} onRefresh={reload} />
      </PageHeader>

      {error !== null && <AdminLoadError error={error} fallback="admin.overview.loadFailed" onRetry={reload} />}

      {data === null && error === null && (
        <div className="flex flex-col gap-6" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-24 w-full" />
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-20" />
            ))}
          </div>
        </div>
      )}

      {data !== null && (
        <>
          <section aria-labelledby="overview-attention" className="flex flex-col gap-3">
            <SectionHeading id="overview-attention" title={t('admin.overview.attention')} count={count > 0 ? formatCount(count) : undefined} />
            {count === 0 ? (
              <p className="flex items-center gap-2 rounded-lg border px-3 py-3 text-sm text-muted-foreground">
                <CircleCheckIcon aria-hidden="true" className="size-4 text-success" />
                {t('admin.overview.allClear')}
              </p>
            ) : (
              <ul className="flex flex-col divide-y overflow-hidden rounded-lg border">
                {attention.map((item, index) => (
                  <AttentionRow key={`${item.kind}-${item.target ?? index}`} item={item} domains={domains} to={scoped} />
                ))}
                {unprotected.map((user) => (
                  <li key={`two-factor-${user.id}`}>
                    <Link
                      to={scoped('/users?role=administrators')}
                      className="flex min-h-11 items-center gap-3 px-3 py-2.5 text-sm outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    >
                      <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-warning" />
                      <span className="min-w-0 flex-1 break-words">{t('admin.attention.noTwoFactor', { address: user.address })}</span>
                      <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section aria-labelledby="overview-counts" className="flex flex-col gap-3">
            <h2 id="overview-counts" className="sr-only">
              {t('admin.overview.counts')}
            </h2>
            <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
              {counts.map((count) => (
                <li key={count.to}>
                  {/* The whole tile is the link, so it is a large target on any screen. */}
                  <Link
                    to={scoped(count.to)}
                    className="flex min-h-20 flex-col justify-between gap-2 rounded-lg border p-3 outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <span className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                      {count.label}
                      <ChevronRightIcon aria-hidden="true" className="size-3.5 rtl:-scale-x-100" />
                    </span>
                    <span className="flex flex-wrap items-baseline gap-2">
                      <span className="text-2xl font-semibold tabular-nums">{formatCount(count.value)}</span>
                      {count.failing !== undefined && count.failing > 0 && (
                        <StatusBadge tone="warning">{t('admin.overview.failing', { count: count.failing })}</StatusBadge>
                      )}
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        </>
      )}
    </Page>
  )
}

function AttentionRow({ item, domains, to }: { item: AttentionItem; domains: AdminDomain[] | null; to: (path: string) => string }) {
  const t = useT()
  const { to: path, text } = describe(item, t)
  const checkedAt = DOMAIN_KINDS.has(item.kind) ? (domains?.find((domain) => domain.domain === item.target)?.checkedAt ?? null) : null
  const severe = item.kind === 'domain_not_ready' || item.kind === 'blocklisted' || item.kind === 'queue_failing'
  // A domain link names its domain already; other links keep the domain chosen in the top bar.
  const href = path.includes('?domain=') ? path : to(path)
  return (
    <li>
      <Link to={href} className="flex min-h-11 items-center gap-3 px-3 py-2.5 text-sm outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset">
        <CircleAlertIcon aria-hidden="true" className={cn('size-4 shrink-0', severe ? 'text-destructive' : 'text-warning')} />
        <span className="min-w-0 flex-1 break-words">{text}</span>
        {checkedAt !== null && (
          <time dateTime={checkedAt} title={formatFullDate(checkedAt)} className="shrink-0 text-xs text-muted-foreground tabular-nums max-sm:hidden">
            {t('admin.checkedAt', { time: formatMessageDate(checkedAt) })}
          </time>
        )}
        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
      </Link>
    </li>
  )
}
