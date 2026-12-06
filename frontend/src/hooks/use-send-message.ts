/**
 * `useSendMessage` wraps `sendMessage` from `@/lib/api` with UI-friendly status tracking.
 * A 200 response — including the partial-rejection case where `result.rejected` is
 * non-empty — lands in `'sent'` status; only a thrown `ApiError` lands in `'error'`.
 * `reset()` returns the hook to its initial `'idle'` state so a `ComposeView` can be
 * reused for a second send without remounting.
 */
import { useCallback, useState } from 'react'
import { ApiError, sendMessage, type OutgoingComposeMessage } from '@/lib/api'
import type { SendMessageResponse } from '@eigenpost/api/types'

export type SendMessageStatus = 'idle' | 'sending' | 'sent' | 'error'

export interface UseSendMessageResult {
  status: SendMessageStatus
  result: SendMessageResponse | null
  error: ApiError | null
  send: (message: OutgoingComposeMessage) => Promise<void>
  reset: () => void
}

export function useSendMessage(accountId: string): UseSendMessageResult {
  const [status, setStatus] = useState<SendMessageStatus>('idle')
  const [result, setResult] = useState<SendMessageResponse | null>(null)
  const [error, setError] = useState<ApiError | null>(null)

  const send = useCallback(
    async (message: OutgoingComposeMessage) => {
      setStatus('sending')
      setResult(null)
      setError(null)
      try {
        const response = await sendMessage(accountId, message)
        setResult(response)
        setStatus('sent')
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

  return { status, result, error, send, reset }
}
