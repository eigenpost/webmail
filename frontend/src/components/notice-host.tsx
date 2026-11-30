import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import {
  DEFAULT_NOTICE_MS,
  isPersistent,
  NoticeTargetContext,
  NotifyContext,
  replaces,
  UndoKeyContext,
  type NoticeSlotMessage,
  type Notify,
  type UndoableMove,
  type UndoKey,
} from '@/context/notify-context'
import { usePreference } from '@/hooks/use-preference'
import { t, useT } from '@/i18n'
import { cn } from '@imapio/ui/lib/utils'

/**
 * Holds the one bottom message and draws it. Mount once above
 * the routes.
 *
 * Where it draws: a layout that wants the message centred on its own main area renders
 * `<NoticeSlot />` inside it (the mailbox does, inside `SidebarInset`), and the message is
 * portalled there, positioned absolutely against that area. With no slot mounted (Settings,
 * Account detail, login) it is fixed to the bottom centre of the viewport, which is those
 * full-width screens' main area. Out of flow either way, so nothing shifts.
 */
export function NotifyProvider({ children }: { children: ReactNode }) {
  const [shown, setShown] = useState<NoticeSlotMessage | null>(null)
  const [target, setTarget] = useState<HTMLElement | null>(null)
  const lastId = useRef(0)
  // The message shown, for the Z shortcut, and the ids whose action already ran (an
  // action runs once, from its button or from Z).
  const shownRef = useRef<NoticeSlotMessage | null>(null)
  // During commit, so a message on screen is always one Z can act on.
  useLayoutEffect(() => {
    shownRef.current = shown
  }, [shown])
  const ran = useRef(new Set<number>())
  // Screens handling Z right now (the mail screen).
  const [undoKeyScreens, setUndoKeyScreens] = useState(0)
  // The message whose action is running (an Undo waiting on the server).
  const [busyId, setBusyId] = useState<number | null>(null)
  // Moves in flight, oldest first: Z waits for the latest one's reply.
  const inFlight = useRef<{ undoRequested: boolean }[]>([])

  const close = useCallback((id: number) => {
    setShown((current) => (current?.id === id ? null : current))
  }, [])

  /** Runs `message`'s action once. One that returns a promise keeps the message, busy,
   * until it settles: it closes on success; a failure reports itself. */
  const runAction = useCallback(
    (message: NoticeSlotMessage) => {
      if (!message.action || ran.current.has(message.id)) return
      ran.current.add(message.id)
      const result = message.action.onAction()
      if (!(result instanceof Promise)) {
        close(message.id)
        return
      }
      setBusyId(message.id)
      result
        .then(
          () => close(message.id),
          (err: unknown) => {
            // Not settled: the button works again.
            console.error('Notice action failed', err)
            ran.current.delete(message.id)
          },
        )
        .finally(() => setBusyId((current) => (current === message.id ? null : current)))
    },
    [close],
  )

  const undoKey = useMemo<UndoKey>(
    () => ({
      undoCurrent: () => {
        const pending = inFlight.current.findLast((move) => !move.undoRequested)
        if (pending) {
          pending.undoRequested = true
          return true
        }
        const message = shownRef.current
        if (message?.action?.label !== t('notices.undo') || ran.current.has(message.id)) return false
        runAction(message)
        return true
      },
      startUndoable: () => {
        const entry = { undoRequested: false }
        inFlight.current.push(entry)
        const move: UndoableMove = {
          get undoRequested() {
            return entry.undoRequested
          },
          done: () => {
            inFlight.current = inFlight.current.filter((candidate) => candidate !== entry)
          },
        }
        return move
      },
      registerUndoKey: () => {
        setUndoKeyScreens((count) => count + 1)
        return () => setUndoKeyScreens((count) => count - 1)
      },
    }),
    [runAction],
  )

  const notify = useCallback<Notify>(
    (input) => {
      lastId.current += 1
      const next: NoticeSlotMessage = {
        id: lastId.current,
        tone: input.tone,
        text: input.text,
        action: input.action,
        duration: input.duration ?? DEFAULT_NOTICE_MS,
        persistent: input.persistent ?? false,
        startedAt: input.startedAt ?? Date.now(),
      }
      setShown((current) => (replaces(current, next) ? next : current))
      if (input.runNow) runAction(next)
      return () => close(next.id)
    },
    [close, runAction],
  )

  const host = shown && (
    <NoticeHost
      key={shown.id}
      message={shown}
      onClose={close}
      onAction={runAction}
      busy={busyId === shown.id}
      undoKeyShown={undoKeyScreens > 0}
      fixed={target === null}
    />
  )

  return (
    <NotifyContext value={notify}>
      <UndoKeyContext value={undoKey}>
        <NoticeTargetContext value={setTarget}>
          {children}
          {target === null ? host : createPortal(host, target)}
        </NoticeTargetContext>
      </UndoKeyContext>
    </NotifyContext>
  )
}

/**
 * Marks a layout's main area as where the bottom message goes. Render it inside a
 * `relative` container that does not scroll (e.g. `SidebarInset`). It adds no box of its
 * own, so the message is positioned against that container.
 */
export function NoticeSlot() {
  const setTarget = useContext(NoticeTargetContext)
  if (setTarget === null) {
    throw new Error('NoticeSlot must be used within a NotifyProvider')
  }
  return <div ref={setTarget} data-slot="notice-slot" className="contents" />
}

/**
 * One message, keyed by its id, so a replaced message's timer and action go with it.
 * Success/neutral hide after `duration`; the time left is kept while hovered or while
 * focus is inside. Below 768 px the inset is the full width: 16 px margins. A layout lifts it
 * by setting `--notice-bottom` on the slot's container (the mailbox does while compose fills
 * the content area, so Attach files stays uncovered).
 * The tints are translucent, so the message sits on an opaque `bg-background` card.
 */
function NoticeHost({
  message,
  onClose,
  onAction,
  busy,
  undoKeyShown,
  fixed,
}: {
  message: NoticeSlotMessage
  onClose: (id: number) => void
  onAction: (message: NoticeSlotMessage) => void
  /** Its action is running: the button waits, and the message stays. */
  busy: boolean
  /** A screen handles Z: an Undo button shows the key (fine pointers, shortcuts on). */
  undoKeyShown: boolean
  fixed: boolean
}) {
  const { id, tone, text, action } = message
  const [hovered, setHovered] = useState(false)
  const [focused, setFocused] = useState(false)
  const remaining = useRef(message.duration)
  const shortcuts = usePreference('shortcuts')
  const translate = useT()
  const showsKey = undoKeyShown && shortcuts && action?.label === translate('notices.undo')
  const timed = !isPersistent(tone) && !message.persistent
  const paused = hovered || focused || busy

  useEffect(() => {
    if (!timed || paused) return
    const started = Date.now()
    const timer = setTimeout(() => onClose(id), Math.max(0, remaining.current))
    return () => {
      clearTimeout(timer)
      remaining.current -= Date.now() - started
    }
  }, [timed, paused, onClose, id])

  // Above the reading area's tiles (z 40 and up) and their split handles (900), so an open compose
  // never hides a message; below a tile being carried (2000).
  return (
    <div
      className={cn(
        'pointer-events-none inset-x-0 bottom-[calc(var(--notice-bottom,0px)+1rem)] z-[1500] flex justify-center px-4',
        fixed ? 'fixed' : 'absolute',
      )}
    >
      <div
        className="pointer-events-auto w-full max-w-120 rounded-lg bg-background shadow-lg ring-1 ring-foreground/5"
        onMouseEnter={() => setHovered(true)}
        onMouseLeave={() => setHovered(false)}
        onFocus={() => setFocused(true)}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false)
        }}
      >
        {/* The notice's own layout drops the action to a second line in a narrow container. Here
            its row is always the wide one: on a phone the message stays one line with Undo at its
            end, and long text wraps before it. A finger's 44 px button sets the height there, so
            the padding around it shrinks. */}
        <Notice
          tone={tone}
          onClose={() => onClose(id)}
          className="border pointer-coarse:py-0.5 [&>div]:flex [&>div>div:first-child]:flex-1 [&_[data-slot=notice-action]]:shrink-0"
          action={
            action && (
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => onAction(message)}
                disabled={busy}
                aria-busy={busy || undefined}
                aria-keyshortcuts={showsKey ? 'z' : undefined}
              >
                {action.label}
                {showsKey && (
                  <kbd aria-hidden="true" className="font-sans text-xs text-muted-foreground pointer-coarse:hidden">
                    Z
                  </kbd>
                )}
              </Button>
            )
          }
        >
          {text}
        </Notice>
      </div>
    </div>
  )
}
