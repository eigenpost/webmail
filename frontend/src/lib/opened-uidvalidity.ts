/**
 * The address names a message by folder and UID only. A server that rebuilds a folder reuses UIDs, so the
 * tab remembers the UIDVALIDITY of each message it opened: a reload then still tells the message it showed
 * from a different one that took its UID. Kept per tab (a window opened from the tab gets a copy) and
 * capped, oldest dropped first.
 */

export const OPENED_KEY = 'imapio-opened-uidvalidity' // Stored name, kept from before the rename.
const OPENED_MAX = 100

function openedKey(accountId: string, folder: string, uid: number): string {
  return JSON.stringify([accountId, folder, uid])
}

function readOpened(): Record<string, number> {
  try {
    const text = window.sessionStorage.getItem(OPENED_KEY)
    const parsed: unknown = text === null ? null : JSON.parse(text)
    return parsed !== null && typeof parsed === 'object' ? (parsed as Record<string, number>) : {}
  } catch (err) {
    console.warn('Could not read the opened messages', err)
    return {}
  }
}

/** The UIDVALIDITY this tab saw `uid` in `folder` with, or `null` when it never opened it. */
export function rememberedUidValidity(accountId: string, folder: string, uid: number): number | null {
  const value = readOpened()[openedKey(accountId, folder, uid)]
  return typeof value === 'number' ? value : null
}

export function rememberUidValidity(accountId: string, folder: string, uid: number, uidValidity: number | undefined) {
  if (uidValidity === undefined) return
  const key = openedKey(accountId, folder, uid)
  const opened = readOpened()
  delete opened[key]
  opened[key] = uidValidity
  const keys = Object.keys(opened)
  for (const old of keys.slice(0, Math.max(0, keys.length - OPENED_MAX))) delete opened[old]
  try {
    window.sessionStorage.setItem(OPENED_KEY, JSON.stringify(opened))
  } catch (err) {
    console.warn('Could not save the opened message', err)
  }
}
