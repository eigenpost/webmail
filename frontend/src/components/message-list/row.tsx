/** One message row, shared by the normal folder list and search results. */
import type React from 'react'
import { useEffect, useRef } from 'react'
import { CheckIcon, ForwardIcon, PaperclipIcon, ReplyIcon } from 'lucide-react'
import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox'
import { formatCompactTimestamp } from '@/lib/format-date'
import { formatAddressName, formatInitials } from '@/lib/format-address'
import type { MessageSummary } from '@/lib/api-types'
import { cn } from '@/lib/utils'

/** A touch held this long ticks the row (spec 019 R8). */
const LONG_PRESS_MS = 500
/** Moving further than this before then cancels the long press. */
const LONG_PRESS_SLOP_PX = 10

export interface MessageRowProps {
  /** `rowKey(rowFolder, message.uid)`. */
  rowKey: string
  message: MessageSummary
  /** The folder this particular message actually lives in (always `folder` for a
   * normal row, but the result's own folder for a search row, which can differ). */
  rowFolder: string
  /** False in Sent and Drafts: the row always renders as read. */
  showsReadState: boolean
  /** When provided, renders a small badge naming the source folder (only meaningful
   * for an all-folders search). */
  folderLabel: string | undefined
  /** This row is the open message. */
  isSelected: boolean
  /** This row's checkbox is checked. */
  isChecked: boolean
  /** Number of checked rows across the list (bulk mode when above zero). */
  selectionSize: number
  /** This row's button is the roving-tabindex target. */
  isActive: boolean
  onToggleSelected: (rowFolder: string, uid: number, shiftKey: boolean) => void
  registerButton: (rowKey: string, el: HTMLButtonElement | null) => void
  onFocusRow: (rowKey: string) => void
  onKeyDown: (event: React.KeyboardEvent<HTMLButtonElement>) => void
  onSelectMessage: (message: MessageSummary, folder: string) => void
}

/** Shared row markup for both the normal accumulated folder list and rendered
 * `SearchResult`s — every action handler acts on `rowFolder`, so the right mailbox is
 * used regardless of which list produced the row. */
export function MessageRow({
  rowKey,
  message,
  rowFolder,
  showsReadState,
  folderLabel,
  isSelected,
  isChecked,
  selectionSize,
  isActive,
  onToggleSelected,
  registerButton,
  onFocusRow,
  onKeyDown,
  onSelectMessage,
}: MessageRowProps) {
  const isUnread = showsReadState && !message.flags.includes('\\Seen')
  const flags = message.flags.map((flag) => flag.toLowerCase())
  const isAnswered = flags.includes('\\answered')
  // Imapio sets `$Forwarded`; other clients use either keyword (spec 018 R6).
  const isForwarded = flags.includes('$forwarded') || flags.includes('forwarded')
  const sender = message.envelope.from[0]
  // No name (or a blank one) → the address.
  const from = (sender && (formatAddressName(sender).trim() || sender.email)) || '(unknown sender)'
  const dateLabel = message.envelope.date ? formatCompactTimestamp(message.envelope.date) : ''
  const subjectLabel = message.envelope.subject || '(no subject)'
  // Distinct from the transient hover-revealed square: this row is the one the
  // toolbar will act on with nothing checked (`findOpenMessage`), so it gets its
  // own persistent ring rather than looking identical to "just hovering,
  // unchecked" — critique finding: reflexively hitting Delete while believing
  // nothing is "selected" could otherwise delete the open message unintentionally.
  // Moot once bulk mode has its own selection, since the toolbar then acts on the
  // checked set instead.
  const armedViaOpen = isSelected && selectionSize === 0 && !isChecked

  // Long press to select on touch (spec 019 R8): a held touch ticks the row and the
  // click that follows it is dropped; while anything is ticked, a tap toggles instead
  // of opening. The mouse keeps click-to-open; keyboard activation (`detail === 0`)
  // always opens.
  const press = useRef<{ timer: number; x: number; y: number; cancelOnScroll: () => void } | null>(null)
  const lastPointerType = useRef<string>('mouse')
  const suppressClick = useRef(false)
  function cancelPress() {
    const current = press.current
    if (!current) return
    press.current = null
    window.clearTimeout(current.timer)
    document.removeEventListener('scroll', current.cancelOnScroll, true)
  }
  useEffect(() => cancelPress, [])

  function handlePointerDown(event: React.PointerEvent<HTMLButtonElement>) {
    lastPointerType.current = event.pointerType
    suppressClick.current = false
    cancelPress()
    if (event.pointerType === 'mouse' || !event.isPrimary) return
    const cancelOnScroll = () => cancelPress()
    document.addEventListener('scroll', cancelOnScroll, { capture: true, passive: true })
    const timer = window.setTimeout(() => {
      cancelPress()
      suppressClick.current = true
      if (!isChecked) onToggleSelected(rowFolder, message.uid, false)
      navigator.vibrate?.(10)
    }, LONG_PRESS_MS)
    press.current = { timer, x: event.clientX, y: event.clientY, cancelOnScroll }
  }

  function handlePointerMove(event: React.PointerEvent<HTMLButtonElement>) {
    const current = press.current
    if (!current) return
    if (Math.hypot(event.clientX - current.x, event.clientY - current.y) > LONG_PRESS_SLOP_PX) cancelPress()
  }

  function handleClick(event: React.MouseEvent<HTMLButtonElement>) {
    if (suppressClick.current) {
      suppressClick.current = false
      return
    }
    const byTouch = event.detail > 0 && lastPointerType.current !== 'mouse'
    if (byTouch && selectionSize > 0) {
      onToggleSelected(rowFolder, message.uid, false)
      return
    }
    onSelectMessage(message, rowFolder)
  }

  return (
    <li
      className="group pointer-coarse:select-none pointer-coarse:[-webkit-touch-callout:none]"
      data-row-key={rowKey}
    >
      {/* The card: checkbox, avatar, and text all live inside this one highlighted
          container, so hover/selected background covers the whole row rather than
          stopping short of the checkbox — previously the checkbox sat outside the
          card's own hover background as a visually disconnected sibling. */}
      <div
        className={cn(
          'flex items-start gap-2 px-2 py-2 transition-colors',
          // Three states, all neutral: unread a faint tint, hover a full `muted`, the
          // open row `muted` plus a foreground bar on its leading edge.
          isSelected
            ? 'bg-muted shadow-[inset_3px_0_0_var(--foreground)]'
            : cn('hover:bg-muted', isUnread && 'bg-muted/50'),
        )}
      >
        {/* The avatar doubles as the row's select control (Superhuman/Gmail's own
            "hover the avatar to select" pattern) instead of a separate small
            checkbox competing for the same slot: it's the avatar's own circle
            with initials by default, morphing into a smaller, letter-free square
            — the universal "this is a checkbox now" shape — on hover/focus, so
            the shape change itself is the affordance rather than a second
            overlaid glyph. On touch (no hover) it stays a square that keeps the
            initials (spec 019 R8). A checked row keeps the square and shows a solid
            checkmark in the initials' place. `isSelected` (this row is the open
            message) and `selectionSize > 0` (bulk mode already active) both keep
            it squared off without needing to hover first, same reveal rule the
            old standalone checkbox used. */}
        <CheckboxPrimitive.Root
          checked={isChecked}
          onCheckedChange={(_checked, eventDetails) =>
            onToggleSelected(
              rowFolder,
              message.uid,
              'shiftKey' in eventDetails.event && eventDetails.event.shiftKey === true,
            )
          }
          aria-label={`Select message from ${from}: ${subjectLabel}`}
          // Skipped by sequential Tab navigation on purpose — every row would
          // otherwise add its own checkbox as a second Tab stop, undermining the
          // one-stop-per-row roving tabindex on the button below. Still fully
          // operable: a click/tap works regardless of tabIndex, and the "x"
          // keyboard shortcut (`handleRowKeyDown` in `list.tsx`) toggles the focused
          // row's own selection without ever needing to reach the checkbox directly.
          tabIndex={-1}
          // `size-8` never changes — shrinking is a `group-hover`/`group-focus-
          // within`-only transform, deliberately NOT triggered by `any-pointer-
          // coarse` (touch) or by the persistent checked/bulk/armed states, so a
          // touch device's real tap target never drops below the resting size.
          // On a coarse pointer an invisible `before:` square 10px out on every side
          // makes the tap target 52px (45.5px while shrunk by focus), spec 015 FR-007.
          className={cn(
            'relative flex size-8 shrink-0 items-center justify-center text-sm font-medium outline-none transition-[border-radius,transform,background-color,color,box-shadow] pointer-coarse:before:absolute pointer-coarse:before:-inset-2.5 after:absolute after:inset-0 after:border after:transition-[border-radius] after:mix-blend-darken focus-visible:ring-3 focus-visible:ring-ring dark:after:mix-blend-lighten',
            isChecked || selectionSize > 0 || isSelected
              ? 'rounded-lg after:rounded-lg'
              : 'rounded-full after:rounded-full group-hover:rounded-lg group-hover:after:rounded-lg group-focus-within:rounded-lg group-focus-within:after:rounded-lg any-pointer-coarse:rounded-lg any-pointer-coarse:after:rounded-lg',
            'group-hover:scale-[0.875] group-focus-within:scale-[0.875]',
            isChecked
              ? 'bg-primary text-primary-foreground after:border-border'
              : armedViaOpen
                ? 'bg-muted text-muted-foreground ring-2 ring-primary/50 after:border-primary'
                : 'bg-muted text-muted-foreground after:border-border',
          )}
        >
          {isChecked ? (
            <CheckIcon className="size-3.5" />
          ) : (
            <span
              className={cn(
                'transition-opacity',
                // The open row keeps its initials: its square shape marks it. In bulk
                // mode unticked rows show the empty checkbox square.
                isSelected
                  ? undefined
                  : selectionSize > 0
                    ? 'opacity-0'
                    : 'group-hover:opacity-0 group-focus-within:opacity-0',
              )}
            >
              {formatInitials(from)}
            </span>
          )}
        </CheckboxPrimitive.Root>
        <button
          type="button"
          ref={(el) => registerButton(rowKey, el)}
          // Roving tabindex (Alex/Sam personas: no keyboard list navigation existed
          // at all) — exactly one row is a normal Tab stop at a time; ArrowUp/Down/
          // Home/End move both `activeRowKey` and real focus together, see
          // `handleRowKeyDown` in `list.tsx`.
          tabIndex={isActive ? 0 : -1}
          onFocus={() => onFocusRow(rowKey)}
          onKeyDown={onKeyDown}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={cancelPress}
          onPointerCancel={cancelPress}
          onPointerLeave={cancelPress}
          // The browser's own long-press menu would cover the tick.
          onContextMenu={(event) => {
            if (lastPointerType.current !== 'mouse') event.preventDefault()
          }}
          onClick={handleClick}
          aria-current={isSelected ? 'true' : undefined}
          className="flex min-w-0 flex-1 items-start gap-2 text-left text-sm"
        >
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            {/* Sender above subject (not below it) — matches every mail client's
                own convention for "who is this from" being the first thing read. */}
            <span className="flex w-full items-center gap-1.5">
              {isUnread && (
                <span
                  role="img"
                  aria-label="Unread"
                  className="inline-block size-2 shrink-0 rounded-full bg-foreground"
                />
              )}
              <span
                title={from}
                className={cn('min-w-0 flex-1 truncate text-foreground', isUnread ? 'font-semibold' : 'font-normal')}
              >
                {from}
              </span>
              {folderLabel && (
                <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground">
                  {folderLabel}
                </span>
              )}
              {message.hasAttachments && (
                <PaperclipIcon
                  className="size-3.5 shrink-0 text-muted-foreground"
                  aria-label="Has attachments"
                />
              )}
              {isAnswered && (
                <ReplyIcon role="img" aria-label="Answered" className="size-3.5 shrink-0 text-muted-foreground" />
              )}
              {isForwarded && (
                <ForwardIcon role="img" aria-label="Forwarded" className="size-3.5 shrink-0 text-muted-foreground" />
              )}
              {dateLabel && <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{dateLabel}</span>}
            </span>
            <span
              title={subjectLabel}
              className={cn('w-full min-w-0 truncate', isUnread ? 'font-semibold text-foreground' : 'text-muted-foreground')}
            >
              {subjectLabel}
            </span>
            {message.previewPending ? (
              // The preview is on its way (deferred previews, specs/010): hold its
              // line so the row does not grow when it arrives.
              <span aria-hidden="true" data-testid="preview-pending" className="my-0.5 h-3 w-2/3 rounded-sm bg-muted" />
            ) : (
              message.snippet && (
                <span className="w-full min-w-0 truncate text-xs text-muted-foreground">{message.snippet}</span>
              )
            )}
          </span>
        </button>
      </div>
    </li>
  )
}
