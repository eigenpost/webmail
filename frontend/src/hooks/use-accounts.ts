/**
 * `useAccounts` fetches the caller's own Mail Account list via `listAccounts` from
 * `@/lib/api`, mirroring `use-folders.ts`'s fetch-on-mount + `refetch()` shape exactly.
 * Per SC-004 (spec.md), this hook never caches stale data across renders — each
 * mount/`refetch()` call issues a fresh live request.
 */
import { useCallback, useEffect, useState } from 'react'
import { listAccounts } from '@/lib/api'
import type { AccountListItem } from '@/lib/api-types'
import { ApiError } from '@/lib/api'

export interface UseAccountsResult {
  data: AccountListItem[] | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
}

export function useAccounts(): UseAccountsResult {
  const [data, setData] = useState<AccountListItem[] | null>(null)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(true)
  const [version, setVersion] = useState<number>(0)

  const refetch = useCallback(() => {
    setVersion((v) => v + 1)
  }, [])

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    setError(null)

    listAccounts()
      .then((accounts) => {
        if (cancelled) return
        setData(accounts)
        setError(null)
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setData(null)
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [version])

  return { data, error, loading, refetch }
}
