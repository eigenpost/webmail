/**
 * A domain's DNS health as a list of things to fix: each failing area in one plain line, the records
 * that fix it right under it, ready to copy, and the mail server's own text folded behind Details.
 * What passed folds into one line; every record the domain needs is under All records, each marked by
 * how its area's check went.
 */
import { useCallback, type ReactNode } from 'react'
import { getDomainRecords } from '@eigenpost/api'
import type { DomainCheck } from '@eigenpost/api/types'
import { REQUIRED, failing, type CheckState } from '@/sections/domain-checks'
import { Button } from '@eigenpost/ui/components/button'
import { Notice } from '@eigenpost/ui/components/notice'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { cn } from '@eigenpost/ui/lib/utils'
import { CopyButton, Disclosure, SectionHeading, StatusBadge, type StatusTone } from '@/sections/admin-shared'
import { parseRecordLine, type RecordLine } from '@/dns-record'
import { adminErrorText, useAdminLoad } from '@/use-admin'
import { formatCount } from '@/format'
import { useT, type Translate, type TranslationKey } from '@/i18n'
import { FRAME } from '@/frame'

/** The check areas by their key in the answer, in people's words; an unknown key shows as sent. */
const AREA_NAMES: Record<string, TranslationKey> = {
  dnssec: 'admin.area.dnssec',
  reverse_dns: 'admin.area.ipRev',
  mx: 'admin.area.mx',
  tls: 'admin.area.tls',
  dane: 'admin.area.dane',
  spf: 'admin.area.spf',
  dkim: 'admin.area.dkim',
  dmarc: 'admin.area.dmarc',
  host_tls_rpt: 'admin.area.hostTlsRpt',
  domain_tls_rpt: 'admin.area.domainTlsRpt',
  mta_sts: 'admin.area.mtaSts',
  srv: 'admin.area.srv',
  autoconfig: 'admin.area.autoconfig',
  autodiscover: 'admin.area.autodiscover',
}

function areaName(area: string, t: Translate): string {
  const key = AREA_NAMES[area]
  return key === undefined ? area : t(key)
}

/** Areas that are one or more DNS records; the rest are about the server (its TLS, its address). */
const RECORD_AREAS = new Set(['mx', 'spf', 'dkim', 'dmarc', 'host_tls_rpt', 'domain_tls_rpt', 'mta_sts', 'srv', 'autoconfig', 'autodiscover'])

// The mail server words a missing record this way; anything else is a record that is there but wrong.
const MISSING = /no such host|no .*record|not found|nxdomain|not configured/i

/** One line in Eigenpost's words for what is wrong with an area, from the server's own text. */
function problemLine(check: DomainCheck, t: Translate): string {
  const name = areaName(check.area, t)
  if (!failing(check)) return t('admin.health.warning', { area: name })
  if (RECORD_AREAS.has(check.area)) {
    return check.errors.some((line) => MISSING.test(line)) ? t('admin.health.missing', { area: name }) : t('admin.health.wrong', { area: name })
  }
  switch (check.area) {
    case 'reverse_dns':
      return t('admin.health.reverseDns')
    case 'tls':
      return t('admin.health.tls')
    case 'dnssec':
      return t('admin.health.dnssec')
    case 'dane':
      return t('admin.health.dane')
    default:
      return t('admin.health.failing', { area: name })
  }
}

function PanelSkeleton({ rows }: { rows: number }) {
  const t = useT()
  return (
    <div className="flex flex-col gap-1.5" role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-10 w-full" />
      ))}
    </div>
  )
}

/** The checks first, then every record. */
export function DomainHealth({ domain, state, status }: { domain: string; state: CheckState; status?: ReactNode }) {
  const t = useT()
  const load = useCallback(() => getDomainRecords(domain), [domain])
  const records = useAdminLoad(load)
  const lines = (records.data?.records ?? []).map((line) => parseRecordLine(line, domain)).filter((line) => line !== null)
  const checks = state.data?.checks ?? []
  const checking = state.checking
  // Skeletons only while there is no result at all yet.
  const nothingYet = state.data === null || (state.data.checkedAt === null && checks.length === 0)
  // Required problems first, then the optional ones, then warnings; what passed folds into one line.
  const problems = [
    ...checks.filter((check) => failing(check) && REQUIRED.has(check.area)),
    ...checks.filter((check) => failing(check) && !REQUIRED.has(check.area)),
  ]
  const warnings = checks.filter((check) => !failing(check) && check.warnings.length > 0)
  const passed = checks.filter((check) => !failing(check) && check.warnings.length === 0)
  const okCount = checks.length - problems.length

  return (
    <>
      <section className="flex flex-col gap-3" aria-labelledby="domain-checks" aria-busy={checking}>
        <SectionHeading
          id="domain-checks"
          title={t('admin.health.title')}
          count={checks.length > 0 ? t('admin.health.passedOf', { passed: formatCount(okCount), total: formatCount(checks.length) }) : undefined}
        >
          {status}
        </SectionHeading>
        {state.error !== null && <Notice tone="danger">{adminErrorText(state.error, 'admin.records.checkFailed')}</Notice>}
        {nothingYet && checking && state.error === null && <PanelSkeleton rows={3} />}
        {checks.length > 0 && (
          <ul className={`${FRAME} flex flex-col divide-y`}>
            {[...problems, ...warnings].map((check) => (
              <CheckRow key={check.area} check={check} lines={lines.filter((line): line is Extract<RecordLine, { kind: 'record' }> => line.kind === 'record' && line.area === check.area)} />
            ))}
            {passed.length > 0 && (
              <li className="px-3 py-2">
                <Disclosure label={t('admin.health.passed', { count: passed.length })}>
                  <ul className="flex flex-wrap gap-1.5 pb-1">
                    {passed.map((check) => (
                      <li key={check.area}>
                        <StatusBadge tone="good">{areaName(check.area, t)}</StatusBadge>
                      </li>
                    ))}
                  </ul>
                </Disclosure>
              </li>
            )}
          </ul>
        )}
      </section>

      <section className="flex flex-col gap-3" aria-labelledby="domain-records">
        <SectionHeading id="domain-records" title={t('admin.records.title')} />
        {records.error !== null && (
          <Notice
            tone="danger"
            action={
              <Button type="button" variant="outline" size="sm" onClick={records.reload}>
                {t('admin.retry')}
              </Button>
            }
          >
            {adminErrorText(records.error, 'admin.records.loadFailed')}
          </Notice>
        )}
        {records.data === null && records.error === null && <PanelSkeleton rows={1} />}
        {records.data !== null && (
          <Disclosure label={t('admin.records.all', { count: lines.filter((line) => line.kind === 'record').length })}>
            <RecordTable lines={lines} checks={checks} />
          </Disclosure>
        )}
      </section>
    </>
  )
}

function CheckRow({ check, lines }: { check: DomainCheck; lines: Array<Extract<RecordLine, { kind: 'record' }>> }) {
  const t = useT()
  const bad = failing(check)
  const required = REQUIRED.has(check.area)
  const tone: StatusTone = bad ? (required ? 'bad' : 'warning') : 'warning'
  const word = bad ? (required ? t('admin.health.failingWord') : t('admin.health.optionalWord')) : t('admin.health.warningWord')
  const serverText = [...check.errors, ...check.warnings, ...check.instructions]
  return (
    <li className="flex flex-col gap-2 px-3 py-3">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="w-28 shrink-0 text-sm font-medium">{areaName(check.area, t)}</span>
        <StatusBadge tone={tone}>{word}</StatusBadge>
        <span className="min-w-0 flex-1 text-sm">{problemLine(check, t)}</span>
      </div>
      {lines.length > 0 && <RecordList lines={lines} />}
      {serverText.length > 0 && (
        <Disclosure label={t('admin.health.details')}>
          <div className="flex flex-col gap-2 rounded-md bg-muted/50 p-2.5">
            {serverText.map((line, index) => (
              <p key={index} dir="ltr" className="font-mono text-xs break-words whitespace-pre-wrap text-muted-foreground">
                {line}
              </p>
            ))}
          </div>
        </Disclosure>
      )}
    </li>
  )
}

const RECORD_COLUMNS = '@3xl:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)]'

/** Records to copy into the DNS host's form: a failing area's here, an admin host's in setup and Settings. */
export function RecordList({ lines }: { lines: Array<Extract<RecordLine, { kind: 'record' }>> }) {
  return (
    <ul className="flex flex-col gap-1">
      {lines.map((line, index) => (
        <li key={index} className={cn('grid gap-x-3 gap-y-1 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 @3xl:items-start', RECORD_COLUMNS)}>
          <RecordFields line={line} />
        </li>
      ))}
    </ul>
  )
}

function RecordFields({ line }: { line: Extract<RecordLine, { kind: 'record' }> }) {
  const t = useT()
  return (
    <>
      <RecordField label={t('admin.records.type')}>
        <code dir="ltr" className="py-1 font-mono text-xs font-medium">
          {line.type}
        </code>
      </RecordField>
      <RecordField label={t('admin.records.name')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.name}
        </code>
        <CopyButton text={line.name} label={t('admin.records.copyName', { type: line.type })} />
      </RecordField>
      <RecordField label={t('admin.records.value')}>
        <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all">
          {line.value}
        </code>
        <CopyButton text={line.value} label={t('admin.records.copyValue', { type: line.type })} />
      </RecordField>
    </>
  )
}

/** One field of a record; where the page is narrow the fields stack, each with its label. */
function RecordField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col @3xl:flex-row @3xl:items-start @3xl:gap-1">
      <span className="text-xs text-muted-foreground @3xl:sr-only">{label}</span>
      <div className="flex min-w-0 items-start gap-1">{children}</div>
    </div>
  )
}

const TABLE_COLUMNS = '@3xl:grid-cols-[3.5rem_minmax(0,2fr)_minmax(0,3fr)_6rem]'

/** Every record the domain needs, each with how its area's check went. */
function RecordTable({ lines, checks }: { lines: RecordLine[]; checks: DomainCheck[] }) {
  const t = useT()
  const byArea = new Map(checks.map((check) => [check.area, check]))
  return (
    <div className="flex flex-col gap-1">
      <div aria-hidden="true" className={cn('hidden gap-x-3 px-2.5 text-xs font-medium text-muted-foreground @3xl:grid', TABLE_COLUMNS)}>
        <span>{t('admin.records.type')}</span>
        <span>{t('admin.records.name')}</span>
        <span>{t('admin.records.value')}</span>
        <span>{t('admin.records.check')}</span>
      </div>
      <ul className="flex flex-col gap-1">
        {lines.map((line, index) => {
          if (line.kind === 'comment') {
            return (
              <li key={index} className="px-2.5 py-1 text-xs break-words text-muted-foreground">
                {line.text}
              </li>
            )
          }
          if (line.kind === 'raw') {
            return (
              <li key={index} className="flex items-start gap-1 rounded-md bg-muted/50 py-1 ps-2.5 pe-1">
                <code dir="ltr" className="min-w-0 flex-1 py-1 font-mono text-xs break-all whitespace-pre-wrap">
                  {line.text}
                </code>
                <CopyButton text={line.text} label={t('admin.records.copy')} />
              </li>
            )
          }
          const check = line.area === null ? undefined : byArea.get(line.area)
          return (
            <li key={index} className={cn('grid gap-x-3 gap-y-1 rounded-md bg-muted/50 py-1.5 ps-2.5 pe-1 @3xl:items-start', TABLE_COLUMNS)}>
              <RecordFields line={line} />
              <RecordField label={t('admin.records.check')}>
                {check === undefined ? (
                  <span className="py-1 text-xs text-muted-foreground">–</span>
                ) : failing(check) ? (
                  <span className="py-0.5">
                    <StatusBadge tone={REQUIRED.has(check.area) ? 'bad' : 'warning'}>{t('admin.records.missing')}</StatusBadge>
                  </span>
                ) : (
                  <span className="py-0.5">
                    <StatusBadge tone="good">{t('admin.records.ok')}</StatusBadge>
                  </span>
                )}
              </RecordField>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
