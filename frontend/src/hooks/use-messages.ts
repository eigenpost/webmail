/**
 * `useMessages` fetches the live message summary list for an account/folder/window via
 * `listMessages` from `@/lib/api`. When `folder` is `null` (nothing selected yet), no
 * request is made — the hook simply reports an idle, non-loading, empty state.
 *
 * Rows are requested without preview text (`deferPreviews`), so they show as soon as
 * the server has the envelopes (specs/010 research.md §9). Rows come back with
 * `previewPending`; the caller fills them in with `fetchAllPreviews` and
 * `mergePreviews`. That is deliberately not done here: this hook drops a request
 * when the window changes (the next page), and a page's previews must still land
 * after the user has scrolled on.
 */
import { useCallback, useEffect, useState } from 'react'
import { fetchPreviews, listMessages } from '@/lib/api'
import type { MessageSummary } from '@/lib/api-types'
import { ApiError } from '@/lib/api'

export interface MessageWindow {
  limit?: number
  before?: number
  beforeDate?: string
}

/** The request a result belongs to. */
export interface MessagesRequest {
  accountId: string
  folder: string
}

export interface UseMessagesResult {
  data: MessageSummary[] | null
  /** The folder's UIDVALIDITY reported with `data` (specs/012); `null` without data. */
  uidValidity: number | null
  error: ApiError | Error | null
  /** The request `data`/`error` came from; `null` when neither is set. On a switch,
   * the previous folder's result is still held until the new one lands. */
  dataFor: MessagesRequest | null
  loading: boolean
  refetch: () => void
}

/** The most UIDs one `fetchPreviews` request may carry (the backend's limit). */
const PREVIEW_BATCH = 100

/**
 * Fills in the previews of `uids` from `previews`, clearing `previewPending`. A UID
 * missing from `previews` gets an empty preview: it no longer exists, or the request
 * for it failed. Rows not in `uids` are returned unchanged.
 */
export function mergePreviews(
  rows: MessageSummary[],
  previews: Record<number, string>,
  uids: number[],
): MessageSummary[] {
  const wanted = new Set(uids)
  return rows.map((row) =>
    wanted.has(row.uid) ? { ...row, snippet: previews[row.uid] ?? '', previewPending: false } : row,
  )
}

/**
 * Fetches the previews of `uids` in batches the backend accepts, merged into one map.
 * Rejects if any batch fails.
 */
export async function fetchAllPreviews(
  accountId: string,
  folder: string,
  uids: number[],
): Promise<Record<number, string>> {
  const batches: number[][] = []
  for (let i = 0; i < uids.length; i += PREVIEW_BATCH) {
    batches.push(uids.slice(i, i + PREVIEW_BATCH))
  }
  const results = await Promise.all(batches.map((batch) => fetchPreviews(accountId, folder, batch)))
  return Object.assign({}, ...results) as Record<number, string>
}

export function useMessages(
  accountId: string,
  folder: string | null,
  win: MessageWindow,
): UseMessagesResult {
  const [data, setData] = useState<MessageSummary[] | null>(null)
  const [uidValidity, setUidValidity] = useState<number | null>(null)
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [dataFor, setDataFor] = useState<MessagesRequest | null>(null)
  const [loading, setLoading] = useState<boolean>(false)
  const [version, setVersion] = useState<number>(0)

  const refetch = useCallback(() => {
    setVersion((v) => v + 1)
  }, [])

  // The window's fields, not `win` itself: callers commonly pass an inline object
  // literal, a new reference every render, which must not refetch.
  const { limit, before, beforeDate } = win

  useEffect(() => {
    if (folder === null) {
      setData(null)
      setUidValidity(null)
      setError(null)
      setDataFor(null)
      setLoading(false)
      return
    }

    let cancelled = false
    setLoading(true)
    setError(null)

    listMessages(accountId, folder, { limit, before, beforeDate, deferPreviews: true })
      .then((page) => {
        if (cancelled) return
        setData(page.messages)
        setUidValidity(page.uidValidity)
        setError(null)
        setDataFor({ accountId, folder })
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setData(null)
        setUidValidity(null)
        setError(err instanceof Error ? err : new Error(String(err)))
        setDataFor({ accountId, folder })
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [accountId, folder, limit, before, beforeDate, version])

  return { data, uidValidity, error, dataFor, loading, refetch }
}
