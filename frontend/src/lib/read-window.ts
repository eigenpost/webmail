/**
 * A message in a browser window of its own: `/read/<folder>/<uid>`, the folder one path segment,
 * `encodeURIComponent`-encoded as in `mail-route.ts`. Like the mailbox's address it names no account: a
 * window opened from a tab gets a copy of the tab's `sessionStorage`, and so the tab's account.
 */
import { rememberUidValidity } from '@/lib/opened-uidvalidity'

export interface ReadRoute {
  folder: string
  /** `null` when the last segment isn't a UID. */
  uid: number | null
}

export function readPath(folder: string, uid: number): string {
  return `/read/${encodeURIComponent(folder)}/${uid}`
}

/** The message `pathname` names, or `null` when it isn't a read address. */
export function parseReadPath(pathname: string): ReadRoute | null {
  const segments = pathname.split('/')
  if (segments[0] !== '' || segments[1] !== 'read') return null
  const rest = segments.slice(2)
  if (rest.length > 0 && rest[rest.length - 1] === '') rest.pop()
  if (rest.length !== 2) return null
  let folder: string
  try {
    folder = decodeURIComponent(rest[0])
  } catch {
    // A malformed escape: not a folder name.
    return null
  }
  if (folder === '') return null
  const text = rest[1]
  const n = /^\d+$/.test(text) ? Number(text) : NaN
  return { folder, uid: Number.isSafeInteger(n) && n > 0 ? n : null }
}

const WINDOW_FEATURES = 'popup,width=900,height=800'

export interface WindowTarget {
  accountId: string
  folder: string
  uid: number
  uidValidity?: number
}

/**
 * Opens the message in its own window. The window's name is per account and message, so asking again
 * brings the same window forward. When the browser blocks the window, `inThisTab` gets the address
 * instead.
 */
export function openMessageWindow(target: WindowTarget, inThisTab: (path: string) => void): void {
  const { accountId, folder, uid, uidValidity } = target
  // Written before opening, so the window's copy of this tab's storage has it.
  rememberUidValidity(accountId, folder, uid, uidValidity)
  const path = readPath(folder, uid)
  // The account is in the name: the same folder and UID in two accounts are different messages.
  const name = `imapio-read-${encodeURIComponent(accountId)}-${encodeURIComponent(folder)}-${uid}`
  // An empty address opens a blank window, or finds the one with this name without loading it again,
  // which would lose a reply being written there.
  const opened = window.open('', name, WINDOW_FEATURES)
  if (opened === null) {
    inThisTab(path)
    return
  }
  if (isBlank(opened)) opened.location.assign(path)
  opened.focus()
}

function isBlank(opened: Window): boolean {
  try {
    return opened.location.href === 'about:blank'
  } catch (err) {
    // Another site's page under that name can't be read; it is ours to replace.
    console.warn('Could not read the message window', err)
    return true
  }
}
