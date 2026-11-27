/**
 * A control that exists but can't be used here, shown disabled with the reason why instead
 * of hidden, so people learn the feature is there and what stands in the way.
 */
import {
  cloneElement,
  type KeyboardEvent,
  type KeyboardEventHandler,
  type MouseEvent,
  type MouseEventHandler,
  type ReactElement,
  type ReactNode,
} from 'react'
import { ContextMenuItem } from '@/components/ui/context-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

interface ControlProps {
  className?: string
  onClick?: MouseEventHandler
  onKeyDown?: KeyboardEventHandler
  'aria-disabled'?: boolean
  'aria-description'?: string
}

/**
 * Renders `children` (a Button, usually) disabled with `reason` on hover and focus. It uses
 * `aria-disabled` and swallows activation rather than `disabled`, because a disabled button
 * takes no focus and keyboard users could never reach the reason.
 */
export function Unavailable({ reason, children }: { reason: string; children: ReactElement<ControlProps> }) {
  const ownKeyDown = children.props.onKeyDown
  const control = cloneElement(children, {
    'aria-disabled': true,
    'aria-description': reason,
    // Button turns off pointer events when aria-disabled; hover has to reach the tooltip.
    className: cn(
      children.props.className,
      'cursor-not-allowed opacity-50 aria-disabled:pointer-events-auto aria-disabled:active:not-aria-[haspopup]:translate-y-0'
    ),
    // Replacing onClick drops the child's handler; stopping it keeps a row or form behind
    // the control from acting on the click either.
    onClick: (event: MouseEvent) => {
      event.preventDefault()
      event.stopPropagation()
    },
    onKeyDown: (event: KeyboardEvent) => {
      if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault()
        event.stopPropagation()
        return
      }
      ownKeyDown?.(event)
    },
  })
  return (
    <Tooltip>
      <TooltipTrigger render={control} />
      <TooltipContent>{reason}</TooltipContent>
    </Tooltip>
  )
}

/** `children` as it is without a `reason`, else shown unavailable for it. */
export function UnavailableIf({ reason, children }: { reason: string | undefined; children: ReactElement<ControlProps> }) {
  return reason === undefined ? children : <Unavailable reason={reason}>{children}</Unavailable>
}

/**
 * A menu item (context menu or dropdown) shown disabled, the reason as a muted line under
 * its label. Menus keep disabled items focusable, so arrow keys still reach it.
 */
export function UnavailableMenuItem({
  reason,
  icon,
  children,
}: {
  reason: string
  icon?: ReactNode
  children: ReactNode
}) {
  return (
    <ContextMenuItem disabled aria-description={reason} className="items-start data-disabled:opacity-100">
      {icon && <span className="mt-0.5 flex opacity-50">{icon}</span>}
      <span className="flex min-w-0 flex-col">
        <span className="opacity-50">{children}</span>
        <span className="text-xs text-muted-foreground">{reason}</span>
      </span>
    </ContextMenuItem>
  )
}
