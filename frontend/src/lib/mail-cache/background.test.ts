/** Fetching ahead and reading folders ahead (specs/024 R4, FR-006, FR-007, FR-009). */
import 'fake-indexeddb/auto'
import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Folder, MessageStructure, MessageSummary } from '@/lib/api-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    fetchStructure: vi.fn(),
    fetchMessagePart: vi.fn(),
    setMessageFlags: vi.fn(),
    listMessages: vi.fn(),
    listConversations: vi.fn(),
  }
})

import { ApiError, fetchMessagePart, fetchStructure, listConversations, listMessages, setMessageFlags } from '@/lib/api'
import { setCacheUser, setKeepsMail } from './db'
import { cancelPrefetch, prefetchFirstPage } from './prefetch'
import { beginAsking, setConnectionDown } from './request-activity'
import { readFirstPage, readPart, readStructure, saveFirstPage, type CachedMessage } from './store'
import { cancelWarmFolders, warmFolders } from './warm-folders'

const message = (uid: number): CachedMessage => ({ accountId: 'a1', folder: 'INBOX', uidValidity: 7, uid })
const messages = (count: number) => Array.from({ length: count }, (_, i) => message(count - i))

const textStructure: MessageStructure = {
  headers: {},
  size: 10,
  text: '1',
  parts: [{ path: '1', type: 'text/plain', charset: 'utf-8', size: 3, role: 'text' }],
}

const fetchedUids = () => vi.mocked(fetchStructure).mock.calls.map((call) => call[2])

function setSaveData(on: boolean) {
  Object.defineProperty(navigator, 'connection', { value: { saveData: on }, configurable: true })
}

/** Moves the faked clock on, letting the database's real callbacks run in between. */
async function advance(ms: number) {
  for (let elapsed = 0; elapsed < ms; elapsed += 100) {
    await vi.advanceTimersByTimeAsync(100)
    await new Promise((resolve) => setImmediate(resolve))
  }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  vi.stubGlobal('indexedDB', new IDBFactory())
  window.localStorage.clear()
  setSaveData(false)
  setConnectionDown(false)
  setCacheUser('u1')
  vi.mocked(fetchStructure).mockReset().mockResolvedValue(textStructure)
  vi.mocked(fetchMessagePart)
    .mockReset()
    .mockResolvedValue({ bytes: new Uint8Array([1, 2, 3]), contentType: 'text/plain' })
  vi.mocked(setMessageFlags).mockReset()
  vi.mocked(listMessages).mockReset()
  vi.mocked(listConversations).mockReset()
})

afterEach(() => {
  cancelPrefetch()
  cancelWarmFolders()
  setCacheUser(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('fetching ahead', () => {
  it('reads structure and body of the newest messages, newest first, and sets no flag', async () => {
    prefetchFirstPage('a1', 'INBOX', messages(3))
    await advance(3000)

    expect(fetchedUids()).toEqual([3, 2, 1])
    expect(vi.mocked(fetchMessagePart)).toHaveBeenCalledTimes(3)
    expect(setMessageFlags).not.toHaveBeenCalled()
    expect(vi.mocked(fetchStructure).mock.calls[0][4]).toMatchObject({ background: true })
    expect(await readStructure(message(3), { touch: false })).not.toBeNull()
    expect(await readPart(message(3), '1', { touch: false })).not.toBeNull()
  })

  it('takes only the newest 20', async () => {
    prefetchFirstPage('a1', 'INBOX', messages(25))
    await advance(6000)
    expect(fetchedUids()).toHaveLength(20)
    expect(fetchedUids()).not.toContain(5)
  })

  it('reads two messages at a time', async () => {
    const finish: (() => void)[] = []
    vi.mocked(fetchStructure).mockImplementation(
      () =>
        new Promise((resolve) => {
          finish.push(() => resolve(textStructure))
        }),
    )
    prefetchFirstPage('a1', 'INBOX', messages(5))
    await advance(3000)
    expect(fetchStructure).toHaveBeenCalledTimes(2)
    finish[0]()
    await advance(1000)
    expect(fetchStructure).toHaveBeenCalledTimes(3)
  })

  it('reads the cid: pictures an HTML body shows, not its attachments', async () => {
    vi.mocked(fetchStructure).mockResolvedValue({
      headers: {},
      size: 10,
      html: '1',
      parts: [
        { path: '1', type: 'text/html', charset: 'utf-8', size: 40, role: 'html' },
        { path: '2', type: 'image/png', size: 5, role: 'inline', contentId: 'pic' },
        { path: '3', type: 'application/pdf', size: 5, role: 'attachment', filename: 'a.pdf' },
      ],
    } as MessageStructure)
    vi.mocked(fetchMessagePart).mockImplementation((_account, _folder, _uid, path) =>
      Promise.resolve({
        bytes: new TextEncoder().encode(path === '1' ? '<img src="cid:pic">' : 'x'),
        contentType: path === '1' ? 'text/html; charset=utf-8' : 'image/png',
      }),
    )
    prefetchFirstPage('a1', 'INBOX', messages(1))
    await advance(3000)
    expect(vi.mocked(fetchMessagePart).mock.calls.map((call) => call[3])).toEqual(['1', '2'])
  })

  it('gives way while the person waits on something', async () => {
    const finished = beginAsking()
    prefetchFirstPage('a1', 'INBOX', messages(2))
    await advance(5000)
    expect(fetchStructure).not.toHaveBeenCalled()
    finished()
    await advance(3000)
    expect(fetchStructure).toHaveBeenCalledTimes(2)
  })

  it('waits while the connection is down', async () => {
    setConnectionDown(true)
    prefetchFirstPage('a1', 'INBOX', messages(1))
    await advance(5000)
    expect(fetchStructure).not.toHaveBeenCalled()
    setConnectionDown(false)
    await advance(3000)
    expect(fetchStructure).toHaveBeenCalledTimes(1)
  })

  it('stays off with saveData', async () => {
    setSaveData(true)
    prefetchFirstPage('a1', 'INBOX', messages(2))
    await advance(3000)
    expect(fetchStructure).not.toHaveBeenCalled()
  })

  it('stays off while keeping mail is off', async () => {
    await setKeepsMail(false)
    prefetchFirstPage('a1', 'INBOX', messages(2))
    await advance(3000)
    expect(fetchStructure).not.toHaveBeenCalled()
  })

  it('tries a message once, however often the first page reloads', async () => {
    vi.mocked(fetchStructure).mockRejectedValue(new ApiError({ status: 500, code: undefined, message: 'x' }))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    prefetchFirstPage('a1', 'INBOX', messages(1))
    await advance(3000)
    prefetchFirstPage('a1', 'INBOX', messages(1))
    await advance(3000)
    expect(fetchStructure).toHaveBeenCalledTimes(1)
    expect(warn).toHaveBeenCalledTimes(1)
    warn.mockRestore()
  })

  it('stops the run when the server is unreachable', async () => {
    vi.mocked(fetchStructure).mockRejectedValue(new TypeError('Failed to fetch'))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    prefetchFirstPage('a1', 'INBOX', messages(10))
    await advance(3000)
    expect(vi.mocked(fetchStructure).mock.calls.length).toBeLessThanOrEqual(2)
    warn.mockRestore()
  })

  it('drops what is queued when cancelled', async () => {
    prefetchFirstPage('a1', 'INBOX', messages(2))
    cancelPrefetch()
    await advance(3000)
    expect(fetchStructure).not.toHaveBeenCalled()
  })
})

describe('reading folders ahead', () => {
  const folder = (name: string, attributes: string[] = []): Folder => ({
    name,
    delimiter: '/',
    attributes,
    uidValidity: 1,
    exists: 1,
    unseen: 0,
    uidNext: 2,
  })

  const summary = { uid: 9, envelope: { date: '2026-10-01T10:00:00Z' }, flags: [] } as unknown as MessageSummary

  beforeEach(() => {
    vi.mocked(listMessages).mockResolvedValue({ messages: [summary], uidValidity: 3 })
    vi.mocked(listConversations).mockResolvedValue({
      uidValidity: 3,
      conversations: [
        {
          latest: summary,
          count: 2,
          participants: [],
          unread: false,
          flagged: false,
          hasAttachments: false,
          members: [],
        },
      ],
    })
  })

  const readFolders = () => [
    ...vi.mocked(listMessages).mock.calls.map((call) => call[1]),
    ...vi.mocked(listConversations).mock.calls.map((call) => call[1]),
  ]

  it('reads the main folders only, with the view each shows, and keeps their rows', async () => {
    const folders = ['INBOX', 'Sent', 'Drafts', 'Archive', 'Spam', 'Trash', 'Projects'].map((name) => folder(name))
    folders.push(folder('[Gmail]/All Mail', ['\\All']))
    warmFolders('a1', folders, true)
    await advance(10000)

    expect(vi.mocked(listConversations).mock.calls.map((call) => call[1]).sort()).toEqual(['Archive', 'Sent'])
    expect(vi.mocked(listMessages).mock.calls.map((call) => call[1]).sort()).toEqual(['Drafts', 'Spam', 'Trash'])
    expect(vi.mocked(listMessages).mock.calls[0][2]).toMatchObject({ background: true })
    const sent = await readFirstPage('a1', 'Sent', 'conversations')
    expect(sent?.uidValidity).toBe(3)
    expect(sent?.rows[0].conversation?.count).toBe(2)
    const trash = await readFirstPage('a1', 'Trash', 'messages')
    expect(trash?.rows[0].message.uid).toBe(9)
  })

  it('with conversations off reads every folder as messages', async () => {
    warmFolders('a1', [folder('Sent')], false)
    await advance(7000)
    expect(listConversations).not.toHaveBeenCalled()
    expect(await readFirstPage('a1', 'Sent', 'messages')).not.toBeNull()
  })

  it('reads one folder at a time', async () => {
    const finish: (() => void)[] = []
    vi.mocked(listMessages).mockImplementation(
      () =>
        new Promise((resolve) => {
          finish.push(() => resolve({ messages: [summary], uidValidity: 3 }))
        }),
    )
    warmFolders('a1', [folder('Drafts'), folder('Trash')], false)
    await advance(9000)
    expect(listMessages).toHaveBeenCalledTimes(1)
    finish[0]()
    await advance(2000)
    expect(listMessages).toHaveBeenCalledTimes(2)
  })

  it('takes one folder per role, the shortest name', async () => {
    warmFolders('a1', [folder('Archive/Sent'), folder('Sent')], false)
    await advance(8000)
    expect(readFolders()).toEqual(['Sent'])
  })

  it('skips a folder with a first page kept', async () => {
    await saveFirstPage('a1', 'Sent', 'messages', 3, [])
    warmFolders('a1', [folder('Sent')], false)
    await advance(8000)
    expect(readFolders()).toEqual([])
  })

  it('reads a folder once per session', async () => {
    vi.mocked(listMessages).mockResolvedValue({ messages: [], uidValidity: 3 })
    warmFolders('a1', [folder('Sent')], false)
    await advance(8000)
    warmFolders('a1', [folder('Sent')], false)
    await advance(8000)
    expect(listMessages).toHaveBeenCalledTimes(1)
  })

  it('waits for fetching ahead to finish', async () => {
    const finish: (() => void)[] = []
    vi.mocked(fetchStructure).mockImplementation(
      () =>
        new Promise((resolve) => {
          finish.push(() => resolve(textStructure))
        }),
    )
    prefetchFirstPage('a1', 'INBOX', messages(1))
    warmFolders('a1', [folder('Sent')], false)
    await advance(9000)
    expect(listMessages).not.toHaveBeenCalled()
    finish[0]()
    await advance(3000)
    expect(listMessages).toHaveBeenCalledTimes(1)
  })

  it('gives way while the person waits on something', async () => {
    const finished = beginAsking()
    warmFolders('a1', [folder('Sent')], false)
    await advance(9000)
    expect(listMessages).not.toHaveBeenCalled()
    finished()
    await advance(7000)
    expect(listMessages).toHaveBeenCalledTimes(1)
  })

  it('moves on after a failure, and stops when the server is unreachable', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(listMessages).mockRejectedValueOnce(new ApiError({ status: 500, code: undefined, message: 'x' }))
    warmFolders('a1', [folder('Drafts'), folder('Trash')], false)
    await advance(9000)
    expect(listMessages).toHaveBeenCalledTimes(2)

    vi.mocked(listMessages).mockReset().mockRejectedValue(new TypeError('Failed to fetch'))
    setCacheUser('u2')
    warmFolders('a1', [folder('Drafts'), folder('Trash')], false)
    await advance(9000)
    expect(listMessages).toHaveBeenCalledTimes(1)
    warn.mockRestore()
  })

  it.each([
    ['saveData', () => setSaveData(true)],
    ['keeping mail off', () => setKeepsMail(false)],
  ])('stays off with %s', async (_name, turnOff) => {
    await turnOff()
    warmFolders('a1', [folder('Sent')], false)
    await advance(8000)
    expect(listMessages).not.toHaveBeenCalled()
  })

  it('drops what is queued when cancelled', async () => {
    warmFolders('a1', [folder('Sent')], false)
    cancelWarmFolders()
    await advance(8000)
    expect(listMessages).not.toHaveBeenCalled()
  })
})
