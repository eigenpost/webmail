/** Send and archive's second half: once the message is sent, the conversation it answers leaves the
 * folder it was read in for Archive. The send stands whatever happens here. */
import { bulkMessageAction, ensureSpecialFolder } from '@/lib/api'
import type { BulkTarget } from '@eigenpost/api/types'
import { buildBulkRequest, describeActionError } from '@/components/message-list/helpers'
import { rowKey } from '@/components/message-list/list-state'

/** What Send and archive did with the conversation. `archived` carries where its members went,
 * for Undo: `moved` is `null` when the server didn't say, and then there is nothing to move back. */
export type ArchiveOutcome =
  | { kind: 'archived'; memberKeys: string[]; archive: string; moved: BulkTarget[] | null }
  /** Nothing to move: no member in the folder, or the folder is Archive already. */
  | { kind: 'skipped' }
  | { kind: 'failed'; reason: string }

/** Moves `conversation`'s members in its folder to the account's Archive (made first when it has
 * none). */
export async function archiveAfterSend(conversation: {
  accountId: string
  folder: string
  members: BulkTarget[]
}): Promise<ArchiveOutcome> {
  const targets = conversation.members.filter((member) => member.folder === conversation.folder)
  if (targets.length === 0) return { kind: 'skipped' }
  try {
    const archive = await ensureSpecialFolder(conversation.accountId, 'archive')
    if (archive === conversation.folder) return { kind: 'skipped' }
    const { results } = await bulkMessageAction(conversation.accountId, {
      action: 'move',
      targets,
      destFolder: archive,
    })
    const failed = results.find((result) => result.error !== null)
    if (failed?.error) return { kind: 'failed', reason: failed.error }
    const moved = results.map((result) =>
      result.newUid == null ? null : { folder: archive, uid: result.newUid, uidValidity: result.uidValidity },
    )
    return {
      kind: 'archived',
      memberKeys: conversation.members.map((member) => rowKey(member.folder, member.uid)),
      archive,
      moved: moved.every((target) => target !== null) ? moved.filter((target) => target !== null) : null,
    }
  } catch (err) {
    return { kind: 'failed', reason: describeActionError(err) }
  }
}

/** Send and archive's Undo: moves what it archived back to the folder it was read in. The sent
 * message stays sent. Resolves to how many didn't move back. */
export async function unarchiveAfterSend(accountId: string, folder: string, moved: BulkTarget[]): Promise<number> {
  const { results } = await bulkMessageAction(accountId, buildBulkRequest('move', moved, folder))
  return results.filter((result) => result.error !== null).length
}
