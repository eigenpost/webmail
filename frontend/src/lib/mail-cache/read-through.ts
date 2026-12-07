/**
 * Structure and parts through the local cache: an entry is the answer, with no
 * request, because a message's content never changes for its UIDVALIDITY and UID. Without a
 * UIDVALIDITY there is no key to keep it under, and the server is asked as before.
 */
import { fetchMessagePart, fetchStructure, type FetchedPart } from '@/lib/api'
import type { Invitation, MessagePart, MessageStructure } from '@eigenpost/api/types'
import { readPart, readStructure, savePart, saveStructure, type CachedMessage } from './store'

export interface MessageIdentity {
  accountId: string
  folder: string
  uid: number
  uidValidity: number | undefined
}

export interface ReadOptions {
  signal?: AbortSignal
  /** The cache didn't have it: a request is about to go out. */
  onRequest?: () => void
  /** Fetching ahead: it isn't someone reading, and it gives way to those who are. */
  background?: boolean
}

function cacheKey({ accountId, folder, uid, uidValidity }: MessageIdentity): CachedMessage | null {
  return uidValidity === undefined ? null : { accountId, folder, uid, uidValidity }
}

export async function cachedStructure(message: MessageIdentity, options: ReadOptions = {}): Promise<MessageStructure> {
  const key = cacheKey(message)
  const hit = key === null ? null : await readStructure(key, { touch: !options.background })
  if (hit !== null) return hit
  options.onRequest?.()
  const { accountId, folder, uid, uidValidity } = message
  const structure = await fetchStructure(accountId, folder, uid, uidValidity, options)
  if (key !== null) void saveStructure(key, structure)
  return structure
}

/** Keeps an answered invitation's new state in the cached structure. The rest of a structure never
 * changes, but the invitation follows the calendar, so reopening the message would otherwise show the
 * answer from before. */
export async function rememberInvitation(message: MessageIdentity, invitation: Invitation): Promise<void> {
  const key = cacheKey(message)
  if (key === null) return
  const hit = await readStructure(key, { touch: false })
  if (hit === null) return
  await saveStructure(key, { ...hit, invitation })
}

/** One part to show: `part` is its entry in the structure (absent: a body the structure
 * only names by path). An attachment is fetched, never kept. */
export async function cachedPart(
  message: MessageIdentity,
  path: string,
  part: MessagePart | undefined,
  options: ReadOptions = {},
): Promise<FetchedPart> {
  const key = cacheKey(message)
  const hit = key === null ? null : await readPart(key, path, { touch: !options.background })
  if (hit !== null) return hit
  options.onRequest?.()
  const { accountId, folder, uid, uidValidity } = message
  const fetched = await fetchMessagePart(accountId, folder, uid, path, uidValidity, options)
  if (key !== null && part?.role !== 'attachment') void savePart(key, path, fetched)
  return fetched
}
