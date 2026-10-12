/**
 * `useMessages` fetches the live message summary list for an account/folder/window via
 * `listMessages` from `@/lib/api`. When `folder` is `null` (nothing selected yet), no
 * request is made — the hook simply reports an idle, non-loading, empty state.
 *
 * Rows are requested without preview text (`deferPreviews`), so they show as soon as
 * the server has the envelopes; the previews are then fetched with `fetchPreviews`
 * and merged in (specs/010 research.md §9). If that second request fails the rows
 * stay, with empty previews.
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

export interface UseMessagesResult {
  data: MessageSummary[] | null
  error: ApiError | Error | null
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

    listMessages(accountId, folder, { ...win, deferPreviews: true })
      .then((messages) => {
        if (cancelled) return
        setData(messages)
        setError(null)
        setLoading(false)

        const pending = messages.filter((m) => m.previewPending).map((m) => m.uid)
        if (pending.length === 0) return
        fetchAllPreviews(accountId, folder, pending)
          .then((previews) => {
            if (cancelled) return
            setData((rows) => (rows ? mergePreviews(rows, previews, pending) : rows))
          })
          .catch(() => {
            if (cancelled) return
            setData((rows) => (rows ? mergePreviews(rows, {}, pending) : rows))
          })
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
