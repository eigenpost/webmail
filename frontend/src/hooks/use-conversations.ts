/**
 * `useConversations` fetches one page of a folder's conversation rows (specs/022,
 * `GET .../conversations`), the sibling of `useMessages` for a list that groups replies.
 * `folder` `null` makes no request and reports an idle, empty state. Only the latest page
 * is held; the list's reducer keeps the pages loaded so far. Rows come without preview
 * text (`previewPending`), as in `useMessages`; the caller fills them in.
 */
import { useCallback, useEffect, useState } from 'react'
import { listConversations } from '@/lib/api'
import type { ConversationRow } from '@/lib/api-types'
import type { MessagesRequest } from '@/hooks/use-messages'

export interface ConversationWindow {
  limit?: number
  /** The previous page's `nextBefore`. */
  before?: string
}

export interface UseConversationsResult {
  data: ConversationRow[] | null
  /** The folder's UIDVALIDITY reported with `data`; `null` without data. */
  uidValidity: number | null
  /** The cursor of the page after `data`; `null` on the last page or without data. */
  nextBefore: string | null
  error: Error | null
  /** The request `data`/`error` came from; `null` when neither is set. */
  dataFor: MessagesRequest | null
  loading: boolean
  refetch: () => void
}

export function useConversations(
  accountId: string,
  folder: string | null,
  win: ConversationWindow,
): UseConversationsResult {
  const [data, setData] = useState<ConversationRow[] | null>(null)
  const [uidValidity, setUidValidity] = useState<number | null>(null)
  const [nextBefore, setNextBefore] = useState<string | null>(null)
  const [error, setError] = useState<Error | null>(null)
  const [dataFor, setDataFor] = useState<MessagesRequest | null>(null)
  const [loading, setLoading] = useState(false)
  const [version, setVersion] = useState(0)

  const refetch = useCallback(() => setVersion((v) => v + 1), [])
  const { limit, before } = win

  useEffect(() => {
    if (folder === null) {
      setData(null)
      setUidValidity(null)
      setNextBefore(null)
      setError(null)
      setDataFor(null)
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError(null)
    listConversations(accountId, folder, { limit, before, deferPreviews: true })
      .then((page) => {
        if (cancelled) return
        setData(page.conversations)
        setUidValidity(page.uidValidity)
        setNextBefore(page.nextBefore ?? null)
        setDataFor({ accountId, folder })
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setData(null)
        setUidValidity(null)
        setNextBefore(null)
        setError(err instanceof Error ? err : new Error(String(err)))
        setDataFor({ accountId, folder })
        setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [accountId, folder, limit, before, version])

  return { data, uidValidity, nextBefore, error, dataFor, loading, refetch }
}
