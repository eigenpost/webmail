/**
 * The admin app's Deliverability page: whether the server's address is on a blocklist, then the DMARC
 * and TLS reports other servers sent in the last 30 days, as passed and failed per sender: for the
 * domain chosen in the top bar, or added up over every domain.
 */
import { useCallback } from 'react'
import { CheckIcon, CircleAlertIcon } from 'lucide-react'
import { getDeliverabilityReports, listBlocklists } from '@imapio/api'
import type { DeliverabilityReports } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable } from '@/data-table'
import { useAdminLoad } from '@/use-admin'
import { useDomains, useScope } from '@/scope-state'
import { formatCount } from '@/format'
import { useT } from '@/i18n'

const REPORT_DAYS = 30

/** Reports from several domains as one: each sender's counts added up. */
function addUp(all: DeliverabilityReports[]): DeliverabilityReports {
  const dmarc = new Map<string, { reporter: string; messages: number; passed: number; failed: number }>()
  const tls = new Map<string, { reporter: string; succeeded: number; failed: number }>()
  for (const reports of all) {
    for (const row of reports.dmarc) {
      const sum = dmarc.get(row.reporter) ?? { reporter: row.reporter, messages: 0, passed: 0, failed: 0 }
      dmarc.set(row.reporter, { ...sum, messages: sum.messages + row.messages, passed: sum.passed + row.passed, failed: sum.failed + row.failed })
    }
    for (const row of reports.tls) {
      const sum = tls.get(row.reporter) ?? { reporter: row.reporter, succeeded: 0, failed: 0 }
      tls.set(row.reporter, { ...sum, succeeded: sum.succeeded + row.succeeded, failed: sum.failed + row.failed })
    }
  }
  return { dmarc: [...dmarc.values()], tls: [...tls.values()] }
}

const BLOCKLIST_COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_8rem]'

export function DeliverabilitySection() {
  const t = useT()
  const blocklists = useAdminLoad(listBlocklists)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.deliverability')} />

      <section className="flex flex-col gap-3" aria-labelledby="deliverability-blocklists">
        <SectionHeading id="deliverability-blocklists" title={t('admin.deliverability.blocklists')} />
        {blocklists.error !== null && (
          <AdminLoadError error={blocklists.error} fallback="admin.deliverability.blocklistsFailed" onRetry={blocklists.reload} />
        )}
        {blocklists.data === null && blocklists.error === null && <AdminListSkeleton rows={2} />}
        {blocklists.data !== null && blocklists.data.length === 0 && (
          // The check exists but has nothing to look at: said as unavailable, with why.
          <p aria-disabled="true" className="flex items-center gap-2 rounded-lg border border-dashed px-3 py-3 text-sm text-muted-foreground">
            <span className="opacity-60">{t('admin.deliverability.blocklistCheck')}</span>
            <span aria-hidden="true">·</span>
            <span>{t('admin.deliverability.noBlocklists')}</span>
          </p>
        )}
        {blocklists.data !== null && blocklists.data.length > 0 && (
          <DataTable
            label={t('admin.deliverability.blocklists')}
            columns={BLOCKLIST_COLUMNS}
            heads={[t('admin.deliverability.list'), t('admin.deliverability.ip'), t('admin.status')]}
          >
            {/* Listed first: that is what needs doing something about. */}
            {[...blocklists.data]
              .sort((a, b) => Number(b.listed) - Number(a.listed))
              .map((entry) => (
                <DataRow key={`${entry.ip}-${entry.list}`} columns={BLOCKLIST_COLUMNS}>
                  <DataCell kind="main">
                    <span className="flex flex-col">
                      <span className="font-medium break-all">{entry.list}</span>
                      {entry.listed && entry.detail && <span className="text-xs break-words text-muted-foreground">{entry.detail}</span>}
                    </span>
                  </DataCell>
                  <DataCell label={t('admin.deliverability.ip')}>
                    <code dir="ltr" className="font-mono text-xs break-all">
                      {entry.ip}
                    </code>
                  </DataCell>
                  <DataCell label={t('admin.status')}>
                    {entry.listed ? (
                      <StatusBadge tone="bad" icon={<CircleAlertIcon aria-hidden="true" />}>
                        {t('admin.deliverability.listed')}
                      </StatusBadge>
                    ) : (
                      <StatusBadge tone="good" icon={<CheckIcon aria-hidden="true" />}>
                        {t('admin.deliverability.notListed')}
                      </StatusBadge>
                    )}
                  </DataCell>
                </DataRow>
              ))}
          </DataTable>
        )}
      </section>

      <Reports />
    </Page>
  )
}

function Reports() {
  const t = useT()
  const domains = useDomains()
  const { domain } = useScope()
  const names = (domains.data ?? []).map((item) => item.domain).join(',')
  const load = useCallback(async () => {
    if (domain !== null) return getDeliverabilityReports(domain, REPORT_DAYS)
    const all = names === '' ? [] : names.split(',')
    return addUp(await Promise.all(all.map((name) => getDeliverabilityReports(name, REPORT_DAYS))))
  }, [domain, names])
  const { data, error, reload } = useAdminLoad(domains.data === null ? null : load)

  return (
    <>
      {error !== null && <AdminLoadError error={error} fallback="admin.deliverability.reportsFailed" onRetry={reload} />}
      {data === null && error === null && (
        <div className="flex flex-col gap-2" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-24 w-full" />
        </div>
      )}
      {data !== null && (
        <>
          <ReportTable
            id="deliverability-dmarc"
            title={t('admin.deliverability.dmarc', { count: REPORT_DAYS })}
            rows={data.dmarc.map((row) => ({ reporter: row.reporter, extra: row.messages, passed: row.passed, failed: row.failed }))}
            heads={[t('admin.deliverability.reporter'), t('admin.deliverability.messages'), t('admin.deliverability.passed'), t('admin.deliverability.failed')]}
          />
          <ReportTable
            id="deliverability-tls"
            title={t('admin.deliverability.tls', { count: REPORT_DAYS })}
            rows={data.tls.map((row) => ({ reporter: row.reporter, extra: null, passed: row.succeeded, failed: row.failed }))}
            heads={[t('admin.deliverability.reporter'), t('admin.deliverability.succeeded'), t('admin.deliverability.failed')]}
          />
        </>
      )}
    </>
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

function ReportTable({ id, title, rows, heads }: { id: string; title: string; rows: ReportRow[]; heads: string[] }) {
  const t = useT()
  const hasExtra = heads.length === 4
  const columns = hasExtra ? WITH_EXTRA : WITHOUT_EXTRA
  // Senders with failures first: those are the ones to look into.
  const sorted = [...rows].sort((a, b) => b.failed - a.failed || a.reporter.localeCompare(b.reporter))
  const [, ...countHeads] = heads
  return (
    <section className="mt-4 flex flex-col gap-3" aria-labelledby={id}>
      <SectionHeading id={id} title={title} count={formatCount(sorted.length)} />
      {sorted.length === 0 ? (
        <EmptyLine>{t('admin.deliverability.noReports')}</EmptyLine>
      ) : (
        <DataTable label={title} columns={columns} heads={heads}>
          {sorted.map((row) => {
            const counts = hasExtra ? [row.extra ?? 0, row.passed, row.failed] : [row.passed, row.failed]
            return (
              <DataRow key={row.reporter} columns={columns}>
                <DataCell kind="main">
                  <span className="break-all">{row.reporter}</span>
                </DataCell>
                {counts.map((value, index) => {
                  const isFailed = index === counts.length - 1
                  return (
                    <DataCell key={index} label={countHeads[index]}>
                      <span className={isFailed && value > 0 ? 'font-medium text-destructive tabular-nums' : 'tabular-nums'}>{formatCount(value)}</span>
                    </DataCell>
                  )
                })}
              </DataRow>
            )
          })}
        </DataTable>
      )}
    </section>
  )
}
