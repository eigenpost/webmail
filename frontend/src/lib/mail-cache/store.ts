/**
 * The local mail cache's stores: reads and writes per store,
 * size accounting and eviction. Every function answers a miss or does nothing when the
 * cache can't be used (`db.ts`).
 *
 * Structure and parts never change for a folder, UIDVALIDITY and UID; folders, rows and
 * conversations are what the server last said, for painting until it answers again.
 */
import type { FetchedPart } from '@/lib/api'
import type { AccountListItem, ConversationResponse, FoldersResponse, MessageStructure } from '@eigenpost/api/types'
import type { ListRow } from '@/components/message-list/list-state'
import { inTransaction, nextCacheEpoch, readCache, withCache, type CacheDatabase, type RowsEntry, type RowsView } from './db'

/** Stored bytes past which the oldest-read messages go, and where that stops. */
export const CACHE_LIMIT_BYTES = 500 * 1024 * 1024
export const CACHE_TARGET_BYTES = 450 * 1024 * 1024
/** The largest part kept. */
export const CACHE_PART_MAX_BYTES = 1024 * 1024
/** Writes settle for this long before the total is checked. */
const EVICTION_DELAY_MS = 2000

/** A message, as the cache keys it. */
export interface CachedMessage {
  accountId: string
  folder: string
  uidValidity: number
  uid: number
}

const STORES = ['folders', 'rows', 'conversations', 'structures', 'parts'] as const

function jsonSize(value: unknown): number {
  return JSON.stringify(value).length
}

/** Every key that starts with `prefix`: arrays sort after every other key part. */
function withPrefix(prefix: (string | number)[]): IDBKeyRange {
  return IDBKeyRange.bound(prefix, [...prefix, []])
}

/** "The whole message" has no path of its own and is never cached. */
function isWholeMessage(path: string): boolean {
  return path === '' || path === '-'
}

/** The last account list, so the mail screen can open with no answer from Eigenpost. */
export function readAccounts(): Promise<AccountListItem[] | null> {
  return readCache(null, async (db) => (await db.get('meta', 'accounts'))?.reply ?? null)
}

export function saveAccounts(reply: AccountListItem[]): Promise<void> {
  return withCache(undefined, async (db) => {
    await db.put('meta', { key: 'accounts', reply, savedAt: Date.now() })
  })
}

export function readFolders(accountId: string): Promise<FoldersResponse | null> {
  return readCache(null, async (db) => (await db.get('folders', accountId))?.reply ?? null)
}

export function saveFolders(accountId: string, reply: FoldersResponse): Promise<void> {
  return withCache(undefined, async (db) => {
    await db.put('folders', { accountId, reply, size: jsonSize(reply), savedAt: Date.now() })
    scheduleEviction()
  })
}

export function readFirstPage(accountId: string, folder: string, view: RowsView): Promise<RowsEntry | null> {
  return readCache(null, async (db) => (await db.get('rows', [accountId, folder, view])) ?? null)
}

export function saveFirstPage(
  accountId: string,
  folder: string,
  view: RowsView,
  uidValidity: number,
  rows: ListRow[],
): Promise<void> {
  return withCache(undefined, async (db) => {
    await db.put('rows', { accountId, folder, view, uidValidity, rows, size: jsonSize(rows), savedAt: Date.now() })
    scheduleEviction()
  })
}

/** `uid` of `folder` from a cached first page (either view), under `uidValidity`. */
export function readCachedRow(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number,
): Promise<ListRow | null> {
  return readCache(null, async (db) => {
    for (const view of ['conversations', 'messages'] as const) {
      const entry = await db.get('rows', [accountId, folder, view])
      const row = entry?.uidValidity === uidValidity ? entry.rows.find((r) => r.message.uid === uid) : undefined
      if (row !== undefined) return row
    }
    return null
  })
}

/** A list reply said `folder`'s UIDVALIDITY is `uidValidity`: entries under another one the
 * cache knows of go, since their UIDs named other messages. */
export function dropFolderIfRenumbered(accountId: string, folder: string, uidValidity: number): Promise<void> {
  return withCache(undefined, async (db) => {
    const pages = await db.getAll('rows', withPrefix([accountId, folder]))
    const old = pages.filter((page) => page.uidValidity !== uidValidity)
    if (old.length === 0) return
    const stale = new Set(old.map((page) => page.uidValidity))
    const tx = db.transaction(['rows', 'conversations', 'structures', 'parts'], 'readwrite')
    await inTransaction(tx.done, async () => {
      const conversations = tx.objectStore('conversations')
      const rows = tx.objectStore('rows')
      // A page saved since the read above is already the new numbering's: it stays.
      for (const { view } of old) {
        const page = await rows.get([accountId, folder, view])
        if (page !== undefined && page.uidValidity !== uidValidity) await rows.delete([accountId, folder, view])
      }
      for (const key of await conversations.getAllKeys(withPrefix([accountId, folder]))) {
        if (stale.has(key[3])) await conversations.delete(key)
      }
      for (const value of stale) {
        await tx.objectStore('structures').delete(withPrefix([accountId, folder, value]))
        await tx.objectStore('parts').delete(withPrefix([accountId, folder, value]))
      }
    })
  })
}

/** Removes everything cached for an account. */
export function dropAccount(accountId: string): Promise<void> {
  return withCache(undefined, async (db) => {
    const tx = db.transaction(STORES, 'readwrite')
    const range = withPrefix([accountId])
    await inTransaction(tx.done, async () => {
      await tx.objectStore('folders').delete(accountId)
      await tx.objectStore('rows').delete(range)
      await tx.objectStore('conversations').delete(range)
      await tx.objectStore('structures').delete(range)
      await tx.objectStore('parts').delete(range)
    })
  })
}

export function readConversation(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number,
): Promise<ConversationResponse | null> {
  return readCache(null, async (db) => (await db.get('conversations', [accountId, folder, uid, uidValidity]))?.reply ?? null)
}

export function saveConversation(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number,
  reply: ConversationResponse,
): Promise<void> {
  return withCache(undefined, async (db) => {
    await db.put('conversations', { accountId, folder, uid, uidValidity, reply, size: jsonSize(reply) })
    scheduleEviction()
  })
}

/** The message's entry read now, for least-recently-read eviction. Not awaited by readers. */
function touchStructure(key: [string, string, number, number]) {
  void withCache(undefined, async (db) => {
    const tx = db.transaction('structures', 'readwrite')
    await inTransaction(tx.done, async () => {
      const entry = await tx.store.get(key)
      if (entry !== undefined) await tx.store.put({ ...entry, readAt: Date.now() })
    })
  })
}

function touchPart(key: [string, string, number, number, string]) {
  void withCache(undefined, async (db) => {
    const tx = db.transaction('parts', 'readwrite')
    await inTransaction(tx.done, async () => {
      const entry = await tx.store.get(key)
      if (entry !== undefined) await tx.store.put({ ...entry, readAt: Date.now() })
    })
  })
}

/** `touch: false` is a look that isn't someone reading: eviction's order stays. */
export interface CacheReadOptions {
  touch?: boolean
}

export function readStructure(
  { accountId, folder, uidValidity, uid }: CachedMessage,
  { touch = true }: CacheReadOptions = {},
): Promise<MessageStructure | null> {
  return readCache(null, async (db) => {
    const key: [string, string, number, number] = [accountId, folder, uidValidity, uid]
    const entry = await db.get('structures', key)
    if (entry === undefined) return null
    if (touch) touchStructure(key)
    return entry.reply
  })
}

export function saveStructure(message: CachedMessage, reply: MessageStructure): Promise<void> {
  return withCache(undefined, async (db) => {
    await db.put('structures', { ...message, reply, size: jsonSize(reply), readAt: Date.now() })
    scheduleEviction()
  })
}

export function readPart(
  { accountId, folder, uidValidity, uid }: CachedMessage,
  path: string,
  { touch = true }: CacheReadOptions = {},
): Promise<FetchedPart | null> {
  if (isWholeMessage(path)) return Promise.resolve(null)
  return readCache(null, async (db) => {
    const key: [string, string, number, number, string] = [accountId, folder, uidValidity, uid, path]
    const entry = await db.get('parts', key)
    if (entry === undefined) return null
    if (touch) touchPart(key)
    return { bytes: entry.bytes, contentType: entry.contentType }
  })
}

/** Keeps a part unless it is the whole message or over `CACHE_PART_MAX_BYTES`. The caller
 * leaves attachments out. */
export function savePart(message: CachedMessage, path: string, part: FetchedPart): Promise<void> {
  const size = part.bytes.byteLength
  if (isWholeMessage(path) || size > CACHE_PART_MAX_BYTES) return Promise.resolve()
  return withCache(undefined, async (db) => {
    await db.put('parts', { ...message, path, ...part, size, readAt: Date.now() })
    scheduleEviction()
  })
}

async function storedBytes(db: CacheDatabase): Promise<number> {
  let total = 0
  for (const store of STORES) {
    let cursor = await db.transaction(store).store.index('size').openKeyCursor()
    while (cursor) {
      total += cursor.key
      cursor = await cursor.continue()
    }
  }
  return total
}

/** What the cache holds, in bytes. */
export function cacheSize(): Promise<number> {
  return withCache(0, storedBytes)
}

/** Deletes everything cached for this user. Nothing is lost: the server has it all. */
export function emptyCache(): Promise<void> {
  return withCache(undefined, async (db) => {
    const tx = db.transaction([...STORES, 'meta'], 'readwrite')
    await inTransaction(tx.done, async () => {
      await Promise.all([...STORES, 'meta' as const].map((store) => tx.objectStore(store).clear()))
    })
    nextCacheEpoch()
  })
}

/** Deletes one message's structure, parts and conversation; answers the bytes freed. */
async function deleteMessage(db: CacheDatabase, key: [string, string, number, number]): Promise<number> {
  const [accountId, folder, uidValidity, uid] = key
  const tx = db.transaction(['structures', 'parts', 'conversations'], 'readwrite')
  return inTransaction(tx.done, async () => {
    const structures = tx.objectStore('structures')
    const conversations = tx.objectStore('conversations')
    const conversationKey: [string, string, number, number] = [accountId, folder, uid, uidValidity]
    let freed = (await structures.get(key))?.size ?? 0
    freed += (await conversations.get(conversationKey))?.size ?? 0
    await structures.delete(key)
    await conversations.delete(conversationKey)
    let part = await tx.objectStore('parts').openCursor(withPrefix(key))
    while (part) {
      freed += part.value.size
      await part.delete()
      part = await part.continue()
    }
    return freed
  })
}

/** Past `limit`, deletes the least recently read messages until under `target`. */
export function evictIfOverLimit(limit = CACHE_LIMIT_BYTES, target = CACHE_TARGET_BYTES): Promise<void> {
  return withCache(undefined, async (db) => {
    let total = await storedBytes(db)
    if (total <= limit) return
    for (const key of await db.getAllKeysFromIndex('structures', 'readAt')) {
      if (total < target) return
      total -= await deleteMessage(db, key)
    }
  })
}

let evictionTimer: ReturnType<typeof setTimeout> | null = null

function scheduleEviction() {
  if (evictionTimer !== null) clearTimeout(evictionTimer)
  evictionTimer = setTimeout(() => {
    evictionTimer = null
    void evictIfOverLimit()
  }, EVICTION_DELAY_MS)
}
