/**
 * The admin app's lists: one dense table per list, hairline rows inside one border, a table where the
 * page has room (its container at least 48rem) and stacked rows on a phone. Table roles in both
 * layouts, so a screen reader hears a table either way. With them: a search field, pages of 50, row
 * checkboxes with the actions for the selected rows, a menu for a row's further actions, and the
 * refresh button with the time the list was loaded.
 */
import { useId, type ReactNode } from 'react'
import { ChevronLeftIcon, ChevronRightIcon, EllipsisIcon, RefreshCwIcon, SearchIcon, XIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@eigenpost/ui/components/dropdown-menu'
import { Input } from '@eigenpost/ui/components/input'
import { cn } from '@eigenpost/ui/lib/utils'
import { formatClock, formatCount } from '@/format'
import { useT } from '@/i18n'
import type { PagerState } from '@/list-state'
import { FRAME } from '@/frame'

/**
 * `columns` is the grid template at table width, e.g. `@3xl:grid-cols-[2rem_minmax(0,2fr)_8rem]`;
 * every track fixed or a share, so the heads line up with the rows.
 */
export function DataTable({ label, columns, heads, children }: { label: string; columns: string; heads: ReactNode[]; children: ReactNode }) {
  return (
    <div role="table" aria-label={label} className={`${FRAME} flex flex-col text-sm`}>
      <div role="rowgroup" className="sr-only @3xl:not-sr-only">
        <div
          role="row"
          className={cn('grid h-9 items-center gap-x-4 border-b bg-muted/40 px-3 text-xs font-medium text-muted-foreground', columns)}
        >
          {heads.map((head, index) => (
            <div key={index} role="columnheader" className="min-w-0 truncate">
              {head}
            </div>
          ))}
        </div>
      </div>
      <div role="rowgroup" className="flex flex-col divide-y">
        {children}
      </div>
    </div>
  )
}

/**
 * One row: on a phone the checkbox, the main cell and the actions share the first line and the other
 * cells follow, each with its label; at table width the cells take the columns.
 */
export function DataRow({ columns, selected, className, children }: { columns: string; selected?: boolean; className?: string; children: ReactNode }) {
  return (
    <div
      role="row"
      aria-selected={selected}
      className={cn(
        'flex flex-wrap items-start gap-x-3 gap-y-1 px-3 py-2 hover:bg-muted/40 @3xl:grid @3xl:items-center @3xl:gap-x-4',
        selected && 'bg-muted/60 hover:bg-muted/60',
        columns,
        className,
      )}
    >
      {children}
    </div>
  )
}

type CellKind = 'select' | 'main' | 'actions' | 'detail'

const CELL_KINDS: Record<CellKind, string> = {
  select: 'order-1 flex shrink-0 items-center pt-0.5 @3xl:order-none @3xl:pt-0',
  main: 'order-2 min-w-0 flex-1 @3xl:order-none',
  actions: 'order-3 flex shrink-0 items-center justify-end gap-1 @3xl:order-none',
  detail: 'order-4 flex w-full min-w-0 items-baseline gap-2 @3xl:order-none @3xl:block @3xl:w-auto',
}

/**
 * A cell. A `detail` cell shows its label beside it on a phone, where the column heads are hidden;
 * screen readers have the heads in both layouts, so the label is hidden from them.
 */
export function DataCell({
  kind = 'detail',
  label,
  className,
  children,
}: {
  kind?: CellKind
  label?: string
  className?: string
  children?: ReactNode
}) {
  return (
    <div role="cell" className={cn(CELL_KINDS[kind], className)}>
      {kind === 'detail' && label !== undefined && (
        <span aria-hidden="true" className="w-24 shrink-0 text-xs text-muted-foreground @3xl:hidden">
          {label}
        </span>
      )}
      {kind === 'detail' ? <div className="min-w-0 flex-1">{children}</div> : children}
    </div>
  )
}

/** A search field over a list, filtering as you type. */
export function SearchField({ label, value, onChange, className }: { label: string; value: string; onChange: (value: string) => void; className?: string }) {
  const id = useId()
  return (
    <div className={cn('relative w-full sm:w-64', className)}>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <SearchIcon aria-hidden="true" className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
      <Input
        id={id}
        type="search"
        autoComplete="off"
        spellCheck={false}
        placeholder={label}
        className="ps-8"
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    </div>
  )
}

/** "1–50 of 230" with Previous and Next; nothing while everything fits on one page. */
export function Pager({ state }: { state: PagerState }) {
  const t = useT()
  if (!state.hasPrevious && !state.hasNext) return null
  const range = t(state.more ? 'admin.pager.rangeMore' : 'admin.pager.range', {
    from: formatCount(state.start + 1),
    to: formatCount(state.start + state.shown),
    total: formatCount(state.total),
  })
  return (
    <nav aria-label={t('admin.pager.label')} className="flex items-center justify-end gap-2 text-xs text-muted-foreground">
      <span className="tabular-nums" aria-live="polite">
        {range}
      </span>
      <Button type="button" variant="outline" size="icon-sm" aria-label={t('admin.pager.previous')} disabled={!state.hasPrevious} onClick={state.previous}>
        <ChevronLeftIcon className="rtl:-scale-x-100" />
      </Button>
      <Button type="button" variant="outline" size="icon-sm" aria-label={t('admin.pager.next')} disabled={!state.hasNext} onClick={state.next}>
        <ChevronRightIcon className="rtl:-scale-x-100" />
      </Button>
    </nav>
  )
}

/** The head's checkbox: ticks or clears every row on the page; half-ticked when some are. */
export function SelectAll({ ids, selected, onChange }: { ids: readonly string[]; selected: ReadonlySet<string>; onChange: (ids: readonly string[], on: boolean) => void }) {
  const t = useT()
  const ticked = ids.filter((id) => selected.has(id)).length
  return (
    <Checkbox
      aria-label={t('admin.selectPage')}
      checked={ids.length > 0 && ticked === ids.length}
      indeterminate={ticked > 0 && ticked < ids.length}
      disabled={ids.length === 0}
      onCheckedChange={(on) => onChange(ids, on)}
    />
  )
}

/** The bar over a list while rows are ticked: how many, the actions for them, and clearing. */
export function BulkBar({ count, onClear, children }: { count: number; onClear: () => void; children: ReactNode }) {
  const t = useT()
  if (count === 0) return null
  return (
    <div role="toolbar" aria-label={t('admin.bulk.label')} className="flex flex-wrap items-center gap-2 rounded-xl border bg-muted/40 px-2 py-1.5">
      <span className="px-1 text-sm font-medium tabular-nums">{t('admin.bulk.selected', { count })}</span>
      <span className="flex flex-wrap gap-1.5">{children}</span>
      <Button type="button" variant="ghost" size="sm" className="ms-auto" onClick={onClear}>
        <XIcon data-icon="inline-start" />
        {t('admin.bulk.clear')}
      </Button>
    </div>
  )
}

/** A row's further actions, behind one button; in a page's header (`header`) it matches the header's buttons. */
export function RowMenu({ label, header = false, children }: { label: string; header?: boolean; children: ReactNode }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          header ? (
            <Button type="button" variant="outline" size="icon" aria-label={label} />
          ) : (
            <Button type="button" variant="ghost" size="icon-sm" aria-label={label} className="pointer-coarse:size-11" />
          )
        }
      >
        <EllipsisIcon />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        {children}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/**
 * A menu item that can't be used, its reason as a muted line under it: said in words, since a finger
 * can't hover for a tooltip. Menus keep disabled items focusable, so arrow keys still reach it.
 */
export function UnavailableItem({ reason, children }: { reason: string; children: ReactNode }) {
  return (
    <DropdownMenuItem disabled aria-description={reason} className="items-start data-disabled:opacity-100">
      <span className="flex min-w-0 flex-col">
        <span className="opacity-50">{children}</span>
        <span className="text-xs text-muted-foreground">{reason}</span>
      </span>
    </DropdownMenuItem>
  )
}

/** Refresh, with the time the list was loaded. The admin app never polls: a list is as fresh as asked. */
export function RefreshButton({ loadedAt, loading, onRefresh }: { loadedAt: Date | null; loading: boolean; onRefresh: () => void }) {
  const t = useT()
  return (
    <span className="flex items-center gap-1.5">
      {loadedAt !== null && (
        <span className="text-xs text-muted-foreground tabular-nums" aria-live="polite">
          {t('admin.updatedAt', { time: formatClock(loadedAt) })}
        </span>
      )}
      {/* Not natively disabled while loading: that would drop the focus to the page. */}
      <Button
        type="button"
        variant="outline"
        size="icon-sm"
        // A phone gets the full tap size even with a fine pointer reported.
        className="max-sm:size-11"
        aria-label={t('admin.refresh')}
        aria-disabled={loading || undefined}
        aria-busy={loading || undefined}
        onClick={() => {
          if (!loading) onRefresh()
        }}
      >
        <RefreshCwIcon className={cn(loading && 'motion-safe:animate-spin')} />
      </Button>
    </span>
  )
}
