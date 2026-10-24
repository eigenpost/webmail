import { useEffect, useEffectEvent } from 'react'
import { usePreference } from '@/hooks/use-preference'

/** The mail screens' single-key shortcuts (spec 020 R6). An action left undefined is
 * unavailable, and its key does nothing (`onReply` etc. without an open message). */
export interface GlobalShortcutHandlers {
  /** `c` */
  onCompose?: () => void
  /** `r` */
  onReply?: () => void
  /** `a` */
  onReplyAll?: () => void
  /** `f` */
  onForward?: () => void
  /** `/` (Shift allowed where the layout needs it) */
  onFocusSearch?: () => void
  /** Shift + `/` */
  onShowShortcuts?: () => void
  /** `j`: the next message (spec 020 R12) */
  onNextMessage?: () => void
  /** `k`: the previous message */
  onPreviousMessage?: () => void
}

const TEXT_FIELD = 'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="combobox"]'
const OPEN_OVERLAY = '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]'

/** Whether a document-level shortcut should leave `event` alone: a modifier is held,
 * the key repeats or is composing, something already handled it (the list's row keys,
 * the compose dock), the user is typing, or a dialog or menu is open. */
function ignored(event: KeyboardEvent): boolean {
  if (event.defaultPrevented || event.repeat || event.isComposing) return true
  if (event.ctrlKey || event.metaKey || event.altKey) return true
  const target = event.target
  if (target instanceof HTMLElement && (target.isContentEditable || target.closest(TEXT_FIELD) !== null)) return true
  return document.querySelector(OPEN_OVERLAY) !== null
}

/** Listens on the document while mounted; mount it only on the mail screens. Does
 * nothing while the shortcuts preference is off (spec 020 R11). */
export function useGlobalShortcuts(handlers: GlobalShortcutHandlers) {
  const enabled = usePreference('shortcuts')
  const onKeyDown = useEffectEvent((event: KeyboardEvent) => {
    if (!enabled || ignored(event)) return
    // Shift + `/` by physical key, so it works on any layout; `?` covers layouts where it
    // sits elsewhere.
    const showShortcuts = (event.code === 'Slash' && event.shiftKey) || event.key === '?'
    const action = showShortcuts
      ? handlers.onShowShortcuts
      : event.key === 'c'
        ? handlers.onCompose
        : event.key === 'r'
          ? handlers.onReply
          : event.key === 'a'
            ? handlers.onReplyAll
            : event.key === 'f'
              ? handlers.onForward
              : event.key === '/'
                ? handlers.onFocusSearch
                : event.key === 'j'
                  ? handlers.onNextMessage
                  : event.key === 'k'
                    ? handlers.onPreviousMessage
                    : undefined
    if (!action) return
    // `/` would otherwise be typed into the field it focuses (or start Find in Firefox).
    event.preventDefault()
    action()
  })

  useEffect(() => {
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [])
}
