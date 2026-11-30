/**
 * What the administration sections show alike: the domain picker, the heading, loading rows, and
 * a failed load, where `404 not_found` reads as there being no mail server to manage rather than
 * as a failure.
 */
import { useId, type ReactNode } from 'react'
import { Button } from '@imapio/ui/components/button'
import { Label } from '@imapio/ui/components/label'
import { Notice } from '@imapio/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@imapio/ui/components/select'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { adminErrorText, isMailServerDown, isNoServer } from '@/use-admin'
import { cn } from '@imapio/ui/lib/utils'
import type { AdminDomain } from '@imapio/api/types'
import { useT, type TranslationKey } from '@/i18n'

export function DomainPicker({ domains, value, onChange }: { domains: AdminDomain[]; value: string; onChange: (domain: string) => void }) {
  const t = useT()
  const id = useId()
  if (domains.length < 2) return null
  return (
    <div className="flex max-w-lg flex-col gap-1.5">
      <Label htmlFor={id}>{t('admin.domain')}</Label>
      <Select
        value={value}
        onValueChange={(next) => {
          if (next) onChange(next)
        }}
        items={domains.map((item) => ({ value: item.domain, label: item.domain }))}
      >
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {domains.map((item) => (
            <SelectItem key={item.domain} value={item.domain}>
              <span className="truncate">{item.domain}</span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

/** A failed load: no mail server here, or the error with Retry. */
export function AdminLoadError({ error, fallback, onRetry }: { error: unknown; fallback: TranslationKey; onRetry: () => void }) {
  const t = useT()
  if (isNoServer(error)) {
    return (
      <Notice tone="neutral" className="max-w-2xl">
        {t('admin.noServer')}
      </Notice>
    )
  }
  return (
    <Notice
      tone={isMailServerDown(error) ? 'warning' : 'danger'}
      className="max-w-2xl"
      action={
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t('admin.retry')}
        </Button>
      }
    >
      {adminErrorText(error, fallback)}
    </Notice>
  )
}

export function AdminListSkeleton({ rows = 2 }: { rows?: number }) {
  const t = useT()
  return (
    <div className="flex max-w-2xl flex-col gap-1.5" role="status">
      <span className="sr-only">{t('admin.loading')}</span>
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-12 w-full" />
      ))}
    </div>
  )
}

/** The section's heading, as every Settings section has it, with the page's own controls beside it. */
export function AdminHeader({ title, children }: { title: TranslationKey; children?: ReactNode }) {
  const t = useT()
  return (
    <header className="flex flex-wrap items-center justify-between gap-3">
      <h2 className="text-lg font-semibold">{t(title)}</h2>
      {children}
    </header>
  )
}

export type StatusTone = 'good' | 'warning' | 'bad' | 'neutral'

const STATUS_TONES: Record<StatusTone, string> = {
  good: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
  warning: 'bg-amber-500/10 text-amber-700 dark:text-amber-400',
  bad: 'bg-destructive/10 text-destructive',
  neutral: 'bg-muted text-muted-foreground',
}

/** A short state word in a tinted pill: Ready, Held, Failed. The word carries it, not the colour. */
export function StatusBadge({ tone, icon, children }: { tone: StatusTone; icon?: ReactNode; children: ReactNode }) {
  return (
    <span
      className={cn(
        'inline-flex w-fit shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium whitespace-nowrap [&>svg]:size-3',
        STATUS_TONES[tone],
      )}
    >
      {icon}
      {children}
    </span>
  )
}

/**
 * The column names over a list of rows laid out as a table where there's room (`@3xl`). Hidden from screen
 * readers: each cell names itself (`Cell`), so a row reads the same in both layouts.
 */
export function ColumnHeads({ columns, className }: { columns: string[]; className: string }) {
  return (
    <div aria-hidden="true" className={cn('hidden gap-x-4 px-3 text-xs font-medium text-muted-foreground @3xl:grid', className)}>
      {columns.map((column, index) => (
        <span key={index}>{column}</span>
      ))}
    </div>
  )
}

/**
 * One cell of a row: in a narrow page its label shows above it; where the row is a table row (the
 * page's container at least 48rem), only screen readers hear it.
 */
export function Cell({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return (
    <div className={cn('flex min-w-0 flex-col', className)}>
      <span className="text-xs text-muted-foreground @3xl:sr-only">{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

/** A short line where a list would be, when there is nothing in it. */
export function EmptyLine({ children }: { children: ReactNode }) {
  return <p className="text-sm text-muted-foreground">{children}</p>
}

/** A few choices of which one shows (Failed / All, 1 / 7 / 30 days), as pressed buttons. */
export function Segmented<T extends string | number>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: ReadonlyArray<{ value: T; label: string }>
  onChange: (value: T) => void
}) {
  return (
    <div role="group" aria-label={label} className="inline-flex w-fit gap-0.5 rounded-lg border p-0.5">
      {options.map((option) => (
        <Button
          key={String(option.value)}
          type="button"
          size="sm"
          variant={option.value === value ? 'secondary' : 'ghost'}
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </Button>
      ))}
    </div>
  )
}
