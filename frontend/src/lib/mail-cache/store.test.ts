/** The cache's stores against docs/api/pages-and-branding.md#test-vectors-local-mail-cache. */
import 'fake-indexeddb/auto'
import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ListRow } from '@/components/message-list/list-state'
import type { MessageStructure } from '@eigenpost/api/types'
import { cacheAvailable, keepsMail, readCache, setCacheUser, setKeepsMail, wipeCaches } from './db'
import {
  CACHE_PART_MAX_BYTES,
  cacheSize,
  dropAccount,
  dropFolderIfRenumbered,
  emptyCache,
  evictIfOverLimit,
  readFirstPage,
  readFolders,
  readPart,
  readStructure,
  saveFirstPage,
  saveFolders,
  savePart,
  saveStructure,
  type CachedMessage,
} from './store'

const message = (uid: number, extra: Partial<CachedMessage> = {}): CachedMessage => ({
  accountId: 'a1',
  folder: 'INBOX',
  uidValidity: 7,
  uid,
  ...extra,
})

const part = (size: number) => ({ bytes: new Uint8Array(size), contentType: 'text/plain' })

const structure: MessageStructure = { headers: {}, size: 10, text: '1', parts: [] }

const pageRows = (uid: number) => [{ folder: 'INBOX', message: { uid } }] as unknown as ListRow[]

async function databaseNames(): Promise<(string | undefined)[]> {
  return (await indexedDB.databases()).map(({ name }) => name)
}

beforeEach(() => {
  vi.stubGlobal('indexedDB', new IDBFactory())
  window.localStorage.clear()
  setCacheUser('u1')
})

afterEach(async () => {
  setCacheUser(null)
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('parts', () => {
  it('answers a kept part', async () => {
    await savePart(message(1), '1', part(10))
    const hit = await readPart(message(1), '1')
    expect(hit?.bytes.byteLength).toBe(10)
    expect(hit?.contentType).toBe('text/plain')
  })

  it('misses an absent part', async () => {
    expect(await readPart(message(1), '1')).toBeNull()
  })

  it('misses under another UIDVALIDITY', async () => {
    await savePart(message(1), '1', part(10))
    expect(await readPart(message(1, { uidValidity: 8 }), '1')).toBeNull()
  })

  it('keeps a part of exactly the limit and not one over it', async () => {
    await savePart(message(1), '1', part(CACHE_PART_MAX_BYTES))
    await savePart(message(1), '2', part(CACHE_PART_MAX_BYTES + 1))
    expect(await readPart(message(1), '1')).not.toBeNull()
    expect(await readPart(message(1), '2')).toBeNull()
  })

  it.each(['-', ''])('never keeps the whole message (path %j)', async (path) => {
    await savePart(message(1), path, part(10))
    expect(await readPart(message(1), path)).toBeNull()
    expect(await cacheSize()).toBe(0)
  })

  it('updates readAt on a read, unless told not to', async () => {
    const now = vi.spyOn(Date, 'now').mockReturnValue(1000)
    await savePart(message(1), '1', part(10))
    now.mockReturnValue(2000)
    await readPart(message(1), '1', { touch: false })
    const stored = () =>
      readCache(0, async (db) => (await db.get('parts', ['a1', 'INBOX', 7, 1, '1']))?.readAt ?? 0)
    expect(await stored()).toBe(1000)
    await readPart(message(1), '1')
    await vi.waitFor(async () => expect(await stored()).toBe(2000))
  })
})

describe('a list reply with a new UIDVALIDITY', () => {
  it("deletes the folder's old entries and nothing else", async () => {
    await saveFirstPage('a1', 'INBOX', 'messages', 7, pageRows(1))
    await saveStructure(message(1), structure)
    await savePart(message(1), '1', part(10))
    await saveFirstPage('a1', 'Sent', 'messages', 7, pageRows(2))
    await saveStructure(message(2, { folder: 'Sent' }), structure)

    await dropFolderIfRenumbered('a1', 'INBOX', 8)

    expect(await readFirstPage('a1', 'INBOX', 'messages')).toBeNull()
    expect(await readStructure(message(1))).toBeNull()
    expect(await readPart(message(1), '1')).toBeNull()
    expect(await readFirstPage('a1', 'Sent', 'messages')).not.toBeNull()
    expect(await readStructure(message(2, { folder: 'Sent' }))).not.toBeNull()
  })

  it('leaves the folder alone under the same one', async () => {
    await saveFirstPage('a1', 'INBOX', 'messages', 7, pageRows(1))
    await saveStructure(message(1), structure)
    await dropFolderIfRenumbered('a1', 'INBOX', 7)
    expect(await readStructure(message(1))).not.toBeNull()
  })
})

describe('eviction', () => {
  it('past the limit, deletes the oldest-read messages until under the target', async () => {
    const now = vi.spyOn(Date, 'now')
    for (const uid of [1, 2, 3]) {
      now.mockReturnValue(uid * 1000)
      await saveStructure(message(uid), structure)
      await savePart(message(uid), '1', part(1000))
    }
    const one = (await cacheSize()) / 3

    await evictIfOverLimit(one * 2.5, one * 1.5)

    expect(await readStructure(message(1), { touch: false })).toBeNull()
    expect(await readPart(message(1), '1', { touch: false })).toBeNull()
    expect(await readStructure(message(2), { touch: false })).toBeNull()
    expect(await readStructure(message(3), { touch: false })).not.toBeNull()
  })

  it('deletes nothing under the limit', async () => {
    await saveStructure(message(1), structure)
    await evictIfOverLimit(Number.MAX_SAFE_INTEGER, 0)
    expect(await readStructure(message(1), { touch: false })).not.toBeNull()
  })
})

describe('sign-out and removal', () => {
  it('sign-out deletes every database, and answers once it has', async () => {
    await saveStructure(message(1), structure)
    setCacheUser('u2')
    await saveStructure(message(1), structure)
    expect(await databaseNames()).toHaveLength(2)

    await wipeCaches()

    expect(await databaseNames()).toEqual([])
    expect(cacheAvailable()).toBe(false)
  })

  it("one user never reads another's", async () => {
    await saveStructure(message(1), structure)
    setCacheUser('u2')
    expect(await readStructure(message(1))).toBeNull()
  })

  it("removing an account deletes that account's entries only", async () => {
    await saveFolders('a1', { folders: [], specialFolders: { trash: null, archive: null }, subscriptionKnown: false })
    await saveFirstPage('a1', 'INBOX', 'messages', 7, pageRows(1))
    await saveStructure(message(1), structure)
    await savePart(message(1), '1', part(10))
    await saveStructure(message(1, { accountId: 'a2' }), structure)

    await dropAccount('a1')

    expect(await readFolders('a1')).toBeNull()
    expect(await readFirstPage('a1', 'INBOX', 'messages')).toBeNull()
    expect(await readStructure(message(1))).toBeNull()
    expect(await readPart(message(1), '1')).toBeNull()
    expect(await readStructure(message(1, { accountId: 'a2' }))).not.toBeNull()
  })

  it('Empty leaves a size of zero', async () => {
    await savePart(message(1), '1', part(100))
    expect(await cacheSize()).toBeGreaterThanOrEqual(100)
    await emptyCache()
    expect(await cacheSize()).toBe(0)
  })
})

describe('without a cache', () => {
  it('without IndexedDB every read misses and every write is a no-op', async () => {
    setCacheUser(null)
    vi.stubGlobal('indexedDB', undefined)
    setCacheUser('u1')

    expect(cacheAvailable()).toBe(false)
    await saveStructure(message(1), structure)
    await savePart(message(1), '1', part(10))
    expect(await readStructure(message(1))).toBeNull()
    expect(await readPart(message(1), '1')).toBeNull()
    expect(await cacheSize()).toBe(0)
  })

  it('a read slower than a second counts as a miss', async () => {
    const answer = await readCache('miss', () => new Promise<string>(() => {}))
    expect(answer).toBe('miss')
  })
})

describe('keeping mail on this device', () => {
  it('is on by default', () => {
    expect(keepsMail()).toBe(true)
    expect(cacheAvailable()).toBe(true)
  })

  it('off deletes what the device holds, then misses and stores nothing', async () => {
    await saveStructure(message(1), structure)
    expect(await databaseNames()).toHaveLength(1)

    await setKeepsMail(false)

    expect(await databaseNames()).toEqual([])
    expect(keepsMail()).toBe(false)
    expect(cacheAvailable()).toBe(false)
    await saveStructure(message(1), structure)
    expect(await readStructure(message(1))).toBeNull()
    expect(await databaseNames()).toEqual([])
  })

  it("off set by another tab stops this one's reads", async () => {
    await saveStructure(message(1), structure)
    window.localStorage.setItem('imapio.keepMail', 'off')
    expect(await readStructure(message(1))).toBeNull()
  })

  it('stays off through a sign-out', async () => {
    await setKeepsMail(false)
    await wipeCaches()
    setCacheUser('u1')
    expect(keepsMail()).toBe(false)
  })

  it('on again stores mail again', async () => {
    await setKeepsMail(false)
    await setKeepsMail(true)
    expect(window.localStorage.getItem('imapio.keepMail')).toBeNull()
    await saveStructure(message(1), structure)
    expect(await readStructure(message(1))).not.toBeNull()
  })
})
