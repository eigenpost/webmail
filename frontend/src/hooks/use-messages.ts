/**
 * `useMessages` fetches the live message summary list for an account/folder/window via
 * `listMessages` from `@/lib/api`. When `folder` is `null` (nothing selected yet), no
 * request is made — the hook simply reports an idle, non-loading, empty state.
 */
import { useCallback, useEffect, useState } from 'react'
import { listMessages } from '@/lib/api'
import type { MessageSummary } from '@/lib/api-types'
import { ApiError } from '@/lib/api'

export interface MessageWindow {
  limit?: number
  before?: number
  beforeDate?: string
}

export interface UseMessagesResult {
  data: MessageSummary[] | null
  error: ApiError | Error | null
  loading: boolean
  refetch: () => void
}

export function useMessages(
  accountId: string,
  folder: string | null,
  win: MessageWindow,
): UseMessagesResult {
  const [data, setData] = useState<MessageSummary[] | null>(null)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(false)
  const [version, setVersion] = useState<number>(0)

  const refetch = useCallback(() => {
    setVersion((v) => v + 1)
  }, [])

  useEffect(() => {
    if (folder === null) {
      setData(null)
      setError(null)
      setLoading(false)
      return
    }

    let cancelled = false
    setLoading(true)
    setError(null)

    listMessages(accountId, folder, win)
      .then((messages) => {
        if (cancelled) return
        setData(messages)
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
    // Depend on win's fields, not `win` itself: callers commonly pass an inline
    // object literal that's a new reference every render, which would otherwise
    // refetch on every render regardless of whether limit/before actually changed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId, folder, win.limit, win.before, win.beforeDate, version])

  return { data, error, loading, refetch }
}
