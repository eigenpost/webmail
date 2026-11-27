import { t } from '@/i18n'
import { ApiError } from '@/lib/api'
import { keyOf, nextAfterRemoval, type ListRow } from '@/components/message-list/list-state'
import { loadFailureCode } from '@/lib/load-failure'
import type { AfterMove } from '@/lib/preferences'

/** The header's position readout: "4 of 300" with the folder's message count
 * (or the search's result count), nothing while that count is unknown, because a lone
 * "4" means nothing to a reader (lists of conversations have no count). `index` is the
 * open message's place in the loaded order; a total behind the loaded rows (a count not
 * yet refreshed after new mail) is raised to them. */
export function positionLabel(index: number, total: number | undefined, loaded: number): string | undefined {
  if (index === -1 || total === undefined) return undefined
  return t('shell.mailbox.position', { index: index + 1, total: Math.max(total, loaded) })
}

/** What a history entry carries besides its URL: shown compose below
 * 1024 px (`pane`), and whether the entry below is the list this message was opened
 * from (`listBelow`), so Back pops to it. */
export interface HistoryEntry {
  pane?: 'compose'
  listBelow?: boolean
}

export function entryOf(state: unknown): HistoryEntry | null {
  if (typeof state !== 'object' || state === null) return null
  const entry: HistoryEntry = {}
  if ('pane' in state && state.pane === 'compose') entry.pane = 'compose'
  if ('listBelow' in state && state.listBelow === true) entry.listBelow = true
  return entry.pane === undefined && entry.listBelow === undefined ? null : entry
}

// Outside the component, so effects can say these without depending on the component's `t`.
export function messageNotFound(): string {
  return t('shell.mailbox.messageNotFound')
}

export function draftNotSaved(): string {
  return t('shell.mailbox.draftNotSaved')
}

/** What the pane says when the message in the URL couldn't be looked up. */
export function openErrorText(err: unknown, offline: boolean): string {
  if (err instanceof ApiError && err.code === 'not_found') return messageNotFound()
  if (offline && loadFailureCode(err) === 'imap_unavailable') return t('reading.message.notAvailableOffline')
  if (err instanceof ApiError && err.code === 'imap_unavailable') return t('shell.mailbox.serverUnreachable')
  return t('shell.mailbox.messageNotLoaded')
}

/** The row to open after `key` leaves the list: the first row after it in
 * `startOrder` that is still in `currentOrder`, else the nearest one before it; with
 * `afterMove` "previous" the nearest one before it first. */
export function nextStillListed(
  startOrder: ListRow[],
  key: string,
  currentOrder: ListRow[],
  afterMove: AfterMove,
): ListRow | null {
  const current = new Map(currentOrder.map((row) => [keyOf(row), row]))
  const kept = startOrder.filter((row) => keyOf(row) === key || current.has(keyOf(row)))
  const next = nextAfterRemoval(kept, new Set([key]), key, afterMove)
  return next ? (current.get(keyOf(next)) ?? null) : null
}

/** The mail server refused the account's stored password. */
export function isReauthRequired(err: unknown): boolean {
  return loadFailureCode(err) === 'reauth_required'
}
