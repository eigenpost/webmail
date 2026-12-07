/**
 * The last folder opened per account on this device (for the start folder
 * "last"): `localStorage["imapio-last-folder"]` maps account id → folder name. Storage
 * is guarded: blocked or malformed storage reads as nothing remembered.
 */
const STORAGE_KEY = 'imapio-last-folder' // Stored name, kept from before the rename.

function readAll(): Record<string, string> {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY)
    if (raw === null) return {}
    const parsed: unknown = JSON.parse(raw)
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return {}
    const map: Record<string, string> = {}
    for (const [accountId, folder] of Object.entries(parsed)) {
      if (typeof folder === 'string' && folder !== '') map[accountId] = folder
    }
    return map
  } catch (err) {
    console.warn('Reading the last folder failed', err)
    return {}
  }
}

/** The folder last opened for `accountId` on this device, or `null`. */
export function readLastFolder(accountId: string): string | null {
  return readAll()[accountId] ?? null
}

/** Remembers `folder` as `accountId`'s last opened folder. */
export function storeLastFolder(accountId: string, folder: string) {
  const all = readAll()
  if (all[accountId] === folder) return
  all[accountId] = folder
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(all))
  } catch (err) {
    console.warn('Saving the last folder failed', err)
  }
}
