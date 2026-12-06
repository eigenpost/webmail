/**
 * `useFolders` fetches the live folder list for an account via `listFolders` from
 * `@/lib/api`: each mount/dependency-change/`refetch()` call issues a fresh live request.
 * A first load also reads the local cache, which paints until the server's
 * reply replaces it; with the server down the cached list stays and retries go on.
 *
 * `specialFolders` (message-actions plan) is surfaced alongside `data` from the same
 * live call — callers that need to know whether Archive/Delete actions are available
 * (message-list.tsx, message-view.tsx) read it from here rather than re-deriving it.
 *
 * `loading` only ever reflects the *first* fetch for a given `accountId` (nothing to
 * show yet, so a loading state is the honest one). A `refetch()` — called after
 * mark-read/unread, archive, or delete, so the sidebar rail's unseen badges pick up
 * the change — revalidates silently in the background instead: the previous `data`
 * stays on screen until the new response replaces it, rather than flashing the whole
 * rail back to its loading-skeleton state on every single message action. A
 * revalidation that *fails* likewise leaves the last-known-good `data`/
 * `specialFolders` in place rather than blanking an otherwise-fine rail over one
 * transient hiccup — `error` still updates, but only an initial (never-yet-loaded)
 * failure clears `data` to `null`, since only then is there nothing worth keeping.
 *
 * An empty `accountId` (no account chosen yet) makes no request and reports an idle
 * state: everything `null`, `loading: false`.
 *
 * While there are no folders because the mail server was unreachable (a 502
 * `imap_unavailable`, or a network error), the list is fetched again every
 * `FOLDER_RETRY_MS` until it loads. The error stays shown during a retry.
 */
import { useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { listFolders } from '@/lib/api'
import type { Folder, SpecialFolders } from '@eigenpost/api/types'
import { ApiError } from '@/lib/api'
import { markServerFolders, sortFolders } from '@/lib/folder-role'
import { folderOrderOf } from '@/lib/preferences'
import { PreferencesContext } from '@/context/preferences-context'
import { readFolders, saveFolders } from '@/lib/mail-cache/store'

/** How long after an unreachable-server failure the folder list is fetched again. */
export const FOLDER_RETRY_MS = 10_000

/** A failure that a later attempt can fix on its own: the mail server or the network
 * was down. */
function isRetryable(err: Error): boolean {
  if (err instanceof ApiError) return err.status === 502 && err.code === 'imap_unavailable'
  return err instanceof TypeError
}

export interface UseFoldersResult {
  data: Folder[] | null
  specialFolders: SpecialFolders | null
  /** Whether the server reported subscription state (`\Subscribed`); false until
   * loaded. */
  subscriptionKnown: boolean
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
  /** Sets one folder's counts in place, for live updates (the `inbox` event; the open
   * folder's `exists` from `new`/`removed`) — no request. INBOX
   * matches in any case; other names exactly. */
  setFolderCounts: (name: string, counts: { exists: number; unseen?: number }) => void
}

export function useFolders(accountId: string): UseFoldersResult {
  const [data, setData] = useState<Folder[] | null>(null)
  const [specialFolders, setSpecialFolders] = useState<SpecialFolders | null>(null)
  const [subscriptionKnown, setSubscriptionKnown] = useState<boolean>(false)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(true)
  const [version, setVersion] = useState<number>(0)
  // `data` came from the local cache and the server hasn't confirmed it yet.
  const [fromCache, setFromCache] = useState<boolean>(false)
  // Tracks whether *this* accountId has completed a fetch yet, so a fresh accountId
  // (a genuinely new subject) still gets a loading state on its first fetch, while a
  // `refetch()` of the same account doesn't. Kept in one ref (not two effects) so
  // there's no risk of an effect-ordering race between "detect accountId changed"
  // and "read whether to show loading" landing in the wrong order across a render.
  const fetchStateRef = useRef({ accountId, hasLoaded: false })

  const refetch = useCallback(() => {
    setVersion((v) => v + 1)
  }, [])

  useEffect(() => {
    if (!accountId) {
      // No account yet: no request, and drop any previous account's folders. The
      // internal `loading` stays true so the first render with a real ID shows the
      // loading state rather than "No folders"; callers see `loading: false`.
      fetchStateRef.current = { accountId, hasLoaded: false }
      setData(null)
      setSpecialFolders(null)
      setSubscriptionKnown(false)
      setError(null)
      setFromCache(false)
      setLoading(true)
      return
    }
    let cancelled = false
    let answered = false
    let painted = false
    if (fetchStateRef.current.accountId !== accountId) {
      fetchStateRef.current = { accountId, hasLoaded: false }
    }
    const wasAlreadyLoaded = fetchStateRef.current.hasLoaded
    if (!wasAlreadyLoaded) {
      setLoading(true)
      setError(null)
      void readFolders(accountId).then((cached) => {
        if (cancelled || answered || cached === null) return
        painted = true
        fetchStateRef.current.hasLoaded = true
        setData(cached.folders)
        setSpecialFolders(cached.specialFolders)
        setSubscriptionKnown(cached.subscriptionKnown)
        setFromCache(true)
        setLoading(false)
      })
    }

    listFolders(accountId)
      .then((response) => {
        if (cancelled) return
        answered = true
        void saveFolders(accountId, response)
        setFromCache(false)
        setData(response.folders)
        setSpecialFolders(response.specialFolders)
        setSubscriptionKnown(response.subscriptionKnown)
        setError(null)
        setLoading(false)
        fetchStateRef.current.hasLoaded = true
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (!wasAlreadyLoaded && !painted) {
          setData(null)
          setSpecialFolders(null)
          setSubscriptionKnown(false)
        }
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
        fetchStateRef.current.hasLoaded = true
      })

    return () => {
      cancelled = true
    }
  }, [accountId, version])

  // No folders (or only cached ones) because the server was unreachable: try again after a pause. A new
  // outcome (success, or another failure's new error) clears this timer.
  useEffect(() => {
    if (!accountId || (data !== null && !fromCache) || error === null || !isRetryable(error)) return
    const timer = setTimeout(() => setVersion((v) => v + 1), FOLDER_RETRY_MS)
    return () => clearTimeout(timer)
  }, [accountId, data, fromCache, error])

  const setFolderCounts = useCallback((name: string, counts: { exists: number; unseen?: number }) => {
    const isInbox = name.toUpperCase() === 'INBOX'
    const matches = (f: Folder) => (isInbox ? f.name.toUpperCase() === 'INBOX' : f.name === name)
    setData(
      (folders) =>
        folders?.map((f) =>
          matches(f) ? { ...f, exists: counts.exists, unseen: counts.unseen ?? f.unseen } : f,
        ) ?? folders,
    )
  }, [])

  const preferences = useContext(PreferencesContext)
  const order = preferences && accountId ? folderOrderOf(preferences.preferences, accountId) : null
  const rejects = specialFolders?.rejects ?? null
  // Rejects (shown as Refused, inside Spam) and the report folders (no unread count, after the
  // person's own) are marked, so their roles hold wherever this list goes.
  const ordered = useMemo(
    () => (data === null ? null : sortFolders(markServerFolders(data, specialFolders), order, rejects)),
    [data, specialFolders, order, rejects],
  )

  if (!accountId) {
    return {
      data: null,
      specialFolders: null,
      subscriptionKnown: false,
      error: null,
      loading: false,
      refetch,
      setFolderCounts,
    }
  }

  return { data: ordered, specialFolders, subscriptionKnown, error, loading, refetch, setFolderCounts }
}
