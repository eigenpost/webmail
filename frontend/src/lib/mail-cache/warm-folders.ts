/**
 * Main folders' first pages in the background (specs/024 FR-009), so a folder's first visit
 * paints at once instead of waiting for a server that hasn't read it yet. One folder at a time,
 * once per session, after fetching ahead has finished and while the person isn't waiting on
 * anything. Only rows: bodies wait until the folder is visited. A folder with a first page kept
 * is skipped, since visiting it refreshes that page anyway.
 */
import { listConversations, listMessages } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { folderGroupsConversations, folderRole, type FolderRole } from '@/lib/folder-role'
import { conversationListRow, type ListRow } from '@/components/message-list/list-state'
import { PAGE_SIZE } from '@/components/message-list/types'
import { cacheAvailable, cacheEpoch, type RowsView } from './db'
import { pause, prefetchRunning, quietFor, saveDataOn, stopsTheRun } from './prefetch'
import { wakeWaiting } from './request-activity'
import { dropFolderIfRenumbered, readFirstPage, saveFirstPage } from './store'

const WARMED_ROLES: ReadonlySet<FolderRole> = new Set<FolderRole>(['sent', 'drafts', 'archive', 'junk', 'trash'])
/** The quiet wanted after start-up, and before each folder. */
const START_IDLE_MS = 5000
const BETWEEN_FOLDERS_MS = 500
const PREFETCH_CHECK_MS = 1000

interface Page {
  uidValidity: number
  rows: ListRow[]
}

let current: AbortController | null = null
/** Folders already tried, so a failure can't make them read again this session. */
const warmed = new Set<string>()
let warmedEpoch = cacheEpoch()

/** One folder per role, the shortest name when a name guess finds several ("Sent" over
 * "Archive/Sent"). */
function foldersToWarm(folders: Folder[]): string[] {
  const byRole = new Map<FolderRole, string>()
  for (const { name, attributes } of folders) {
    const role = folderRole(name, attributes)
    if (role === null || !WARMED_ROLES.has(role) || attributes.includes('\\Noselect')) continue
    const found = byRole.get(role)
    if (found === undefined || name.length < found.length) byRole.set(role, name)
  }
  return [...byRole.values()]
}

async function readPage(accountId: string, folder: string, view: RowsView, signal: AbortSignal): Promise<Page> {
  const request = { limit: PAGE_SIZE, signal, background: true }
  if (view === 'conversations') {
    const { uidValidity, conversations } = await listConversations(accountId, folder, request)
    return { uidValidity, rows: conversations.map((row) => conversationListRow(folder, row, uidValidity)) }
  }
  const { uidValidity, messages } = await listMessages(accountId, folder, request)
  return { uidValidity, rows: messages.map((message) => ({ folder, message, uidValidity })) }
}

async function warmFolder(accountId: string, folder: string, view: RowsView, signal: AbortSignal): Promise<void> {
  if ((await readFirstPage(accountId, folder, view)) !== null) return
  const { uidValidity, rows } = await readPage(accountId, folder, view, signal)
  await dropFolderIfRenumbered(accountId, folder, uidValidity)
  if (rows.length > 0) await saveFirstPage(accountId, folder, view, uidValidity, rows)
}

async function run(accountId: string, folders: Folder[], conversations: boolean, signal: AbortSignal): Promise<void> {
  let logged = false
  await quietFor(START_IDLE_MS, signal)
  for (const folder of foldersToWarm(folders)) {
    while (prefetchRunning() && !signal.aborted) await pause(PREFETCH_CHECK_MS, signal)
    await quietFor(BETWEEN_FOLDERS_MS, signal)
    if (signal.aborted || !cacheAvailable()) return
    const view: RowsView = conversations && folderGroupsConversations(folder, folders) ? 'conversations' : 'messages'
    const key = JSON.stringify([accountId, folder, view])
    if (warmed.has(key)) continue
    warmed.add(key)
    try {
      await warmFolder(accountId, folder, view, signal)
    } catch (err) {
      if (signal.aborted || stopsTheRun(err)) warmed.delete(key)
      if (signal.aborted) return
      if (!logged) console.warn('Reading folders ahead failed', err)
      logged = true
      if (stopsTheRun(err)) return
    }
  }
}

/** The account's folders are known: their first pages get read. */
export function warmFolders(accountId: string, folders: Folder[], conversations: boolean) {
  cancelWarmFolders()
  if (!cacheAvailable() || saveDataOn()) return
  const epoch = cacheEpoch()
  if (epoch !== warmedEpoch) {
    warmed.clear()
    warmedEpoch = epoch
  }
  const controller = new AbortController()
  current = controller
  void run(accountId, folders, conversations, controller.signal)
    .catch((err: unknown) => console.warn('Reading folders ahead failed', err))
    .finally(() => {
      if (current === controller) current = null
    })
}

/** The account closed: what's queued goes, and what's in flight is dropped. */
export function cancelWarmFolders() {
  current?.abort()
  current = null
  wakeWaiting()
}
