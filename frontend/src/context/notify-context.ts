/**
 * The one bottom message (spec 014 FR-001..FR-004, contracts/notices.md "API",
 * data-model.md "Notice slot"). `NotifyProvider` (components/notice-host.tsx) holds the
 * slot; components report a result with `useNotify()`.
 */
import { createContext, useContext } from 'react'
import type { NoticeTone } from '@/components/ui/notice'

export interface NoticeAction {
  label: string
  /** A promise keeps the message, its button busy, until it settles; then it closes. */
  onAction: () => void | Promise<void>
}

export interface NotifyInput {
  tone: NoticeTone
  text: string
  action?: NoticeAction
  /** ms before a success/neutral message hides. Default 5000. Ignored for danger/warning. */
  duration?: number
  /** Stays until closed or acted on, whatever its tone: an offer the person decides on in their own time. */
  persistent?: boolean
  /** When the action behind this message began (ms since epoch). Default now. */
  startedAt?: number
  /** Runs `action` as soon as the message shows: Z was pressed while the move it
   * reports was still in flight (`UndoKey.startUndoable`). */
  runNow?: boolean
}

/** Shows `input`; returns a function that closes this message if it is still shown
 * (e.g. an Undo whose list has moved on). */
export type Notify = (input: NotifyInput) => () => void

/** What the slot holds. `id` increases; timers and actions act only on their own id. */
export interface NoticeSlotMessage {
  id: number
  tone: NoticeTone
  text: string
  action?: NoticeAction
  duration: number
  /** Never hides by itself. */
  persistent: boolean
  startedAt: number
}

export const DEFAULT_NOTICE_MS = 5000

export function isPersistent(tone: NoticeTone): boolean {
  return tone === 'danger' || tone === 'warning'
}

/**
 * Newest replaces what shows, except that a danger/warning message is not replaced by a
 * success/neutral one whose action started before it.
 */
export function replaces(shown: NoticeSlotMessage | null, next: NoticeSlotMessage): boolean {
  if (shown === null) return true
  if (isPersistent(shown.tone) && !isPersistent(next.tone)) return next.startedAt >= shown.startedAt
  return true
}

/** Stable across renders. */
export const NotifyContext = createContext<Notify | null>(null)

/** Where the mailbox wants the message drawn; `null` means the fixed fallback. */
export const NoticeTargetContext = createContext<((element: HTMLElement | null) => void) | null>(null)

/** A move whose reply hasn't arrived yet, as far as the Z shortcut is concerned. */
export interface UndoableMove {
  /** Z was pressed for this move while it was in flight: report it with `runNow`. */
  readonly undoRequested: boolean
  /** The reply arrived (or the move failed); Z no longer waits on this move. */
  done: () => void
}

/** The Z shortcut: undoes the latest move, waiting for its reply if
 * it is still in flight, else runs the shown message's Undo. */
export interface UndoKey {
  /** Marks the latest move in flight for Undo, else runs the shown message's action
   * when it is Undo, as its button would; false when there is neither. */
  undoCurrent: () => boolean
  /** Call as a move starts; call `done` once its reply is handled. */
  startUndoable: () => UndoableMove
  /** A screen that handles Z calls this while mounted, so Undo buttons show the key;
   * returns the unregister function. */
  registerUndoKey: () => () => void
}

/** Stable across renders. */
export const UndoKeyContext = createContext<UndoKey | null>(null)

/** The Z shortcut's handle, or `null` outside a `NotifyProvider`. */
export function useUndoKey(): UndoKey | null {
  return useContext(UndoKeyContext)
}

export function useNotify(): Notify {
  const notify = useContext(NotifyContext)
  if (notify === null) {
    throw new Error('useNotify must be used within a NotifyProvider')
  }
  return notify
}
