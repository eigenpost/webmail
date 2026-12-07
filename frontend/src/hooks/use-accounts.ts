/**
 * `useAccounts` fetches the caller's own Mail Account list via `listAccounts` from
 * `@/lib/api`, mirroring `use-folders.ts`'s fetch-on-mount + `refetch()` shape.
 * Each mount/`refetch()` call issues a fresh live request. Until a list has loaded, the
 * local cache's copy paints first, so the account list shows while Eigenpost can't answer.
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { listAccounts } from '@/lib/api'
import type { AccountListItem } from '@eigenpost/api/types'
import { ApiError } from '@/lib/api'
import { readAccounts, saveAccounts } from '@/lib/mail-cache/store'

export interface UseAccountsResult {
  data: AccountListItem[] | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
}

// Every mounted `useAccounts`, so a change made in one place (a password fixed on the mail
// screen) also clears the "needs update" tag in the account menu, which fetches its own list.
const mounted = new Set<() => void>()

/** Fetches the account list again in every component that shows it. */
export function refreshAccounts(): void {
  for (const refetch of mounted) refetch()
}

export function useAccounts(): UseAccountsResult {
  const [data, setData] = useState<AccountListItem[] | null>(null)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(true)
  const [version, setVersion] = useState<number>(0)
  // Something (live or cached) is on screen: a later failure keeps it, and the cache isn't read again.
  const loadedRef = useRef(false)

  const refetch = useCallback(() => {
    setVersion((v) => v + 1)
  }, [])

  useEffect(() => {
    mounted.add(refetch)
    return () => {
      mounted.delete(refetch)
    }
  }, [refetch])

  useEffect(() => {
    let cancelled = false
    let answered = false
    setLoading(true)
    setError(null)

    if (!loadedRef.current) {
      void readAccounts().then((cached) => {
        if (cancelled || answered || cached === null) return
        loadedRef.current = true
        setData(cached)
        setLoading(false)
      })
    }

    listAccounts()
      .then((accounts) => {
        if (cancelled) return
        answered = true
        loadedRef.current = true
        void saveAccounts(accounts)
        setData(accounts)
        setError(null)
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        // Not `answered`: offline the request fails before the cache is read, and the cached
        // list should still paint.
        if (!loadedRef.current) setData(null)
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [version])

  return { data, error, loading, refetch }
}
