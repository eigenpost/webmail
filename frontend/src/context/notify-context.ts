/**
 * The one bottom message (spec 014 FR-001..FR-004, contracts/notices.md "API",
 * data-model.md "Notice slot"). `NotifyProvider` (components/notice-host.tsx) holds the
 * slot; components report a result with `useNotify()`.
 */
import { createContext, useContext } from 'react'
import type { NoticeTone } from '@/components/ui/notice'

export interface NoticeAction {
  label: string
  onAction: () => void
}

export interface NotifyInput {
  tone: NoticeTone
  text: string
  action?: NoticeAction
  /** ms before a success/neutral message hides. Default 5000. Ignored for danger/warning. */
  duration?: number
  /** When the action behind this message began (ms since epoch). Default now. */
  startedAt?: number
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

/** The Z shortcut (spec 020 R13): runs the shown message's Undo, if it has one. */
export interface UndoKey {
  /** Runs the shown message's action when it is Undo, as its button would; false when
   * no Undo is shown. */
  undoCurrent: () => boolean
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
