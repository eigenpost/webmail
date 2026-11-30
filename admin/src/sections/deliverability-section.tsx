/**
 * The admin app's Deliverability page: whether the server's address is on a blocklist, then for one
 * domain (`?domain=`) the DMARC and TLS reports other servers sent in the last 30 days, as passed and
 * failed per sender.
 */
import { useCallback } from 'react'
import { CheckIcon, CircleAlertIcon } from 'lucide-react'
import { getDeliverabilityReports, listBlocklists } from '@imapio/api'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { Skeleton } from '@imapio/ui/components/skeleton'
import {
  AdminHeader,
  AdminListSkeleton,
  AdminLoadError,
  Cell,
  ColumnHeads,
  DomainPicker,
  EmptyLine,
  StatusBadge,
} from '@/sections/admin-shared'
import { adminErrorText, useAdminDomains, useAdminLoad, useDomainParam } from '@/use-admin'
import { formatCount } from '@/format'
import { useT } from '@/i18n'

const REPORT_DAYS = 30

export function DeliverabilitySection() {
  const t = useT()
  const blocklists = useAdminLoad(listBlocklists)
  const domains = useAdminDomains()
  const [domain, setDomain] = useDomainParam(domains.data)

  return (
    <div className="flex max-w-4xl flex-col gap-6">
      <AdminHeader title="admin.section.deliverability" />

      <section className="flex flex-col gap-3" aria-labelledby="deliverability-blocklists">
        <h3 id="deliverability-blocklists" className="text-sm font-medium">
          {t('admin.deliverability.blocklists')}
        </h3>
        {blocklists.error !== null && (
          <AdminLoadError error={blocklists.error} fallback="admin.deliverability.blocklistsFailed" onRetry={blocklists.reload} />
        )}
        {blocklists.data === null && blocklists.error === null && <AdminListSkeleton rows={2} />}
        {blocklists.data !== null && blocklists.data.length === 0 && <EmptyLine>{t('admin.deliverability.noBlocklists')}</EmptyLine>}
        {blocklists.data !== null && blocklists.data.length > 0 && (
          <ul className="flex flex-col divide-y rounded-lg border text-sm">
            {/* Listed first: that is what needs doing something about. */}
            {[...blocklists.data]
              .sort((a, b) => Number(b.listed) - Number(a.listed))
              .map((entry) => (
                <li key={`${entry.ip}-${entry.list}`} className="flex flex-col gap-1 px-3 py-2.5 sm:flex-row sm:items-start sm:gap-3">
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="font-medium break-all">{entry.list}</span>
                    <code dir="ltr" className="font-mono text-xs break-all text-muted-foreground">
                      {entry.ip}
                    </code>
                    {entry.listed && entry.detail && <span className="text-xs break-words text-destructive">{entry.detail}</span>}
                  </span>
                  {entry.listed ? (
                    <StatusBadge tone="bad" icon={<CircleAlertIcon aria-hidden="true" />}>
                      {t('admin.deliverability.listed')}
                    </StatusBadge>
                  ) : (
                    <StatusBadge tone="good" icon={<CheckIcon aria-hidden="true" />}>
                      {t('admin.deliverability.notListed')}
                    </StatusBadge>
                  )}
                </li>
              ))}
          </ul>
        )}
      </section>

      <section className="mt-4 flex flex-col gap-3" aria-labelledby="deliverability-reports">
        <h3 id="deliverability-reports" className="text-sm font-medium">
          {t('admin.deliverability.reports', { count: REPORT_DAYS })}
        </h3>
        {domains.error !== null && <AdminLoadError error={domains.error} fallback="admin.domains.loadFailed" onRetry={domains.reload} />}
        {domains.data === null && domains.error === null && <AdminListSkeleton rows={2} />}
        {domains.data !== null && domains.data.length === 0 && <EmptyLine>{t('admin.domains.none')}</EmptyLine>}
        {domains.data !== null && domains.data.length > 0 && (
          <>
            <DomainPicker domains={domains.data} value={domain} onChange={setDomain} />
            {domain && <Reports domain={domain} />}
          </>
        )}
      </section>
    </div>
  )
}

function Reports({ domain }: { domain: string }) {
  const t = useT()
  const load = useCallback(() => getDeliverabilityReports(domain, REPORT_DAYS), [domain])
  const { data, error, reload } = useAdminLoad(load)

  if (error !== null) {
    return (
      <Notice
        tone="danger"
        className="max-w-2xl"
        action={
          <Button type="button" variant="outline" size="sm" onClick={reload}>
            {t('admin.retry')}
          </Button>
        }
      >
        {adminErrorText(error, 'admin.deliverability.reportsFailed')}
      </Notice>
    )
  }
  if (data === null) {
    return (
      <div className="flex flex-col gap-2" role="status">
        <span className="sr-only">{t('admin.loading')}</span>
        <Skeleton className="h-24 w-full" />
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-6">
      <ReportTable
        title={t('admin.deliverability.dmarc')}
        empty={t('admin.deliverability.noReports')}
        rows={data.dmarc.map((row) => ({ reporter: row.reporter, extra: row.messages, passed: row.passed, failed: row.failed }))}
        heads={[t('admin.deliverability.reporter'), t('admin.deliverability.messages'), t('admin.deliverability.passed'), t('admin.deliverability.failed')]}
      />
      <ReportTable
        title={t('admin.deliverability.tls')}
        empty={t('admin.deliverability.noReports')}
        rows={data.tls.map((row) => ({ reporter: row.reporter, extra: null, passed: row.succeeded, failed: row.failed }))}
        heads={[t('admin.deliverability.reporter'), t('admin.deliverability.succeeded'), t('admin.deliverability.failed')]}
      />
    </div>
  )
}

interface ReportRow {
  reporter: string
  /** DMARC's message count; TLS reports have none. */
  extra: number | null
  passed: number
  failed: number
}

const WITH_EXTRA = '@3xl:grid-cols-[minmax(0,2fr)_7rem_7rem_7rem]'
const WITHOUT_EXTRA = '@3xl:grid-cols-[minmax(0,2fr)_7rem_7rem]'

function ReportTable({ title, empty, rows, heads }: { title: string; empty: string; rows: ReportRow[]; heads: string[] }) {
  const hasExtra = heads.length === 4
  const columns = hasExtra ? WITH_EXTRA : WITHOUT_EXTRA
  // Senders with failures first: those are the ones to look into.
  const sorted = [...rows].sort((a, b) => b.failed - a.failed || a.reporter.localeCompare(b.reporter))
  const [reporterHead, ...countHeads] = heads
  return (
    <div className="flex flex-col gap-2">
      <h4 className="text-xs font-medium text-muted-foreground">{title}</h4>
      {sorted.length === 0 ? (
        <EmptyLine>{empty}</EmptyLine>
      ) : (
        <div className="flex flex-col gap-1">
          <ColumnHeads columns={heads} className={columns} />
          <ul className="flex flex-col gap-1">
            {sorted.map((row) => {
              const counts = hasExtra ? [row.extra ?? 0, row.passed, row.failed] : [row.passed, row.failed]
              return (
                <li key={row.reporter} className={`grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border p-3 text-sm @3xl:items-center ${columns}`}>
                  <Cell label={reporterHead ?? ''} className="col-span-2 @3xl:col-span-1">
                    <span className="break-all">{row.reporter}</span>
                  </Cell>
                  {counts.map((value, index) => {
                    const isFailed = index === counts.length - 1
                    return (
                      <Cell key={index} label={countHeads[index] ?? ''}>
                        <span className={isFailed && value > 0 ? 'font-medium text-destructive tabular-nums' : 'tabular-nums'}>
                          {formatCount(value)}
                        </span>
                      </Cell>
                    )
                  })}
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </div>
  )
}
