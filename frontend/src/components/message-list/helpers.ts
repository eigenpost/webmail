/** Pure helpers shared by the `message-list/` modules. */
import { t } from '@/i18n'
import { ApiError, bulkMessageAction } from '@/lib/api'
import type { BulkActionRequest, BulkTarget, Folder, MoveMessageResult, ScheduledItem } from '@eigenpost/api/types'
import { folderDisplayName, folderRole } from '@/lib/folder-role'
import type { BulkActionKind, MoveKind, PendingBulkUndo, PendingUndo } from './types'

/** The bulk kinds that take messages out of their folder: a move, a delete (to Trash),
 * and Spam / Not spam. */
export function isMoveKind(kind: BulkActionKind): kind is 'move' | 'delete' | 'spam' | 'not_spam' {
  return kind === 'move' || kind === 'delete' || kind === 'spam' || kind === 'not_spam'
}

/** Distinct-per-`ApiErrorCode` copy for the mark read/unread, archive, and delete
 * actions — matches the same pattern already used for the list's own load
 * error state (and folder-list.tsx/message-view.tsx's equivalents). */
export function describeActionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return t('list.errors.serverUnreachable')
      case 'reauth_required':
        return t('list.errors.passwordChanged')
      case 'not_found':
        return t('list.errors.messageNotFound')
      case 'uid_validity_changed':
        return t('list.errors.folderChanged')
      default:
        return err.message || t('list.errors.actionFailed')
    }
  }
  // `fetch` got no answer (offline, Eigenpost down): its own message reads "Failed to fetch".
  if (err instanceof TypeError) return t('list.errors.serverUnreachable')
  return err instanceof Error ? err.message : t('list.errors.actionFailed')
}

/** Distinct-per-`ApiErrorCode` copy for a failed search request. */
export function describeSearchError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'imap_unavailable':
        return t('list.errors.serverUnreachable')
      case 'reauth_required':
        return t('list.errors.passwordChanged')
      case 'unsupported_extension':
        return t('list.errors.searchUnsupported')
      default:
        return err.message || t('list.errors.searchFailed')
    }
  }
  return err instanceof Error ? err.message : t('list.errors.searchFailed')
}

/** Sent/Drafts/Scheduled hold copies of messages *you* authored — never a folder a person
 * would manually file an arbitrary received message into, unlike every other
 * folder (including Trash/Archive/Junk, all legitimate destinations). Filtered
 * out of the "Move to…" picker for that reason — moving a message *out of*
 * Sent/Drafts to somewhere else is unaffected, since this only ever excludes
 * candidate destinations, never the currently-open folder's own toolbar actions.
 * The role comes from `folderRole` (special-use attribute, else whole-word name). */
export function isComposeOnlyFolder(candidate: Folder): boolean {
  const role = folderRole(candidate.name, candidate.attributes)
  return role === 'sent' || role === 'drafts' || role === 'scheduled'
}

/** Folders Move to and a drag never offer: Sent, Drafts and Scheduled (`isComposeOnlyFolder`),
 * and Rejects, which only the server files into and which shows as Refused inside Spam. */
export function refusesMovedMail(candidate: Folder): boolean {
  return isComposeOnlyFolder(candidate) || folderRole(candidate.name, candidate.attributes) === 'rejects'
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
    case 'permanent_delete':
      return { action: 'permanent_delete', targets }
    case 'spam':
      return { action: 'spam', targets }
    case 'not_spam':
      return { action: 'not_spam', targets }
  }
}

/** Spam (to the junk-role folder) or Not spam (to INBOX) for one message, through the
 * bulk route; resolves like `moveMessage`. A
 * refused target throws: `uid_validity_changed` as that code, anything else with the
 * server's text. */
export async function markOneSpam(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number | undefined,
  spam: boolean,
): Promise<MoveMessageResult> {
  const target: BulkTarget = uidValidity === undefined ? { folder, uid } : { folder, uid, uidValidity }
  const { results } = await bulkMessageAction(accountId, { action: spam ? 'spam' : 'not_spam', targets: [target] })
  const result = results.find((r) => r.folder === folder && r.uid === uid)
  if (!result) throw new Error('No result for the message')
  if (result.error !== null) {
    const stale = result.error.startsWith('uid_validity_changed')
    throw new ApiError({ status: 200, code: stale ? 'uid_validity_changed' : undefined, message: result.error })
  }
  return { newUid: result.newUid ?? null, uidValidity: result.uidValidity }
}

/** After a Spam's Undo moved `targets` back: removes the `$Junk` keyword Spam set, as a
 * best effort. A failure is logged; the messages are back either way. */
export function clearJunkKeyword(accountId: string, targets: BulkTarget[]): void {
  if (targets.length === 0) return
  bulkMessageAction(accountId, { action: 'set_flags', targets, add: [], remove: ['$Junk'] })
    .then(({ results }) => {
      const failed = results.filter((r) => r.error !== null).length
      if (failed > 0) console.warn(`Removing $Junk after Undo failed for ${failed} messages`)
    })
    .catch((err: unknown) => console.warn('Removing $Junk after Undo failed', err))
}

/** The bottom message after a move: what it says for each kind of move. */
export function describeUndo(undo: PendingUndo | PendingBulkUndo): string {
  if (undo.type === 'single') return describeMove(undo.kind, undo.destFolder)
  if (undo.kind === 'bulk_spam') return describeMove('spam', undo.destFolder)
  if (undo.kind === 'bulk_not_spam') return describeMove('not_spam', undo.destFolder)

  return describeMessagesMoved(undo.kind, undo.succeededCount, undo.succeededCount - undo.items.length)
}

/** The bottom message after `count` messages moved or were deleted together, of which
 * `unrestorable` have no Undo. */
export function describeMessagesMoved(
  kind: 'bulk_moved' | 'bulk_deleted',
  count: number,
  unrestorable: number,
): string {
  if (kind === 'bulk_moved') {
    return unrestorable > 0
      ? t('list.notices.messagesMovedSomeKept', { count, unrestorable })
      : t('list.notices.messagesMoved', { count })
  }
  return unrestorable > 0
    ? t('list.notices.messagesDeletedSomeKept', { count, unrestorable })
    : t('list.notices.messagesDeleted', { count })
}

/** A move's notice when the server didn't say where the message went, so there is
 * nothing to move back. */
export function cantUndo(text: string): string {
  return t('list.notices.cantUndo', { text })
}

/** The bottom message after one message moved, from the list or the reading pane. */
export function describeMove(kind: MoveKind, destFolder: string): string {
  if (kind === 'archived') return t('list.notices.archived')
  if (kind === 'unarchived' || kind === 'not_spam') return t('list.notices.movedToInbox')
  if (kind === 'spam') return t('list.notices.markedSpam')
  if (kind === 'moved') return t('list.notices.movedTo', { folder: displayFolderName(destFolder) })
  return t('list.notices.deleted')
}

/** The bottom message when some targets of a bulk action failed. */
export function describeBulkFailures(kind: BulkActionKind, failedCount: number): string {
  if (kind === 'move' || kind === 'spam' || kind === 'not_spam') return t('list.notices.notMoved', { count: failedCount })
  if (kind === 'delete' || kind === 'permanent_delete') return t('list.notices.notDeleted', { count: failedCount })
  return t('list.notices.notUpdated', { count: failedCount })
}

/** The bottom message when some members of a Mute or Unmute failed. */
export function describeMuteFailures(mute: boolean, failedCount: number): string {
  return mute ? t('list.notices.notMuted', { count: failedCount }) : t('list.notices.notUnmuted', { count: failedCount })
}

/** `rows` with the scheduled ones first, earliest send time first; the rest keep their order after
 * them, since a message in Scheduled that has no schedule has no time to go by. */
export function orderBySendAt<Row extends { folder: string; message: { uid: number } }>(
  rows: Row[],
  scheduleOf: (rowFolder: string, uid: number) => ScheduledItem | undefined,
): Row[] {
  const sendAt = (row: Row) => {
    const item = scheduleOf(row.folder, row.message.uid)
    const time = item ? Date.parse(item.sendAt) : Number.NaN
    return Number.isNaN(time) ? Number.POSITIVE_INFINITY : time
  }
  return rows
    .map((row, index) => ({ row, index, time: sendAt(row) }))
    .sort((a, b) => (a.time === b.time ? a.index - b.index : a.time - b.time))
    .map(({ row }) => row)
}
