/** The mailbox URLs (specs/020 R9, contracts/ui.md "Routes"). */
import { describe, expect, it } from 'vitest'
import { mailPath, NO_SEARCH, parseMailRoute, searchOf, withSearch } from '@/lib/mail-route'
import { safeReturnTo } from '@/lib/mail-route'

/** `mailPath`'s result split for `parseMailRoute`. */
function split(url: string): [string, string] {
  const at = url.indexOf('?')
  return at === -1 ? [url, ''] : [url.slice(0, at), url.slice(at)]
}

describe('mailPath', () => {
  it('builds a folder URL', () => {
    expect(mailPath('acct-1', 'INBOX')).toBe('/mail/acct-1/INBOX')
  })

  it('encodes a folder name as one segment, / and % included', () => {
    expect(mailPath('acct-1', 'Work/2026 %done')).toBe('/mail/acct-1/Work%2F2026%20%25done')
  })

  it('adds the open message and its UIDVALIDITY', () => {
    expect(mailPath('acct-1', 'INBOX', { uid: 42, uidValidity: 7 })).toBe('/mail/acct-1/INBOX/42?v=7')
    expect(mailPath('acct-1', 'INBOX', { uid: 42 })).toBe('/mail/acct-1/INBOX/42')
  })

  it('adds a search, with scope only when not the default', () => {
    expect(mailPath('acct-1', 'INBOX', null, { query: 'from:bob', scope: 'folder' })).toBe(
      '/mail/acct-1/INBOX?q=from%3Abob',
    )
    expect(mailPath('acct-1', 'INBOX', { uid: 3, uidValidity: 9 }, { query: 'bob', scope: 'all_folders' })).toBe(
      '/mail/acct-1/INBOX/3?v=9&q=bob&scope=all',
    )
  })

  it('drops the scope without a query', () => {
    expect(mailPath('acct-1', 'INBOX', null, { query: '', scope: 'all_folders' })).toBe('/mail/acct-1/INBOX')
  })
})

describe('parseMailRoute', () => {
  it('reads a folder URL', () => {
    expect(parseMailRoute('/mail/acct-1/INBOX', '')).toEqual({
      accountId: 'acct-1',
      folder: 'INBOX',
      uid: null,
      uidValidity: null,
      query: '',
      scope: 'folder',
    })
  })

  it.each(['Work/2026', '100% done', 'a%2Fb', 'Ünïcode/ünd %20'])('round-trips the folder %j', (folder) => {
    const url = mailPath('acct-1', folder, { uid: 5, uidValidity: 11 }, { query: 'a & b', scope: 'all_folders' })
    expect(parseMailRoute(...split(url))).toEqual({
      accountId: 'acct-1',
      folder,
      uid: 5,
      uidValidity: 11,
      query: 'a & b',
      scope: 'all_folders',
    })
  })

  it('reads v only with a message', () => {
    expect(parseMailRoute('/mail/acct-1/INBOX', '?v=7')?.uidValidity).toBeNull()
    expect(parseMailRoute('/mail/acct-1/INBOX/4', '?v=7')?.uidValidity).toBe(7)
  })

  it.each(['', '?v=', '?v=0', '?v=-1', '?v=1.5', '?v=abc'])('reads a missing or invalid v (%j) as null', (search) => {
    const route = parseMailRoute('/mail/acct-1/INBOX/4', search)
    expect(route?.uid).toBe(4)
    expect(route?.uidValidity).toBeNull()
  })

  it('accepts a trailing slash after the folder', () => {
    expect(parseMailRoute('/mail/acct-1/INBOX/', '')?.uid).toBeNull()
  })

  it('reads an unknown scope as the folder', () => {
    expect(parseMailRoute('/mail/acct-1/INBOX', '?q=x&scope=everything')?.scope).toBe('folder')
  })

  it.each([
    ['/settings/appearance'],
    ['/mail'],
    ['/mail/acct-1'],
    ['/mail/acct-1/'],
    ['/mail//INBOX'],
    ['/mail/acct-1/INBOX/0'],
    ['/mail/acct-1/INBOX/abc'],
    ['/mail/acct-1/INBOX/4/extra'],
    ['/mail/acct-1/%E0%A4%A'],
  ])('is null for %s', (pathname) => {
    expect(parseMailRoute(pathname, '')).toBeNull()
  })
})

describe('searchOf / withSearch', () => {
  it('reads q and scope', () => {
    expect(searchOf('?q=bob&scope=all')).toEqual({ query: 'bob', scope: 'all_folders' })
    expect(searchOf('')).toEqual(NO_SEARCH)
  })

  it('replaces the search and keeps other parameters', () => {
    expect(withSearch('?v=7&q=old&scope=all', { query: 'new', scope: 'folder' })).toBe('?v=7&q=new')
    expect(withSearch('?v=7&q=old', NO_SEARCH)).toBe('?v=7')
    expect(withSearch('?q=old', NO_SEARCH)).toBe('')
  })
})

describe('safeReturnTo', () => {
  it.each(['/', '/mail/acct-1/INBOX', '/settings/security?x=1'])('keeps the path %s', (path) => {
    expect(safeReturnTo(path)).toBe(path)
  })

  it.each([null, '', 'mail/acct-1', 'https://example.com/', '//example.com/', '/\\example.com/'])(
    'refuses %s',
    (value) => {
      expect(safeReturnTo(value)).toBe('/')
    },
  )
})
