/** Structure and parts through the cache (specs/024 contracts/cache.md). */
import 'fake-indexeddb/auto'
import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessagePart, MessageStructure } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return { ...actual, fetchStructure: vi.fn(), fetchMessagePart: vi.fn() }
})

import { fetchMessagePart, fetchStructure } from '@/lib/api'
import { setCacheUser } from './db'
import { cachedPart, cachedStructure } from './read-through'
import { readPart, readStructure } from './store'

const identity = { accountId: 'a1', folder: 'INBOX', uid: 1, uidValidity: 7 }
const structure: MessageStructure = { headers: {}, size: 10, text: '1', parts: [] }
const body: MessagePart = { path: '1', type: 'text/plain', charset: 'utf-8', size: 3, role: 'text' }
const fetched = { bytes: new Uint8Array([1, 2, 3]), contentType: 'text/plain' }

beforeEach(() => {
  vi.stubGlobal('indexedDB', new IDBFactory())
  window.localStorage.clear()
  setCacheUser('u1')
  vi.mocked(fetchStructure).mockReset().mockResolvedValue(structure)
  vi.mocked(fetchMessagePart).mockReset().mockResolvedValue(fetched)
})

afterEach(() => {
  setCacheUser(null)
  vi.unstubAllGlobals()
})

describe('cachedPart', () => {
  it('fetches and keeps a part once, then answers with no request', async () => {
    const onRequest = vi.fn()
    await cachedPart(identity, '1', body, { onRequest })
    await vi.waitFor(async () => expect(await readPart(identity, '1')).not.toBeNull())

    const again = await cachedPart(identity, '1', body, { onRequest })

    expect(again.bytes.byteLength).toBe(3)
    expect(fetchMessagePart).toHaveBeenCalledTimes(1)
    expect(onRequest).toHaveBeenCalledTimes(1)
  })

  it('fetches an attachment every time, never keeping it', async () => {
    const attachment: MessagePart = { ...body, role: 'attachment' }
    await cachedPart(identity, '1', attachment)
    await cachedPart(identity, '1', attachment)
    expect(fetchMessagePart).toHaveBeenCalledTimes(2)
    expect(await readPart(identity, '1')).toBeNull()
  })

  it('asks the server again under another UIDVALIDITY', async () => {
    await cachedPart(identity, '1', body)
    await vi.waitFor(async () => expect(await readPart(identity, '1')).not.toBeNull())
    await cachedPart({ ...identity, uidValidity: 8 }, '1', body)
    expect(fetchMessagePart).toHaveBeenCalledTimes(2)
  })

  it('without a UIDVALIDITY asks the server and keeps nothing', async () => {
    const unknown = { ...identity, uidValidity: undefined }
    await cachedPart(unknown, '1', body)
    await cachedPart(unknown, '1', body)
    expect(fetchMessagePart).toHaveBeenCalledTimes(2)
    expect(await readPart(identity, '1')).toBeNull()
  })
})

describe('cachedStructure', () => {
  it('fetches and keeps a structure once, then answers with no request', async () => {
    await cachedStructure(identity)
    await vi.waitFor(async () => expect(await readStructure(identity)).not.toBeNull())
    expect(await cachedStructure(identity)).toEqual(structure)
    expect(fetchStructure).toHaveBeenCalledTimes(1)
  })

  it('still answers when IndexedDB is unavailable', async () => {
    setCacheUser(null)
    vi.stubGlobal('indexedDB', undefined)
    setCacheUser('u1')
    expect(await cachedStructure(identity)).toEqual(structure)
  })

  it('passes a failed request on', async () => {
    vi.mocked(fetchStructure).mockRejectedValue(new TypeError('Failed to fetch'))
    await expect(cachedStructure(identity)).rejects.toBeInstanceOf(TypeError)
  })
})
