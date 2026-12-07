/**
 * The last mail URL shown in this tab: `/` (Back to Mail) returns to it,
 * open message and search included. Kept per signed-in user in
 * `sessionStorage["imapio-last-mail-url"]`, so it lasts for the tab only. Storage is
 * guarded: blocked or malformed storage reads as nothing remembered.
 */
const STORAGE_KEY = 'imapio-last-mail-url' // Stored name, kept from before the rename.

interface LastMailUrl {
  userId: string
  path: string
}

/** The mail URL `userId` last had open in this tab, or `null`. */
export function readLastMailUrl(userId: string): string | null {
  try {
    const raw = window.sessionStorage.getItem(STORAGE_KEY)
    if (raw === null) return null
    const parsed: unknown = JSON.parse(raw)
    if (typeof parsed !== 'object' || parsed === null) return null
    const { userId: storedUser, path } = parsed as Partial<LastMailUrl>
    if (storedUser !== userId || typeof path !== 'string' || !path.startsWith('/mail/')) return null
    return path
  } catch (err) {
    console.warn('Reading the last mail URL failed', err)
    return null
  }
}

/** Remembers `path` (pathname and search) as `userId`'s last mail URL in this tab. */
export function storeLastMailUrl(userId: string, path: string) {
  const value: LastMailUrl = { userId, path }
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(value))
  } catch (err) {
    console.warn('Saving the last mail URL failed', err)
  }
}
