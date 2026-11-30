/**
 * The admin app's first page: what needs attention, each linking to the page where it's fixed, then
 * the counts and the mail server's version. The server answers from what it already knows, so this
 * never waits on DNS.
 */
import { Link } from 'react-router'
import { ChevronRightIcon, CircleAlertIcon, CircleCheckIcon } from 'lucide-react'
import { getOverview } from '@imapio/api'
import type { AttentionItem } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminHeader, AdminLoadError } from '@/sections/admin-shared'
import { useAdminLoad } from '@/use-admin'
import { formatCount } from '@/format'
import { useT, type Translate } from '@/i18n'

/** The page an item is fixed on, and its line. An unknown kind still links somewhere sensible. */
function describe(item: AttentionItem, t: Translate): { to: string; text: string } {
  const target = item.target ?? ''
  switch (item.kind) {
    case 'domain_not_ready':
      return { to: `/domains?domain=${encodeURIComponent(target)}`, text: t('admin.attention.domainNotReady', { domain: target }) }
    case 'domain_unchecked':
      return {
        to: target ? `/domains?domain=${encodeURIComponent(target)}` : '/domains',
        text: target ? t('admin.attention.domainUnchecked', { domain: target }) : t('admin.attention.domainsUnchecked'),
      }
    case 'queue_failing':
      return { to: '/outgoing', text: t('admin.attention.queueFailing', { count: item.count ?? 0 }) }
    case 'blocklisted':
      return { to: '/deliverability', text: t('admin.attention.blocklisted', { list: target }) }
    case 'sign_in_failures':
      return { to: '/sign-ins', text: t('admin.attention.signInFailures', { count: item.count ?? 0 }) }
    default:
      return { to: '/', text: item.kind }
  }
}

export function OverviewSection() {
  const t = useT()
  const { data, error, reload } = useAdminLoad(getOverview)

  const counts = data
    ? [
        { label: t('admin.section.domains'), value: data.counts.domains, to: '/domains' },
        { label: t('admin.section.mailboxes'), value: data.counts.mailboxes, to: '/mailboxes' },
        { label: t('admin.overview.aliases'), value: data.counts.aliases, to: '/addresses' },
        { label: t('admin.section.administrators'), value: data.counts.administrators, to: '/administrators' },
        { label: t('admin.overview.waiting'), value: data.counts.queued, to: '/outgoing' },
      ]
    : []

  return (
    <div className="flex max-w-3xl flex-col gap-8">
      <AdminHeader title="admin.section.overview" />

      {error !== null && <AdminLoadError error={error} fallback="admin.overview.loadFailed" onRetry={reload} />}

      {data === null && error === null && (
        <div className="flex flex-col gap-6" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-14 w-full" />
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-16" />
            ))}
          </div>
        </div>
      )}

      {data !== null && (
        <>
          <section aria-labelledby="overview-attention" className="flex flex-col gap-2">
            <h3 id="overview-attention" className="text-sm font-medium">
              {t('admin.overview.attention')}
            </h3>
            {data.attention.length === 0 ? (
              <p className="flex items-center gap-2 text-sm text-muted-foreground">
                <CircleCheckIcon aria-hidden="true" className="size-4 text-emerald-700 dark:text-emerald-400" />
                {t('admin.overview.allClear')}
              </p>
            ) : (
              <ul className="flex flex-col divide-y rounded-lg border">
                {data.attention.map((item, index) => {
                  const { to, text } = describe(item, t)
                  return (
                    <li key={`${item.kind}-${item.target ?? index}`}>
                      <Link
                        to={to}
                        className="flex items-center gap-3 px-3 py-2.5 text-sm outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-amber-700 dark:text-amber-400" />
                        <span className="min-w-0 flex-1 break-words">{text}</span>
                        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
                      </Link>
                    </li>
                  )
                })}
              </ul>
            )}
          </section>

          <section aria-labelledby="overview-counts" className="flex flex-col gap-2">
            <h3 id="overview-counts" className="sr-only">
              {t('admin.overview.counts')}
            </h3>
            <dl className="grid grid-cols-2 gap-x-6 gap-y-4 sm:grid-cols-5">
              {counts.map((count) => (
                <div key={count.to} className="flex flex-col-reverse gap-0.5">
                  <dt className="text-xs text-muted-foreground">
                    <Link to={count.to} className="hover:text-foreground hover:underline focus-visible:underline">
                      {count.label}
                    </Link>
                  </dt>
                  <dd className="text-2xl font-semibold tabular-nums">{formatCount(count.value)}</dd>
                </div>
              ))}
            </dl>
          </section>

          {data.version && (
            <p className="text-xs text-muted-foreground">{t('admin.overview.version', { version: data.version })}</p>
          )}
        </>
      )}
    </div>
  )
}
