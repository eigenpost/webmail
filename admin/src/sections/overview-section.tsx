/**
 * The admin app's first page, about the whole server. What needs attention leads, full width and most
 * severe first, each row linking to where it's fixed; a compact row of counts sits under it; then, side
 * by side on a wide screen, the domains and the latest activity beside the failed sign-ins and the
 * outgoing queue. The server answers from what it already knows, so this never waits on DNS. An
 * administrator without two-factor needs attention too: the overview doesn't carry it, so it is read
 * from the people list here.
 *
 * Each fact has one home: a domain already in Needs attention shows no problem badge among the domains,
 * and a domain being checked is said once, as checking, among the domains.
 *
 * One Refresh reloads every load on the page, and "Updated" is the oldest of them. A refresh that fails
 * leaves the old answer dimmed under "Could not refresh", never passing as fresh.
 *
 * Setup ends once the admin app has its addresses; what is left to do is a checklist built from what
 * these pages already load. On a fresh install it is the welcome at the top; once something is done it
 * is a compact card at the foot of the right column. A step can be skipped, kept per administrator in
 * the preferences, and the skip undone; the card goes once every step is done or skipped, and a link at
 * the foot of the page brings the skipped ones back.
 */
import { Link } from 'react-router'
import { useEffect, useRef, useState } from 'react'
import { ChevronRightIcon, CircleAlertIcon, CircleCheckIcon, CircleIcon, ExternalLinkIcon, PlusIcon, TriangleAlertIcon } from 'lucide-react'
import {
  getOverview,
  getPreferences,
  getSettings,
  listActivity,
  listBrands,
  listProviders,
  listQueue,
  listSignIns,
  listUsers,
  patchPreferences,
} from '@eigenpost/api'
import type { ActivityEntry, AdminDomain, AdminOverview, AdminUser, AttentionItem } from '@eigenpost/api/types'
import { brand, useBrand } from '@eigenpost/session/brand'
import { useSession } from '@eigenpost/session/use-session'
import { Button } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { Age, AdminListSkeleton, AdminLoadError, Page, PageHeader, SectionHeading, StatusBadge } from '@/sections/admin-shared'
import { activityText } from '@/sections/activity-text'
import { ResultBadge } from '@/sections/sign-ins-section'
import { domainStatus } from '@/sections/domain-checks'
import { RefreshButton } from '@/data-table'
import { useAdminLoad, type Loaded } from '@/use-admin'
import { useAppInfo, useBundled } from '@/app-info-state'
import { DOMAIN_HOME, domainPath, useDomains } from '@/domains-state'
import { domainOf } from '@/patterns'
import { formatCount } from '@/format'
import { useT, type Translate } from '@/i18n'
import type { ReactNode } from 'react'
import { FRAME } from '@/frame'

/**
 * The overview where Eigenpost runs no mail server: there is no overview to ask for, so the
 * administrators are counted from the people list, and nothing about mail needs attention.
 */
async function overviewWithoutServer(): Promise<AdminOverview> {
  const users = await listUsers()
  return {
    counts: { domains: 0, mailboxes: 0, aliases: 0, administrators: users.filter((user) => user.administrator).length, queued: 0 },
    attention: [],
    version: '',
  }
}

type Severity = 'problem' | 'warning'

/** One row of Needs attention: how bad, what, and where it's fixed (`null`: nowhere to send it). */
interface Concern {
  key: string
  severity: Severity
  text: string
  to: string | null
  /** The domain a row is about, so the domain list doesn't say it again. */
  domain: string | null
  checkedAt: string | null
}

const PROBLEM_KINDS = new Set(['domain_not_ready', 'blocklisted', 'queue_failing'])
const DOMAIN_KINDS = new Set(['domain_not_ready', 'domain_unchecked'])

/** The page an item is fixed on, and its line. An unknown kind says so in words and links nowhere. */
function describe(item: AttentionItem, t: Translate): { to: string | null; text: string } {
  const target = item.target ?? ''
  const domainPage = domainPath(target, 'checks')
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
      return { to: null, text: target ? t('admin.attention.unknownTarget', { target }) : t('admin.attention.unknown') }
  }
}

/**
 * Everything that needs attention, problems first. A domain the server is checking now isn't said to be
 * unchecked: the domain list says it is checking.
 */
function concerns(items: AttentionItem[], unprotected: AdminUser[], domains: AdminDomain[] | null, t: Translate): Concern[] {
  const byName = new Map((domains ?? []).map((domain) => [domain.domain, domain]))
  const rows: Concern[] = []
  items.forEach((item, index) => {
    const domain = DOMAIN_KINDS.has(item.kind) && item.target ? item.target : null
    const known = domain === null ? undefined : byName.get(domain)
    if (item.kind === 'domain_unchecked' && known?.checking === true) return
    rows.push({
      key: `${item.kind}-${item.target ?? index}`,
      severity: PROBLEM_KINDS.has(item.kind) ? 'problem' : 'warning',
      ...describe(item, t),
      domain,
      checkedAt: known?.checkedAt ?? null,
    })
  })
  for (const user of unprotected) {
    rows.push({
      key: `two-factor-${user.id}`,
      severity: 'warning',
      text: t('admin.attention.noTwoFactor', { address: user.address }),
      // The Users page takes a search from the address, which narrows the list to this person.
      to: `/users?role=administrators&q=${encodeURIComponent(user.address)}`,
      domain: null,
      checkedAt: null,
    })
  }
  // Stable, so the server's order holds within each severity.
  return [...rows.filter((row) => row.severity === 'problem'), ...rows.filter((row) => row.severity === 'warning')]
}

/** How many rows each side list shows; its heading links to the whole list. */
const SIDE_ROWS = 5

const ROW_LINK = 'flex min-h-11 items-center gap-3 px-3 py-2.5 text-sm outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset'

const loadActivity = () => listActivity()
const loadFailedSignIns = () => listSignIns('failed')
const loadQueue = () => listQueue()
const loadBrands = () => listBrands()
const loadProviders = () => listProviders()
const loadSettings = () => getSettings()
const loadPreferences = () => getPreferences()

/** A load still on its first answer. */
function pending(load: Loaded<unknown>): boolean {
  return load.data === null && load.error === null
}

/** A load whose last refresh failed: its answer is older than it looks. */
function stale(load: Loaded<unknown>): boolean {
  return load.data !== null && load.error !== null
}

export function OverviewSection() {
  const t = useT()
  const bundled = useBundled()
  const overview = useAdminLoad(bundled === undefined ? null : bundled ? getOverview : overviewWithoutServer)
  const domains = useDomains()
  const users = useAdminLoad(listUsers)
  const activity = useAdminLoad(loadActivity)
  const signIns = useAdminLoad(bundled === true ? loadFailedSignIns : null)
  const queue = useAdminLoad(bundled === true ? loadQueue : null)
  const brands = useAdminLoad(loadBrands)
  const providers = useAdminLoad(loadProviders)
  const settings = useAdminLoad(loadSettings)
  const { session } = useSession()
  const ownId = session.status === 'authenticated' ? session.userId : null

  const loads: Loaded<unknown>[] = [overview, users, activity, brands, providers, settings, ...(bundled === true ? [domains, signIns, queue] : [])]
  const loadedAt = loads.reduce<Date | null>((oldest, load) => (load.loadedAt !== null && (oldest === null || load.loadedAt < oldest) ? load.loadedAt : oldest), null)
  const refreshing = loads.some((load) => load.loading)
  const refresh = () => loads.forEach((load) => load.reload())

  const steps = useNextSteps({ brands, providers, settings, users, domains: bundled === true ? domains : null })
  const { skipped, ready: skipsReady, skip, undo } = useSkipped()
  // Reopened from the skipped link once every step is done or skipped.
  const [reopened, setReopened] = useState(false)
  const open = (steps ?? []).filter((step) => !step.done && !skipped.includes(step.id))
  const skippedUndone = (steps ?? []).filter((step) => !step.done && skipped.includes(step.id)).length
  const showSteps = steps !== null && (open.length > 0 || (reopened && skippedUndone > 0))

  const { data, error } = overview
  // A fresh install: nothing on the list done yet, or no mailboxes beyond the administrator's own.
  const fresh = steps !== null && (steps.every((step) => !step.done) || (bundled === true && data !== null && data.counts.mailboxes <= 1))

  // The signed-in administrator's own two-factor, while it is a step on the card, isn't said twice.
  const ownTwoFactorStep = open.some((step) => step.id === 'twoFactor')
  const unprotected = (users.data ?? []).filter((user) => user.administrator && !user.twoFactor && !(ownTwoFactorStep && user.id === ownId))
  const rows = data === null ? [] : concerns(data.attention, unprotected, domains.data, t)
  const flagged = new Set(rows.flatMap((row) => (row.domain === null ? [] : [row.domain])))

  // The page shows once the overview and the steps are in, so the steps card never pushes anything down.
  const ready = data !== null && steps !== null && skipsReady
  const oneDomain = domains.data?.length === 1 ? domains.data[0].domain : null

  // Without a mail server of its own, only what exists here is counted.
  const counts = data
    ? [
        { label: t('admin.section.domains'), value: data.counts.domains, to: '/domains', mail: true },
        { label: t('admin.section.mailboxes'), value: data.counts.mailboxes, to: oneDomain === null ? '/domains' : domainPath(oneDomain, DOMAIN_HOME), mail: true },
        { label: t('admin.overview.administrators'), value: data.counts.administrators, to: '/users?role=administrators', mail: false },
      ].filter((count) => bundled !== false || !count.mail)
    : []

  const stepsCard = (compact: boolean) =>
    showSteps &&
    steps !== null && <NextStepsCard steps={steps} skipped={skipped} onSkip={skip} onUndo={undo} showSkipped={open.length === 0} compact={compact} />

  return (
    <Page width="wide">
      <PageHeader title={t('admin.section.overview')} lead={t('admin.overview.lead')}>
        <RefreshButton loadedAt={loadedAt} loading={refreshing} onRefresh={refresh} />
      </PageHeader>

      {data === null && error !== null && <AdminLoadError error={error} fallback="admin.overview.loadFailed" onRetry={overview.reload} />}

      {!ready && !(data === null && error !== null) && (
        <div className="flex flex-col gap-6" role="status">
          <span className="sr-only">{t('admin.loading')}</span>
          <Skeleton className="h-24 w-full" />
          <div className="grid grid-cols-3 gap-2">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-14" />
            ))}
          </div>
          <div className="grid gap-8 @5xl:grid-cols-2">
            <Skeleton className="h-40" />
            <Skeleton className="h-40" />
          </div>
        </div>
      )}

      {ready && (
        <>
          {fresh && stepsCard(false)}

          {/* What needs attention, the counts close under it. */}
          <div className="flex flex-col gap-3">
            <section aria-labelledby="overview-attention" className="flex flex-col gap-3">
              <SectionHeading id="overview-attention" title={t('admin.overview.attention')} count={rows.length > 0 ? formatCount(rows.length) : undefined}>
                {(stale(overview) || stale(users)) && (
                  <StaleNote
                    onRetry={() => {
                      if (stale(overview)) overview.reload()
                      if (stale(users)) users.reload()
                    }}
                  />
                )}
              </SectionHeading>
              <div className={cn((stale(overview) || stale(users)) && 'opacity-60')}>
                {rows.length === 0 ? (
                  <QuietLine icon={<CircleCheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />}>{t('admin.overview.allClear')}</QuietLine>
                ) : (
                  <ul className={`${FRAME} flex flex-col divide-y`}>
                    {rows.map((row) => (
                      <AttentionRow key={row.key} row={row} />
                    ))}
                  </ul>
                )}
              </div>
            </section>

            <section aria-labelledby="overview-counts" className={cn(stale(overview) && 'opacity-60')}>
              <h2 id="overview-counts" className="sr-only">
                {t('admin.overview.counts')}
              </h2>
              <ul className="grid grid-cols-3 gap-2">
                {counts.map((count) => (
                  <li key={count.label} className="min-w-0">
                    {/* The whole tile is the link, so it is a large target on any screen. */}
                    <Link
                      to={count.to}
                      className={`${FRAME} flex min-h-11 flex-col gap-0.5 px-3 py-2 outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring sm:flex-row sm:items-center sm:justify-between sm:gap-2`}
                    >
                      <span className="min-w-0 text-xs break-words text-muted-foreground sm:text-sm">{count.label}</span>
                      <span className="sr-only">,</span>{' '}
                      <span className="text-lg font-semibold tabular-nums">{formatCount(count.value)}</span>
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          </div>

          <div className="grid items-start gap-8 @5xl:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-8">
              {bundled === true && <DomainsPanel load={domains} flagged={flagged} />}
              <ActivityPanel load={activity} />
            </div>
            <div className="flex min-w-0 flex-col gap-8">
              {bundled === true && <SignInsPanel load={signIns} />}
              {bundled === true && <QueuePanel load={queue} />}
              {!fresh && stepsCard(true)}
            </div>
          </div>

          {!showSteps && skippedUndone > 0 && (
            <footer className="flex">
              <Button type="button" variant="link" size="sm" className="px-0 text-muted-foreground hover:text-foreground" onClick={() => setReopened(true)}>
                {t('admin.overview.skippedSteps', { count: formatCount(skippedUndone) })}
              </Button>
            </footer>
          )}
        </>
      )}
    </Page>
  )
}

/** The one quiet line every part of the page uses for "nothing here" and "all clear". */
function QuietLine({ icon, action, children }: { icon?: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <div className={`${FRAME} flex flex-wrap items-center gap-x-2 gap-y-2 px-3 py-2.5 text-sm text-muted-foreground`}>
      {icon}
      <span className="min-w-0 flex-1">{children}</span>
      {action}
    </div>
  )
}

/** The last refresh of a part failed: said beside its heading, with Retry. */
function StaleNote({ onRetry }: { onRetry: () => void }) {
  const t = useT()
  return (
    <p role="status" className="flex items-center gap-1.5 text-xs text-muted-foreground">
      {t('admin.overview.refreshFailed')}
      <span aria-hidden="true">·</span>
      <Button type="button" variant="link" size="sm" className="h-auto px-0 text-xs max-sm:min-h-11" onClick={onRetry}>
        {t('admin.retry')}
      </Button>
    </p>
  )
}

/** A side list: its heading with a link to the whole page, then a few rows, a quiet line, or the error with Retry. */
function Panel({
  id,
  title,
  link,
  load,
  empty,
  children,
}: {
  id: string
  title: string
  link: { to: string; label: string }
  load: Loaded<unknown>
  empty: ReactNode | null
  children: ReactNode
}) {
  const t = useT()
  const old = stale(load)
  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <SectionHeading id={id} title={title}>
        {old && <StaleNote onRetry={load.reload} />}
        <Link
          to={link.to}
          className="inline-flex items-center rounded-sm text-sm text-muted-foreground underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring max-sm:min-h-11"
        >
          {link.label}
        </Link>
      </SectionHeading>
      {pending(load) ? (
        <AdminListSkeleton rows={3} />
      ) : load.data === null ? (
        <QuietLine
          icon={<CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-destructive" />}
          action={
            <Button type="button" variant="outline" size="sm" onClick={load.reload}>
              {t('admin.retry')}
            </Button>
          }
        >
          {t('admin.overview.panelFailed')}
        </QuietLine>
      ) : (
        <div className={cn(old && 'opacity-60')}>{empty !== null ? empty : <ul className={`${FRAME} flex flex-col divide-y`}>{children}</ul>}</div>
      )}
    </section>
  )
}

function DomainsPanel({ load, flagged }: { load: Loaded<AdminDomain[]>; flagged: ReadonlySet<string> }) {
  const t = useT()
  const domains = load.data ?? []
  return (
    <Panel
      id="overview-domains"
      title={t('admin.section.domains')}
      link={{ to: '/domains', label: t('admin.overview.allDomains') }}
      load={load}
      empty={
        domains.length === 0 ? (
          <QuietLine
            action={
              <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/domains?add" />}>
                <PlusIcon data-icon="inline-start" />
                {t('admin.domains.add')}
              </Button>
            }
          >
            {t('admin.domains.none')}
          </QuietLine>
        ) : null
      }
    >
      {domains.map((domain) => {
        const status = domainStatus(domain, t)
        // A check running is said here; a domain in Needs attention says its problem there, not again here.
        const badge = status.checking ? { tone: 'neutral' as const, text: t('admin.domains.checking') } : flagged.has(domain.domain) ? null : status
        return (
          <li key={domain.domain}>
            <Link to={domainPath(domain.domain, DOMAIN_HOME)} className={ROW_LINK}>
              <span className="flex min-w-0 flex-1 flex-col gap-x-3 sm:flex-row sm:items-baseline">
                <span className="min-w-0 truncate font-medium">{domain.domain}</span>{' '}
                <span className="text-xs text-muted-foreground tabular-nums">{t('admin.overview.mailboxCount', { count: domain.mailboxes })}</span>
              </span>{' '}
              {/* Always there, so a change of state (checking, then ready) is announced once. */}
              <span role="status" className="shrink-0">
                {badge !== null && <StatusBadge tone={badge.tone}>{badge.text}</StatusBadge>}
              </span>
              <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
            </Link>
          </li>
        )
      })}
    </Panel>
  )
}

/** Consecutive entries alike in action, target and who acted, as one row with how many. */
function fold(entries: ActivityEntry[], t: Translate): Array<{ entry: ActivityEntry; text: string; times: number }> {
  const rows: Array<{ entry: ActivityEntry; text: string; times: number }> = []
  for (const entry of entries) {
    const text = activityText(entry, t)
    const last = rows.at(-1)
    if (last !== undefined && last.text === text && last.entry.target === entry.target && last.entry.user.id === entry.user.id) last.times += 1
    else rows.push({ entry, text, times: 1 })
  }
  return rows
}

function ActivityPanel({ load }: { load: Loaded<{ entries: ActivityEntry[] }> }) {
  const t = useT()
  const rows = fold(load.data?.entries ?? [], t).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-activity"
      title={t('admin.overview.recentActivity')}
      link={{ to: '/activity', label: t('admin.overview.allActivity') }}
      load={load}
      empty={rows.length === 0 ? <QuietLine>{t('admin.activity.none')}</QuietLine> : null}
    >
      {rows.map(({ entry, text, times }) => (
        <li key={entry.id} className="flex flex-col gap-0.5 px-3 py-2.5 text-sm">
          <span className="flex flex-wrap items-baseline gap-x-2">
            <span>{text}</span>
            {times > 1 && <span className="text-xs text-muted-foreground tabular-nums">{t('admin.overview.repeated', { count: times })}</span>}
            <span className="min-w-0 break-all text-muted-foreground">{entry.target}</span>
          </span>
          <span className="flex flex-wrap items-baseline gap-x-1.5 text-xs text-muted-foreground">
            <span className="min-w-0 break-all">{entry.user.address}</span>
            <span aria-hidden="true">·</span>
            <Age at={entry.at} />
          </span>
        </li>
      ))}
    </Panel>
  )
}

function SignInsPanel({ load }: { load: Loaded<Awaited<ReturnType<typeof listSignIns>>> }) {
  const t = useT()
  const rows = (load.data ?? []).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-sign-ins"
      title={t('admin.overview.failedSignIns')}
      link={{ to: '/sign-ins?show=failed', label: t('admin.overview.allSignIns') }}
      load={load}
      empty={rows.length === 0 ? <QuietLine>{t('admin.signIns.noneFailed')}</QuietLine> : null}
    >
      {rows.map((signIn, index) => (
        <li key={`${signIn.address}-${signIn.at}-${index}`} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3 py-2.5 text-sm">
          <span className="min-w-0 flex-1 break-all">{signIn.address || '–'}</span>
          <ResultBadge result={signIn.result} />
          <Age at={signIn.at} className="text-xs text-muted-foreground" />
        </li>
      ))}
    </Panel>
  )
}

function QueuePanel({ load }: { load: Loaded<Awaited<ReturnType<typeof listQueue>>> }) {
  const t = useT()
  const rows = (load.data ?? []).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-queue"
      title={t('admin.overview.queue')}
      link={{ to: '/outgoing', label: t('admin.overview.outgoingMail') }}
      load={load}
      empty={rows.length === 0 ? <QuietLine>{t('admin.overview.queueEmpty')}</QuietLine> : null}
    >
      {rows.map((message) => (
        <li key={message.id} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3 py-2.5 text-sm">
          <span className="min-w-0 flex-1 break-all">{message.to}</span>
          {message.held ? (
            <StatusBadge tone="neutral">{t('admin.outgoing.held')}</StatusBadge>
          ) : message.lastError !== null ? (
            <StatusBadge tone="warning">{t('admin.overview.retrying')}</StatusBadge>
          ) : null}
          <Age at={message.queuedAt} className="text-xs text-muted-foreground" />
        </li>
      ))}
    </Panel>
  )
}

function AttentionRow({ row }: { row: Concern }) {
  const t = useT()
  const problem = row.severity === 'problem'
  const content = (
    <>
      {problem ? (
        <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-destructive" />
      ) : (
        <TriangleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-warning" />
      )}
      <span className="flex min-w-0 flex-1 flex-col gap-x-3 sm:flex-row sm:items-baseline">
        <span className="min-w-0 flex-1 break-words">
          <span className="sr-only">{problem ? t('admin.overview.problem') : t('admin.overview.warning')}:</span> {row.text}
        </span>{' '}
        {row.checkedAt !== null && (
          <span className="shrink-0 text-xs text-muted-foreground">
            {t('admin.domains.checkedAge')} <Age at={row.checkedAt} />
          </span>
        )}
      </span>
    </>
  )
  return (
    <li>
      {row.to === null ? (
        <div className="flex min-h-11 items-center gap-3 px-3 py-2.5 text-sm">{content}</div>
      ) : (
        <Link to={row.to} className={ROW_LINK}>
          {content}
          <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
        </Link>
      )}
    </li>
  )
}

type StepId = 'webmail' | 'domainDns' | 'twoFactor' | 'brand' | 'providers'

const STEP_IDS: readonly StepId[] = ['webmail', 'domainDns', 'twoFactor', 'brand', 'providers']

interface Step {
  id: StepId
  done: boolean
  label: string
  /** Why it matters, in one line; or why its action can't be taken yet. */
  why: string
  action: string
  /** A page in this app, or a full address elsewhere (the webmail's); `null` when there is nowhere to go yet. */
  to: string | null
  external?: boolean
}

/**
 * The next steps, from what the Brands, Accounts, Settings, Users and Domains pages load and the
 * session; `null` until every load has answered, so the list never jumps. A load that fails drops its
 * one step. `domains` is `null` without a mail server of its own: there are no DNS checks to make.
 */
function useNextSteps({
  brands,
  providers,
  settings,
  users,
  domains,
}: {
  brands: Loaded<Awaited<ReturnType<typeof listBrands>>>
  providers: Loaded<Awaited<ReturnType<typeof listProviders>>>
  settings: Loaded<Awaited<ReturnType<typeof getSettings>>>
  users: Loaded<AdminUser[]>
  domains: Loaded<AdminDomain[]> | null
}): Step[] | null {
  const t = useT()
  const app = useAppInfo()
  const { session } = useSession()
  const loads: Loaded<unknown>[] = [brands, providers, settings, users, ...(domains === null ? [] : [domains])]
  if (loads.some(pending) || session.status !== 'authenticated') return null

  const webmailUrl = settings.data?.webmail.value.url ?? ''
  // Two-factor is set up in the webmail's own settings; the admin app has no page for it.
  const webmail = (webmailUrl || app?.webmailUrl || '').replace(/\/+$/, '')
  const ownAddress = users.data?.find((user) => user.id === session.userId)?.address ?? ''
  const ownDomain = domains?.data?.find((domain) => domain.domain === domainOf(ownAddress)) ?? null
  const steps: Step[] = []
  // The webmail's address first: two-factor is set up in the webmail, so it needs it.
  if (settings.data !== null) {
    steps.push({
      id: 'webmail',
      done: webmailUrl !== '',
      label: t('admin.overview.step.webmail'),
      why: t('admin.overview.step.webmailWhy'),
      action: t('admin.overview.step.webmailAction'),
      to: '/settings/mail#webmail',
    })
  }
  if (ownDomain !== null) {
    steps.push({
      id: 'domainDns',
      done: ownDomain.ready === true,
      label: t('admin.overview.step.domainDns'),
      why: t('admin.overview.step.domainDnsWhy'),
      action: t('admin.overview.step.domainDnsAction'),
      to: domainPath(ownDomain.domain, 'checks'),
    })
  }
  steps.push({
    id: 'twoFactor',
    done: session.twoFactorEnabled,
    label: t('admin.overview.step.twoFactor'),
    why: webmail ? t('admin.overview.step.twoFactorWhy') : t('admin.overview.step.twoFactorNoWebmail'),
    action: t('admin.overview.step.twoFactorAction'),
    to: webmail ? `${webmail}/settings/security` : null,
    external: true,
  })
  if (brands.data !== null) {
    steps.push({
      id: 'brand',
      done: brands.data.length > 0,
      label: t('admin.overview.step.brand'),
      why: t('admin.overview.step.brandWhy'),
      action: t('admin.overview.step.brandAction'),
      to: '/brands/new',
    })
  }
  if (providers.data !== null) {
    steps.push({
      id: 'providers',
      done: providers.data.some((provider) => provider.configured),
      label: t('admin.overview.step.providers'),
      why: t('admin.overview.step.providersWhy'),
      action: t('admin.overview.step.providersAction'),
      to: '/settings/sign-in-providers',
    })
  }
  return steps
}

const SKIPPED_PREFERENCE = 'adminSkippedSteps'
/** Where skips were kept on one device before they moved to the preferences. */
export const SKIPPED_STEPS_KEY = 'imapio-admin-skipped-steps' // Stored name, kept from before the rename.

function stepIds(value: unknown): StepId[] {
  return Array.isArray(value) ? STEP_IDS.filter((id) => value.includes(id)) : []
}

/** The skips this device kept before; blocked or unreadable storage has none to bring over. */
function readLegacy(): StepId[] | null {
  let raw: string | null
  try {
    raw = localStorage.getItem(SKIPPED_STEPS_KEY)
  } catch (err) {
    console.warn(`Couldn't read ${SKIPPED_STEPS_KEY} from this device`, err)
    return null
  }
  if (raw === null) return null
  try {
    return stepIds(JSON.parse(raw))
  } catch (err) {
    console.warn(`Ignoring an unreadable ${SKIPPED_STEPS_KEY}`, err)
    return []
  }
}

function forgetLegacy(): void {
  try {
    localStorage.removeItem(SKIPPED_STEPS_KEY)
  } catch (err) {
    console.warn(`Couldn't remove ${SKIPPED_STEPS_KEY} from this device`, err)
  }
}

/**
 * The steps this administrator skipped, kept in their preferences, with skip and undo. Skips this device
 * kept before are brought over once, when the preferences have none, and then forgotten here.
 */
function useSkipped(): { skipped: StepId[]; ready: boolean; skip: (id: StepId) => void; undo: (id: StepId) => void } {
  const t = useT()
  const notify = useNotify()
  const prefs = useAdminLoad(loadPreferences)
  const [legacy] = useState(readLegacy)
  // The latest change made here, ahead of the stored answer.
  const [changed, setChanged] = useState<StepId[] | null>(null)
  const stored = prefs.data?.preferences[SKIPPED_PREFERENCE]
  const skipped = changed ?? (stored !== undefined ? stepIds(stored) : (legacy ?? []))

  const migrated = useRef(false)
  useEffect(() => {
    if (prefs.data === null || legacy === null || migrated.current) return
    migrated.current = true
    if (prefs.data.preferences[SKIPPED_PREFERENCE] !== undefined || legacy.length === 0) {
      forgetLegacy()
      return
    }
    patchPreferences({ [SKIPPED_PREFERENCE]: legacy })
      .then(forgetLegacy)
      .catch((err: unknown) => console.warn('Moving the skipped steps to the preferences failed; tried again on the next visit', err))
  }, [prefs.data, legacy])

  function change(next: StepId[]) {
    const previous = skipped
    setChanged(next)
    patchPreferences({ [SKIPPED_PREFERENCE]: next.length > 0 ? next : null }).catch((err: unknown) => {
      console.warn('Saving the skipped steps failed', err)
      setChanged(previous)
      notify({ tone: 'danger', text: t('admin.overview.skipFailed') })
    })
  }
  return {
    skipped,
    ready: !pending(prefs),
    skip: (id) => change(skipped.includes(id) ? skipped : [...skipped, id]),
    undo: (id) => change(skipped.filter((other) => other !== id)),
  }
}

/**
 * What is left to do. On a fresh install it is the welcome at the top, every step listed with the done
 * ones checked; later it is a compact card with only what is left. Skipped steps fold away at the end.
 */
function NextStepsCard({
  steps,
  skipped,
  onSkip,
  onUndo,
  showSkipped,
  compact,
}: {
  steps: Step[]
  skipped: StepId[]
  onSkip: (id: StepId) => void
  onUndo: (id: StepId) => void
  showSkipped: boolean
  compact: boolean
}) {
  const t = useT()
  useBrand()
  const [open, setOpen] = useState(showSkipped)
  const isSkipped = (step: Step) => !step.done && skipped.includes(step.id)
  const left = steps.filter((step) => !step.done && !skipped.includes(step.id))
  const listed = compact ? left : steps.filter((step) => !isSkipped(step))
  const set = steps.filter(isSkipped)
  const handled = steps.length - left.length
  return (
    <section aria-labelledby="overview-next-steps" className="flex flex-col gap-3">
      {compact ? (
        <SectionHeading id="overview-next-steps" title={t('admin.overview.nextSteps')} count={formatCount(left.length)} />
      ) : (
        <div className="flex flex-col gap-0.5 border-b pb-2">
          <h2 id="overview-next-steps" className="text-lg font-semibold tracking-tight text-balance break-words">
            {t('admin.overview.welcome', { name: brand.name })}
          </h2>
          <p className="text-sm text-muted-foreground tabular-nums">
            {t('admin.overview.nextSteps')} · {t('admin.overview.stepsDone', { done: formatCount(handled), total: formatCount(steps.length) })}
          </p>
        </div>
      )}
      {listed.length > 0 && (
        <ul className={`${FRAME} flex flex-col divide-y`}>
          {listed.map((step) => (
            <StepRow key={step.id} step={step}>
              {!step.done && (
                <>
                  <StepAction step={step} />
                  <Button type="button" variant="ghost" size="sm" aria-label={t('admin.overview.skipStep', { step: step.label })} onClick={() => onSkip(step.id)}>
                    {t('admin.overview.skip')}
                  </Button>
                </>
              )}
            </StepRow>
          ))}
        </ul>
      )}
      {set.length > 0 && (
        <div className="flex flex-col gap-2">
          <p className="flex items-center gap-1 text-sm text-muted-foreground">
            <span className="tabular-nums">{t('admin.overview.skipped', { count: formatCount(set.length) })}</span>
            <span aria-hidden="true">·</span>
            <Button
              type="button"
              variant="link"
              size="sm"
              className="h-auto px-0 text-muted-foreground hover:text-foreground"
              aria-expanded={open}
              aria-controls="overview-skipped-steps"
              onClick={() => setOpen(!open)}
            >
              {open ? t('admin.overview.hideSkipped') : t('admin.overview.showSkipped')}
            </Button>
          </p>
          {open && (
            <ul id="overview-skipped-steps" className={`${FRAME} flex flex-col divide-y`}>
              {set.map((step) => (
                <StepRow key={step.id} step={step} skipped>
                  <Button type="button" variant="outline" size="sm" aria-label={t('admin.overview.undoSkip', { step: step.label })} onClick={() => onUndo(step.id)}>
                    {t('admin.overview.undo')}
                  </Button>
                </StepRow>
              ))}
            </ul>
          )}
        </div>
      )}
    </section>
  )
}

/** One step: its status, label and reason; its buttons beside it, below it on a phone. */
function StepRow({ step, skipped = false, children }: { step: Step; skipped?: boolean; children: ReactNode }) {
  const t = useT()
  const status = step.done ? t('admin.overview.stepDone') : skipped ? t('admin.overview.stepSkipped') : t('admin.overview.stepTodo')
  return (
    <li className="flex flex-col gap-3 px-3 py-3 sm:flex-row sm:items-center">
      <div className="flex min-w-0 flex-1 items-start gap-3">
        {step.done ? (
          <CircleCheckIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success" />
        ) : (
          <CircleIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        )}
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className={cn('text-sm font-medium break-words', (step.done || skipped) && 'text-muted-foreground')}>
            <span className="sr-only">{status}: </span>
            {step.label}
          </span>
          {!step.done && !skipped && <span className="text-xs text-muted-foreground">{step.why}</span>}
        </div>
      </div>
      {!step.done && <div className="flex shrink-0 items-center gap-2 max-sm:*:flex-1">{children}</div>}
    </li>
  )
}

function StepAction({ step }: { step: Step }) {
  const t = useT()
  if (step.to === null) {
    return (
      <Button type="button" variant="outline" size="sm" disabled>
        {step.action}
      </Button>
    )
  }
  if (step.external) {
    return (
      <Button variant="outline" size="sm" nativeButton={false} render={<a href={step.to} target="_blank" rel="noreferrer" />}>
        {step.action}
        <ExternalLinkIcon data-icon="inline-end" aria-hidden="true" className="rtl:-scale-x-100" />{' '}
        <span className="sr-only">{t('admin.overview.opensNewTab')}</span>
      </Button>
    )
  }
  return (
    <Button variant="outline" size="sm" nativeButton={false} render={<Link to={step.to} />}>
      {step.action}
    </Button>
  )
}
