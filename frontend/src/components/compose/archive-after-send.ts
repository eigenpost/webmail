/** Send and archive's second half: once the message is sent, the conversation it answers leaves the
 * folder it was read in for Archive. The send stands whatever happens here. */
import { bulkMessageAction, ensureSpecialFolder } from '@/lib/api'
import type { BulkTarget } from '@imapio/api/types'
import { describeActionError } from '@/components/message-list/helpers'
import { rowKey } from '@/components/message-list/list-state'

/** Moves `conversation`'s members in its folder to the account's Archive (made first when it has
 * none). `onArchived` gets every member's key once all of them moved; `onFailed` gets the reason
 * when any did not. */
export async function archiveAfterSend(
  conversation: { accountId: string; folder: string; members: BulkTarget[] },
  onArchived: (memberKeys: string[]) => void,
  onFailed: (reason: string) => void,
): Promise<void> {
  const targets = conversation.members.filter((member) => member.folder === conversation.folder)
  if (targets.length === 0) return
  try {
    const archive = await ensureSpecialFolder(conversation.accountId, 'archive')
    if (archive === conversation.folder) return
    const { results } = await bulkMessageAction(conversation.accountId, {
      action: 'move',
      targets,
      destFolder: archive,
    })
    const failed = results.find((result) => result.error !== null)
    if (failed?.error) {
      onFailed(failed.error)
      return
    }
    onArchived(conversation.members.map((member) => rowKey(member.folder, member.uid)))
  } catch (err) {
    onFailed(describeActionError(err))
  }
}
