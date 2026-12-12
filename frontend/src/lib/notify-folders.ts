/**
 * Which of an account's folders can notify of new mail: not Spam, Trash, Sent, Drafts, nor those
 * that only show mail kept elsewhere (All mail, Starred, Important, which would count each arrival
 * twice). Its Inbox notifies until the person unticks it.
 */
import type { Folder } from '@eigenpost/api/types'
import { folderRole } from '@/lib/folder-role'

/** The contract's limit on one account's notified folders. */
export const MAX_NOTIFY_FOLDERS = 100

/** Folders that only show mail kept in other folders. */
const COLLECTIONS = new Set(['\\all', '\\flagged', '\\important'])

/** Whether `folder` may notify. `rejects` is the server's Rejects folder, which never notifies, as
 * Spam; its report folders never notify either. */
export function offeredForNotifying(folder: Folder, rejects: string | null): boolean {
  const attributes = folder.attributes.map((a) => a.toLowerCase())
  if (attributes.some((a) => a === '\\noselect' || a === '\\nonexistent' || COLLECTIONS.has(a))) return false
  const role = folderRole(folder.name, folder.attributes, rejects)
  return role !== 'junk' && role !== 'rejects' && role !== 'reports' && role !== 'trash' && role !== 'sent' && role !== 'drafts' && role !== 'scheduled'
}

/** The same folder: INBOX in any case, other names exactly. */
export function sameFolder(a: string, b: string): boolean {
  return a === b || (a.toUpperCase() === 'INBOX' && b.toUpperCase() === 'INBOX')
}
