/**
 * The account's scheduled messages (`GET …/scheduled`), read while `enabled`. The schedule lives
 * beside the Scheduled folder's mail, so whoever shows that folder passes `refreshKey`: a new value
 * (the folder's list reloaded, or its messages changed) reads it again. The data carries the
 * account it was read for, so a switch of account never shows the previous one's schedule.
 */
import { useCallback, useEffect, useState } from 'react'
import { useOffline } from '@/context/connection-context'
import { listScheduled } from '@/lib/api'
import type { ScheduledList } from '@eigenpost/api/types'

export interface UseScheduledResult {
  /** `null` until a read for this account succeeds. */
  data: ScheduledList | null
  error: Error | null
  refetch: () => void
}

export function useScheduled(accountId: string, enabled: boolean, refreshKey: unknown = null): UseScheduledResult {
  const [state, setState] = useState<{ for: string; data: ScheduledList | null; error: Error | null }>({
    for: '',
    data: null,
    error: null,
  })
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])

  // Offline there's nothing to ask; the last schedule read stays shown, and coming back reads it again.
  const offline = useOffline()
  useEffect(() => {
    if (!accountId || !enabled || offline) return
    const controller = new AbortController()
    listScheduled(accountId, undefined, controller.signal)
      .then((value) => setState({ for: accountId, data: value, error: null }))
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setState((previous) => ({
          for: accountId,
          // A failed re-read keeps the times already shown rather than blanking them.
          data: previous.for === accountId ? previous.data : null,
          error: err instanceof Error ? err : new Error(String(err)),
        }))
      })
    return () => controller.abort()
  }, [accountId, enabled, offline, version, refreshKey])

  const current = state.for === accountId
  return { data: current ? state.data : null, error: current ? state.error : null, refetch }
}
