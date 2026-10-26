/**
 * One compose session's frame (specs/021 research R9, contracts/ui.md "Windows").
 *
 * On desktop (`mode: 'window'`) composes are tiles in the reading pane, laid out with the
 * open message by `lib/tiling.ts` (App gives each its `tile`): nothing floats or is
 * dragged. Minimise (or a click on the title bar) takes it out of the tiling into a bar
 * along the pane's bottom edge (`bar`); Maximise gives it the whole pane. Esc minimises.
 * `role="dialog"` with `aria-modal="false"`: the mail beside it stays usable.
 *
 * Below 1024 px (`mode: 'pane'`) the same element fills the content area, so compose
 * keeps its state when the width crosses the breakpoint.
 */
import type { ReactNode } from 'react'
import type { Rect } from '@/lib/tiling'
import { Maximize2Icon, Minimize2Icon, MinusIcon, XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'

/** What compose's header needs to act as the title bar. */
export interface ComposeChrome {
  /** Spread on the header row: a click on it (not on a button) minimises. */
  titleBarProps: React.HTMLAttributes<HTMLDivElement>
  /** Minimise, Maximise and Close, in place of the pane's Close. */
  controls: ReactNode
}

export interface ComposeWindowProps {
  mode: 'pane' | 'window'
  /** Below 1024 px only the compose in front shows; the others stay mounted, hidden. */
  hiddenInPane?: boolean
  title: string
  status?: string
  /** Its tile in the pane, while open. */
  tile: Rect | null
  /** Its bar along the pane's bottom edge, while minimised. */
  bar: Rect | null
  minimised: boolean
  maximised: boolean
  zIndex: number
  onFocusWindow: () => void
  onMinimise: () => void
  onRestore: () => void
  onToggleMaximise: () => void
  onClose: () => void
  children: (chrome: ComposeChrome | undefined) => ReactNode
}

/** A minimised compose's bar: its width and height in the pane. */
export const BAR_WIDTH = 240
export const BAR_HEIGHT = 36

export function ComposeWindow({
  mode,
  hiddenInPane = false,
  title,
  status,
  tile,
  bar,
  minimised,
  maximised,
  zIndex,
  onFocusWindow,
  onMinimise,
  onRestore,
  onToggleMaximise,
  onClose,
  children,
}: ComposeWindowProps) {
  const titleBarProps: React.HTMLAttributes<HTMLDivElement> = {
    className: 'cursor-pointer select-none',
    onClick: (event) => {
      if ((event.target as HTMLElement).closest('button, a, input')) return
      onMinimise()
    },
  }

  const controls = (
    <>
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
        hidden={isWindow ? minimised || tile === null : hiddenInPane}
        // A click on an empty part of the window still puts focus in it, so Esc is its.
        tabIndex={isWindow ? -1 : undefined}
        style={isWindow && tile ? { ...tile, zIndex } : undefined}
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
            ? 'absolute flex flex-col overflow-hidden rounded-lg border bg-background outline-none'
            : 'absolute inset-0 flex flex-col bg-background'
        }
      >
        {children(isWindow ? { titleBarProps, controls } : undefined)}
      </div>
      {isWindow && minimised && bar && (
        <div
          style={{ ...bar, zIndex }}
          className="absolute flex items-center gap-1 rounded-lg border bg-background pr-1 pl-3"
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
