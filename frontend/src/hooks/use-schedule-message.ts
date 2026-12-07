/**
 * `useScheduleMessage` wraps `scheduleMessage` from `@/lib/api` the way `useSendMessage` wraps
 * sending: `'scheduled'` once the message waits in the Scheduled folder, `'error'` on a thrown
 * `ApiError`. Kept apart from `useSendMessage` so a send's result and a schedule's never share
 * a slot.
 */
import { useCallback, useState } from 'react'
import { ApiError, scheduleMessage, type OutgoingComposeMessage } from '@/lib/api'
import type { ScheduledMessageResponse } from '@eigenpost/api/types'

export type ScheduleMessageStatus = 'idle' | 'scheduling' | 'scheduled' | 'error'

export interface UseScheduleMessageResult {
  status: ScheduleMessageStatus
  result: ScheduledMessageResponse | null
  error: ApiError | null
  schedule: (message: OutgoingComposeMessage & { sendAt: Date }) => Promise<void>
  reset: () => void
}

export function useScheduleMessage(accountId: string): UseScheduleMessageResult {
  const [status, setStatus] = useState<ScheduleMessageStatus>('idle')
  const [result, setResult] = useState<ScheduledMessageResponse | null>(null)
  const [error, setError] = useState<ApiError | null>(null)

  const schedule = useCallback(
    async (message: OutgoingComposeMessage & { sendAt: Date }) => {
      setStatus('scheduling')
      setResult(null)
      setError(null)
      try {
        setResult(await scheduleMessage(accountId, message))
        setStatus('scheduled')
      } catch (err) {
        setError(err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) }))
        setStatus('error')
      }
    },
    [accountId],
  )

  const reset = useCallback(() => {
    setStatus('idle')
    setResult(null)
    setError(null)
  }, [])

  return { status, result, error, schedule, reset }
}
