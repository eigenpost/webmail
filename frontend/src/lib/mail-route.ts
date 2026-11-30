/**
 * The mailbox's addresses: `/mail/<folder>[/<uid>]?q=<query>&scope=all`, plus the list's filters
 * (`unread=1&flagged=1&att=1&from=…&to=…&since=…&until=…&larger=…`). The folder name is one path
 * segment, `encodeURIComponent`-encoded (a `/` in it included). The address names the folder, open message
 * and search but not the account: that is the tab's (see `tab-account.ts`), so a shared or bookmarked
 * address carries no account identifier.
 */
import type { SearchFilters, SearchScope } from '@imapio/api/types'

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
  /** Absent when no filter is on. */
  filters?: SearchFilters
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

/** The longest From or To text the server is asked for; longer text is cut. */
export const MAX_FILTER_TEXT = 200
/** The largest size filter, in MB. */
const MAX_LARGER_MB = 1000

const FILTER_PARAMS = ['unread', 'flagged', 'att', 'from', 'to', 'since', 'until', 'larger'] as const

/** `day` when it is a real calendar day as `YYYY-MM-DD`, else `undefined`. */
function calendarDay(day: string | null): string | undefined {
  const match = day === null ? null : /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (!match) return undefined
  const [year, month, date] = [Number(match[1]), Number(match[2]), Number(match[3])]
  const parsed = new Date(Date.UTC(year, month - 1, date))
  const real = parsed.getUTCFullYear() === year && parsed.getUTCMonth() === month - 1 && parsed.getUTCDate() === date
  return real ? match[0] : undefined
}

/** Text a server can be asked to match: trimmed, cut to the limit, and without control characters,
 * which the server refuses. */
export function filterText(text: string | null | undefined): string | undefined {
  if (!text) return undefined
  // C0 controls and DEL.
  const cleaned = Array.from(text)
    .filter((char) => {
      const code = char.codePointAt(0) ?? 0
      return code >= 0x20 && code !== 0x7f
    })
    .join('')
    .trim()
  const cut = Array.from(cleaned).slice(0, MAX_FILTER_TEXT).join('').trim()
  return cut === '' ? undefined : cut
}

/** The filters in `params`; only `1` turns a toggle on, and a value that isn't valid is dropped. */
function filtersOf(params: URLSearchParams): SearchFilters | undefined {
  const filters: SearchFilters = {}
  if (params.get('unread') === '1') filters.unread = true
  if (params.get('flagged') === '1') filters.flagged = true
  if (params.get('att') === '1') filters.attachments = true
  const from = filterText(params.get('from'))
  if (from !== undefined) filters.from = from
  const to = filterText(params.get('to'))
  if (to !== undefined) filters.to = to
  const since = calendarDay(params.get('since'))
  const until = calendarDay(params.get('until'))
  // A range that ends before it starts matches nothing the person meant: neither end is kept.
  if (!(since !== undefined && until !== undefined && since > until)) {
    if (since !== undefined) filters.since = since
    if (until !== undefined) filters.until = until
  }
  const larger = positiveInt(params.get('larger'))
  if (larger !== null && larger <= MAX_LARGER_MB) filters.largerMb = larger
  return hasFilters(filters) ? filters : undefined
}

/** Whether any filter is on. */
export function hasFilters(filters: SearchFilters | undefined): filters is SearchFilters {
  if (!filters) return false
  return (
    filters.unread === true ||
    filters.flagged === true ||
    filters.attachments === true ||
    (filters.from ?? '') !== '' ||
    (filters.to ?? '') !== '' ||
    (filters.since ?? '') !== '' ||
    (filters.until ?? '') !== '' ||
    (filters.largerMb ?? 0) > 0
  )
}

/** How many filters are on; a date range counts once. */
export function filterCount(filters: SearchFilters | undefined): number {
  if (!filters) return 0
  let count = 0
  if (filters.unread) count++
  if (filters.flagged) count++
  if (filters.attachments) count++
  if (filters.from) count++
  if (filters.to) count++
  if (filters.since || filters.until) count++
  if (filters.largerMb) count++
  return count
}

/** The search held in `search` (a location's `?…`). */
export function searchOf(search: string): MailSearch {
  const params = new URLSearchParams(search)
  const result: MailSearch = {
    query: params.get('q') ?? '',
    scope: params.get('scope') === ALL_FOLDERS ? 'all_folders' : 'folder',
  }
  const filters = filtersOf(params)
  if (filters) result.filters = filters
  return result
}

/** `search` with the query, scope and filters replaced; the scope is kept only with a query or a
 * filter. */
export function withSearch(search: string, next: MailSearch): string {
  const params = new URLSearchParams(search)
  params.delete('q')
  params.delete('scope')
  for (const name of FILTER_PARAMS) params.delete(name)
  const filters = hasFilters(next.filters) ? next.filters : undefined
  if (next.query !== '') params.set('q', next.query)
  if ((next.query !== '' || filters) && next.scope === 'all_folders') params.set('scope', ALL_FOLDERS)
  if (filters) {
    if (filters.unread) params.set('unread', '1')
    if (filters.flagged) params.set('flagged', '1')
    if (filters.attachments) params.set('att', '1')
    const from = filterText(filters.from)
    if (from !== undefined) params.set('from', from)
    const to = filterText(filters.to)
    if (to !== undefined) params.set('to', to)
    const since = calendarDay(filters.since ?? null)
    if (since !== undefined) params.set('since', since)
    const until = calendarDay(filters.until ?? null)
    if (until !== undefined) params.set('until', until)
    if (filters.largerMb && Number.isSafeInteger(filters.largerMb) && filters.largerMb > 0 && filters.largerMb <= MAX_LARGER_MB) {
      params.set('larger', String(filters.largerMb))
    }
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
