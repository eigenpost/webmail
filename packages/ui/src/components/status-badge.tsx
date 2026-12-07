import type { ReactNode } from "react"

import { cn } from "../lib/utils"

export type StatusTone = "good" | "warning" | "bad" | "neutral"

const STATUS_TONES: Record<StatusTone, string> = {
  good: "bg-success/10 text-success",
  // The warning hue is light for small text on its own tint in the light theme: darkened there to read.
  warning: "bg-warning/10 text-[color-mix(in_oklch,var(--warning),black_22%)] dark:text-warning",
  bad: "bg-destructive/10 text-destructive",
  neutral: "bg-muted text-muted-foreground",
}

/** A short state word in a tinted pill: Ready, Held, Failed. The word carries it, not the colour. */
function StatusBadge({
  id,
  tone,
  icon,
  className,
  children,
}: {
  id?: string
  tone: StatusTone
  icon?: ReactNode
  className?: string
  children: ReactNode
}) {
  return (
    <span
      id={id}
      data-slot="status-badge"
      className={cn(
        "inline-flex w-fit shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium whitespace-nowrap [&>svg]:size-3",
        STATUS_TONES[tone],
        className
      )}
    >
      {icon}
      {children}
    </span>
  )
}

export { StatusBadge }
