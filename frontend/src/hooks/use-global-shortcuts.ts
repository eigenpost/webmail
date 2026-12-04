import { useEffect, useEffectEvent } from 'react'
import { usePreference } from '@/hooks/use-preference'

/** The mail screens' keyboard shortcuts. An action left undefined is
 * unavailable, and its key does nothing (`onReply` etc. without an open message). */
export interface GlobalShortcutHandlers {
  /** `c` */
  onCompose?: () => void
  /** Shift + `c`: a new message in a window of its own */
  onComposeInNewWindow?: () => void
  /** `r` */
  onReply?: () => void
  /** `a` */
  onReplyAll?: () => void
  /** `f` */
  onForward?: () => void
  /** `e`: archive the open message, else the focused row */
  onArchive?: () => void
  /** `#`: delete the open message, else the focused row */
  onDelete?: () => void
  /** `u`: mark the open message (else the focused row) unread or read */
  onToggleRead?: () => void
  /** `x`: tick the open message's row (else the focused row) */
  onToggleSelect?: () => void
  /** `!`: Spam (Not spam in Spam) for the open message, else the focused row */
  onSpam?: () => void
  /** `m`: Mute or Unmute the ticked conversations, else the open one, else the focused row */
  onToggleMute?: () => void
  /** `z`: the bottom message's Undo */
  onUndo?: () => void
  /** `/` (Shift allowed where the layout needs it) */
  onFocusSearch?: () => void
  /** Shift + `F` */
  onOpenFilters?: () => void
  /** Shift + `/` */
  onShowShortcuts?: () => void
  /** `j`: the next message. `held` while the key repeats. */
  onNextMessage?: (held: boolean) => void
  /** `k`: the previous message. `held` while the key repeats. */
  onPreviousMessage?: (held: boolean) => void
  /** `n`: the next message of the open conversation */
  onNextInConversation?: () => void
  /** `p`: the previous message of the open conversation */
  onPreviousInConversation?: () => void
  /** `o`: opens or folds that message */
  onToggleMessage?: () => void
  /** `]`: shows or hides the right sheet */
  onToggleSheet?: () => void
  /** Escape: close the topmost thing (compose, then the open message). Works with the
   * shortcuts preference off, and inside compose's fields. */
  onEscape?: () => void
}

const TEXT_FIELD = 'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="combobox"]'
// Only overlays that are open: one animating closed (`data-closed`, `data-ending-style`)
// or kept mounted while hidden no longer takes keys.
// A desktop compose window (`aria-modal="false"`) is not one: the mail behind
// it keeps its keys.
const OPEN_OVERLAY = ['dialog', 'alertdialog', 'menu', 'listbox']
  .map((role) => `[role="${role}"]:not([aria-modal="false"]):not([data-closed]):not([data-ending-style]):not([hidden])`)
  .join(', ')
/** Single keys pressed inside a compose window are the window's (its buttons, toolbar). */
const COMPOSE_WINDOW = '[data-compose-window]'
/** Where Escape still closes while typing. */
const COMPOSE = '[data-compose]'

function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || target.closest(TEXT_FIELD) !== null)
}

/** Whether a document-level shortcut should leave `event` alone: a modifier is held,
 * it is composing, something already handled it (the list's row keys, the compose
 * dock), the user is typing, or a dialog or menu was open when the key went down. */
function ignored(event: KeyboardEvent, overlayOpen: boolean): boolean {
  if (event.defaultPrevented || event.isComposing) return true
  if (event.ctrlKey || event.metaKey || event.altKey) return true
  if (isTyping(event.target)) return true
  if (event.target instanceof HTMLElement && event.target.closest(COMPOSE_WINDOW) !== null) return true
  return overlayOpen
}

/** Listens on the document while mounted; mount it only on the mail screens. Single
 * keys do nothing while the shortcuts preference is off; Escape still
 * closes. */
export function useGlobalShortcuts(handlers: GlobalShortcutHandlers) {
  const enabled = usePreference('shortcuts')
  // Whether a dialog or menu was open as the key went down, read before any handler
  // (a menu's own Escape) could start closing it, so one Escape closes one layer.
  const onKeyDownCapture = useEffectEvent((event: KeyboardEvent) => {
    overlayOpenAtKeyDown.set(event, document.querySelector(OPEN_OVERLAY) !== null)
  })
  const onKeyDown = useEffectEvent((event: KeyboardEvent) => {
    const overlayOpen = overlayOpenAtKeyDown.get(event) ?? document.querySelector(OPEN_OVERLAY) !== null
    if (event.key === 'Escape') {
      if (event.defaultPrevented || event.isComposing || overlayOpen) return
      if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return
      const target = event.target
      if (isTyping(target) && !(target instanceof HTMLElement && target.closest(COMPOSE) !== null)) return
      if (!handlers.onEscape) return
      event.preventDefault()
      handlers.onEscape()
      return
    }
    if (!enabled || ignored(event, overlayOpen)) return
    // J and K move while held; every other key acts once per press.
    if (event.key === 'j' || event.key === 'k') {
      const step = event.key === 'j' ? handlers.onNextMessage : handlers.onPreviousMessage
      if (!step) return
      event.preventDefault()
      step(event.repeat)
      return
    }
    if (event.repeat) return
    // Shift + `/` by physical key, so it works on any layout; `?` covers layouts where it
    // sits elsewhere.
    const showShortcuts = (event.code === 'Slash' && event.shiftKey) || event.key === '?'
    const action = showShortcuts ? handlers.onShowShortcuts : letterAction(handlers, event.key, event.shiftKey)
    if (!action) return
    // `/` would otherwise be typed into the field it focuses (or start Find in Firefox).
    event.preventDefault()
    action()
  })

  useEffect(() => {
    document.addEventListener('keydown', onKeyDownCapture, true)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('keydown', onKeyDownCapture, true)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [])
}

/** What the overlay check saw for each key press, taken in the capture phase. */
const overlayOpenAtKeyDown = new WeakMap<KeyboardEvent, boolean>()

function letterAction(handlers: GlobalShortcutHandlers, key: string, shift: boolean): (() => void) | undefined {
  switch (key) {
    case 'c':
      return handlers.onCompose
    case 'C':
      // Caps Lock alone makes `C` too; only Shift asks for the window.
      return shift ? handlers.onComposeInNewWindow : undefined
    case 'r':
      return handlers.onReply
    case 'a':
      return handlers.onReplyAll
    case 'f':
      return handlers.onForward
    case 'F':
      // Caps Lock alone makes `F` too; only Shift opens the filters.
      return shift ? handlers.onOpenFilters : undefined
    case 'e':
      return handlers.onArchive
    case '#':
      return handlers.onDelete
    case 'u':
      return handlers.onToggleRead
    case 'x':
      return handlers.onToggleSelect
    case '!':
      return handlers.onSpam
    case 'm':
      return handlers.onToggleMute
    case 'z':
      return handlers.onUndo
    case 'n':
      return handlers.onNextInConversation
    case 'p':
      return handlers.onPreviousInConversation
    case 'o':
      return handlers.onToggleMessage
    case '/':
      return handlers.onFocusSearch
    case ']':
      return handlers.onToggleSheet
    default:
      return undefined
  }
}
