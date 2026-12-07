/**
 * One DMARC or TLS report in a panel at the side (the whole screen on a phone), opened from
 * Deliverability: who sent it and the period it covers, then its rows. A DMARC report lists each sending
 * address with how many messages and how their DKIM and SPF checks went; a TLS report lists each policy
 * with its successes and failures.
 */
import { useCallback, useState } from 'react'
import { getDmarcReport, getTlsReport } from '@eigenpost/api'
import type { DmarcReport, ReportKind, TlsReport } from '@eigenpost/api/types'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@eigenpost/ui/components/sheet'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { AdminLoadError, EmptyLine, Facts, SectionHeading, StatusBadge, type StatusTone } from '@/sections/admin-shared'
import { DataCell, DataRow, DataTable } from '@/data-table'
import { useAdminLoad } from '@/use-admin'
import { formatCount, formatPeriod } from '@/format'
import { useT } from '@/i18n'

export interface OpenReport {
  kind: ReportKind
  domain: string
  id: string
  /** Known from the list, so the panel has its title before the report is in. */
  reporter: string
}

type Loaded = { kind: 'dmarc'; report: DmarcReport } | { kind: 'tls'; report: TlsReport }

export function ReportSheet({ report, onClose }: { report: OpenReport | null; onClose: () => void }) {
  // The report stays while the panel animates closed.
  const [kept, setKept] = useState(report)
  if (report !== null && report !== kept) setKept(report)

  return (
    <Sheet
      open={report !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <SheetContent side="end" className="gap-0 overflow-y-auto data-[side=end]:w-full data-[side=end]:sm:max-w-2xl">
        {kept !== null && <ReportDetail key={`${kept.kind}/${kept.domain}/${kept.id}`} open={kept} />}
      </SheetContent>
    </Sheet>
  )
}

function ReportDetail({ open }: { open: OpenReport }) {
  const t = useT()
  const { kind, domain, id } = open
  const load = useCallback(
    async (): Promise<Loaded> =>
      kind === 'dmarc' ? { kind, report: await getDmarcReport(domain, id) } : { kind, report: await getTlsReport(domain, id) },
    [kind, domain, id],
  )
  const { data, error, reload } = useAdminLoad(load)
  const kindName = t(kind === 'dmarc' ? 'admin.reports.dmarc' : 'admin.reports.tls')

  return (
    <>
      <SheetHeader className="gap-1 border-b pe-12">
        <SheetTitle className="break-all">{data?.report.reporter ?? open.reporter}</SheetTitle>
        <SheetDescription className="tabular-nums">
          {data === null ? kindName : `${kindName} · ${formatPeriod(data.report.start, data.report.end)}`}
        </SheetDescription>
      </SheetHeader>
      <div className="flex flex-col gap-8 p-4">
        {error !== null && <AdminLoadError error={error} fallback="admin.reports.loadFailed" onRetry={reload} />}
        {data === null && error === null && (
          <div className="flex flex-col gap-3" role="status">
            <span className="sr-only">{t('admin.loading')}</span>
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-32 w-full" />
          </div>
        )}
        {data?.kind === 'dmarc' && <DmarcDetail report={data.report} domain={domain} />}
        {data?.kind === 'tls' && <TlsDetail report={data.report} domain={domain} />}
      </div>
    </>
  )
}

/** A check's result in the report's own word, toned by what it means. */
function resultTone(result: string): StatusTone {
  const word = result.toLowerCase()
  if (word === 'pass') return 'good'
  if (word === 'fail' || word === 'permerror' || word === 'temperror' || word === 'softfail') return 'bad'
  return 'neutral'
}

/** Each result with the domain it was for, one per line. */
function Results({ results }: { results: ReadonlyArray<{ domain: string; result: string; selector?: string }> }) {
  if (results.length === 0) return <span className="text-muted-foreground">–</span>
  return (
    <ul className="flex flex-col gap-1">
      {results.map((item, index) => (
        <li key={index} className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5">
          <StatusBadge tone={resultTone(item.result)}>{item.result}</StatusBadge>
          <span dir="ltr" className="min-w-0 text-xs break-all text-muted-foreground">
            {item.selector ? `${item.selector}._domainkey.${item.domain}` : item.domain}
          </span>
        </li>
      ))}
    </ul>
  )
}

const DMARC_COLUMNS = '@3xl:grid-cols-[minmax(0,1.4fr)_5rem_6rem_minmax(0,1.6fr)_minmax(0,1.6fr)]'

function DmarcDetail({ report, domain }: { report: DmarcReport; domain: string }) {
  const t = useT()
  const policy = report.policy
  const total = report.rows.reduce((sum, row) => sum + row.count, 0)
  return (
    <>
      <Facts
        items={[
          { label: t('admin.domain'), value: <span dir="ltr">{policy.domain || domain}</span> },
          {
            label: t('admin.reports.policy'),
            value: (
              <code dir="ltr" className="font-mono text-xs">
                {[`p=${policy.p}`, policy.sp ? `sp=${policy.sp}` : null, `pct=${policy.pct}`].filter((part) => part !== null).join('; ')}
              </code>
            ),
          },
        ]}
      />
      <section className="flex flex-col gap-3" aria-labelledby="report-rows">
        <SectionHeading id="report-rows" title={t('admin.reports.sources')} count={formatCount(total)} />
        {report.rows.length === 0 ? (
          <EmptyLine>{t('admin.reports.noRows')}</EmptyLine>
        ) : (
          <DataTable
            label={t('admin.reports.sources')}
            columns={DMARC_COLUMNS}
            heads={[t('admin.reports.sourceIp'), t('admin.deliverability.messages'), t('admin.reports.disposition'), 'DKIM', 'SPF']}
          >
            {report.rows.map((row, index) => (
              <DataRow key={`${row.sourceIp}-${index}`} columns={DMARC_COLUMNS}>
                <DataCell kind="main">
                  <code dir="ltr" className="font-mono text-xs break-all">
                    {row.sourceIp}
                  </code>
                </DataCell>
                <DataCell label={t('admin.deliverability.messages')}>
                  <span className="tabular-nums">{formatCount(row.count)}</span>
                </DataCell>
                <DataCell label={t('admin.reports.disposition')}>{row.disposition || '–'}</DataCell>
                <DataCell label="DKIM">
                  <Results results={row.dkim} />
                </DataCell>
                <DataCell label="SPF">
                  <Results results={row.spf} />
                </DataCell>
              </DataRow>
            ))}
          </DataTable>
        )}
      </section>
    </>
  )
}

const TLS_COLUMNS = '@3xl:grid-cols-[minmax(0,1.2fr)_minmax(0,1.4fr)_minmax(0,1.4fr)_5rem_minmax(0,1.6fr)]'

function TlsDetail({ report, domain }: { report: TlsReport; domain: string }) {
  const t = useT()
  return (
    <>
      <Facts items={[{ label: t('admin.domain'), value: <span dir="ltr">{domain}</span> }]} />
      {report.policies.length === 0 && <EmptyLine>{t('admin.reports.noRows')}</EmptyLine>}
      {report.policies.map((policy, index) => {
        const failed = policy.failures.reduce((sum, failure) => sum + failure.count, 0)
        const headingId = `report-policy-${index}`
        return (
          <section key={index} className="flex flex-col gap-3" aria-labelledby={headingId}>
            <SectionHeading id={headingId} title={t('admin.reports.policyOf', { policy: policy.policy })}>
              <StatusBadge tone="good">{t('admin.reports.succeeded', { count: formatCount(policy.successes) })}</StatusBadge>
              <StatusBadge tone={failed > 0 ? 'bad' : 'neutral'}>{t('admin.reports.failed', { count: formatCount(failed) })}</StatusBadge>
            </SectionHeading>
            {policy.failures.length === 0 ? (
              <EmptyLine>{t('admin.reports.noFailures')}</EmptyLine>
            ) : (
              <DataTable
                label={t('admin.reports.policyOf', { policy: policy.policy })}
                columns={TLS_COLUMNS}
                heads={[
                  t('admin.reports.failureType'),
                  t('admin.reports.sendingMta'),
                  t('admin.reports.receivingHost'),
                  t('admin.reports.count'),
                  t('admin.reports.reason'),
                ]}
              >
                {policy.failures.map((failure, row) => (
                  <DataRow key={row} columns={TLS_COLUMNS}>
                    <DataCell kind="main">
                      <code dir="ltr" className="font-mono text-xs break-all">
                        {failure.type}
                      </code>
                    </DataCell>
                    <DataCell label={t('admin.reports.sendingMta')}>
                      <span dir="ltr" className="break-all">
                        {failure.sendingMta || '–'}
                      </span>
                    </DataCell>
                    <DataCell label={t('admin.reports.receivingHost')}>
                      <span dir="ltr" className="break-all">
                        {failure.receivingHost || '–'}
                      </span>
                    </DataCell>
                    <DataCell label={t('admin.reports.count')}>
                      <span className="tabular-nums">{formatCount(failure.count)}</span>
                    </DataCell>
                    <DataCell label={t('admin.reports.reason')}>
                      <span className="break-words">{failure.reason || '–'}</span>
                    </DataCell>
                  </DataRow>
                ))}
              </DataTable>
            )}
          </section>
        )
      })}
    </>
  )
}
