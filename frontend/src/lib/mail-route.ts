/**
 * The mailbox's URLs (spec 020 R9, contracts/ui.md "Routes"):
 * `/mail/:accountId/:folder[/:uid]?v=<uidValidity>&q=<query>&scope=all`. The folder name
 * is one path segment, `encodeURIComponent`-encoded (a `/` in it included). The URL is
 * the source of truth for the account, folder, open message and search query.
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
  accountId: string
  folder: string
  /** The open message, or `null` for the folder alone. */
  uid: number | null
  /** The open message's folder UIDVALIDITY (`?v=`); `null` when missing or invalid. */
  uidValidity: number | null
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

/** The mailbox URL for a folder, optionally with an open message and a search. */
export function mailPath(
  accountId: string,
  folder: string,
  message: { uid: number; uidValidity?: number } | null = null,
  search: MailSearch = NO_SEARCH,
): string {
  let path = `/mail/${encodeURIComponent(accountId)}/${encodeURIComponent(folder)}`
  const params = new URLSearchParams()
  if (message) {
    path += `/${message.uid}`
    if (message.uidValidity !== undefined) params.set('v', String(message.uidValidity))
  }
  const text = params.toString()
  return path + withSearch(text === '' ? '' : `?${text}`, search)
}

/** The mailbox route in `pathname` + `search`, or `null` when it isn't one. */
export function parseMailRoute(pathname: string, search: string): MailRoute | null {
  const segments = pathname.split('/')
  // ['', 'mail', account, folder, uid?]
  if (segments[1] !== 'mail' || segments.length < 4 || segments.length > 5) return null
  const accountId = decodeSegment(segments[2])
  const folder = decodeSegment(segments[3])
  if (!accountId || !folder) return null
  const uidSegment = segments[4]
  const uid = uidSegment === undefined || uidSegment === '' ? null : positiveInt(uidSegment)
  if (uidSegment !== undefined && uidSegment !== '' && uid === null) return null
  const params = new URLSearchParams(search)
  return {
    accountId,
    folder,
    uid,
    uidValidity: uid === null ? null : positiveInt(params.get('v')),
    ...searchOf(search),
  }
}
