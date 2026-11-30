/**
 * `useRecoveryActions` fetches the administrator-only recovery-action audit trail via
 * `listRecoveryActions` from `@/lib/api`, mirroring `use-accounts.ts`'s fetch-on-mount
 * + `refetch()` shape exactly. The audit trail must be current, so this hook never caches stale data
 * across renders — each mount/`refetch()` call issues a fresh live request.
 */
import { useCallback, useEffect, useState } from 'react'
import { listRecoveryActions } from '@imapio/api'
import type { RecoveryActionRow } from '@imapio/api/types'
import { ApiError } from '@imapio/api'

export interface UseRecoveryActionsResult {
  data: RecoveryActionRow[] | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
}

export function useRecoveryActions(): UseRecoveryActionsResult {
  const [data, setData] = useState<RecoveryActionRow[] | null>(null)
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

    listRecoveryActions()
      .then((actions) => {
        if (cancelled) return
        setData(actions)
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
