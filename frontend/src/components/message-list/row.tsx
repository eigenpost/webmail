/** One message row, shared by the normal folder list and search results. */
import type React from 'react'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import {
  ArchiveIcon,
  BellOffIcon,
  CheckIcon,
  FlagIcon,
  FlagOffIcon,
  ForwardIcon,
  MailIcon,
  MailOpenIcon,
  PaperclipIcon,
  ReplyIcon,
  Trash2Icon,
} from 'lucide-react'
import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox'
import { Button } from '@eigenpost/ui/components/button'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { MadeByTag } from '@/components/made-by-tag'
import { Checkbox } from '@eigenpost/ui/components/checkbox'
import { useClock } from '@/hooks/use-clock'
import { useTimePassed } from '@/hooks/use-time-passed'
import { usePreference } from '@/hooks/use-preference'
import { formatSendTime } from '@eigenpost/i18n/format-date'
import { formatRowDate } from '@/lib/row-date'
import { formatAddressName, formatInitials } from '@/lib/format-address'
import type { EnvelopeAddress, MessageSummary, ScheduledItem } from '@eigenpost/api/types'
import { decodeEncodedWords } from '@/lib/mime'
import type { SwipeAction } from '@/lib/preferences'
import { cn } from '@eigenpost/ui/lib/utils'
import { dragsWith } from '@/lib/drag'
import { useT, type Translate } from '@/i18n'
import { formatMessages } from '@/lib/format-count'
import { readsAsSending } from '@/lib/schedule-times'
import type { ConversationInfo } from './list-state'
import type { RowMotion } from './row-motion'
import type { RowMenuAction } from './types'
import { MUTED, hasKeyword } from '@/lib/keywords'

/** A touch held this long ticks the row. */
const LONG_PRESS_MS = 500
/** Moving further than this before then cancels the long press. */
const LONG_PRESS_SLOP_PX = 10
/** A swipe is horizontal once it moves this far sideways before moving
 * this far up or down; otherwise the list scrolls. */
const SWIPE_LOCK_PX = 10
/** A swipe past this share of the row's width runs its action on release. */
const SWIPE_COMMIT_RATIO = 0.3
/** A row carried off by a swipe whose action left it in the list comes back after this. */
const CARRY_SETTLE_MS = 600
/** A state icon that changes pops in. */
const POP = 'animate-in zoom-in-85 duration-(--motion-fast) ease-motion'

/** What a swipe to one side does: the preference's action and how to run it. */
export interface RowSwipe {
  action: Exclude<SwipeAction, 'none'>
  run: () => void
}

export interface MessageRowProps {
  /** `rowKey(rowFolder, message.uid)`. */
  rowKey: string
  message: MessageSummary
  /** Set on a conversation row: its people, count and states lead; `message`
   * is its latest member. */
  conversation?: ConversationInfo
  /** Every connected mailbox's address, lower-cased: shown as `me` among the people. */
  ownAddresses?: string[]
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
  /** A touch swipe to the left/right; `null` = no swipe that side. */
  swipeLeft?: RowSwipe | null
  swipeRight?: RowSwipe | null
  /** What the row's hover buttons and right-click menu offer. */
  actions: RowMenuAction[]
  /** Offered instead when this row is ticked. */
  selectionActions: RowMenuAction[]
  onOpenMenu: (x: number, y: number, actions: RowMenuAction[]) => void
  /** A mouse or pen drag of the row began: onto a folder in the sidebar. */
  onDragStart?: (event: React.DragEvent<HTMLLIElement>) => void
  onDragEnd?: () => void
  /** Set in the Scheduled folder: the row shows when it goes out instead of its date. */
  schedule?: ScheduledItem
  /** The row names who the message goes to rather than who it's from. */
  showsRecipients?: boolean
  /** Leaving: drawn while it collapses, out of reach. Entering: opening up with a tint. */
  motion?: RowMotion
  /** A sideways swipe of this row started (`true`) or ended. */
  onSwipeActive?: (active: boolean) => void
}

const HOVER_ACTIONS: RowMenuAction['id'][] = ['read', 'archive', 'delete']


/** Shared row markup for both the normal accumulated folder list and rendered
 * `SearchResult`s — every action handler acts on `rowFolder`, so the right mailbox is
 * used regardless of which list produced the row. */
export function MessageRow({
  rowKey,
  message,
  conversation,
  ownAddresses,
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
  swipeLeft = null,
  swipeRight = null,
  actions,
  selectionActions,
  onOpenMenu,
  onDragStart,
  onDragEnd,
  schedule,
  showsRecipients = false,
  motion = null,
  onSwipeActive,
}: MessageRowProps) {
  const t = useT()
  const [hovered, setHovered] = useState(false)
  const hoverActions = hovered && selectionSize === 0 ? actions.filter((a) => HOVER_ACTIONS.includes(a.id)) : []
  const clock = useClock()
  const senderPictures = usePreference('senderPictures')
  const previewLine = usePreference('previewLine')
  const isUnread = showsReadState && (conversation ? conversation.unread : !message.flags.includes('\\Seen'))
  const isFlagged = conversation ? conversation.flagged : message.flags.includes('\\Flagged')
  const hasAttachments = conversation ? conversation.hasAttachments : message.hasAttachments
  const flags = message.flags.map((flag) => flag.toLowerCase())
  const isAnswered = flags.includes('\\answered')
  // Eigenpost sets `$Forwarded`; other clients use either keyword.
  const isForwarded = flags.includes('$forwarded') || flags.includes('forwarded')
  const isMuted = conversation ? conversation.muted : hasKeyword(flags, MUTED)
  const recipients = showsRecipients && !conversation ? recipientsOf(message) : null
  // Who the row is about, for its initials: the sender, or the first recipient.
  const person = recipients ? recipients[0] : message.envelope.from[0]
  // No name (or a blank one) → the address.
  const from = conversation
    ? participantsLabel(conversation.participants, ownAddresses ?? [], t)
    : recipients
      ? recipients.map(addressLabel).join(', ') || t('list.row.noRecipients')
      : (person && addressLabel(person)) || t('list.row.unknownSender')
  const notSent = schedule?.state === 'failed'
  const sendTimePassed = useTimePassed(schedule?.sendAt)
  const dateLabel = notSent
    ? t('list.row.notSent')
    : schedule
      ? readsAsSending(schedule.state, sendTimePassed)
        ? t('list.row.sending')
        : formatSendTime(schedule.sendAt, new Date(), undefined, clock)
      : message.envelope.date
        ? formatRowDate(message.envelope.date, clock)
        : ''
  const subjectLabel = message.envelope.subject || t('list.row.noSubject')
  // The unread dot pops when it changes, not when the row first shows.
  const [unreadSeen, setUnreadSeen] = useState({ unread: isUnread, changes: 0 })
  if (unreadSeen.unread !== isUnread) setUnreadSeen({ unread: isUnread, changes: unreadSeen.changes + 1 })

  // Long press to select on touch: a held touch ticks the row and the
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

  // Swipes: touch only, never while rows are ticked. The row follows the
  // finger by transform only; the action's icon shows behind it. Archive and Delete carry the
  // row off the way it was swiped, then it collapses; Read and Flag snap it back.
  const swipeEnabled = selectionSize === 0 && (swipeLeft !== null || swipeRight !== null)
  const liRef = useRef<HTMLLIElement>(null)
  const slideRef = useRef<HTMLDivElement>(null)
  const swipe = useRef<{
    x: number
    y: number
    width: number
    horizontal: boolean
    side: 'left' | 'right'
    run: (() => void) | null
    removes: boolean
  } | null>(null)
  // Which swipe shows behind the row, and whether letting go now runs it.
  const [swipeShown, setSwipeShown] = useState<{ side: 'left' | 'right'; armed: boolean } | null>(null)
  // The row was carried off by a swipe and waits to leave the list.
  const [carried, setCarried] = useState(false)
  // A row back from leaving (Undo while it collapsed) is no longer carried off.
  const [motionBefore, setMotionBefore] = useState(motion)
  if (motionBefore !== motion) {
    setMotionBefore(motion)
    if (motionBefore === 'leaving' && carried) {
      setCarried(false)
      setSwipeShown(null)
    }
  }
  // When the action kept the row (it failed, or the row stays in this list), it comes back.
  useEffect(() => {
    if (!carried || motion === 'leaving') return
    const timer = window.setTimeout(() => {
      setCarried(false)
      setSwipeShown(null)
    }, CARRY_SETTLE_MS)
    return () => window.clearTimeout(timer)
  }, [carried, motion])
  const wasCarried = useRef(false)
  useLayoutEffect(() => {
    const slide = slideRef.current
    if (wasCarried.current && !carried && slide) {
      slide.style.transition = ''
      slide.style.transform = ''
    }
    wasCarried.current = carried
  }, [carried])
  // A leaving row can't keep focus: it goes to <body>, and the list moves it on to the next row.
  useLayoutEffect(() => {
    const active = document.activeElement
    if (motion === 'leaving' && active instanceof HTMLElement && liRef.current?.contains(active)) active.blur()
  }, [motion])

  function slideTo(px: number, animate: boolean) {
    const slide = slideRef.current
    if (!slide) return
    // The class's transition animates the snap back; a drag follows the finger at once.
    slide.style.transition = animate ? '' : 'none'
    slide.style.transform = px === 0 ? '' : `translateX(${px}px)`
  }

  function carryOff(side: 'left' | 'right') {
    const slide = slideRef.current
    if (!slide) return
    slide.style.transition = 'transform var(--motion-fast) var(--motion-ease)'
    slide.style.transform = `translateX(${side === 'left' ? '-100%' : '100%'})`
    setCarried(true)
  }

  function endSwipe(commit: boolean) {
    const current = swipe.current
    swipe.current = null
    if (!current?.horizontal) return
    onSwipeActive?.(false)
    const run = commit ? current.run : null
    if (run !== null && current.removes) {
      carryOff(current.side)
    } else {
      slideTo(0, true)
      setSwipeShown(null)
    }
    run?.()
  }

  function handleSwipeMove(event: React.PointerEvent<HTMLButtonElement>) {
    const current = swipe.current
    if (!current) return
    const dx = event.clientX - current.x
    const dy = event.clientY - current.y
    if (!current.horizontal) {
      // Vertical first: the list scrolls and this is no swipe.
      if (Math.abs(dy) >= SWIPE_LOCK_PX && Math.abs(dx) < SWIPE_LOCK_PX) {
        swipe.current = null
        return
      }
      if (Math.abs(dx) < SWIPE_LOCK_PX) return
      current.horizontal = true
      cancelPress()
      suppressClick.current = true
      onSwipeActive?.(true)
    }
    const side = dx < 0 ? 'left' : 'right'
    const target = side === 'left' ? swipeLeft : swipeRight
    const armed = target !== null && Math.abs(dx) >= current.width * SWIPE_COMMIT_RATIO
    current.side = side
    current.run = armed ? target.run : null
    current.removes = target !== null && (target.action === 'archive' || target.action === 'delete')
    slideTo(target === null ? 0 : dx, false)
    setSwipeShown((shown) =>
      target === null
        ? null
        : shown?.side === side && shown.armed === armed
          ? shown
          : { side, armed },
    )
  }

  function handlePointerDown(event: React.PointerEvent<HTMLButtonElement>) {
    lastPointerType.current = event.pointerType
    // Only a mouse or pen drags the row; touch keeps long press for selecting.
    if (liRef.current) liRef.current.draggable = onDragStart !== undefined && dragsWith(event.pointerType)
    suppressClick.current = false
    cancelPress()
    swipe.current = null
    if (swipeEnabled && event.pointerType === 'touch' && event.isPrimary) {
      const width = liRef.current?.getBoundingClientRect().width ?? 0
      swipe.current = { x: event.clientX, y: event.clientY, width, horizontal: false, side: 'left', run: null, removes: false }
    }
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
    handleSwipeMove(event)
    const current = press.current
    if (!current) return
    if (Math.hypot(event.clientX - current.x, event.clientY - current.y) > LONG_PRESS_SLOP_PX) cancelPress()
  }

  const toggleFromCheckbox = (_checked: boolean, eventDetails: CheckboxPrimitive.Root.ChangeEventDetails) =>
    onToggleSelected(
      rowFolder,
      message.uid,
      'shiftKey' in eventDetails.event && eventDetails.event.shiftKey === true,
    )
  const checkboxLabel = recipients
    ? t('list.row.selectMessageTo', { to: from, subject: subjectLabel })
    : t(conversation && conversation.count > 1 ? 'list.row.selectConversation' : 'list.row.selectMessage', {
        from,
        subject: subjectLabel,
      })

  function handleClick(event: React.MouseEvent<HTMLButtonElement>) {
    if (suppressClick.current) {
      suppressClick.current = false
      return
    }
    // Shift opens the row in a window of its own; Shift on the tick box is what extends a selection.
    const inWindow = event.shiftKey ? actions.find((action) => action.id === 'openWindow') : undefined
    if (inWindow) {
      inWindow.run()
      return
    }
    const byTouch = event.detail > 0 && lastPointerType.current !== 'mouse'
    if (byTouch && selectionSize > 0) {
      onToggleSelected(rowFolder, message.uid, false)
      return
    }
    onSelectMessage(message, rowFolder)
  }

  const shownSwipe = swipeShown === null ? null : swipeShown.side === 'left' ? swipeLeft : swipeRight

  return (
    <li
      ref={liRef}
      className={cn(
        // The row's height eases between none and all of it through the grid row, so nothing
        // is measured; without motion it simply changes.
        'group grid grid-cols-1 overflow-hidden transition-[grid-template-rows] duration-(--motion-base) ease-motion pointer-coarse:select-none pointer-coarse:[-webkit-touch-callout:none]',
        motion === 'leaving' ? 'grid-rows-[0fr]' : 'grid-rows-[1fr]',
        motion === 'entering' && 'starting:grid-rows-[0fr]',
        // A swiped row is carried off first, then collapses.
        motion === 'leaving' && carried && 'delay-(--motion-fast) reduced-motion:delay-0',
      )}
      // Still drawn while it collapses, but no longer part of the list.
      inert={motion === 'leaving'}
      data-row-key={rowKey}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onContextMenu={(event) => {
        // A touch long press selects the row instead. A ticked row offers what the selection
        // bar does, for every ticked message.
        if (window.matchMedia?.('(pointer: coarse)').matches) return
        const offered = isChecked ? selectionActions : actions
        if (offered.length === 0) return
        event.preventDefault()
        onOpenMenu(event.clientX, event.clientY, offered)
      }}
    >
      <div className="relative min-h-0">
      {swipeShown !== null && shownSwipe !== null && (
        <div
          aria-hidden="true"
          className={cn(
            'absolute inset-0 flex items-center px-6 transition-colors',
            // A swipe is physical (it follows the finger), so its icon shows on the side the
            // row uncovers whichever way the page reads.
            swipeShown.side === 'left' ? 'justify-end rtl:justify-start' : 'justify-start rtl:justify-end',
            // Armed, it says what letting go does: red only when that deletes. Background-coloured
            // icons, since both fills are dark in light mode and light in dark mode.
            !swipeShown.armed
              ? 'bg-muted text-muted-foreground'
              : shownSwipe.action === 'delete'
                ? 'bg-destructive text-background'
                : 'bg-muted-foreground text-background',
          )}
        >
          <SwipeIcon
            action={shownSwipe.action}
            unread={conversation ? conversation.unread : !message.flags.includes('\\Seen')}
            flagged={isFlagged}
          />
        </div>
      )}
      {/* What a swipe moves: the card, on an opaque layer over the swipe's icon. */}
      <div ref={slideRef} className="relative bg-background transition-transform">
      {motion === 'entering' && (
        // A row back in the list, or new mail, is marked for a moment.
        <span
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-selection opacity-0 motion-fade transition-opacity duration-600 ease-out starting:opacity-100"
        />
      )}
      {hoverActions.length > 0 && (
        <div className="absolute top-1.5 end-2 z-10 flex items-center gap-0.5 rounded-md bg-card p-0.5 shadow-sm ring-1 ring-border pointer-coarse:hidden">
          {hoverActions.map((action) =>
            action.unavailableReason !== undefined ? (
              <Unavailable key={action.id} reason={action.unavailableReason}>
                <Button type="button" variant="ghost" size="icon-xs" tabIndex={-1} aria-label={action.label}>
                  {action.icon}
                </Button>
              </Unavailable>
            ) : (
              <Button
                key={action.id}
                type="button"
                variant="ghost"
                size="icon-xs"
                tabIndex={-1}
                title={action.label}
                aria-label={action.label}
                className={cn(action.destructive && 'hover:text-destructive')}
                onClick={(event) => {
                  event.stopPropagation()
                  action.run()
                }}
              >
                {action.icon}
              </Button>
            ),
          )}
        </div>
      )}
      {/* The card: checkbox, avatar, and text all live inside this one highlighted
          container, so hover/selected background covers the whole row rather than
          stopping short of the checkbox — previously the checkbox sat outside the
          card's own hover background as a visually disconnected sibling. */}
      <div
        className={cn(
          // Compact: two lines, no snippet, tighter padding; about 48 px. `relative`: the
          // open button's hit area below stretches over all of it.
          'relative flex items-start gap-2 px-2 py-2 transition-colors compact:py-1',
          // Keyboard focus: a quiet 1 px outline inside the row, only for
          // :focus-visible and never on the open row, whose own style already marks it
          // (a key pressed after a click would otherwise outline the clicked row).
          !isSelected && 'outline-ring has-[>button:focus-visible]:outline-1 has-[>button:focus-visible]:-outline-offset-1',
          // One open style: `selection` plus its bar on the leading edge. Hover is
          // lighter than that, unread lighter still. A ticked row takes a `primary` tint
          // (the checkbox's own colour) over any of these; open and ticked keeps the bar.
          isSelected && 'shadow-[inset_3px_0_0_var(--selection-bar)] rtl:shadow-[inset_-3px_0_0_var(--selection-bar)]',
          isChecked
            ? 'bg-primary/8 hover:bg-primary/12 dark:bg-primary/20 dark:hover:bg-primary/25'
            : isSelected
              ? 'bg-selection'
              : cn('hover:bg-muted/60', isUnread && 'bg-muted/35'),
        )}
      >
        {/* The avatar doubles as the row's select control. Hovering the
            avatar itself (not the row) turns it into the checkbox: the circle squares and
            the initials fade, so moving the mouse down the list changes nothing and no
            row flickers. Ticked rows, and every row while any are ticked (selection
            mode), show the checkbox square: a check, or empty. On touch the square keeps
            the initials; a tap on it ticks. */}
        {senderPictures ? (
          <CheckboxPrimitive.Root
            checked={isChecked}
            onCheckedChange={toggleFromCheckbox}
            aria-label={checkboxLabel}
            // Skipped by sequential Tab navigation on purpose — every row would
            // otherwise add its own checkbox as a second Tab stop, undermining the
            // one-stop-per-row roving tabindex on the button below. Still fully
            // operable: a click/tap works regardless of tabIndex, and the X shortcut
            // (global, `App.tsx`, through the list's `rowAction`) toggles the focused
            // row's own selection without ever needing to reach the checkbox directly.
            tabIndex={-1}
            // `size-8` never changes. On a coarse pointer an invisible `before:` square
            // 10px out on every side makes the tap target 52px.
            className={cn(
              'group/avatar relative z-10 flex size-8 shrink-0 items-center justify-center text-sm font-medium outline-none transition-[border-radius,background-color,color] pointer-coarse:before:absolute pointer-coarse:before:-inset-2.5 after:absolute after:inset-0 after:border after:transition-[border-radius] after:mix-blend-darken focus-visible:ring-2 focus-visible:ring-ring dark:after:mix-blend-lighten',
              isChecked || selectionSize > 0
                ? 'rounded-lg after:rounded-lg'
                : 'rounded-full after:rounded-full pointer-fine:hover:rounded-lg pointer-fine:hover:after:rounded-lg any-pointer-coarse:rounded-lg any-pointer-coarse:after:rounded-lg',
              isChecked
                ? 'bg-primary text-primary-foreground after:border-border'
                : 'bg-muted text-muted-foreground after:border-border',
            )}
          >
            {isChecked ? (
              <CheckIcon className="size-3.5" />
            ) : (
              <span
                className={cn(
                  'transition-opacity',
                  // In selection mode unticked rows show the empty checkbox square (the
                  // open row keeps its initials); otherwise only hovering the
                  // avatar itself does.
                  selectionSize > 0 && !isSelected ? 'opacity-0' : 'pointer-fine:group-hover/avatar:opacity-0',
                )}
              >
                {formatInitials((person && formatAddressName(person).trim()) || from)}
              </span>
            )}
          </CheckboxPrimitive.Root>
        ) : (
          // Sender pictures off: a plain checkbox in the first line's
          // height. Fine pointers show it on hover or focus; coarse pointers tick by
          // long press and show it in selection mode.
          <span
            className={cn(
              'relative z-10 flex h-5 shrink-0 items-center px-1',
              !isChecked &&
                selectionSize === 0 &&
                'opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 pointer-coarse:hidden',
            )}
          >
            <Checkbox
              checked={isChecked}
              onCheckedChange={toggleFromCheckbox}
              aria-label={checkboxLabel}
              // Not a Tab stop, like the avatar: "x" toggles the focused row.
              tabIndex={-1}
            />
          </span>
        )}
        <button
          type="button"
          ref={(el) => registerButton(rowKey, motion === 'leaving' ? null : el)}
          // Roving tabindex (Alex/Sam personas: no keyboard list navigation existed
          // at all) — exactly one row is a normal Tab stop at a time; ArrowUp/Down/
          // Home/End move both `activeRowKey` and real focus together, see
          // `handleRowKeyDown` in `list.tsx`.
          tabIndex={isActive ? 0 : -1}
          data-row-open=""
          onFocus={() => onFocusRow(rowKey)}
          onKeyDown={onKeyDown}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={() => {
            cancelPress()
            endSwipe(true)
          }}
          onPointerCancel={() => {
            cancelPress()
            endSwipe(false)
          }}
          onPointerLeave={cancelPress}
          // The browser's own long-press menu would cover the tick.
          onContextMenu={(event) => {
            if (lastPointerType.current !== 'mouse') event.preventDefault()
          }}
          onClick={handleClick}
          aria-current={isSelected ? 'true' : undefined}
          className={cn(
            // The whole row opens the message, padding included: an invisible layer over
            // the card takes the clicks the drawn row suggests. The avatar sits above it.
            "flex min-w-0 flex-1 items-start gap-2 text-start text-sm outline-none after:absolute after:inset-0 after:content-['']",
            // The browser keeps vertical scrolling; sideways moves come here as a swipe.
            swipeEnabled && 'pointer-coarse:touch-pan-y',
          )}
        >
          <span className="flex min-w-0 flex-1 flex-col gap-0.5 compact:gap-0">
            {/* Sender above subject (not below it) — matches every mail client's
                own convention for "who is this from" being the first thing read. */}
            <span className="flex w-full items-center gap-1.5">
              {isUnread && (
                <span
                  key={unreadSeen.changes}
                  role="img"
                  aria-label={t('list.row.unread')}
                  className={cn('inline-block size-2 shrink-0 rounded-full bg-brand-text', unreadSeen.changes > 0 && POP)}
                />
              )}
              {/* The count sits right after the names: they truncate, it stays. */}
              <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
                <span
                  title={from}
                  dir="auto"
                  className={cn('bidi-start min-w-0 truncate text-foreground', isUnread ? 'font-semibold' : 'font-normal')}
                >
                  {from}
                </span>
                {conversation && conversation.count > 1 && (
                  <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                    <span aria-hidden>{conversation.count}</span>
                    <span className="sr-only">{formatMessages(conversation.count)}</span>
                  </span>
                )}
              </span>
              {folderLabel && (
                <span className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground">
                  {folderLabel}
                </span>
              )}
              {hasAttachments && (
                <PaperclipIcon
                  className="size-3.5 shrink-0 text-muted-foreground"
                  aria-label={t('list.row.hasAttachments')}
                />
              )}
              {isAnswered && (
                <ReplyIcon role="img" aria-label={t('list.row.answered')} className="size-3.5 shrink-0 text-muted-foreground rtl:-scale-x-100" />
              )}
              {isForwarded && (
                <ForwardIcon role="img" aria-label={t('list.row.forwarded')} className="size-3.5 shrink-0 text-muted-foreground rtl:-scale-x-100" />
              )}
              {isMuted && (
                <BellOffIcon role="img" aria-label={t('list.row.muted')} className="size-3.5 shrink-0 text-muted-foreground" />
              )}
              {dateLabel && (
                // Under the hover buttons: hidden, so it never shows through them.
                <span
                  className={cn(
                    'shrink-0 text-xs tabular-nums',
                    notSent ? 'text-destructive/80' : 'text-muted-foreground',
                    hoverActions.length > 0 && 'invisible',
                  )}
                >
                  {dateLabel}
                </span>
              )}
            </span>
            <span className="flex w-full min-w-0 items-center gap-1.5">
              <span
                title={subjectLabel}
                dir="auto"
                className={cn('bidi-start min-w-0 flex-1 truncate', isUnread ? 'font-semibold text-foreground' : 'text-muted-foreground')}
              >
                {subjectLabel}
              </span>
              {message.madeBy && <MadeByTag name={message.madeBy.name} />}
            </span>
            {!previewLine ? null : message.previewPending ? (
              // The preview is on its way (previews come after the rows): hold its
              // line so the row does not grow when it arrives.
              <span aria-hidden="true" data-testid="preview-pending" className="my-0.5 h-3 w-2/3 rounded-sm bg-muted" />
            ) : (
              message.snippet && (
                <span dir="auto" className="bidi-start w-full min-w-0 truncate text-xs text-muted-foreground">{message.snippet}</span>
              )
            )}
          </span>
        </button>
      </div>
      </div>
      </div>
    </li>
  )
}

/** A conversation's people: first names, else addresses,
 * the person's own addresses as `me` and last. */
/** An address as a row names it: its display name, or the address when the name is blank. */
function addressLabel(address: EnvelopeAddress): string {
  return formatAddressName(address).trim() || address.email
}

/** Who a message goes to: To, else Cc, for one that names only Cc recipients. */
function recipientsOf(message: MessageSummary): EnvelopeAddress[] {
  return message.envelope.to.length > 0 ? message.envelope.to : (message.envelope.cc ?? [])
}

function participantsLabel(
  participants: ConversationInfo['participants'],
  ownAddresses: string[],
  t: Translate,
): string {
  const own = new Set(ownAddresses)
  const others: string[] = []
  let includesMe = false
  for (const participant of participants) {
    if (own.has(participant.address.trim().toLowerCase())) {
      includesMe = true
      continue
    }
    const name = participant.name ? decodeEncodedWords(participant.name).trim() : ''
    others.push(name ? name.split(/\s+/)[0].replace(/[,;]$/, '') : participant.address)
  }
  if (includesMe) others.push(t('list.row.me'))
  return others.join(', ') || t('list.row.unknownSender')
}

/** The icon behind a swiped row: what letting go will do. */
function SwipeIcon({ action, unread, flagged }: { action: RowSwipe['action']; unread: boolean; flagged: boolean }) {
  const className = 'size-5'
  switch (action) {
    case 'archive':
      return <ArchiveIcon className={className} />
    case 'delete':
      return <Trash2Icon className={className} />
    case 'read':
      return unread ? <MailOpenIcon className={className} /> : <MailIcon className={className} />
    case 'flag':
      return flagged ? <FlagOffIcon className={className} /> : <FlagIcon className={className} />
  }
}
