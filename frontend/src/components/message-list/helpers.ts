/** Pure helpers shared by the `message-list/` modules. */
import { ApiError } from '@/lib/api'
import type { BulkActionRequest, BulkTarget, Folder } from '@/lib/api-types'
import type { BulkActionKind, PendingBulkUndo, PendingUndo } from './types'

/** Distinct-per-`ApiErrorCode` copy for the mark read/unread, archive, and delete
 * actions — matches the same pattern already used for the list's own load
 * error state (and folder-list.tsx/message-view.tsx's equivalents). */
export function describeActionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      case 'reauth_required':
        return 'Please sign in again to continue.'
      case 'not_found':
        return 'Message not found — it may have already been moved.'
      default:
        return err.message || 'Something went wrong performing that action.'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong performing that action.'
}

/** Distinct-per-`ApiErrorCode` copy for a failed search request. */
export function describeSearchError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Mail server unreachable. There is a problem connecting to IMAP right now.'
      case 'reauth_required':
        return 'Please sign in again to search your messages.'
      case 'unsupported_extension':
        return 'Search is not supported by this mail server.'
      default:
        return err.message || 'Something went wrong searching your messages.'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong searching your messages.'
}

/** Sent/Drafts hold copies of messages *you* authored — never a folder a person
 * would manually file an arbitrary received message into, unlike every other
 * folder (including Trash/Archive/Junk, all legitimate destinations). Filtered
 * out of the "Move to…" picker for that reason — moving a message *out of*
 * Sent/Drafts to somewhere else is unaffected, since this only ever excludes
 * candidate destinations, never the currently-open folder's own toolbar actions.
 * Matches primarily on name (like `folder-list.tsx`'s own `iconForFolder`) rather
 * than trusting the SPECIAL-USE `\Sent`/`\Drafts` attributes alone — that file's
 * own doc comment notes real IMAP servers don't reliably expose them — checking
 * the attribute too as a secondary signal for servers that do. Name matching is
 * whole-word (split on non-alphanumeric), not a raw substring check, so a folder
 * like "Presentations" or "Consent Forms" doesn't false-positive on "sent". */
export function isComposeOnlyFolder(candidate: Folder): boolean {
  const words = candidate.name.toLowerCase().split(/[^a-z0-9]+/)
  return (
    candidate.attributes.includes('\\Sent') ||
    candidate.attributes.includes('\\Drafts') ||
    words.includes('sent') ||
    words.includes('draft') ||
    words.includes('drafts')
  )
}

export function buildBulkRequest(kind: BulkActionKind, targets: BulkTarget[], destFolder?: string): BulkActionRequest {
  switch (kind) {
    case 'mark_read':
      return { action: 'set_flags', targets, add: ['\\Seen'], remove: [] }
    case 'mark_unread':
      return { action: 'set_flags', targets, add: [], remove: ['\\Seen'] }
    case 'flag':
      return { action: 'set_flags', targets, add: ['\\Flagged'], remove: [] }
    case 'unflag':
      return { action: 'set_flags', targets, add: [], remove: ['\\Flagged'] }
    case 'move':
      return { action: 'move', targets, destFolder: destFolder ?? '' }
    case 'delete':
      return { action: 'delete', targets }
  }
}

/** Copy for the undo banner (`role="status"` container) — the one function shared by
 * both the single-message and bulk paths, so a screen reader and a sighted user
 * always hear/see the same sentence the banner renders. */
export function describeUndoBanner(undo: PendingUndo | PendingBulkUndo): string {
  if (undo.type === 'single') {
    if (undo.kind === 'archived') return 'Message archived.'
    if (undo.kind === 'unarchived') return 'Message moved to Inbox.'
    if (undo.kind === 'moved') return `Message moved to ${undo.destFolder}.`
    return 'Message moved to trash.'
  }
  const count = undo.succeededCount
  const verb = undo.kind === 'bulk_moved' ? 'moved' : 'moved to trash'
  const base = `${count} message${count === 1 ? '' : 's'} ${verb}.`
  const unrestorable = count - undo.items.length
  return unrestorable > 0 ? `${base} ${unrestorable} can't be undone.` : base
}
