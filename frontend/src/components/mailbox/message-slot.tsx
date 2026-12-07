import { useRef } from 'react'
import { useTileMotion } from '@/hooks/use-tile-motion'
import { whileDragging } from '@/lib/drag-cancel'
import type { Rect } from '@/lib/tiling'
import { cn } from '@eigenpost/ui/lib/utils'
import type { TileCarry, TileOwner } from './tiles'

/** A tile this close to the reading area's top is along it: its bar lines up with the list's. */
const TOP_TILE = 16

/** How far the pointer moves before a press on a tile's bar is a drag, not a click. */
const DRAG_THRESHOLD = 4

/** What in a bar is a control, not empty space to grab it by. */
const BAR_CONTROL = 'button, a, input, [role="button"], [tabindex]'

/** The bar of the message view in `slot`, if (`target`) is its empty space. The toolbar
 * marks itself; its parent is the whole bar, padding included, so that counts too. */
function barHandleAt(slot: HTMLElement | null, target: EventTarget): HTMLElement | null {
  if (slot === null || !(target instanceof Element)) return null
  const bar = slot.querySelector('[data-pane-toolbar]')?.parentElement ?? null
  if (bar === null || !bar.contains(target)) return null
  const control = target.closest(BAR_CONTROL)
  return control !== null && bar.contains(control) ? null : bar
}

/** A tile's bar shows it can be grabbed, on its empty space only: the controls keep the
 * plain cursor (a disabled one keeps its own). */
const GRAB_BAR = [
  '[&_:is([data-pane-toolbar],:has(>[data-pane-toolbar]))]:cursor-grab',
  '[&_:is([data-pane-toolbar],:has(>[data-pane-toolbar]))]:active:cursor-grabbing',
  '[&_:has(>[data-pane-toolbar])]:touch-none [&_:has(>[data-pane-toolbar])]:select-none',
  '[&_[data-pane-toolbar]_:is(button,a,input,[role=button],[tabindex]):not([aria-disabled=true])]:cursor-default',
].join(' ')


/** One message view in the reading pane, laid out as a tile or filling the pane. */
export function MessageSlot({
  rect,
  tiled,
  animate,
  hidden,
  inUse = false,
  ghost = false,
  carry,
  owner,
  onActivate,
  children,
}: {
  rect: Rect | null
  tiled: boolean
  animate: boolean
  hidden: boolean
  /** The message the shortcuts act on, among several: marked like its row in the list. */
  inUse?: boolean
  /** Being carried: a translucent ghost following the pointer. */
  ghost?: boolean
  /** Set while it can be carried by its bar's empty space, as a compose by its title bar. */
  carry?: TileCarry
  owner?: TileOwner
  /** Focus or a press inside: this tile becomes the one in use. */
  onActivate?: (owner: TileOwner) => void
  children: React.ReactNode
}) {
  const ref = useRef<HTMLDivElement>(null)
  const drag = useRef<{
    x: number
    y: number
    moved: boolean
    bar: HTMLElement
    pointerId: number
    // Ends the drag's other exits once the press has become a drag.
    stop: (() => void) | null
  } | null>(null)
  useTileMotion(ref, rect, animate, tiled)
  const activate = onActivate === undefined || owner === undefined ? undefined : () => onActivate(owner)
  return (
    <div
      ref={ref}
      style={
        tiled && rect !== null
          ? {
              position: 'absolute',
              ...rect,
              zIndex: ghost ? 2000 : undefined,
              // A tile along the reading area's top trims its bar by its gap and border, so the
              // bar's line stays level with the list's. A tile lower down keeps the full bar.
              ...(rect.top <= TOP_TILE && !ghost ? { '--tile-bar-trim': `${rect.top + 1}px` } : {}),
            }
          : undefined
      }
      onPointerDownCapture={(event) => {
        // A press on the bar's empty space may be a move, which leaves the address alone;
        // it makes the tile the one in use only if it ends as a click.
        if (carry === undefined || barHandleAt(ref.current, event.target) === null) activate?.()
      }}
      onFocusCapture={activate}
      onPointerDown={(event) => {
        if (carry === undefined || event.button !== 0) return
        const bar = barHandleAt(ref.current, event.target)
        if (bar === null) return
        drag.current = { x: event.clientX, y: event.clientY, moved: false, bar, pointerId: event.pointerId, stop: null }
        bar.setPointerCapture(event.pointerId)
      }}
      onPointerMove={(event) => {
        const start = drag.current
        if (start === null || carry === undefined) return
        if (!start.moved && Math.hypot(event.clientX - start.x, event.clientY - start.y) < DRAG_THRESHOLD) return
        if (!start.moved) {
          start.moved = true
          carry.onStart(start.x, start.y)
          // The open HTML mail's frame would swallow the pointer once it is crossed.
          document.body.classList.add('[&_iframe]:pointer-events-none')
          const cancel = carry.onCancel
          // Esc, the window losing focus or the pointer being taken away puts the tile back.
          start.stop = whileDragging(() => {
            if (drag.current !== start) return
            drag.current = null
            if (start.bar.hasPointerCapture(start.pointerId)) start.bar.releasePointerCapture(start.pointerId)
            document.body.classList.remove('[&_iframe]:pointer-events-none')
            cancel()
          })
        }
        carry.onMove(event.clientX, event.clientY)
      }}
      onPointerUp={(event) => {
        const start = drag.current
        drag.current = null
        if (start === null) return
        // Before releasing the capture: losing it is one of the ways a drag is abandoned.
        start.stop?.()
        if (start.bar.hasPointerCapture(event.pointerId)) start.bar.releasePointerCapture(event.pointerId)
        if (!start.moved) {
          activate?.()
          return
        }
        document.body.classList.remove('[&_iframe]:pointer-events-none')
        carry?.onEnd(event.clientX, event.clientY)
      }}
      onPointerCancel={() => {
        // Taken away before it became a drag: nothing to put back. A drag has its own exit.
        if (drag.current !== null && !drag.current.moved) drag.current = null
      }}
      className={cn(
        'min-h-0 flex-1',
        hidden && 'hidden',
        // Only a tile has a border: a clear one around the full pane would push its bar
        // 1 px below the list's.
        tiled && 'overflow-hidden rounded-lg border',
        inUse && 'border-(--selection-bar)',
        carry !== undefined && GRAB_BAR,
        ghost && 'pointer-events-none border-ring opacity-60 shadow-2xl',
      )}
    >
      {children}
    </div>
  )
}
