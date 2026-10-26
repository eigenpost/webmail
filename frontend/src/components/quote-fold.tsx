/**
 * The row that folds quoted history (owner, 2026-10-26): "Quoted text" with a chevron
 * that turns when open, the same in plain-text mail and compose; HTML mail draws the
 * same row in its frame (`lib/quote-collapse.ts`).
 */
import { ChevronDownIcon } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface QuoteFoldProps {
  open: boolean
  onToggle: () => void
  className?: string
}

export function QuoteFold({ open, onToggle, className }: QuoteFoldProps) {
  return (
    <button
      type="button"
      aria-expanded={open}
      onClick={onToggle}
      className={cn(
        'inline-flex items-center gap-1.5 rounded-lg border bg-muted/50 px-2.5 py-1 font-sans text-xs font-semibold text-foreground outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring pointer-coarse:min-h-11',
        className,
      )}
    >
      Quoted text
      <ChevronDownIcon
        aria-hidden="true"
        className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', open && 'rotate-180')}
      />
    </button>
  )
}
