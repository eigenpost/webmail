/**
 * One compose session's frame (specs/021 research R9, contracts/ui.md "Windows").
 *
 * On desktop (`mode: 'window'`) it is a window over the mail: 560 × 520 px, starting at
 * the bottom right and staggered 32 px per session. The title bar drags it, kept inside
 * the screen (also when the window resizes). Move takes the arrow keys (16 px, Shift 64).
 * Minimise leaves a 280 px bar along the bottom edge; Maximise fills 90% of the viewport.
 * Esc minimises. `role="dialog"` with `aria-modal="false"`: the mail stays usable.
 *
 * Below 1024 px (`mode: 'pane'`) the same element fills the content area, so compose
 * keeps its state when the width crosses the breakpoint.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Maximize2Icon, Minimize2Icon, MinusIcon, MoveIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export interface WindowPosition {
  x: number
  y: number
}

/** What compose's header needs to act as the title bar. */
export interface ComposeChrome {
  /** Spread on the header row: it drags the window. */
  titleBarProps: React.HTMLAttributes<HTMLDivElement>
  /** Minimise, Maximise, Move and Close, in place of the pane's Close. */
  controls: ReactNode
}

export interface ComposeWindowProps {
  mode: 'pane' | 'window'
  /** Below 1024 px only the compose in front shows; the others stay mounted, hidden. */
  hiddenInPane?: boolean
  title: string
  status?: string
  /** Place among open windows, for the starting offset. */
  index: number
  /** Place among minimised bars, from the right edge. */
  barIndex: number
  minimised: boolean
  maximised: boolean
  /** Null until moved: the default bottom-right place. */
  position: WindowPosition | null
  zIndex: number
  onFocusWindow: () => void
  onMinimise: () => void
  onRestore: () => void
  onToggleMaximise: () => void
  onMove: (position: WindowPosition) => void
  onClose: () => void
  children: (chrome: ComposeChrome | undefined) => ReactNode
}

const WIDTH = 560
const HEIGHT = 520
const EDGE = 24
const STAGGER = 32
const TITLE_BAR = 48
const BAR_WIDTH = 280
const STEP = 16
const BIG_STEP = 64

/** The viewport's size, kept current. */
function useViewport() {
  const [size, setSize] = useState(() => ({ w: window.innerWidth, h: window.innerHeight }))
  useEffect(() => {
    const onResize = () => setSize({ w: window.innerWidth, h: window.innerHeight })
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])
  return size
}

export function ComposeWindow({
  mode,
  hiddenInPane = false,
  title,
  status,
  index,
  barIndex,
  minimised,
  maximised,
  position,
  zIndex,
  onFocusWindow,
  onMinimise,
  onRestore,
  onToggleMaximise,
  onMove,
  onClose,
  children,
}: ComposeWindowProps) {
  const viewport = useViewport()
  const [moving, setMoving] = useState(false)
  const drag = useRef<{ dx: number; dy: number } | null>(null)

  const width = Math.min(WIDTH, viewport.w - 2 * 8)
  const height = Math.min(HEIGHT, viewport.h - 2 * 8)
  /** The window's place: the stored one (or the default), kept inside the viewport so
   * the whole title bar shows. The stored place is kept as it was. */
  function clamp(p: WindowPosition): WindowPosition {
    return {
      x: Math.min(Math.max(p.x, 0), Math.max(viewport.w - width, 0)),
      y: Math.min(Math.max(p.y, 0), Math.max(viewport.h - TITLE_BAR, 0)),
    }
  }
  const place = clamp(
    position ?? { x: viewport.w - width - EDGE - index * STAGGER, y: viewport.h - height - EDGE },
  )

  function moveBy(dx: number, dy: number) {
    onMove(clamp({ x: place.x + dx, y: place.y + dy }))
  }

  const titleBarProps: React.HTMLAttributes<HTMLDivElement> = {
    className: cn(!maximised && 'cursor-move touch-none select-none'),
    onPointerDown: (event) => {
      if (maximised || event.button !== 0) return
      if ((event.target as HTMLElement).closest('button, input, a, [role="status"]')) return
      drag.current = { dx: event.clientX - place.x, dy: event.clientY - place.y }
      event.currentTarget.setPointerCapture(event.pointerId)
      // The open HTML mail's frame would swallow the pointer once it is crossed.
      document.body.classList.add('[&_iframe]:pointer-events-none')
    },
    onPointerMove: (event) => {
      if (drag.current === null) return
      onMove(clamp({ x: event.clientX - drag.current.dx, y: event.clientY - drag.current.dy }))
    },
    onPointerUp: (event) => {
      if (drag.current === null) return
      drag.current = null
      event.currentTarget.releasePointerCapture(event.pointerId)
      document.body.classList.remove('[&_iframe]:pointer-events-none')
    },
  }

  const controls = (
    <>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label="Move"
        aria-pressed={moving}
        disabled={maximised}
        onClick={() => setMoving((on) => !on)}
        onBlur={() => setMoving(false)}
        onKeyDown={(event) => {
          if (!moving) return
          const step = event.shiftKey ? BIG_STEP : STEP
          const moves: Record<string, [number, number]> = {
            ArrowLeft: [-step, 0],
            ArrowRight: [step, 0],
            ArrowUp: [0, -step],
            ArrowDown: [0, step],
          }
          if (event.key in moves) {
            event.preventDefault()
            moveBy(...moves[event.key])
          } else if (event.key === 'Escape' || event.key === 'Enter') {
            event.preventDefault()
            event.stopPropagation()
            setMoving(false)
          }
        }}
        className="text-muted-foreground hover:text-foreground"
      >
        <MoveIcon />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label="Minimise"
        onClick={onMinimise}
        className="text-muted-foreground hover:text-foreground"
      >
        <MinusIcon />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={maximised ? 'Restore' : 'Maximise'}
        onClick={onToggleMaximise}
        className="text-muted-foreground hover:text-foreground"
      >
        {maximised ? <Minimize2Icon /> : <Maximize2Icon />}
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label="Close"
        onClick={onClose}
        className="text-muted-foreground hover:text-foreground"
      >
        <XIcon />
      </Button>
    </>
  )

  // One element shape in both modes, so the compose inside never remounts when the
  // width crosses 1024 px.
  const isWindow = mode === 'window'
  const box = maximised
    ? { left: viewport.w * 0.05, top: viewport.h * 0.05, width: viewport.w * 0.9, height: viewport.h * 0.9 }
    : { left: place.x, top: place.y, width, height }

  return (
    <>
      <div
        role={isWindow ? 'dialog' : undefined}
        aria-modal={isWindow ? 'false' : undefined}
        aria-label={isWindow ? title : undefined}
        // Escape closes compose even from its fields below 1024 px (useGlobalShortcuts);
        // a window handles its own Escape (minimise) and single keys don't leave it.
        data-compose=""
        data-compose-window={isWindow ? '' : undefined}
        hidden={isWindow ? minimised : hiddenInPane}
        // A click on an empty part of the window still puts focus in it, so Esc is its.
        tabIndex={isWindow ? -1 : undefined}
        style={isWindow ? { ...box, zIndex } : undefined}
        onPointerDownCapture={isWindow ? onFocusWindow : undefined}
        onFocusCapture={isWindow ? onFocusWindow : undefined}
        onKeyDown={(event) => {
          // Esc minimises. Keys from a dialog or menu portalled out of the window are
          // theirs, and so is Esc in a field whose own popup is open (suggestions).
          if (!isWindow || event.key !== 'Escape') return
          const target = event.target as HTMLElement
          if (!event.currentTarget.contains(target) || target.getAttribute('aria-expanded') === 'true') return
          event.preventDefault()
          event.stopPropagation()
          onMinimise()
        }}
        className={
          isWindow
            ? 'fixed flex flex-col overflow-hidden rounded-xl border bg-background shadow-2xl outline-none'
            : 'absolute inset-0 flex flex-col bg-background'
        }
      >
        {children(isWindow ? { titleBarProps, controls } : undefined)}
      </div>
      {isWindow && minimised && (
        <div
          style={{ right: EDGE + barIndex * (BAR_WIDTH + 8), width: BAR_WIDTH, zIndex }}
          className="fixed bottom-0 flex items-center gap-1 rounded-t-lg border border-b-0 bg-background py-1 pr-1 pl-3 shadow-lg"
        >
          <button
            type="button"
            onClick={onRestore}
            className="flex min-w-0 flex-1 items-baseline gap-2 rounded-md py-1 text-left text-sm font-medium outline-none focus-visible:ring-3 focus-visible:ring-ring pointer-coarse:min-h-11"
          >
            <span className="truncate">{title}</span>
            {status && <span className="shrink-0 text-xs font-normal text-muted-foreground">{status}</span>}
          </button>
          <Button type="button" variant="ghost" size="icon-sm" aria-label={`Close ${title}`} onClick={onClose}>
            <XIcon />
          </Button>
        </div>
      )}
    </>
  )
}
