/**
 * The admin app's Deliverability page: whether the server's address is on a blocklist, then the DMARC
 * and TLS reports other servers sent in the last 30 days for every domain, newest first. A report opens
 * in a panel at the side with what it says, row by row.
 */
import { useCallback, useState } from 'react'
import { CheckIcon, CircleAlertIcon } from 'lucide-react'
import { listBlocklists, listReports } from '@eigenpost/api'
import type { ReportKind, ReportSummary } from '@eigenpost/api/types'
import { Link } from 'react-router'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable, Pager } from '@/data-table'
import { ReportSheet, type OpenReport } from '@/sections/report-detail'
import { usePaged } from '@/list-state'
import { useAdminLoad } from '@/use-admin'
import { domainPath, useDomains } from '@/domains-state'
import { REPORT_ADDRESSES_ANCHOR } from '@/sections/report-addresses'
import { formatCount, formatPeriod } from '@/format'
import { useT } from '@/i18n'

const REPORT_DAYS = 30

/** Every domain's reports of one kind as one list, newest first. */
async function allReports(kind: ReportKind, domains: readonly string[]): Promise<ReportSummary[]> {
  const lists = await Promise.all(domains.map((domain) => listReports(kind, domain, REPORT_DAYS)))
  return lists.flat().sort((a, b) => b.end.localeCompare(a.end) || a.reporter.localeCompare(b.reporter))
}

const BLOCKLIST_COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_8rem]'

export function DeliverabilitySection() {
  const t = useT()
  const blocklists = useAdminLoad(listBlocklists)

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.deliverability')} lead={t('admin.deliverability.lead')} />

      <section className="flex flex-col gap-3" aria-labelledby="deliverability-blocklists">
        <SectionHeading id="deliverability-blocklists" title={t('admin.deliverability.blocklists')} />
        {blocklists.error !== null && (
          <AdminLoadError error={blocklists.error} fallback="admin.deliverability.blocklistsFailed" onRetry={blocklists.reload} />
        )}
        {blocklists.data === null && blocklists.error === null && <AdminListSkeleton rows={2} />}
        {blocklists.data !== null && blocklists.data.length === 0 && (
          // The check exists but has nothing to look at: said as unavailable, with why.
          <EmptyLine>{t('admin.deliverability.noBlocklists')}</EmptyLine>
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
  const names = (domains.data ?? []).map((item) => item.domain).join(',')
  const load = useCallback(async () => {
    const all = names === '' ? [] : names.split(',')
    const [dmarc, tls] = await Promise.all([allReports('dmarc', all), allReports('tls', all)])
    return { dmarc, tls }
  }, [names])
  const { data, error, reload } = useAdminLoad(domains.data === null ? null : load)
  const [open, setOpen] = useState<OpenReport | null>(null)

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
            kind="dmarc"
            title={t('admin.deliverability.dmarc', { count: REPORT_DAYS })}
            rows={data.dmarc}
            passedHead={t('admin.deliverability.passed')}
            onOpen={setOpen}
          />
          <ReportTable
            id="deliverability-tls"
            kind="tls"
            title={t('admin.deliverability.tls', { count: REPORT_DAYS })}
            rows={data.tls}
            passedHead={t('admin.deliverability.succeeded')}
            onOpen={setOpen}
          />
        </>
      )}
      <ReportSheet report={open} onClose={() => setOpen(null)} />
    </>
  )
}

const REPORT_COLUMNS = '@3xl:grid-cols-[minmax(0,2fr)_minmax(0,1.2fr)_minmax(0,1.2fr)_6rem_6rem]'

function ReportTable({
  id,
  kind,
  title,
  rows,
  passedHead,
  onOpen,
}: {
  id: string
  kind: ReportKind
  title: string
  rows: ReportSummary[]
  passedHead: string
  onOpen: (report: OpenReport) => void
}) {
  const t = useT()
  const { page, pager } = usePaged(rows, '')
  return (
    <section className="flex flex-col gap-3" aria-labelledby={id}>
      <SectionHeading id={id} title={title} count={formatCount(rows.length)} />
      {rows.length === 0 ? (
        <EmptyLine action={<ReportAddressesLink />}>{t('admin.deliverability.noReports')}</EmptyLine>
      ) : (
        <>
          <DataTable
            label={title}
            columns={REPORT_COLUMNS}
            heads={[t('admin.deliverability.reporter'), t('admin.domain'), t('admin.deliverability.period'), passedHead, t('admin.deliverability.failed')]}
          >
            {page.map((row) => (
              <DataRow key={`${row.domain}/${row.id}`} columns={REPORT_COLUMNS}>
                <DataCell kind="main">
                  <button
                    type="button"
                    aria-haspopup="dialog"
                    className="inline-flex min-h-6 max-w-full items-center rounded-sm text-start font-medium break-all underline decoration-foreground/25 underline-offset-4 outline-none hover:decoration-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
                    onClick={() => onOpen({ kind, domain: row.domain, id: row.id, reporter: row.reporter })}
                  >
                    {row.reporter}
                  </button>
                </DataCell>
                <DataCell label={t('admin.domain')}>
                  <span className="break-all">{row.domain}</span>
                </DataCell>
                <DataCell label={t('admin.deliverability.period')}>
                  <span className="tabular-nums">{formatPeriod(row.start, row.end)}</span>
                </DataCell>
                <DataCell label={passedHead}>
                  <span className="tabular-nums">{formatCount(row.passed)}</span>
                </DataCell>
                <DataCell label={t('admin.deliverability.failed')}>
                  {row.failed > 0 ? (
                    <StatusBadge tone="bad">{formatCount(row.failed)}</StatusBadge>
                  ) : (
                    <span className="tabular-nums">{formatCount(row.failed)}</span>
                  )}
                </DataCell>
              </DataRow>
            ))}
          </DataTable>
          <Pager state={pager} />
        </>
      )}
    </section>
  )
}

/**
 * To the form that says where reports go: a domain's Checks page. With one domain it opens there; with
 * several, the Domains list, where each has its Checks.
 */
function ReportAddressesLink() {
  const t = useT()
  const domains = useDomains()
  const list = domains.data ?? []
  const only = list.length === 1 ? list[0] : undefined
  const to = only === undefined ? '/domains' : `${domainPath(only.domain, 'checks')}#${REPORT_ADDRESSES_ANCHOR}`
  return (
    <Button variant="outline" size="sm" render={<Link to={to} />} nativeButton={false}>
      {t('admin.deliverability.setReportAddresses')}
    </Button>
  )
}
