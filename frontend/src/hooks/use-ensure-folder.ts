/**
 * Archive, Delete and Report spam on an account without that folder make it first, as
 * mail apps do, then act. `onCreated` refetches the folder list so the new folder shows.
 */
import { ensureSpecialFolder } from '@/lib/api'

export type EnsurableRole = 'archive' | 'trash' | 'junk'

/** `known` when the account has the folder, else the server makes it and names it. */
export function useEnsureFolder(accountId: string, onCreated?: () => void) {
  return async (role: EnsurableRole, known: string | null | undefined): Promise<string> => {
    if (known) return known
    const name = await ensureSpecialFolder(accountId, role)
    onCreated?.()
    return name
  }
}
