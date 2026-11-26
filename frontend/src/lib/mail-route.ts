/**
 * The mailbox's addresses: `/mail/<folder>[/<uid>]?q=<query>&scope=all`. The folder name is one path
 * segment, `encodeURIComponent`-encoded (a `/` in it included). The address names the folder, open message
 * and search but not the account: that is the tab's (see `tab-account.ts`), so a shared or bookmarked
 * address carries no account identifier.
 */
import type { SearchScope } from '@/lib/api-types'

/**
 * Where to go after signing in: `returnTo` when it is a path on this site, else `/`.
 * `//host` and `/\\host` start with a slash, but browsers read them as another site.
 */
export function safeReturnTo(returnTo: string | null): string {
  return returnTo !== null && /^\/(?![/\\])/.test(returnTo) ? returnTo : '/'
}

export interface MailSearch {
  query: string
  scope: SearchScope
}

export interface MailRoute extends MailSearch {
  folder: string
  /** The open message, or `null` for the folder alone. */
  uid: number | null
  /** Set only by an old address that named the account: the account it named. */
  accountId?: string
  /** The address to replace this one with: set for an old address and for a uid that isn't one. */
  rewriteTo?: string
}

export const NO_SEARCH: MailSearch = { query: '', scope: 'folder' }

/** The URL value of the non-default scope. */
const ALL_FOLDERS = 'all'

function positiveInt(text: string | null | undefined): number | null {
  if (!text || !/^\d+$/.test(text)) return null
  const n = Number(text)
  return Number.isSafeInteger(n) && n > 0 ? n : null
}

function decodeSegment(segment: string): string | null {
  try {
    return decodeURIComponent(segment)
  } catch {
    // A malformed escape: not a mailbox URL.
    return null
  }
}

/** The search held in `search` (a location's `?…`). */
export function searchOf(search: string): MailSearch {
  const params = new URLSearchParams(search)
  return {
    query: params.get('q') ?? '',
    scope: params.get('scope') === ALL_FOLDERS ? 'all_folders' : 'folder',
  }
}

/** `search` with the query and scope replaced; the scope is kept only with a query. */
export function withSearch(search: string, next: MailSearch): string {
  const params = new URLSearchParams(search)
  params.delete('q')
  params.delete('scope')
  if (next.query !== '') {
    params.set('q', next.query)
    if (next.scope === 'all_folders') params.set('scope', ALL_FOLDERS)
  }
  const text = params.toString()
  return text === '' ? '' : `?${text}`
}

/** The mailbox address for a folder, optionally with an open message and a search. */
export function mailPath(folder: string, uid: number | null = null, search: MailSearch = NO_SEARCH): string {
  let path = `/mail/${encodeURIComponent(folder)}`
  if (uid !== null) path += `/${uid}`
  return path + withSearch('', search)
}

/**
 * The mailbox route in `pathname` + `search`, or `null` when it isn't one (`/mail` alone included, which
 * the caller sends to INBOX). `accountIds` are the person's accounts: a first segment that is one of them is
 * an old address that named the account, `/mail/<accountId>[/<folder>[/<uid>]]`. Matching only real ids
 * keeps a folder whose name happens to look like an id readable. `v` is ignored: the message is found by
 * its UID within the folder.
 */
export function parseMailRoute(pathname: string, search: string, accountIds: string[]): MailRoute | null {
  const segments = pathname.split('/')
  if (segments[0] !== '' || segments[1] !== 'mail') return null
  // A trailing slash ends the address; it isn't an empty last segment.
  const rest = segments.slice(2)
  if (rest.length > 0 && rest[rest.length - 1] === '') rest.pop()

  let accountId: string | undefined
  const first = rest[0] === undefined ? null : decodeSegment(rest[0])
  if (first !== null && accountIds.includes(first)) {
    accountId = first
    rest.shift()
    // The old `/mail/<accountId>` opened that account's INBOX.
    if (rest.length === 0) rest.push('INBOX')
  }
  if (rest.length === 0 || rest.length > 2) return null

  const folder = decodeSegment(rest[0])
  if (!folder) return null
  const uidSegment = rest[1]
  const uid = uidSegment === undefined ? null : positiveInt(uidSegment)
  const route: MailRoute = { folder, uid, ...searchOf(search) }
  // A uid that isn't one shows the folder, and the address says so.
  if (accountId !== undefined || (uidSegment !== undefined && uid === null)) {
    route.rewriteTo = mailPath(folder, uid, route)
  }
  if (accountId !== undefined) route.accountId = accountId
  return route
}
