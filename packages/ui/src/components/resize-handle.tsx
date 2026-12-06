import * as React from "react"
import { useDirection } from "@base-ui/react/direction-provider"

import { cn } from "../lib/utils"

const STEP = 16
const STEP_LARGE = 64
const KEY_COMMIT_DELAY = 400

type ResizeHandleProps = Omit<
  React.ComponentProps<"div">,
  | "onChange"
  | "defaultValue"
  | "role"
  | "tabIndex"
  | "aria-orientation"
  | "aria-valuenow"
  | "aria-valuemin"
  | "aria-valuemax"
  | "aria-label"
> & {
  /** Current width of the resized pane in px. */
  value: number
  min: number
  max: number
  /** Width restored by Enter or double-click. */
  defaultValue: number
  /** Live width while dragging or stepping with keys. */
  onChange: (px: number) => void
  /** Final width, once at the end of a drag or a key sequence. */
  onCommit: (px: number) => void
  "aria-label": string
  /**
   * Which edge of the resized pane the handle sits on, in reading order. "end"
   * (default): the pane grows as the handle moves toward the end (right in left to
   * right, left in right to left); "start": it grows moving toward the start.
   */
  side?: "start" | "end"
  /**
   * "vertical" (default): a line between panes side by side, dragged left and right.
   * "horizontal": a line between stacked panes, dragged up and down (the value is then
   * the resized pane's height; ArrowDown/ArrowUp step it).
   */
  orientation?: "vertical" | "horizontal"
}

type Drag = {
  pointerId: number
  startX: number
  startWidth: number
  width: number
  cursor: string
  userSelect: string
}

// While dragging, frames (an open HTML email) don't take the pointer, so the drag
// keeps going when the cursor crosses one.
const DRAGGING_BODY_CLASS = "[&_iframe]:pointer-events-none"

function clamp(px: number, min: number, max: number) {
  return Math.round(Math.min(max, Math.max(min, px)))
}

function ResizeHandle({
  value,
  min,
  max,
  defaultValue,
  onChange,
  onCommit,
  side = "end",
  orientation = "vertical",
  className,
  onPointerDown,
  onPointerMove,
  onPointerUp,
  onPointerCancel,
  onLostPointerCapture,
  onKeyDown,
  onBlur,
  onDoubleClick,
  ...props
}: ResizeHandleProps) {
  const [dragging, setDragging] = React.useState(false)
  const drag = React.useRef<Drag | null>(null)
  const keyTimer = React.useRef<number | null>(null)
  const keyPending = React.useRef<number | null>(null)
  const commitRef = React.useRef(onCommit)
  const across = orientation === "horizontal"
  // Pointer and arrow keys move along the screen; in right to left the end edge is
  // on the left, so a side-by-side pane grows the other way.
  const direction = useDirection()
  const flipped = !across && direction === "rtl"
  const sign = (side === "end" ? 1 : -1) * (flipped ? -1 : 1)

  React.useEffect(() => {
    commitRef.current = onCommit
  }, [onCommit])

  const flushKeys = React.useCallback(() => {
    if (keyTimer.current !== null) {
      window.clearTimeout(keyTimer.current)
      keyTimer.current = null
    }
    const pending = keyPending.current
    keyPending.current = null
    if (pending !== null) commitRef.current(pending)
  }, [])

  const endDrag = React.useCallback(() => {
    const d = drag.current
    if (!d) return null
    drag.current = null
    document.body.style.cursor = d.cursor
    document.body.style.userSelect = d.userSelect
    document.body.classList.remove(DRAGGING_BODY_CLASS)
    setDragging(false)
    return d
  }, [])

  // Unmounting mid-drag or mid-key-sequence: restore the body, keep the width.
  React.useEffect(
    () => () => {
      const d = endDrag()
      if (d && d.width !== d.startWidth) commitRef.current(d.width)
      flushKeys()
    },
    [endDrag, flushKeys]
  )

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    onPointerDown?.(event)
    if (event.defaultPrevented || event.button !== 0 || drag.current) return
    flushKeys()
    event.currentTarget.setPointerCapture(event.pointerId)
    drag.current = {
      pointerId: event.pointerId,
      startX: across ? event.clientY : event.clientX,
      startWidth: value,
      width: value,
      cursor: document.body.style.cursor,
      userSelect: document.body.style.userSelect,
    }
    document.body.style.cursor = across ? "row-resize" : "col-resize"
    document.body.style.userSelect = "none"
    document.body.classList.add(DRAGGING_BODY_CLASS)
    setDragging(true)
  }

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    onPointerMove?.(event)
    const d = drag.current
    if (!d || d.pointerId !== event.pointerId) return
    const next = clamp(
      d.startWidth + sign * ((across ? event.clientY : event.clientX) - d.startX),
      min,
      max
    )
    if (next === d.width) return
    d.width = next
    onChange(next)
  }

  const handlePointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    onPointerUp?.(event)
    if (drag.current?.pointerId !== event.pointerId) return
    const d = endDrag()
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    if (d && d.width !== d.startWidth) onCommit(d.width)
  }

  // A cancelled drag puts the width back where it started.
  const cancelDrag = (pointerId: number) => {
    if (drag.current?.pointerId !== pointerId) return
    const d = endDrag()
    if (d && d.width !== d.startWidth) onChange(d.startWidth)
  }

  const handlePointerCancel = (event: React.PointerEvent<HTMLDivElement>) => {
    onPointerCancel?.(event)
    cancelDrag(event.pointerId)
  }

  const handleLostPointerCapture = (
    event: React.PointerEvent<HTMLDivElement>
  ) => {
    onLostPointerCapture?.(event)
    cancelDrag(event.pointerId)
  }

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event)
    if (event.defaultPrevented || drag.current) return
    if (event.ctrlKey || event.metaKey || event.altKey) return
    const current = keyPending.current ?? value
    const step = event.shiftKey ? STEP_LARGE : STEP
    let next: number
    switch (event.key) {
      case across ? "ArrowDown" : "ArrowRight":
        next = current + sign * step
        break
      case across ? "ArrowUp" : "ArrowLeft":
        next = current - sign * step
        break
      case "Home":
        next = min
        break
      case "End":
        next = max
        break
      case "Enter":
        next = defaultValue
        break
      default:
        return
    }
    event.preventDefault()
    next = clamp(next, min, max)
    if (next !== current) onChange(next)
    if (next === value && keyPending.current === null) return
    keyPending.current = next
    if (keyTimer.current !== null) window.clearTimeout(keyTimer.current)
    keyTimer.current = window.setTimeout(flushKeys, KEY_COMMIT_DELAY)
  }

  const handleBlur = (event: React.FocusEvent<HTMLDivElement>) => {
    onBlur?.(event)
    flushKeys()
  }

  const handleDoubleClick = (event: React.MouseEvent<HTMLDivElement>) => {
    onDoubleClick?.(event)
    if (event.defaultPrevented) return
    flushKeys()
    const next = clamp(defaultValue, min, max)
    if (next === value) return
    onChange(next)
    onCommit(next)
  }

  return (
    <div
      data-slot="resize-handle"
      data-dragging={dragging ? "" : undefined}
      role="separator"
      aria-orientation={orientation}
      aria-valuenow={Math.round(value)}
      aria-valuemin={min}
      aria-valuemax={max}
      tabIndex={0}
      className={cn(
        across
          ? [
              "group/resize relative z-10 -my-1 h-2 shrink-0 cursor-row-resize touch-none self-stretch outline-none select-none",
              "before:absolute before:inset-x-0 before:top-1/2 before:h-px before:-translate-y-1/2 before:bg-transparent",
              "after:absolute after:inset-x-0 after:inset-y-0 pointer-coarse:after:-inset-y-[18px]",
            ]
          : [
              "group/resize relative z-10 -mx-1 w-2 shrink-0 cursor-col-resize touch-none self-stretch outline-none select-none",
              "before:absolute before:inset-y-0 before:left-1/2 before:w-px before:-translate-x-1/2 before:bg-transparent",
              "after:absolute after:inset-y-0 after:inset-x-0 pointer-coarse:after:-inset-x-[18px]",
            ],
        "hover:before:bg-ring focus-visible:before:bg-ring data-dragging:before:bg-ring",
        "focus-visible:ring-2 focus-visible:ring-ring",
        className
      )}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerCancel}
      onLostPointerCapture={handleLostPointerCapture}
      onKeyDown={handleKeyDown}
      onBlur={handleBlur}
      onDoubleClick={handleDoubleClick}
      {...props}
    >
      {/* The grip: a short bar on the line while hovered, focused or dragged. */}
      <span
        aria-hidden="true"
        className={cn(
          "pointer-events-none absolute top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-ring opacity-0 transition-opacity group-hover/resize:opacity-100 group-focus-visible/resize:opacity-100 group-data-dragging/resize:opacity-100",
          across ? "h-1 w-8" : "h-8 w-1"
        )}
      />
    </div>
  )
}

export { ResizeHandle }
export type { ResizeHandleProps }
