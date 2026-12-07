/**
 * Opening a message that just left the schedule for Drafts (Edit, or a schedule's Undo).
 */
import type { ComposeInitialValues } from '@/components/compose-view'
import { listFolders } from '@/lib/api'
import type { Folder } from '@eigenpost/api/types'
import { loadDraft } from '@/lib/draft-loader'
import { folderRole } from '@/lib/folder-role'

function draftsName(folders: Folder[] | null | undefined): string | undefined {
  return folders?.find((folder) => folderRole(folder.name, folder.attributes) === 'drafts')?.name
}

/** Compose's values for draft `uid` in `accountId`'s Drafts. Taking a message out of the schedule
 * may have made that folder, so a list without one is read again first. */
export async function loadCancelledDraft(
  accountId: string,
  uid: number,
  folders: Folder[] | null | undefined,
): Promise<ComposeInitialValues> {
  const drafts = draftsName(folders) ?? draftsName((await listFolders(accountId)).folders)
  if (drafts === undefined) throw new Error('The account has no Drafts folder')
  return loadDraft(accountId, drafts, uid, undefined)
}
