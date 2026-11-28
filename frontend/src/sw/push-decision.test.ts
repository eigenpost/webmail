/** The worker's decisions on a push, as pure functions. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mustAlwaysShow, openPath, parsePushPayload } from './push-decision'

const IPHONE =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1'
const IPHONE_CHROME =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/124.0.6367.88 Mobile/15E148 Safari/604.1'
const IPAD =
  'Mozilla/5.0 (iPad; CPU OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1'
const MAC_SAFARI =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15'
const MAC_CHROME =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36'
const MAC_FIREFOX = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 14.4; rv:125.0) Gecko/20100101 Firefox/125.0'
const MAC_EDGE =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36 Edg/124.0.0.0'
const ANDROID =
  'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36'
const WINDOWS =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('parsePushPayload', () => {
  it('reads a full payload', () => {
    const payload = {
      kind: 'arrived',
      title: 'Alice Example',
      body: 'Lunch on Friday?',
      tag: 'arrived:a1:INBOX',
      badge: 3,
      open: { accountId: 'a1', folder: 'INBOX', uid: 42, uidValidity: 7 },
    }
    expect(parsePushPayload(JSON.stringify(payload))).toEqual(payload)
  })

  it('reads a folder-only target and a reauth push without a target', () => {
    expect(
      parsePushPayload(
        JSON.stringify({ kind: 'arrived', title: '3 new messages', body: '', tag: 't', badge: 3, open: { accountId: 'a1', folder: 'Work' } }),
      )?.open,
    ).toEqual({ accountId: 'a1', folder: 'Work' })
    expect(
      parsePushPayload(JSON.stringify({ kind: 'reauth', title: 'Sign in again', body: '', tag: 'reauth:a1', badge: 0, open: null })),
    ).toEqual({ kind: 'reauth', title: 'Sign in again', body: '', tag: 'reauth:a1', badge: 0, open: null })
  })

  it('fills in a missing body, tag, badge and target', () => {
    expect(parsePushPayload(JSON.stringify({ kind: 'arrived', title: 'New mail' }))).toEqual({
      kind: 'arrived',
      title: 'New mail',
      body: '',
      tag: 'arrived',
      badge: 0,
      open: null,
    })
  })

  it('drops a negative badge and a target of the wrong shape', () => {
    const parsed = parsePushPayload(
      JSON.stringify({ kind: 'arrived', title: 'x', badge: -1, open: { accountId: 'a1', folder: 'INBOX', uid: '42' } }),
    )
    expect(parsed?.badge).toBe(0)
    expect(parsed?.open).toBeNull()
  })

  it.each([
    ['not JSON', '{'],
    ['not an object', '"hello"'],
    ['null', 'null'],
    ['an unknown kind', JSON.stringify({ kind: 'other', title: 'x' })],
    ['no kind', JSON.stringify({ title: 'x' })],
    ['no title', JSON.stringify({ kind: 'arrived' })],
    ['a title that is not text', JSON.stringify({ kind: 'arrived', title: 3 })],
  ])('refuses %s', (_case, text) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    expect(parsePushPayload(text)).toBeNull()
  })
})

describe('mustAlwaysShow', () => {
  it.each([
    ['iPhone Safari', IPHONE, true],
    ['iPhone Chrome', IPHONE_CHROME, true],
    ['iPad', IPAD, true],
    ['Mac Safari', MAC_SAFARI, true],
    ['Mac Chrome', MAC_CHROME, false],
    ['Mac Firefox', MAC_FIREFOX, false],
    ['Mac Edge', MAC_EDGE, false],
    ['Android', ANDROID, false],
    ['Windows', WINDOWS, false],
  ])('%s: %s', (_name, userAgent, expected) => {
    expect(mustAlwaysShow(userAgent)).toBe(expected)
  })
})

describe('openPath', () => {
  it('opens the message', () => {
    expect(openPath({ accountId: 'a1', folder: 'INBOX', uid: 42, uidValidity: 7 })).toBe('/mail/INBOX/42')
  })

  it('opens a folder-only target, its name encoded', () => {
    expect(openPath({ accountId: 'a1', folder: 'Work/Q&A' })).toBe('/mail/Work%2FQ%26A')
  })

  it('opens the mail without a target', () => {
    expect(openPath(null)).toBe('/mail')
  })
})
