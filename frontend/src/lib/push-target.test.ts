/** The tapped notification's target, handed from the worker to the page through IndexedDB. */
import 'fake-indexeddb/auto'
import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { isPushTarget, putPushTarget, takePushTarget } from './push-target'

describe('isPushTarget', () => {
  it.each<[string, unknown, boolean]>([
    ['a message', { accountId: 'a1', folder: 'INBOX', uid: 42, uidValidity: 7 }, true],
    ['a folder', { accountId: 'a1', folder: 'Work' }, true],
    ['null', null, false],
    ['text', 'INBOX', false],
    ['no account', { folder: 'INBOX' }, false],
    ['no folder', { accountId: 'a1' }, false],
    ['an account that is not text', { accountId: 1, folder: 'INBOX' }, false],
    ['a uid that is not a number', { accountId: 'a1', folder: 'INBOX', uid: '42' }, false],
    ['a uidValidity that is not a number', { accountId: 'a1', folder: 'INBOX', uid: 42, uidValidity: '7' }, false],
  ])('%s: %s', (_case, value, expected) => {
    expect(isPushTarget(value)).toBe(expected)
  })
})

describe('putPushTarget and takePushTarget', () => {
  beforeEach(() => {
    vi.stubGlobal('indexedDB', new IDBFactory())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('has nothing to take at first', async () => {
    expect(await takePushTarget()).toBeNull()
  })

  it('takes the latest target once', async () => {
    await putPushTarget({ accountId: 'a1', folder: 'INBOX', uid: 1, uidValidity: 7 })
    await putPushTarget({ accountId: 'a2', folder: 'Work' })
    expect(await takePushTarget()).toEqual({ accountId: 'a2', folder: 'Work' })
    expect(await takePushTarget()).toBeNull()
  })
})
