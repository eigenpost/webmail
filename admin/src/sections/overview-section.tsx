/**
 * The admin app's first page, about the whole server: the counts, each a link to its page; then, side by
 * side on a wide screen, what needs attention (each linking to where it's fixed) and the domains, beside
 * the latest activity, failed sign-ins and the outgoing queue. The server answers from what it already
 * knows, so this never waits on DNS. An administrator without two-factor needs attention too: the
 * overview doesn't carry it, so it is read from the people list here.
 *
 * Setup ends once the admin app has its addresses; what is left to do (a brand, Google or Microsoft
 * sign-in, two-factor for whoever is signed in, the webmail's address) is a checklist here, built from
 * what these pages already load, on a card at the top of the right column. A step can be skipped on
 * this device and the skip undone; the card goes once every step is done or skipped, and a link at the
 * foot of the page brings the skipped ones back.
 */
import { Link } from 'react-router'
import { useState } from 'react'
import { ChevronRightIcon, CircleAlertIcon, CircleCheckIcon, CircleIcon } from 'lucide-react'
import { getSettings, listActivity, listBrands, listProviders, getOverview, listQueue, listSignIns, listUsers } from '@imapio/api'
import type { AdminOverview } from '@imapio/api/types'
import { brand, useBrand } from '@imapio/session/brand'
import { useSession } from '@imapio/session/use-session'
import { Button } from '@imapio/ui/components/button'
import type { AdminDomain, AttentionItem } from '@imapio/api/types'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { cn } from '@imapio/ui/lib/utils'
import { Age, AdminListSkeleton, AdminLoadError, EmptyLine, Page, PageHeader, SectionHeading, StatusBadge, Time } from '@/sections/admin-shared'
import { activityText } from '@/sections/activity-text'
import { ResultBadge } from '@/sections/sign-ins-section'
import { domainStatus } from '@/sections/domain-checks'
import { RefreshButton } from '@/data-table'
import { useAdminLoad } from '@/use-admin'
import { useAppInfo, useBundled } from '@/app-info-state'
import { DOMAIN_HOME, domainPath, useDomains } from '@/domains-state'
import { formatCount } from '@/format'
import { useT, type Translate } from '@/i18n'
import type { ReactNode } from 'react'

const DOMAIN_KINDS = new Set(['domain_not_ready', 'domain_unchecked'])

/**
 * The overview where Imapio runs no mail server: there is no overview to ask for, so the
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

/** The page an item is fixed on, and its line. An unknown kind still links somewhere sensible. */
function describe(item: AttentionItem, t: Translate): { to: string; text: string } {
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
      return { to: '/', text: item.kind }
  }
}

/** How many rows each side list shows; its heading links to the whole list. */
const SIDE_ROWS = 5

const ROW_LINK = 'flex min-h-11 items-center gap-3 px-3 py-2.5 text-sm outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset'

export function OverviewSection() {
  const t = useT()
  const bundled = useBundled()
  const overview = useAdminLoad(bundled === undefined ? null : bundled ? getOverview : overviewWithoutServer)
  const { data: domains } = useDomains()
  const { data, error, reload } = overview
  const steps = useNextSteps()
  const { skipped, skip, undo } = useSkipped()
  // Reopened from the skipped link once every step is done or skipped.
  const [reopened, setReopened] = useState(false)
  const open = (steps ?? []).filter((step) => !step.done && !skipped.includes(step.id))
  const skippedUndone = (steps ?? []).filter((step) => !step.done && skipped.includes(step.id)).length
  const showSteps = steps !== null && (open.length > 0 || (reopened && skippedUndone > 0))
  // The signed-in administrator's own two-factor, while it is a step on the card, isn't said twice.
  const ownTwoFactorStep = open.some((step) => step.id === 'twoFactor')
  const { session } = useSession()
  const ownId = session.status === 'authenticated' ? session.userId : null
  // A failed people list only costs this one item; the load logs it.
  const users = useAdminLoad(listUsers)
  const unprotected = (users.data ?? []).filter((user) => user.administrator && !user.twoFactor && !(ownTwoFactorStep && user.id === ownId))

  const attention = data?.attention ?? []
  const count = attention.length + unprotected.length
  const failing = data?.attention.find((item) => item.kind === 'queue_failing')?.count ?? 0

  // Without a mail server of its own, only what exists here is counted.
  const counts = data
    ? [
        { label: t('admin.section.domains'), value: data.counts.domains, to: '/domains', mail: true },
        { label: t('admin.section.mailboxes'), value: data.counts.mailboxes, to: '/domains', mail: true },
        { label: t('admin.overview.aliases'), value: data.counts.aliases, to: '/domains', mail: true },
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
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-20" />
            ))}
          </div>
          <Skeleton className="h-24 w-full" />
        </div>
      )}

      {data !== null && (
        <>
          <section aria-labelledby="overview-counts" className="flex flex-col gap-3">
            <h2 id="overview-counts" className="sr-only">
              {t('admin.overview.counts')}
            </h2>
            <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
              {counts.map((count) => (
                <li key={count.label}>
                  {/* The whole tile is the link, so it is a large target on any screen. */}
                  <Link
                    to={count.to}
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

          <div className="grid items-start gap-8 @5xl:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-8">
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
                      <AttentionRow key={`${item.kind}-${item.target ?? index}`} item={item} domains={domains} />
                    ))}
                    {unprotected.map((user) => (
                      <li key={`two-factor-${user.id}`}>
                        <Link to="/users?role=administrators" className={ROW_LINK}>
                          <CircleAlertIcon aria-hidden="true" className="size-4 shrink-0 text-warning" />
                          <span className="min-w-0 flex-1 break-words">{t('admin.attention.noTwoFactor', { address: user.address })}</span>
                          <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
                        </Link>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
              {bundled === true && <DomainsPanel domains={domains} />}
            </div>
            <div className="flex min-w-0 flex-col gap-8">
              {showSteps && steps !== null && <NextStepsCard steps={steps} skipped={skipped} onSkip={skip} onUndo={undo} showSkipped={open.length === 0} />}
              <ActivityPanel />
              {bundled === true && <SignInsPanel />}
              {bundled === true && <QueuePanel />}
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

/** A side list: its heading with a link to the whole page, then a few rows. */
function Panel({ id, title, to, loading, error, empty, children }: { id: string; title: string; to: string; loading: boolean; error: boolean; empty: string | null; children: ReactNode }) {
  const t = useT()
  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <SectionHeading id={id} title={title}>
        <Link to={to} className="rounded-sm text-sm text-muted-foreground underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring">
          {t('admin.overview.viewAll')}
        </Link>
      </SectionHeading>
      {loading && <AdminListSkeleton rows={3} />}
      {error && <p className="text-sm text-destructive">{t('admin.overview.panelFailed')}</p>}
      {empty !== null && <EmptyLine>{empty}</EmptyLine>}
      {!loading && !error && empty === null && <ul className="flex flex-col divide-y overflow-hidden rounded-lg border">{children}</ul>}
    </section>
  )
}

function DomainsPanel({ domains }: { domains: AdminDomain[] | null }) {
  const t = useT()
  return (
    <Panel
      id="overview-domains"
      title={t('admin.section.domains')}
      to="/domains"
      loading={domains === null}
      error={false}
      empty={domains !== null && domains.length === 0 ? t('admin.domains.none') : null}
    >
      {(domains ?? []).map((domain) => {
        const status = domainStatus(domain, t)
        return (
          <li key={domain.domain}>
            <Link to={domainPath(domain.domain, DOMAIN_HOME)} className={ROW_LINK}>
              <span className="min-w-0 flex-1 truncate font-medium">{domain.domain}</span>
              <span className="shrink-0 text-xs text-muted-foreground tabular-nums max-sm:hidden">
                {t('admin.overview.mailboxCount', { count: domain.mailboxes })}
              </span>
              <StatusBadge tone={status.tone}>{status.text}</StatusBadge>
              <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
            </Link>
          </li>
        )
      })}
    </Panel>
  )
}

const loadActivity = () => listActivity()

function ActivityPanel() {
  const t = useT()
  const { data, error } = useAdminLoad(loadActivity)
  const entries = (data?.entries ?? []).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-activity"
      title={t('admin.overview.recentActivity')}
      to="/activity"
      loading={data === null && error === null}
      error={error !== null}
      empty={data !== null && entries.length === 0 ? t('admin.activity.none') : null}
    >
      {entries.map((entry) => (
        <li key={entry.id} className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 px-3 py-2.5 text-sm">
          <span className="font-medium">{activityText(entry, t)}</span>
          <span className="min-w-0 flex-1 break-all text-muted-foreground">{entry.target}</span>
          <Age at={entry.at} className="text-xs text-muted-foreground" />
        </li>
      ))}
    </Panel>
  )
}

const loadFailedSignIns = () => listSignIns('failed')

function SignInsPanel() {
  const t = useT()
  const { data, error } = useAdminLoad(loadFailedSignIns)
  const rows = (data ?? []).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-sign-ins"
      title={t('admin.overview.failedSignIns')}
      to="/sign-ins"
      loading={data === null && error === null}
      error={error !== null}
      empty={data !== null && rows.length === 0 ? t('admin.signIns.noneFailed') : null}
    >
      {rows.map((signIn, index) => (
        <li key={`${signIn.address}-${signIn.at}-${index}`} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3 py-2.5 text-sm">
          <span className="min-w-0 flex-1 break-all">{signIn.address || '–'}</span>
          <ResultBadge result={signIn.result} />
          <Time at={signIn.at} className="text-xs text-muted-foreground" />
        </li>
      ))}
    </Panel>
  )
}

const loadQueue = () => listQueue()

function QueuePanel() {
  const t = useT()
  const { data, error } = useAdminLoad(loadQueue)
  const rows = (data ?? []).slice(0, SIDE_ROWS)
  return (
    <Panel
      id="overview-queue"
      title={t('admin.overview.queue')}
      to="/outgoing"
      loading={data === null && error === null}
      error={error !== null}
      empty={data !== null && rows.length === 0 ? t('admin.overview.queueEmpty') : null}
    >
      {rows.map((message) => (
        <li key={message.id} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3 py-2.5 text-sm">
          <span className="min-w-0 flex-1 break-all">{message.to}</span>
          {message.held ? (
            <StatusBadge tone="neutral">{t('admin.outgoing.held')}</StatusBadge>
          ) : message.lastError !== null ? (
            <StatusBadge tone="warning">{t('admin.overview.retrying')}</StatusBadge>
          ) : null}
          <Time at={message.queuedAt} className="text-xs text-muted-foreground" />
        </li>
      ))}
    </Panel>
  )
}

function AttentionRow({ item, domains }: { item: AttentionItem; domains: AdminDomain[] | null }) {
  const t = useT()
  const { to, text } = describe(item, t)
  const checkedAt = DOMAIN_KINDS.has(item.kind) ? (domains?.find((domain) => domain.domain === item.target)?.checkedAt ?? null) : null
  const severe = item.kind === 'domain_not_ready' || item.kind === 'blocklisted' || item.kind === 'queue_failing'
  return (
    <li>
      <Link to={to} className={ROW_LINK}>
        <CircleAlertIcon aria-hidden="true" className={cn('size-4 shrink-0', severe ? 'text-destructive' : 'text-warning')} />
        <span className="min-w-0 flex-1 break-words">{text}</span>
        {checkedAt !== null && (
          <span className="shrink-0 text-xs text-muted-foreground max-sm:hidden">
            {t('admin.domains.checkedAge')} <Age at={checkedAt} />
          </span>
        )}
        <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" />
      </Link>
    </li>
  )
}

type StepId = 'brand' | 'providers' | 'twoFactor' | 'webmail'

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

const loadBrands = () => listBrands()
const loadProviders = () => listProviders()
const loadSettings = () => getSettings()

/**
 * The next steps, from what the Brands, Sign-in providers and Settings pages load and the session; `null`
 * until every load has answered, so the list never jumps. A load that fails drops its one step.
 */
function useNextSteps(): Step[] | null {
  const t = useT()
  const app = useAppInfo()
  const { session } = useSession()
  const brands = useAdminLoad(loadBrands)
  const providers = useAdminLoad(loadProviders)
  const settings = useAdminLoad(loadSettings)
  const pending = [brands, providers, settings].some((load) => load.data === null && load.error === null)
  if (pending || session.status !== 'authenticated') return null

  const webmailUrl = settings.data?.webmail.value.url ?? ''
  // Two-factor is set up in the webmail's own settings; the admin app has no page for it.
  const webmail = (webmailUrl || app?.webmailUrl || '').replace(/\/+$/, '')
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
      to: '/providers',
    })
  }
  return steps
}

const SKIPPED_KEY = 'imapio-admin-skipped-steps'
const STEP_IDS: readonly StepId[] = ['webmail', 'twoFactor', 'brand', 'providers']

/** The steps skipped on this device. Blocked storage only means they show again on the next visit. */
function readSkipped(): StepId[] {
  let raw: string | null
  try {
    raw = localStorage.getItem(SKIPPED_KEY)
  } catch (err) {
    console.warn(`Couldn't read ${SKIPPED_KEY} from this device`, err)
    return []
  }
  if (raw === null) return []
  try {
    const value: unknown = JSON.parse(raw)
    return Array.isArray(value) ? STEP_IDS.filter((id) => value.includes(id)) : []
  } catch (err) {
    console.warn(`Ignoring an unreadable ${SKIPPED_KEY}`, err)
    return []
  }
}

function keepSkipped(ids: StepId[]): void {
  try {
    if (ids.length === 0) localStorage.removeItem(SKIPPED_KEY)
    else localStorage.setItem(SKIPPED_KEY, JSON.stringify(ids))
  } catch (err) {
    console.warn(`Couldn't keep ${SKIPPED_KEY} on this device`, err)
  }
}

/** The skipped steps, kept on this device, with skip and undo. */
function useSkipped(): { skipped: StepId[]; skip: (id: StepId) => void; undo: (id: StepId) => void } {
  const [skipped, setSkipped] = useState(readSkipped)
  function change(next: StepId[]) {
    keepSkipped(next)
    setSkipped(next)
  }
  return {
    skipped,
    skip: (id) => change(skipped.includes(id) ? skipped : [...skipped, id]),
    undo: (id) => change(skipped.filter((other) => other !== id)),
  }
}

/** What is left to do, at the top of the right column: done steps checked, skipped ones folded away at the end. */
function NextStepsCard({
  steps,
  skipped,
  onSkip,
  onUndo,
  showSkipped,
}: {
  steps: Step[]
  skipped: StepId[]
  onSkip: (id: StepId) => void
  onUndo: (id: StepId) => void
  showSkipped: boolean
}) {
  const t = useT()
  useBrand()
  const [open, setOpen] = useState(showSkipped)
  const isSkipped = (step: Step) => !step.done && skipped.includes(step.id)
  const listed = steps.filter((step) => !isSkipped(step))
  const set = steps.filter(isSkipped)
  const handled = steps.length - steps.filter((step) => !step.done && !skipped.includes(step.id)).length
  return (
    <section aria-labelledby="overview-next-steps" className="flex flex-col gap-3">
      <div className="flex flex-col gap-0.5 border-b pb-2">
        <h2 id="overview-next-steps" className="text-lg font-semibold tracking-tight text-balance break-words">
          {t('admin.overview.welcome', { name: brand.name })}
        </h2>
        <p className="text-sm text-muted-foreground tabular-nums">
          {t('admin.overview.nextSteps')} · {t('admin.overview.stepsDone', { done: formatCount(handled), total: formatCount(steps.length) })}
        </p>
      </div>
      {listed.length > 0 && (
        <ul className="flex flex-col divide-y overflow-hidden rounded-lg border">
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
            <ul id="overview-skipped-steps" className="flex flex-col divide-y overflow-hidden rounded-lg border">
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
  if (step.to === null) {
    return (
      <Button type="button" variant="outline" size="sm" disabled>
        {step.action}
      </Button>
    )
  }
  return (
    <Button
      variant="outline"
      size="sm"
      nativeButton={false}
      render={step.external ? <a href={step.to} target="_blank" rel="noreferrer" /> : <Link to={step.to} />}
    >
      {step.action}
    </Button>
  )
}
