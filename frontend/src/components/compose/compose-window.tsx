/**
 * One compose session's frame.
 *
 * On desktop (`mode: 'window'`) composes are tiles in the reading pane, laid out with the
 * open message by `lib/tiling.ts` (App gives each its `tile`): nothing floats or is
 * dragged. Minimise takes it out of the tiling into a bar
 * along the pane's bottom edge (`bar`); Full size gives it the whole pane. Esc minimises.
 * Dragging the title bar carries it out of the layout as a ghost that follows the pointer
 * (App re-tiles the rest and shows where it would land); letting go drops it there, and Esc
 * or losing the pointer puts it back. Ctrl +
 * Alt + an arrow swaps with the neighbouring tile that way.
 * `role="dialog"` with `aria-modal="false"`: the mail beside it stays usable.
 *
 * Below 1024 px (`mode: 'pane'`) the same element fills the content area, so compose
 * keeps its state when the width crosses the breakpoint. On a phone it rises from where it was
 * opened and, on closing, a still copy of it shrinks back there.
 */
import { useEffect, useLayoutEffect, useRef, type ReactNode } from 'react'
import { cn } from '@eigenpost/ui/lib/utils'
import { whileDragging } from '@/lib/drag-cancel'
import { useTileMotion } from '@/hooks/use-tile-motion'
import type { Rect } from '@/lib/tiling'
import { ChevronUpIcon, ExternalLinkIcon, Maximize2Icon, Minimize2Icon, MinusIcon, MoreVerticalIcon, XIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { ActionMenu, type MenuAction } from '@/components/action-menu'
import { useT } from '@/i18n'

/** What compose's header needs to act as the title bar. */
export interface ComposeChrome {
  /** Spread on the header row: a drag swaps tiles. */
  titleBarProps: React.HTMLAttributes<HTMLDivElement>
  /** Open in new window, Minimise, Maximise and Close, in place of the pane's Close. */
  controls: ReactNode
  /** Open in new window, Minimise, Full size or Exit full size, and Close, for the title bar's
   * right-click menu. */
  windowActions: MenuAction[]
}

export interface ComposeWindowProps {
  mode: 'pane' | 'window'
  /** Below 1024 px only the compose in front shows; the others stay mounted, hidden. */
  hiddenInPane?: boolean
  /** A phone's pane: it grows from the floating Compose button's corner (`button`) or from the
   * bottom edge (`bottom`, a Reply in the message's bottom bar), and closes back there. */
  rise?: 'button' | 'bottom'
  title: string
  status?: string
  /** Its tile in the pane, while open. */
  tile: Rect | null
  /** Its bar along the pane's bottom edge, while minimised. */
  bar: Rect | null
  minimised: boolean
  maximised: boolean
  /** Glide into a new tile (off while a split is being resized or it is carried). */
  animate: boolean
  /** Being carried: drawn as a translucent ghost following the pointer. */
  ghost?: boolean
  zIndex: number
  onFocusWindow: () => void
  onMinimise: () => void
  onRestore: () => void
  onToggleMaximise: () => void
  onClose: () => void
  /** Moves this draft into a browser window of its own. */
  onOpenInWindow?: () => void
  /** A title-bar drag began at (x, y), where the button went down, in viewport coordinates. */
  onDragStart: (x: number, y: number) => void
  /** A title-bar drag is under the pointer at (x, y), in viewport coordinates. */
  onDragMove: (x: number, y: number) => void
  /** The drag ended at (x, y): swap with the tile there. */
  onDragEnd: (x: number, y: number) => void
  /** The drag was abandoned (Esc, the window losing focus, the pointer taken away): drop nothing. */
  onDragCancel: () => void
  /** Ctrl + Alt + an arrow: swap with the neighbouring tile that way. */
  onSwapToward: (direction: 'left' | 'right' | 'up' | 'down') => void
  children: (chrome: ComposeChrome | undefined) => ReactNode
}

/** How far the pointer moves before a press on the title bar is a drag, not a click. */
const DRAG_THRESHOLD = 4
const ARROWS: Record<string, 'left' | 'right' | 'up' | 'down'> = {
  ArrowLeft: 'left',
  ArrowRight: 'right',
  ArrowUp: 'up',
  ArrowDown: 'down',
}

/** Below this header width the window buttons fold into More (Close stays out). The header is
 * the `compose-bar` container (compose-view). Matched on the header, not the viewport,
 * because three tiles side by side make a narrow header on a wide screen. */
const FOLDED = '@max-xs/compose-bar:hidden'
const FOLDED_MORE = 'hidden @max-xs/compose-bar:inline-flex'

/** A minimised compose's bar: its width and height in the pane. 44 px tall, so its
 * restore button's 44 px touch target fits inside it. */
export const BAR_WIDTH = 240
export const BAR_HEIGHT = 44

/** Where a phone's compose grows from: the centre of the floating Compose button (1rem from the
 * corner, 3.5rem across), or the middle of the bottom edge. */
const RISE_ORIGIN = {
  button: 'origin-[calc(100%-2.75rem)_calc(100%-2.75rem)] rtl:origin-[2.75rem_calc(100%-2.75rem)]',
  bottom: 'origin-bottom',
}

/** What a closing compose shrinks to, as it grows from. */
const CLOSED = { scale: '0.5', opacity: '0' }

/** Plays the close of a phone's compose that has just left the page: a still, inert copy of it,
 * taken while it was on screen, shrinks back to where it rose from and goes. The compose itself
 * is gone at once, so nothing waits on this. */
function playClose(copy: HTMLElement, rect: DOMRect, origin: string) {
  copy.removeAttribute('id')
  for (const element of copy.querySelectorAll('[id]')) element.removeAttribute('id')
  copy.removeAttribute('data-compose')
  copy.setAttribute('aria-hidden', 'true')
  copy.inert = true
  // Only the classes that draw it; its own motion and placement are set here.
  copy.className = 'motion-fade flex flex-col overflow-hidden bg-background'
  Object.assign(copy.style, {
    position: 'fixed',
    top: `${rect.top}px`,
    left: `${rect.left}px`,
    width: `${rect.width}px`,
    height: `${rect.height}px`,
    margin: '0',
    zIndex: '50',
    pointerEvents: 'none',
    transformOrigin: origin,
    transition: 'scale var(--motion-base) var(--motion-ease), opacity var(--motion-base) var(--motion-ease)',
  })
  document.body.append(copy)
  // The first frame is drawn where the compose was, so the change below transitions.
  copy.getBoundingClientRect()
  Object.assign(copy.style, CLOSED)
  window.setTimeout(() => copy.remove(), 250)
}

export function ComposeWindow({
  mode,
  hiddenInPane = false,
  rise,
  title,
  status,
  tile,
  bar,
  minimised,
  maximised,
  animate,
  ghost = false,
  zIndex,
  onFocusWindow,
  onMinimise,
  onRestore,
  onToggleMaximise,
  onClose,
  onOpenInWindow,
  onDragStart,
  onDragMove,
  onDragEnd,
  onDragCancel,
  onSwapToward,
  children,
}: ComposeWindowProps) {
  const t = useT()
  const drag = useRef<{
    x: number
    y: number
    moved: boolean
    bar: HTMLElement
    pointerId: number
    // Ends the drag's other exits once the press has become a drag.
    stop: (() => void) | null
  } | null>(null)
  const root = useRef<HTMLDivElement>(null)
  useTileMotion(root, mode === 'window' && !minimised ? tile : null, animate)

  // Whether the close plays, as of the last render: the cleanup below runs after it.
  const risesRef = useRef(false)
  useEffect(() => {
    risesRef.current = mode === 'pane' && rise !== undefined
  })
  useLayoutEffect(() => {
    const node = root.current
    return () => {
      // Taken now, while the compose is still on the page; played only if it really left
      // (a development remount puts it straight back) and no other compose took its place.
      if (node === null || !risesRef.current || node.hidden || !node.isConnected) return
      const rect = node.getBoundingClientRect()
      // Not laid out (nothing on screen to shrink back).
      if (rect.width === 0 || rect.height === 0) return
      const origin = window.getComputedStyle(node).transformOrigin
      const copy = node.cloneNode(true)
      if (!(copy instanceof HTMLElement)) return
      queueMicrotask(() => {
        if (node.isConnected || document.querySelector('[data-compose]:not([hidden])') !== null) return
        playClose(copy, rect, origin)
      })
    }
  }, [])

  const titleBarProps: React.HTMLAttributes<HTMLDivElement> = {
    className: maximised ? 'select-none' : 'cursor-grab touch-none select-none active:cursor-grabbing',
    onPointerDown: (event) => {
      if (maximised || event.button !== 0 || (event.target as HTMLElement).closest('button, a, input')) return
      drag.current = {
        x: event.clientX,
        y: event.clientY,
        moved: false,
        bar: event.currentTarget,
        pointerId: event.pointerId,
        stop: null,
      }
      event.currentTarget.setPointerCapture(event.pointerId)
    },
    onPointerMove: (event) => {
      const start = drag.current
      if (start === null) return
      if (!start.moved && Math.hypot(event.clientX - start.x, event.clientY - start.y) < DRAG_THRESHOLD) return
      if (!start.moved) {
        start.moved = true
        onDragStart(start.x, start.y)
        // The open HTML mail's frame would swallow the pointer once it is crossed.
        document.body.classList.add('[&_iframe]:pointer-events-none')
        // Esc, the window losing focus or the pointer being taken away puts the tile
        // back where it was. Esc is taken before the window's own Esc, so it doesn't
        // also minimise.
        start.stop = whileDragging(() => {
          if (drag.current !== start) return
          drag.current = null
          if (start.bar.hasPointerCapture(start.pointerId)) start.bar.releasePointerCapture(start.pointerId)
          document.body.classList.remove('[&_iframe]:pointer-events-none')
          onDragCancel()
        })
      }
      onDragMove(event.clientX, event.clientY)
    },
    onPointerUp: (event) => {
      const start = drag.current
      drag.current = null
      if (start === null) return
      // Before releasing the capture: losing it is one of the ways a drag is abandoned.
      start.stop?.()
      event.currentTarget.releasePointerCapture(event.pointerId)
      if (!start.moved) return
      document.body.classList.remove('[&_iframe]:pointer-events-none')
      onDragEnd(event.clientX, event.clientY)
    },
  }

  const openInWindowLabel = t('reading.actions.openInWindow')
  const moreLabel = t('reading.actions.more')
  const foldedActions: MenuAction[] = [
    ...(onOpenInWindow
      ? [{ id: 'openInWindow', label: openInWindowLabel, icon: <ExternalLinkIcon className="rtl:-scale-x-100" />, run: onOpenInWindow }]
      : []),
    { id: 'minimise', label: t('compose.window.minimise'), icon: <MinusIcon />, run: onMinimise },
    maximised
      ? { id: 'exitFullSize', label: t('compose.window.exitFullSize'), icon: <Minimize2Icon />, run: onToggleMaximise }
      : { id: 'fullSize', label: t('compose.window.fullSize'), icon: <Maximize2Icon />, run: onToggleMaximise },
  ]
  const controls = (
    <>
      {onOpenInWindow && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={openInWindowLabel}
                onClick={onOpenInWindow}
                className={cn('text-muted-foreground hover:text-foreground', FOLDED)}
              />
            }
          >
            <ExternalLinkIcon className="rtl:-scale-x-100" />
          </TooltipTrigger>
          <TooltipContent>{openInWindowLabel}</TooltipContent>
        </Tooltip>
      )}
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={t('compose.window.minimise')}
        onClick={onMinimise}
        className={cn('text-muted-foreground hover:text-foreground', FOLDED)}
      >
        <MinusIcon />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={maximised ? t('compose.window.exitFullSize') : t('compose.window.fullSize')}
        onClick={onToggleMaximise}
        className={cn('text-muted-foreground hover:text-foreground', FOLDED)}
      >
        {maximised ? <Minimize2Icon /> : <Maximize2Icon />}
      </Button>
      <DropdownMenu>
        <Tooltip>
          <TooltipTrigger
            render={
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={moreLabel}
                    className={cn('text-muted-foreground hover:text-foreground', FOLDED_MORE)}
                  />
                }
              />
            }
          >
            <MoreVerticalIcon />
          </TooltipTrigger>
          <TooltipContent>{moreLabel}</TooltipContent>
        </Tooltip>
        <DropdownMenuContent align="end" className="w-auto">
          {foldedActions.map((action) => (
            <DropdownMenuItem key={action.id} onClick={action.run}>
              {action.icon}
              {action.label}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={t('common.close')}
        onClick={onClose}
        className="text-muted-foreground hover:text-foreground"
      >
        <XIcon />
      </Button>
    </>
  )

  const windowActions: MenuAction[] = [
    ...foldedActions,
    { id: 'close', label: t('common.close'), icon: <XIcon />, run: onClose },
  ]

  // One element shape in both modes, so the compose inside never remounts when the
  // width crosses 1024 px.
  const isWindow = mode === 'window'

  return (
    <>
      <div
        ref={root}
        role={isWindow ? 'dialog' : undefined}
        aria-modal={isWindow ? 'false' : undefined}
        aria-label={isWindow ? title : undefined}
        // Escape closes compose even from its fields below 1024 px (useGlobalShortcuts);
        // a window handles its own Escape (minimise) and single keys don't leave it.
        data-compose=""
        data-compose-window={isWindow ? '' : undefined}
        hidden={isWindow ? minimised || tile === null : hiddenInPane}
        // A click on an empty part of the window still puts focus in it, so Esc is its.
        tabIndex={isWindow ? -1 : undefined}
        style={isWindow && tile ? { ...tile, zIndex } : undefined}
        onPointerDownCapture={isWindow ? onFocusWindow : undefined}
        onFocusCapture={isWindow ? onFocusWindow : undefined}
        onKeyDown={(event) => {
          if (!isWindow) return
          // Ctrl + Alt + an arrow swaps this tile with its neighbour that way.
          if (event.ctrlKey && event.altKey && !event.shiftKey && !event.metaKey && event.key in ARROWS) {
            event.preventDefault()
            onSwapToward(ARROWS[event.key])
            return
          }
          // Esc minimises. Keys from a dialog or menu portalled out of the window are
          // theirs, and so is Esc in a field whose own popup is open (suggestions).
          if (event.key !== 'Escape') return
          const target = event.target as HTMLElement
          if (!event.currentTarget.contains(target) || target.getAttribute('aria-expanded') === 'true') return
          event.preventDefault()
          event.stopPropagation()
          onMinimise()
        }}
        className={
          isWindow
            ? cn(
                // The tile being written in carries the ring: that's where Esc,
                // Ctrl/⌘ + Enter and Ctrl + Alt + arrows act.
                'absolute flex flex-col overflow-hidden rounded-lg border bg-background outline-none focus-within:border-ring',
                ghost && 'pointer-events-none border-ring opacity-60 shadow-2xl',
              )
            : cn(
                'absolute inset-0 flex flex-col bg-background',
                // Grows in as it first shows; with less motion, only the fade is left.
                rise !== undefined &&
                  'motion-fade transition-[scale,opacity] duration-(--motion-slow) ease-motion starting:scale-50 starting:opacity-0',
                rise !== undefined && RISE_ORIGIN[rise],
              )
        }
      >
        {children(isWindow ? { titleBarProps, controls, windowActions } : undefined)}
      </div>
      {isWindow && minimised && bar && (
        <ActionMenu
          groups={[
            [
              { id: 'expand', label: t('compose.window.expand'), icon: <ChevronUpIcon />, run: onRestore },
              { id: 'close', label: t('common.close'), icon: <XIcon />, run: onClose },
            ],
          ]}
        >
        <div
          style={{ ...bar, zIndex }}
          className="absolute flex items-center gap-1 rounded-lg border bg-background pe-1 ps-3"
        >
          <button
            type="button"
            onClick={onRestore}
            className="flex min-w-0 flex-1 items-baseline gap-2 rounded-md py-1 text-start text-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
          >
            <span dir="auto" className="truncate">{title}</span>
            {status && <span className="shrink-0 text-xs font-normal text-muted-foreground">{status}</span>}
          </button>
          <Button type="button" variant="ghost" size="icon-sm" aria-label={t('compose.window.closeNamed', { title })} onClick={onClose}>
            <XIcon />
          </Button>
        </div>
        </ActionMenu>
      )}
    </>
  )
}
