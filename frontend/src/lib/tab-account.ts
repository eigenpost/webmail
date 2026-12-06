/**
 * Which account a tab shows. The address no longer names the account, so each tab keeps its own in
 * `sessionStorage` (survives a reload, and the browser copies it into a tab opened from this one), and the
 * device remembers the last one used in `localStorage` for a first visit.
 *
 * Storage can throw (private mode, blocked site data, quota); that is logged and read as "nothing saved",
 * so the app falls back to the primary account instead of failing to open.
 */

const TAB_KEY = 'imapio-tab-account' // Stored name, kept from before the rename.
const LAST_KEY = 'imapio-last-account' // Stored name, kept from before the rename.

function read(storage: () => Storage, key: string): string | null {
  try {
    const value = storage().getItem(key)
    return value === '' ? null : value
  } catch (err) {
    console.warn(`Could not read ${key}`, err)
    return null
  }
}

function write(storage: () => Storage, key: string, value: string): void {
  try {
    storage().setItem(key, value)
  } catch (err) {
    console.warn(`Could not save ${key}`, err)
  }
}

// Getters rather than the objects themselves: even touching `window.sessionStorage` can throw.
const session = () => window.sessionStorage
const local = () => window.localStorage

/** The account this tab shows, or `null` when none is saved. */
export function getTabAccount(): string | null {
  return read(session, TAB_KEY)
}

export function setTabAccount(id: string): void {
  write(session, TAB_KEY, id)
}

/** Sets the account of `target`, a window this tab opened and still blank, so it opens on `id`. */
export function setTabAccountOf(target: Window, id: string): void {
  write(() => target.sessionStorage, TAB_KEY, id)
}

/** The account used last on this device, or `null` when none is saved. */
export function getLastAccount(): string | null {
  return read(local, LAST_KEY)
}

export function setLastAccount(id: string): void {
  write(local, LAST_KEY, id)
}

/** Records a switch: this tab shows `id`, and a new visit on this device starts there. */
export function rememberAccount(id: string): void {
  setTabAccount(id)
  setLastAccount(id)
}

/**
 * The account to show: the tab's, else the device's last-used, else the primary. A saved id that is no
 * longer one of the person's accounts (removed, or another person signed in) is skipped.
 */
export function resolveAccount(accountIds: string[], primaryId: string | null): string | null {
  const tab = getTabAccount()
  if (tab !== null && accountIds.includes(tab)) return tab
  const last = getLastAccount()
  if (last !== null && accountIds.includes(last)) return last
  return primaryId
}
