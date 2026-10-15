import * as React from "react"
import { XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

export type NoticeTone = "danger" | "warning" | "success" | "neutral"

const toneClasses: Record<NoticeTone, string> = {
  danger: "border-destructive/30 bg-destructive/10 text-destructive",
  warning:
    "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
  success:
    "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
  neutral: "border-border bg-muted text-muted-foreground",
}

interface NoticeProps extends Omit<React.ComponentProps<"div">, "title"> {
  tone: NoticeTone
  /** Shows a small Dismiss button. */
  onClose?: () => void
  /** A control placed after the text, e.g. an Undo button. */
  action?: React.ReactNode
}

/**
 * A tinted inline message. `role` defaults to "alert" for danger and warning,
 * "status" otherwise; pass `role` to override.
 */
function Notice({
  tone,
  onClose,
  action,
  role,
  className,
  children,
  ...props
}: NoticeProps) {
  return (
    <div
      data-slot="notice"
      data-tone={tone}
      role={role ?? (tone === "danger" || tone === "warning" ? "alert" : "status")}
      className={cn(
        "flex items-center gap-3 rounded-lg p-3 text-sm",
        toneClasses[tone],
        className
      )}
      {...props}
    >
      <div className="min-w-0 flex-1 wrap-break-word">{children}</div>
      {action}
      {onClose && (
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Dismiss"
          onClick={onClose}
          className="-my-1 text-current hover:bg-current/10 hover:text-current"
        >
          <XIcon />
        </Button>
      )}
    </div>
  )
}

export { Notice }
