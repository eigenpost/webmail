/** Pure helpers shared by the `message-list/` modules. */
import { ApiError } from '@/lib/api'
import type { BulkActionRequest, BulkTarget, Folder } from '@/lib/api-types'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import type { BulkActionKind, MoveKind, PendingBulkUndo, PendingUndo } from './types'

/** Distinct-per-`ApiErrorCode` copy for the mark read/unread, archive, and delete
 * actions — matches the same pattern already used for the list's own load
 * error state (and folder-list.tsx/message-view.tsx's equivalents). */
export function describeActionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Server unreachable'
      case 'reauth_required':
        return 'Sign in again'
      case 'not_found':
        return 'Message not found'
      case 'uid_validity_changed':
        return 'Folder changed'
      default:
        return err.message || 'Something went wrong performing that action'
    }
  }
  return err instanceof Error ? err.message : 'Something went wrong performing that action'
}

/** Distinct-per-`ApiErrorCode` copy for a failed search request. */
export function describeSearchError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return 'Server unreachable'
      case 'reauth_required':
        return 'Sign in again'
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
 * The role comes from `folderRole` (special-use attribute, else whole-word name). */
export function isComposeOnlyFolder(candidate: Folder): boolean {
  const role = folderRole(candidate.name, candidate.attributes)
  return role === 'sent' || role === 'drafts'
}

/** The name shown for the folder called `name`: its role from its attributes in `folders`
 * when listed there, else from the name alone. The server name stays the key. */
export function displayFolderName(name: string, folders?: Folder[] | null): string {
  const folder = folders?.find((candidate) => candidate.name === name)
  return folderDisplayName(name, folderRole(name, folder?.attributes ?? []))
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

/** The bottom message after a move (contracts/notices.md "Message list"). */
export function describeUndo(undo: PendingUndo | PendingBulkUndo): string {
  if (undo.type === 'single') return describeMove(undo.kind, undo.destFolder)

  return describeMessagesMoved(undo.kind, undo.succeededCount, undo.succeededCount - undo.items.length)
}

/** The bottom message after `count` messages moved or were deleted together, of which
 * `unrestorable` have no Undo. */
export function describeMessagesMoved(
  kind: PendingBulkUndo['kind'],
  count: number,
  unrestorable: number,
): string {
  const verb = kind === 'bulk_moved' ? 'moved' : 'deleted'
  const base = `${count} message${count === 1 ? '' : 's'} ${verb}`
  return unrestorable > 0 ? `${base}, ${unrestorable} can't be undone` : base
}

/** The bottom message after one message moved, from the list or the reading pane. */
export function describeMove(kind: MoveKind, destFolder: string): string {
  if (kind === 'archived') return 'Archived'
  if (kind === 'unarchived') return 'Moved to Inbox'
  if (kind === 'moved') return `Moved to ${displayFolderName(destFolder)}`
  return 'Deleted'
}

/** The bottom message when some targets of a bulk action failed. */
export function describeBulkFailures(kind: BulkActionKind, failedCount: number): string {
  if (kind === 'move') return `${failedCount} not moved`
  if (kind === 'delete') return `${failedCount} not deleted`
  return `${failedCount} not updated`
}
