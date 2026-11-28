/** The mailbox addresses: no account in the path, old addresses with one rewritten. */
import { describe, expect, it } from 'vitest'
import { filterCount, filterText, mailPath, NO_SEARCH, parseMailRoute, searchOf, withSearch } from '@/lib/mail-route'
import { safeReturnTo } from '@/lib/mail-route'

const A = '6f1c2a9e-0d4b-4a57-9c1e-2b7f3d8a1c01'
const B = '0b9e4d72-5c3a-4f18-8e6d-9a2c1f7b3e02'
const ACCOUNTS = [A, B]
const NOT_AN_ACCOUNT = 'c3d8e1f4-7a2b-4c69-b05e-4f1a9d2c6e03'

/** `mailPath`'s result split for `parseMailRoute`. */
function split(url: string): [string, string] {
  const at = url.indexOf('?')
  return at === -1 ? [url, ''] : [url.slice(0, at), url.slice(at)]
}

describe('mailPath', () => {
  it('builds a folder address', () => {
    expect(mailPath('INBOX')).toBe('/mail/INBOX')
  })

  it('encodes a folder name as one segment, / and % included', () => {
    expect(mailPath('Work/2026 %done')).toBe('/mail/Work%2F2026%20%25done')
  })

  it('adds the open message', () => {
    expect(mailPath('INBOX', 42)).toBe('/mail/INBOX/42')
  })

  it('adds a search, with scope only when not the default', () => {
    expect(mailPath('INBOX', null, { query: 'from:bob', scope: 'folder' })).toBe('/mail/INBOX?q=from%3Abob')
    expect(mailPath('INBOX', 3, { query: 'bob', scope: 'all_folders' })).toBe('/mail/INBOX/3?q=bob&scope=all')
  })

  it('drops the scope without a query', () => {
    expect(mailPath('INBOX', null, { query: '', scope: 'all_folders' })).toBe('/mail/INBOX')
  })
})

describe('parseMailRoute', () => {
  it('reads a folder address', () => {
    expect(parseMailRoute('/mail/INBOX', '', ACCOUNTS)).toEqual({
      folder: 'INBOX',
      uid: null,
      query: '',
      scope: 'folder',
    })
  })

  it.each(['Work/2026', '100% done', 'a%2Fb', 'Ünïcode/ünd %20'])('round-trips the folder %j', (folder) => {
    const url = mailPath(folder, 5, { query: 'a & b', scope: 'all_folders' })
    expect(parseMailRoute(...split(url), ACCOUNTS)).toEqual({
      folder,
      uid: 5,
      query: 'a & b',
      scope: 'all_folders',
    })
  })

  // These cases pin how an old or odd mail address reads.
  describe('address vectors', () => {
    it('/mail/INBOX/12 stays', () => {
      expect(parseMailRoute('/mail/INBOX/12', '', ACCOUNTS)).toEqual({
        folder: 'INBOX',
        uid: 12,
        query: '',
        scope: 'folder',
      })
    })

    it('an old address with an account id names it and is rewritten without v', () => {
      expect(parseMailRoute(`/mail/${B}/INBOX/12`, '?v=9', ACCOUNTS)).toEqual({
        accountId: B,
        folder: 'INBOX',
        uid: 12,
        query: '',
        scope: 'folder',
        rewriteTo: '/mail/INBOX/12',
      })
    })

    it('/mail/Work%2F2026 is the folder Work/2026', () => {
      expect(parseMailRoute('/mail/Work%2F2026', '', ACCOUNTS)).toEqual({
        folder: 'Work/2026',
        uid: null,
        query: '',
        scope: 'folder',
      })
    })

    it('a UUID that is not an account is a folder name', () => {
      expect(parseMailRoute(`/mail/${NOT_AN_ACCOUNT}/5`, '', ACCOUNTS)).toEqual({
        folder: NOT_AN_ACCOUNT,
        uid: 5,
        query: '',
        scope: 'folder',
      })
    })

    it('/mail/INBOX/abc shows the folder and is rewritten', () => {
      expect(parseMailRoute('/mail/INBOX/abc', '', ACCOUNTS)).toEqual({
        folder: 'INBOX',
        uid: null,
        query: '',
        scope: 'folder',
        rewriteTo: '/mail/INBOX',
      })
    })

    it.each(['/mail', '/mail/', '/'])('%s is not an address, so the caller opens INBOX', (pathname) => {
      expect(parseMailRoute(pathname, '', ACCOUNTS)).toBeNull()
    })
  })

  it('keeps the search when rewriting an old address', () => {
    expect(parseMailRoute(`/mail/${A}/Work%2F2026`, '?v=3&q=bob&scope=all', ACCOUNTS)?.rewriteTo).toBe(
      '/mail/Work%2F2026?q=bob&scope=all',
    )
  })

  it('reads an old account-only address as its INBOX', () => {
    const route = parseMailRoute(`/mail/${A}`, '', ACCOUNTS)
    expect(route?.accountId).toBe(A)
    expect(route?.folder).toBe('INBOX')
    expect(route?.rewriteTo).toBe('/mail/INBOX')
  })

  it('ignores v', () => {
    expect(parseMailRoute('/mail/INBOX/4', '?v=7', ACCOUNTS)).toEqual({
      folder: 'INBOX',
      uid: 4,
      query: '',
      scope: 'folder',
    })
  })

  it.each(['0', '-1', '1.5'])('reads the uid %j as the folder alone', (uid) => {
    const route = parseMailRoute(`/mail/INBOX/${uid}`, '', ACCOUNTS)
    expect(route?.uid).toBeNull()
    expect(route?.rewriteTo).toBe('/mail/INBOX')
  })

  it('accepts a trailing slash', () => {
    expect(parseMailRoute('/mail/INBOX/', '', ACCOUNTS)?.uid).toBeNull()
    expect(parseMailRoute('/mail/INBOX/4/', '', ACCOUNTS)?.uid).toBe(4)
  })

  it('reads an unknown scope as the folder', () => {
    expect(parseMailRoute('/mail/INBOX', '?q=x&scope=everything', ACCOUNTS)?.scope).toBe('folder')
  })

  it.each([['/settings/appearance'], ['/mail//INBOX'], ['/mail/INBOX/4/extra'], ['/mail/%E0%A4%A']])(
    'is null for %s',
    (pathname) => {
      expect(parseMailRoute(pathname, '', ACCOUNTS)).toBeNull()
    },
  )
})

describe('searchOf / withSearch', () => {
  it('reads q and scope', () => {
    expect(searchOf('?q=bob&scope=all')).toEqual({ query: 'bob', scope: 'all_folders' })
    expect(searchOf('')).toEqual(NO_SEARCH)
  })

  it('replaces the search and keeps other parameters', () => {
    expect(withSearch('?x=7&q=old&scope=all', { query: 'new', scope: 'folder' })).toBe('?x=7&q=new')
    expect(withSearch('?x=7&q=old', NO_SEARCH)).toBe('?x=7')
    expect(withSearch('?q=old', NO_SEARCH)).toBe('')
  })
})

describe('filters in the address', () => {
  // docs/api/folders-and-search.md#test-vectors-mail-address-filters
  describe('contract vectors', () => {
    it.each([
      ['?unread=1', { query: '', scope: 'folder', filters: { unread: true } }],
      ['?flagged=1&att=1', { query: '', scope: 'folder', filters: { flagged: true, attachments: true } }],
      [
        '?from=alice&since=2026-11-20&until=2026-11-27',
        { query: '', scope: 'folder', filters: { from: 'alice', since: '2026-11-20', until: '2026-11-27' } },
      ],
      ['?larger=5&scope=all&q=invoice', { query: 'invoice', scope: 'all_folders', filters: { largerMb: 5 } }],
      ['?unread=0', NO_SEARCH],
      ['?since=2026-13-01', NO_SEARCH],
    ] as const)('%s', (address, search) => {
      expect(searchOf(address)).toEqual(search)
    })

    it('writes every filter back in order', () => {
      const address = '?q=invoice&scope=all&unread=1&flagged=1&att=1&from=alice&to=bob&since=2026-11-20&until=2026-11-27&larger=5'
      const search = searchOf(address)
      expect(search).toEqual({
        query: 'invoice',
        scope: 'all_folders',
        filters: {
          unread: true,
          flagged: true,
          attachments: true,
          from: 'alice',
          to: 'bob',
          since: '2026-11-20',
          until: '2026-11-27',
          largerMb: 5,
        },
      })
      expect(withSearch('', search)).toBe(address)
    })
  })

  it('keeps the scope with filters alone', () => {
    expect(withSearch('', { query: '', scope: 'all_folders', filters: { flagged: true } })).toBe('?scope=all&flagged=1')
  })

  it('drops a range that ends before it starts, and a size out of range', () => {
    expect(searchOf('?since=2026-11-27&until=2026-11-20').filters).toBeUndefined()
    expect(searchOf('?larger=1001').filters).toBeUndefined()
    expect(searchOf('?larger=0').filters).toBeUndefined()
    expect(searchOf('?larger=1000').filters).toEqual({ largerMb: 1000 })
  })

  it('replaces old filters and keeps other parameters', () => {
    expect(withSearch('?x=7&unread=1&from=alice', { query: '', scope: 'folder', filters: { flagged: true } })).toBe(
      '?x=7&flagged=1',
    )
    expect(withSearch('?x=7&unread=1&larger=5', NO_SEARCH)).toBe('?x=7')
  })

  it('leaves filters behind on a folder change', () => {
    const [, search] = split(mailPath('Archive'))
    expect(search).toBe('')
    expect(mailPath('INBOX', null, { query: '', scope: 'folder', filters: { unread: true } })).toBe('/mail/INBOX?unread=1')
  })

  it('keeps filters when an old address is rewritten', () => {
    expect(parseMailRoute(`/mail/${A}/INBOX`, '?unread=1&from=alice', ACCOUNTS)?.rewriteTo).toBe(
      '/mail/INBOX?unread=1&from=alice',
    )
  })
})

describe('filterCount', () => {
  it('counts each filter on, a date range once', () => {
    expect(filterCount(undefined)).toBe(0)
    expect(filterCount({})).toBe(0)
    expect(filterCount({ unread: false, from: '', largerMb: 0 })).toBe(0)
    expect(filterCount({ since: '2026-11-20', until: '2026-11-27' })).toBe(1)
    expect(filterCount({ until: '2026-11-27' })).toBe(1)
    expect(
      filterCount({ unread: true, flagged: true, attachments: true, from: 'a', to: 'b', since: '2026-11-20', largerMb: 1 }),
    ).toBe(7)
  })
})

describe('filterText', () => {
  it('trims, and is undefined when nothing is left', () => {
    expect(filterText('  alice  ')).toBe('alice')
    expect(filterText('   ')).toBeUndefined()
    expect(filterText('')).toBeUndefined()
    expect(filterText(null)).toBeUndefined()
  })

  it('removes control characters, which the server refuses', () => {
    expect(filterText('ali\u0000ce\t\u007f')).toBe('alice')
  })

  it('cuts at 200 characters, counting a surrogate pair as one', () => {
    expect(filterText('a'.repeat(250))).toBe('a'.repeat(200))
    expect(filterText('\u{1F600}'.repeat(201))).toBe('\u{1F600}'.repeat(200))
  })
})

describe('safeReturnTo', () => {
  it.each(['/', '/mail/INBOX', '/settings/security?x=1'])('keeps the path %s', (path) => {
    expect(safeReturnTo(path)).toBe(path)
  })

  it.each([null, '', 'mail/INBOX', 'https://example.com/', '//example.com/', '/\\example.com/'])(
    'refuses %s',
    (value) => {
      expect(safeReturnTo(value)).toBe('/')
    },
  )
})
