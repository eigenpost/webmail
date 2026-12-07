/**
 * A message in a browser window of its own: `/read/<folder>/<uid>`, the folder one path segment,
 * `encodeURIComponent`-encoded as in `mail-route.ts`. Like the mailbox's address it names no account: a
 * window opened from a tab gets a copy of the tab's `sessionStorage`, and so the tab's account.
 */
import { rememberUidValidity } from '@/lib/opened-uidvalidity'
import { setTabAccountOf } from '@/lib/tab-account'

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
  const name = `eigenpost-read-${encodeURIComponent(accountId)}-${encodeURIComponent(folder)}-${uid}`
  if (!openNamedWindow(name, path)) inThisTab(path)
}

/**
 * Compose in a browser window of its own: `/compose` for a new message, `/compose/draft/<uid>` for the
 * draft with that UID in the account's Drafts folder. Like the read address it names no account.
 */
export const COMPOSE_PATH = '/compose'

export function composeDraftPath(uid: number): string {
  return `${COMPOSE_PATH}/draft/${uid}`
}

export interface ComposeRoute {
  /** The draft to open, `undefined` for a new message, `null` when the last segment isn't a UID. */
  draftUid: number | null | undefined
}

/** The compose `pathname` names, or `null` when it isn't a compose address. */
export function parseComposePath(pathname: string): ComposeRoute | null {
  const segments = pathname.split('/')
  if (segments[0] !== '' || segments[1] !== 'compose') return null
  const rest = segments.slice(2)
  if (rest.length > 0 && rest[rest.length - 1] === '') rest.pop()
  if (rest.length === 0) return { draftUid: undefined }
  if (rest.length !== 2 || rest[0] !== 'draft') return null
  const n = /^\d+$/.test(rest[1]) ? Number(rest[1]) : NaN
  return { draftUid: Number.isSafeInteger(n) && n > 0 ? n : null }
}

/**
 * Opens a new message in its own window. Each gets a window of its own, so the name is unique. When the
 * browser blocks it, `inThisTab` gets the address instead.
 */
export function openNewComposeWindow(accountId: string, inThisTab: (path: string) => void): void {
  const name = `eigenpost-compose-${encodeURIComponent(accountId)}-new-${Date.now()}`
  if (!openNamedWindow(name, COMPOSE_PATH)) inThisTab(COMPOSE_PATH)
}

/**
 * Opens saved draft `uid` of `accountId` in its own window, or brings forward the one already showing
 * it. False when the browser blocked it.
 */
export function openDraftComposeWindow(accountId: string, uid: number): boolean {
  const opened = window.open('', composeWindowName(accountId, uid), WINDOW_FEATURES)
  if (opened === null) return false
  if (isBlank(opened)) {
    setTabAccountOf(opened, accountId)
    opened.location.assign(composeDraftPath(uid))
  }
  opened.focus()
  return true
}

/**
 * A blank window opened at once, while the click still lets the page open one, to be pointed at a draft
 * once it is saved (which can take longer than the browser waits). `null` when the browser blocked it.
 */
export interface PendingComposeWindow {
  /** Shows draft `uid` of `accountId` in the window, on that account. False when the window was
   * closed meanwhile. */
  show: (accountId: string, uid: number) => boolean
  /** Starts a new message in the window: there was nothing to save. False when the window was closed
   * meanwhile. */
  showNew: () => boolean
  /** Closes the window: the draft couldn't be saved. */
  cancel: () => void
}

export function openPendingComposeWindow(provisionalName: string): PendingComposeWindow | null {
  const opened = window.open('', provisionalName, WINDOW_FEATURES)
  if (opened === null) return null
  return {
    show: (accountId, uid) => {
      if (opened.closed) return false
      // Renamed to the draft's name, so asking for this draft again finds this window.
      opened.name = composeWindowName(accountId, uid)
      // The draft can be in another account than this tab's (From was changed): the window opens on
      // the draft's.
      setTabAccountOf(opened, accountId)
      opened.location.assign(composeDraftPath(uid))
      opened.focus()
      return true
    },
    showNew: () => {
      if (opened.closed) return false
      opened.location.assign(COMPOSE_PATH)
      opened.focus()
      return true
    },
    cancel: () => opened.close(),
  }
}

export function composeWindowName(accountId: string, uid: number): string {
  return `eigenpost-compose-${encodeURIComponent(accountId)}-${uid}`
}

/**
 * Opens `path` in the window called `name`, or brings that window forward. False when the browser
 * blocked it.
 */
function openNamedWindow(name: string, path: string): boolean {
  // An empty address opens a blank window, or finds the one with this name without loading it again,
  // which would lose what's being written there.
  const opened = window.open('', name, WINDOW_FEATURES)
  if (opened === null) return false
  if (isBlank(opened)) opened.location.assign(path)
  opened.focus()
  return true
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
