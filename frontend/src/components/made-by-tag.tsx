import { useT } from '@/i18n'
import { cn } from '@/lib/utils'

/** The quiet tag on a draft an assistant connection wrote, naming the connection. */
export function MadeByTag({ name, className }: { name: string; className?: string }) {
  const t = useT()
  const label = t('list.row.draftBy', { name })
  return (
    <span
      title={label}
      dir="auto"
      className={cn(
        'min-w-0 max-w-[50%] shrink truncate rounded bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground',
        className,
      )}
    >
      {label}
    </span>
  )
}
