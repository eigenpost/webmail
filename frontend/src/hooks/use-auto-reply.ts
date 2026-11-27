/**
 * One account's auto-reply (specs/023 US1), fetched when the account changes; `refetch()`
 * after a change made elsewhere. The data carries the account it was read for, so a
 * switch of account never shows the previous account's state.
 */
import { useCallback, useEffect, useState } from 'react'
import { useOffline } from '@/context/connection-context'
import { getAutoReply } from '@/lib/api'
import type { AutoReply } from '@/lib/api-types'

export interface UseAutoReplyResult {
  /** `null` until the first load for `accountId` (or when it failed). */
  data: AutoReply | null
  error: Error | null
  refetch: () => void
  /** Replaces the data with what a save read back. */
  setData: (value: AutoReply) => void
}

export function useAutoReply(accountId: string): UseAutoReplyResult {
  const [state, setState] = useState<{ for: string; data: AutoReply | null; error: Error | null }>({
    for: '',
    data: null,
    error: null,
  })
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])
  const setData = useCallback((value: AutoReply) => setState({ for: accountId, data: value, error: null }), [accountId])

  // Offline there's nothing to ask; coming back loads it again.
  const offline = useOffline()
  useEffect(() => {
    if (!accountId || offline) return
    const controller = new AbortController()
    getAutoReply(accountId, undefined, controller.signal)
      .then((value) => setState({ for: accountId, data: value, error: null }))
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setState({ for: accountId, data: null, error: err instanceof Error ? err : new Error(String(err)) })
      })
    return () => controller.abort()
  }, [accountId, version, offline])

  const current = state.for === accountId
  return { data: current ? state.data : null, error: current ? state.error : null, refetch, setData }
}
