/**
 * `useFolders` fetches the live folder list for an account via `listFolders` from
 * `@/lib/api`. Per SC-001 (spec.md), this hook never caches stale data across renders —
 * each mount/dependency-change/`refetch()` call issues a fresh live request.
 */
import { useCallback, useEffect, useState } from 'react'
import { listFolders } from '@/lib/api'
import type { Folder } from '@/lib/api-types'
import { ApiError } from '@/lib/api'

export interface UseFoldersResult {
  data: Folder[] | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
}

export function useFolders(accountId: string): UseFoldersResult {
  const [data, setData] = useState<Folder[] | null>(null)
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

    listFolders(accountId)
      .then((folders) => {
        if (cancelled) return
        setData(folders)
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
  }, [accountId, version])

  return { data, error, loading, refetch }
}
