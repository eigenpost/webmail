/** A folder's role: its special-use attribute (RFC 6154), else a guess from its name
 * (many servers, Greenmail included, report no attributes). `null` is a folder of the
 * person's own. Rejects has no attribute or telling name: only the server's
 * `specialFolders.rejects` names it, so `useFolders` marks it in the list it returns
 * (`REJECTS_MARK`), and callers holding a list from elsewhere pass that name. */
import { t, type TranslationKey } from '@/i18n'
import type { Folder, SpecialFolders } from '@eigenpost/api/types'

export type FolderRole =
  | 'inbox'
  | 'sent'
  | 'drafts'
  | 'scheduled'
  | 'trash'
  | 'junk'
  | 'archive'
  | 'all'
  | 'flagged'
  | 'rejects'
  | 'reports'

const SPECIAL_USE: Record<string, FolderRole> = {
  '\\Sent': 'sent',
  '\\Drafts': 'drafts',
  '\\Trash': 'trash',
  '\\Junk': 'junk',
  '\\Archive': 'archive',
  '\\All': 'all',
  '\\Flagged': 'flagged',
}

/** Not IMAP attributes: the marks `markServerFolders` puts on the bundled server's Rejects folder
 * and its DMARC/TLS report folders, so every lookup through a folder's attributes finds their
 * roles. Never sent to the server. */
export const REJECTS_MARK = 'eigenpost:rejects'
export const REPORTS_MARK = 'eigenpost:reports'

/** `folders` with the server's Rejects folder (`specialFolders.rejects`) and report folders
 * (`specialFolders.reports`) marked. */
export function markServerFolders(folders: Folder[], specialFolders: SpecialFolders | null): Folder[] {
  const rejects = specialFolders?.rejects ?? null
  const reports = specialFolders?.reports ?? []
  if (rejects === null && reports.length === 0) return folders
  return folders.map((folder) => {
    const mark = folder.name === rejects ? REJECTS_MARK : reports.includes(folder.name) ? REPORTS_MARK : null
    return mark === null || folder.attributes.includes(mark) ? folder : { ...folder, attributes: [...folder.attributes, mark] }
  })
}

/** The Rejects folder in `folders` that Spam shows as its Refused row: named by the server and
 * listed. `null` when the account has none. */
export function rejectsFolder(folders: Folder[] | null | undefined, specialFolders: SpecialFolders | null | undefined): Folder | null {
  const rejects = specialFolders?.rejects ?? null
  if (rejects === null) return null
  return folders?.find((folder) => folder.name === rejects) ?? null
}

export function folderRole(name: string, attributes: string[], rejects: string | null = null): FolderRole | null {
  if ((rejects !== null && name === rejects) || attributes.includes(REJECTS_MARK)) return 'rejects'
  if (attributes.includes(REPORTS_MARK)) return 'reports'
  for (const attribute of attributes) {
    const role = SPECIAL_USE[attribute]
    if (role) return role
  }
  if (name.toLowerCase() === 'inbox') return 'inbox'
  // Eigenpost makes this one itself, at the top level; no special-use attribute names it.
  if (name.toLowerCase() === 'scheduled') return 'scheduled'
  // Whole words of the last path segment ("[Gmail]/Sent Mail" → sent, "Deleted Items"
  // → trash), so "Presentations" or "INBOX/Sent/Receipts" are not Sent.
  const segment = (name.split(/[/.]/).pop() ?? '').toLowerCase()
  const words = segment.split(/[^a-z0-9]+/)
  if (words.includes('sent')) return 'sent'
  if (words.includes('drafts') || words.includes('draft')) return 'drafts'
  if (words.includes('trash') || words.includes('deleted') || segment === 'bin') return 'trash'
  if (words.includes('junk') || words.includes('spam')) return 'junk'
  if (words.includes('archive') || words.includes('archives')) return 'archive'
  return null
}

const ROLE_ORDER: FolderRole[] = ['inbox', 'drafts', 'scheduled', 'sent', 'archive', 'all', 'flagged', 'junk', 'rejects', 'trash']

/** The order people expect, which the server's own (often alphabetical) one isn't:
 * special folders first, by role; then the person's own, in `order` (theirs, from a drag
 * or Move up/down), and any `order` doesn't name last, as the server lists them; then the
 * server's report folders. */
export function sortFolders(folders: Folder[], order: readonly string[] | null = null, rejects: string | null = null): Folder[] {
  const own = ROLE_ORDER.length
  const rank = (folder: Folder) => {
    const role = folderRole(folder.name, folder.attributes, rejects)
    // The server's report folders come after the person's own, in the server's order.
    if (role === 'reports') return own + 1
    return role === null ? own : ROLE_ORDER.indexOf(role)
  }
  const place = new Map(order?.map((name, index) => [name, index]))
  const placeOf = (folder: Folder) => place.get(folder.name) ?? place.size
  return [...folders].sort((a, b) => {
    const byRole = rank(a) - rank(b)
    if (byRole !== 0 || rank(a) !== own) return byRole
    return placeOf(a) - placeOf(b)
  })
}

/** Whether `folder` is one the person made: no role, so its place is theirs to choose. */
export function isOwnFolder(folder: Folder, rejects: string | null = null): boolean {
  return folderRole(folder.name, folder.attributes, rejects) === null
}

// Report folders keep the name the server gave them.
const DISPLAY_NAMES: Record<Exclude<FolderRole, 'reports'>, TranslationKey> = {
  inbox: 'reading.folder.inbox',
  sent: 'reading.folder.sent',
  drafts: 'reading.folder.drafts',
  scheduled: 'reading.folder.scheduled',
  trash: 'reading.folder.trash',
  // Shown as Spam everywhere, the name people know.
  junk: 'reading.folder.junk',
  archive: 'reading.folder.archive',
  all: 'reading.folder.all',
  flagged: 'reading.folder.flagged',
  rejects: 'reading.folder.rejects',
}

/** The name shown for a folder: a special folder's name in the active language, else the
 * last segment of its path ("Projects/2026" → "2026"). The server name stays the key. */
export function folderDisplayName(name: string, role: FolderRole | null): string {
  if (role && role !== 'reports') return t(DISPLAY_NAMES[role])
  return name.split(/[/.]/).pop() || name
}

/** The person wrote every message in Sent, Drafts and Scheduled, so read/unread means nothing there. */
export function ignoresReadState(role: FolderRole | null): boolean {
  return role === 'sent' || role === 'drafts' || role === 'scheduled'
}

/** `ignoresReadState` for the folder named `name`, using its attributes from `folders`
 * when listed there. */
export function folderIgnoresReadState(name: string, folders: Folder[] | null | undefined): boolean {
  const folder = folders?.find((candidate) => candidate.name === name)
  return ignoresReadState(folderRole(name, folder?.attributes ?? []))
}

/** Whether the folder named `name` lists each message by who it goes to: Scheduled, whose messages
 * the person wrote and tells apart by recipient. */
export function folderListsRecipients(name: string, folders: Folder[] | null | undefined): boolean {
  const folder = folders?.find((candidate) => candidate.name === name)
  return folderRole(name, folder?.attributes ?? []) === 'scheduled'
}

/** Drafts, Scheduled, Trash, Spam and Rejects always list one row per message (Scheduled's rows go by
 * send time, which a conversation has no one of); every other folder can list conversations. */
export function folderGroupsConversations(
  name: string,
  folders: Folder[] | null | undefined,
  rejects: string | null = null,
): boolean {
  const folder = folders?.find((candidate) => candidate.name === name)
  const role = folderRole(name, folder?.attributes ?? [], rejects)
  return role !== 'drafts' && role !== 'scheduled' && role !== 'trash' && role !== 'junk' && role !== 'rejects'
}

/** The account's junk-role folder, shown as Spam: one marked `\Junk`, else
 * one whose name says so; `null` when there is none, and Spam / Not spam are hidden. */
export function junkFolderName(folders: Folder[] | null | undefined): string | null {
  if (!folders) return null
  const marked = folders.find((folder) => folder.attributes.includes('\\Junk'))
  if (marked) return marked.name
  return folders.find((folder) => folderRole(folder.name, folder.attributes) === 'junk')?.name ?? null
}

/** Whether mail in the folder named `name` is held as spam, so it offers Not spam: the
 * junk-role folder, or the bundled server's Rejects. */
export function holdsSpam(name: string, spamFolder: string | null, specialFolders: SpecialFolders | null | undefined): boolean {
  if (spamFolder !== null && name === spamFolder) return true
  const rejects = specialFolders?.rejects ?? null
  return rejects !== null && name === rejects
}

/** The folder Not spam moves to, when the account lists it. */
export function inboxFolderName(folders: Folder[] | null | undefined): string | null {
  return folders?.find((folder) => folder.name.toUpperCase() === 'INBOX')?.name ?? null
}

/** Trash, Spam and Rejects are emptied by Delete all (permanently), never moved to Trash. */
export function folderEmpties(folder: Folder, specialFolders: SpecialFolders | null | undefined): boolean {
  const role = folderRole(folder.name, folder.attributes)
  return (
    role === 'trash' ||
    role === 'junk' ||
    folder.name === specialFolders?.trash ||
    (specialFolders?.rejects != null && folder.name === specialFolders.rejects)
  )
}
