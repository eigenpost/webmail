/**
 * The person's signatures (specs/021), fetched on mount like `useAccounts`; `refetch()`
 * after a change.
 */
import { useCallback, useEffect, useState } from 'react'
import { listSignatures } from '@/lib/api'
import type { Signature } from '@/lib/api-types'

export interface UseSignaturesResult {
  /** `null` until the first load (or when it failed). */
  data: Signature[] | null
  error: Error | null
  refetch: () => void
}

export function useSignatures(): UseSignaturesResult {
  const [data, setData] = useState<Signature[] | null>(null)
  const [error, setError] = useState<Error | null>(null)
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])

  useEffect(() => {
    let cancelled = false
    listSignatures()
      .then((signatures) => {
        if (cancelled) return
        setData(signatures)
        setError(null)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setError(err instanceof Error ? err : new Error(String(err)))
      })
    return () => {
      cancelled = true
    }
  }, [version])

  return { data, error, refetch }
}
