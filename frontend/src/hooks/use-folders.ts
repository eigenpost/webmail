/**
 * `useFolders` fetches the live folder list for an account via `listFolders` from
 * `@/lib/api`. Per SC-001 (spec.md), this hook never caches stale data across renders —
 * each mount/dependency-change/`refetch()` call issues a fresh live request.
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
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { listFolders } from '@/lib/api'
import type { Folder, SpecialFolders } from '@/lib/api-types'
import { ApiError } from '@/lib/api'

export interface UseFoldersResult {
  data: Folder[] | null
  specialFolders: SpecialFolders | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
  /** Sets one folder's counts in place, for live updates (specs/010's `inbox`
   * event) — no request. */
  setFolderCounts: (name: string, counts: { exists: number; unseen: number }) => void
}

export function useFolders(accountId: string): UseFoldersResult {
  const [data, setData] = useState<Folder[] | null>(null)
  const [specialFolders, setSpecialFolders] = useState<SpecialFolders | null>(null)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(true)
  const [version, setVersion] = useState<number>(0)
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
      setError(null)
      setLoading(true)
      return
    }
    let cancelled = false
    if (fetchStateRef.current.accountId !== accountId) {
      fetchStateRef.current = { accountId, hasLoaded: false }
    }
    const wasAlreadyLoaded = fetchStateRef.current.hasLoaded
    if (!wasAlreadyLoaded) {
      setLoading(true)
    }
    setError(null)

    listFolders(accountId)
      .then((response) => {
        if (cancelled) return
        setData(response.folders)
        setSpecialFolders(response.specialFolders)
        setError(null)
        setLoading(false)
        fetchStateRef.current.hasLoaded = true
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (!wasAlreadyLoaded) {
          setData(null)
          setSpecialFolders(null)
        }
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
        fetchStateRef.current.hasLoaded = true
      })

    return () => {
      cancelled = true
    }
  }, [accountId, version])

  const setFolderCounts = useCallback((name: string, counts: { exists: number; unseen: number }) => {
    setData((folders) =>
      folders?.map((f) => (f.name.toLowerCase() === name.toLowerCase() ? { ...f, ...counts } : f)) ?? folders,
    )
  }, [])

  if (!accountId) {
    return { data: null, specialFolders: null, error: null, loading: false, refetch, setFolderCounts }
  }
  return { data, specialFolders, error, loading, refetch, setFolderCounts }
}
