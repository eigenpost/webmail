/**
 * The row that folds quoted history (owner, 2026-10-26): who wrote the hidden message and
 * when ("Bob Example · Oct 26, 16:30"), or "Quoted text", with a chevron that turns
 * when open. Plain-text mail and compose use it; HTML mail draws the same row in its
 * frame (`lib/quote-collapse.ts`).
 */
import { ChevronDownIcon } from 'lucide-react'
import type { Attribution } from '@/lib/quote-collapse'
import { cn } from '@/lib/utils'

export interface QuoteFoldProps {
  label: Attribution | null
  open: boolean
  onToggle: () => void
  className?: string
}

export function QuoteFold({ label, open, onToggle, className }: QuoteFoldProps) {
  return (
    <button
      type="button"
      aria-expanded={open}
      aria-label={`${open ? 'Hide' : 'Show'} quoted text${label ? ` from ${label.name}` : ''}`}
      onClick={onToggle}
      className={cn(
        'inline-flex max-w-full items-center gap-1.5 rounded-lg border bg-muted/50 px-2.5 py-1 font-sans text-xs text-muted-foreground outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring pointer-coarse:min-h-11',
        className,
      )}
    >
      {label ? (
        <>
          <span className="truncate font-semibold text-foreground">{label.name}</span>
          <span aria-hidden="true">·</span>
          <span className="whitespace-nowrap">{label.date}</span>
        </>
      ) : (
        <span className="font-semibold text-foreground">Quoted text</span>
      )}
      <ChevronDownIcon
        aria-hidden="true"
        className={cn('size-3.5 shrink-0 transition-transform', open && 'rotate-180')}
      />
    </button>
  )
}
