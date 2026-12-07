/**
 * The local mail cache's database: one IndexedDB database
 * per Eigenpost user, deleted whole on sign-out. The cache is disposable, so all access goes
 * through `withCache`: without IndexedDB, without a user, with keeping turned off on this
 * device, or on any failure, the caller gets its fallback (a miss or a no-op), and the
 * failure is logged once.
 */
import { deleteDB, openDB, type DBSchema, type IDBPDatabase } from 'idb'
import type { AccountListItem, ConversationResponse, FoldersResponse, MessageStructure } from '@eigenpost/api/types'
import type { ListRow } from '@/components/message-list/list-state'

/** The two kinds of first page a folder has. */
export type RowsView = 'conversations' | 'messages'

/** `size` is the entry's stored bytes (approximate outside `parts`), indexed so the total
 * can be summed without reading the entries. */
export interface FoldersEntry {
  accountId: string
  reply: FoldersResponse
  size: number
  savedAt: number
}

export interface RowsEntry {
  accountId: string
  folder: string
  view: RowsView
  uidValidity: number
  rows: ListRow[]
  size: number
  savedAt: number
}

export interface ConversationEntry {
  accountId: string
  folder: string
  uid: number
  uidValidity: number
  reply: ConversationResponse
  size: number
}

export interface StructureEntry {
  accountId: string
  folder: string
  uidValidity: number
  uid: number
  reply: MessageStructure
  size: number
  readAt: number
}

export interface PartEntry {
  accountId: string
  folder: string
  uidValidity: number
  uid: number
  path: string
  bytes: Uint8Array<ArrayBuffer>
  contentType: string
  size: number
  readAt: number
}

/** Whole replies that aren't per account, by name. */
export interface MetaEntry {
  key: 'accounts'
  reply: AccountListItem[]
  savedAt: number
}

export interface CacheSchema extends DBSchema {
  folders: { key: string; value: FoldersEntry; indexes: { size: number } }
  rows: { key: [string, string, RowsView]; value: RowsEntry; indexes: { size: number } }
  conversations: { key: [string, string, number, number]; value: ConversationEntry; indexes: { size: number } }
  structures: {
    key: [string, string, number, number]
    value: StructureEntry
    indexes: { size: number; readAt: number }
  }
  parts: { key: [string, string, number, number, string]; value: PartEntry; indexes: { size: number } }
  meta: { key: string; value: MetaEntry }
}

export type CacheDatabase = IDBPDatabase<CacheSchema>

export const DATABASE_PREFIX = 'imapio-cache-' // Stored name, kept from before the rename.
const DATABASE_VERSION = 2
/** Per device, not a synced preference: a shared computer's choice stays on that computer. */
const KEEP_MAIL_KEY = 'imapio.keepMail' // Stored name, kept from before the rename.
/** A read slower than this counts as a miss, so a stuck database can't hold up mail. */
const READ_TIMEOUT_MS = 1000
/** Sign-out waits this long at most for the wipe before showing the sign-in screen. */
const WIPE_TIMEOUT_MS = 2000

let userId: string | null = null
/** The last user, for browsers that can't list their databases. */
let lastUserId: string | null = null
let connection: Promise<CacheDatabase | null> | null = null
let broken = false
let logged = false
/** Changes whenever the cache was emptied or changed hands. */
let epoch = 0

function logOnce(err: unknown) {
  if (logged) return
  logged = true
  console.warn('Mail cache unavailable', err)
}

function forgetConnection() {
  const closing = connection
  connection = null
  void closing?.then((db) => db?.close())
}

/** Whether this device keeps mail. Read each time, so another tab's change holds here too. */
export function keepsMail(): boolean {
  try {
    return window.localStorage.getItem(KEEP_MAIL_KEY) !== 'off'
  } catch (err) {
    logOnce(err)
    return true
  }
}

function connect(): Promise<CacheDatabase | null> {
  if (userId === null || broken || typeof indexedDB === 'undefined' || !keepsMail()) return Promise.resolve(null)
  connection ??= openDB<CacheSchema>(`${DATABASE_PREFIX}${userId}`, DATABASE_VERSION, {
    // Each step adds only what its version brought, so an older database keeps what it holds.
    upgrade(db, oldVersion) {
      if (oldVersion < 1) createFirstStores(db)
      if (oldVersion < 2) db.createObjectStore('meta', { keyPath: 'key' })
    },
    // Another tab is deleting the database (sign-out) or upgrading it: let it.
    blocking: forgetConnection,
    terminated: forgetConnection,
  }).catch((err: unknown) => {
    logOnce(err)
    broken = true
    return null
  })
  return connection
}

function createFirstStores(db: CacheDatabase) {
  db.createObjectStore('folders', { keyPath: 'accountId' }).createIndex('size', 'size')
  db.createObjectStore('rows', { keyPath: ['accountId', 'folder', 'view'] }).createIndex('size', 'size')
  db.createObjectStore('conversations', { keyPath: ['accountId', 'folder', 'uid', 'uidValidity'] }).createIndex(
    'size',
    'size',
  )
  const structures = db.createObjectStore('structures', { keyPath: ['accountId', 'folder', 'uidValidity', 'uid'] })
  structures.createIndex('size', 'size')
  structures.createIndex('readAt', 'readAt')
  db.createObjectStore('parts', { keyPath: ['accountId', 'folder', 'uidValidity', 'uid', 'path'] }).createIndex(
    'size',
    'size',
  )
}

/** Whose cache is in use; `null` on sign-out, which makes every access a miss or no-op. */
export function setCacheUser(next: string | null) {
  if (next === userId) return
  forgetConnection()
  userId = next
  if (next !== null) lastUserId = next
  broken = false
  epoch += 1
}

/** Whatever was remembered about the cache's contents holds only within one epoch. */
export function cacheEpoch(): number {
  return epoch
}

/** The cache was just emptied. */
export function nextCacheEpoch() {
  epoch += 1
}

/** Whether a read could hit: otherwise there is nothing worth waiting for. */
export function cacheAvailable(): boolean {
  return userId !== null && !broken && typeof indexedDB !== 'undefined' && keepsMail()
}

/** Runs `work` on the database, or answers `fallback` when that isn't possible. */
export async function withCache<T>(fallback: T, work: (db: CacheDatabase) => Promise<T>): Promise<T> {
  try {
    const db = await connect()
    return db === null ? fallback : await work(db)
  } catch (err) {
    logOnce(err)
    return fallback
  }
}

/** `withCache` for reads: one that takes too long counts as a miss. */
export function readCache<T>(fallback: T, work: (db: CacheDatabase) => Promise<T>): Promise<T> {
  return new Promise<T>((resolve) => {
    const timer = setTimeout(() => {
      logOnce(new Error(`read took over ${READ_TIMEOUT_MS} ms`))
      resolve(fallback)
    }, READ_TIMEOUT_MS)
    void withCache(fallback, work).then((value) => {
      clearTimeout(timer)
      resolve(value)
    })
  })
}

/** Runs `work` in the transaction `done` belongs to, settling once both have. */
export async function inTransaction<T>(done: Promise<void>, work: () => Promise<T>): Promise<T> {
  const [value] = await Promise.all([work(), done])
  return value
}

async function deleteDatabases(): Promise<void> {
  const listed = typeof indexedDB.databases === 'function' ? await indexedDB.databases() : []
  const names = new Set(listed.flatMap(({ name }) => (name?.startsWith(DATABASE_PREFIX) ? [name] : [])))
  if (lastUserId !== null) names.add(`${DATABASE_PREFIX}${lastUserId}`)
  await Promise.all([...names].map((name) => deleteDB(name)))
}

/** Never rejects, and gives up after `WIPE_TIMEOUT_MS`. */
async function deleteDatabasesInTime(): Promise<void> {
  if (typeof indexedDB === 'undefined') return
  await new Promise<void>((resolve) => {
    const timer = setTimeout(() => {
      logOnce(new Error(`wipe took over ${WIPE_TIMEOUT_MS} ms`))
      resolve()
    }, WIPE_TIMEOUT_MS)
    deleteDatabases()
      .catch(logOnce)
      .finally(() => {
        clearTimeout(timer)
        resolve()
      })
  })
}

/** Deletes every user's cache: nobody is signed in now, so none of it may stay. */
export async function wipeCaches(): Promise<void> {
  setCacheUser(null)
  await deleteDatabasesInTime()
}

/** Turns keeping mail on or off on this device; off deletes what it holds. */
export async function setKeepsMail(on: boolean): Promise<void> {
  try {
    if (on) window.localStorage.removeItem(KEEP_MAIL_KEY)
    else window.localStorage.setItem(KEEP_MAIL_KEY, 'off')
  } catch (err) {
    logOnce(err)
  }
  if (on) return
  forgetConnection()
  nextCacheEpoch()
  await deleteDatabasesInTime()
}
