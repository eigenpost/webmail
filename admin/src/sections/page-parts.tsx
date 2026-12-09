/**
 * The parts of one thing's page (a domain, a mailbox): the tabs between its views, the buttons that step to
 * the previous and next one in its list, and the band of facts under its header, each linking to the tab
 * that deals with it.
 */
import type { ReactNode } from 'react'
import { Link, NavLink } from 'react-router'
import { ChevronLeftIcon, ChevronRightIcon, type LucideIcon } from 'lucide-react'
import { Button, buttonVariants } from '@eigenpost/ui/components/button'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { cn } from '@eigenpost/ui/lib/utils'
import { FRAME } from '@/frame'

export interface PageTab {
  to: string
  label: string
  icon?: LucideIcon
}

/** The tabs between a page's views, each its own address; on a phone they scroll sideways. */
export function PageTabs({ label, tabs }: { label: string; tabs: readonly PageTab[] }) {
  return (
    <nav aria-label={label} className="-mx-1 overflow-x-auto overflow-y-hidden border-b [scrollbar-width:none]">
      <ul className="flex min-w-max gap-1 px-1">
        {tabs.map((tab) => (
          <li key={tab.to}>
            <NavLink
              to={tab.to}
              className={({ isActive }) =>
                cn(
                  '-mb-px flex min-h-9 items-center gap-1.5 border-b-2 px-2.5 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11',
                  isActive ? 'border-foreground font-medium text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
                )
              }
            >
              {tab.icon !== undefined && <tab.icon aria-hidden="true" className="size-4" />}
              {tab.label}
            </NavLink>
          </li>
        ))}
      </ul>
    </nav>
  )
}

/** Previous and next in the list the page was opened from; an end of the list leaves its button disabled. */
export function StepButtons({
  previous,
  next,
}: {
  previous: { to: string; label: string } | null
  next: { to: string; label: string } | null
}) {
  const step = (target: { to: string; label: string } | null, Icon: LucideIcon, fallback: string) =>
    target === null ? (
      <Button type="button" variant="outline" size="icon" disabled aria-label={fallback}>
        <Icon className="rtl:-scale-x-100" />
      </Button>
    ) : (
      <Link to={target.to} aria-label={target.label} title={target.label} className={buttonVariants({ variant: 'outline', size: 'icon' })}>
        <Icon className="rtl:-scale-x-100" />
      </Link>
    )
  return (
    <span className="flex items-center gap-1">
      {step(previous, ChevronLeftIcon, previous?.label ?? '')}
      {step(next, ChevronRightIcon, next?.label ?? '')}
    </span>
  )
}

/**
 * A few facts about the thing, always in view under its header: one frame, hairlines between the facts,
 * four across when there is room, two in a narrow panel, one under another on a phone.
 */
export function StatusBand({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="@container">
      <ul aria-label={label} className={cn(FRAME, 'grid gap-px bg-border @sm:grid-cols-2 @3xl:grid-cols-4')}>
        {children}
      </ul>
    </div>
  )
}

/** How full a limit is: the share used, warning at three quarters and danger at nine tenths. */
export interface FactMeter {
  used: number
  limit: number
}

/** One fact on the band: its label, the value, a quiet line, and where it is dealt with. */
export function StatusFact({
  label,
  to,
  value,
  detail,
  meter,
  loading = false,
}: {
  label: string
  to: string
  /** `null` while unknown: a failed load, said on the tab it links to. */
  value: ReactNode
  detail?: ReactNode
  meter?: FactMeter
  loading?: boolean
}) {
  const share = meter === undefined || meter.limit <= 0 ? 0 : Math.min(meter.used / meter.limit, 1)
  return (
    <li className="flex bg-card">
      <Link
        to={to}
        className="flex min-w-0 flex-1 flex-col gap-1 px-3 py-2.5 outline-none hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
      >
        <span className="text-xs text-muted-foreground">{label}</span>
        {loading ? (
          <Skeleton className="h-5 w-24" />
        ) : (
          <span className="min-w-0 text-sm font-medium break-words tabular-nums">{value ?? '–'}</span>
        )}
        {!loading && meter !== undefined && meter.limit > 0 && (
          // The value above says the same in words, so the bar is only for the eye.
          <span aria-hidden="true" className="mt-0.5 block h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <span
              className={cn('block h-full rounded-full', share >= 0.9 ? 'bg-destructive' : share >= 0.75 ? 'bg-warning' : 'bg-primary')}
              style={{ width: `${share * 100}%` }}
            />
          </span>
        )}
        {!loading && detail !== undefined && <span className="text-xs text-muted-foreground">{detail}</span>}
      </Link>
    </li>
  )
}
