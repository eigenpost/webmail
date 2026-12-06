/** The record that lets the app open signed in with no answer from Eigenpost. */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { clearOfflineSession, noteAnswer, readOfflineSession, writeOfflineSession } from './offline-session'

const KEY = 'imapio-offline-session'
const KEEP_MAIL_KEY = 'imapio.keepMail'
const session = { userId: 'u1', isAdministrator: false, twoFactorEnabled: true }

function stored(): unknown {
  const raw = localStorage.getItem(KEY)
  return raw === null ? null : JSON.parse(raw)
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-11-20T10:00:00Z'))
  localStorage.clear()
  clearOfflineSession()
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe('offline session record', () => {
  it('is written with the answer time while this device keeps mail', () => {
    writeOfflineSession(session)
    expect(stored()).toEqual({ ...session, lastAnswerAt: '2026-11-20T10:00:00.000Z' })
    expect(readOfflineSession()).toEqual({ ...session, lastAnswerAt: '2026-11-20T10:00:00.000Z' })
  })

  it('is not written while keeping mail is off', () => {
    localStorage.setItem(KEEP_MAIL_KEY, 'off')
    writeOfflineSession(session)
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(readOfflineSession()).toBeNull()
  })

  it('is removed by clear', () => {
    writeOfflineSession(session)
    clearOfflineSession()
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(readOfflineSession()).toBeNull()
  })

  it('moves the answer time on at most once a minute', () => {
    writeOfflineSession(session)
    vi.setSystemTime(new Date('2026-11-20T10:00:30Z'))
    noteAnswer()
    expect(readOfflineSession()?.lastAnswerAt).toBe('2026-11-20T10:00:00.000Z')
    vi.setSystemTime(new Date('2026-11-20T10:01:00Z'))
    noteAnswer()
    expect(readOfflineSession()?.lastAnswerAt).toBe('2026-11-20T10:01:00.000Z')
    vi.setSystemTime(new Date('2026-11-20T10:01:59Z'))
    noteAnswer()
    expect(readOfflineSession()?.lastAnswerAt).toBe('2026-11-20T10:01:00.000Z')
  })

  it('an answer writes nothing without a record, or with keeping mail off', () => {
    noteAnswer()
    expect(localStorage.getItem(KEY)).toBeNull()

    writeOfflineSession(session)
    localStorage.setItem(KEEP_MAIL_KEY, 'off')
    vi.setSystemTime(new Date('2026-11-20T10:05:00Z'))
    noteAnswer()
    expect(readOfflineSession()?.lastAnswerAt).toBe('2026-11-20T10:00:00.000Z')
  })

  it.each([
    ['not JSON', '{'],
    ['not an object', '"u1"'],
    ['null', 'null'],
    ['an empty user id', JSON.stringify({ ...session, userId: '', lastAnswerAt: 'x' })],
    ['a missing flag', JSON.stringify({ userId: 'u1', isAdministrator: false, lastAnswerAt: 'x' })],
    ['a flag of the wrong type', JSON.stringify({ ...session, isAdministrator: 'no', lastAnswerAt: 'x' })],
    ['no answer time', JSON.stringify(session)],
  ])('counts %s as no record', (_name, raw) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    localStorage.setItem(KEY, raw)
    expect(readOfflineSession()).toBeNull()
  })

  it('counts storage that fails as no record', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    expect(readOfflineSession()).toBeNull()
    expect(warn).toHaveBeenCalled()
  })
})
