/**
 * `useMessageSearch` wraps `searchMessages` (`@/lib/api`) with debounced input
 * (research.md §4), following `use-folders.ts`'s
 * data/loading/error shape. Per data-model.md's `SearchState` validation rule, an
 * empty (or whitespace-only) query is "no active search" — this hook never calls
 * `searchMessages` in that case, matching the backend's own `400 bad_request` on an
 * empty `q` that the frontend must simply never send.
 *
 * `hasActiveSearch` distinguishes "no results yet because there's no active search"
 * (the caller should render its normal unfiltered folder view, FR-003) from "no
 * results for a real search" (the caller should render a distinct empty-results
 * state, FR-004) — both look like an empty `results` array from this hook's
 * perspective otherwise.
 */
import { useCallback, useEffect, useState } from 'react'
import { searchMessages } from '@/lib/api'
import { ApiError } from '@/lib/api'
import type { SearchResult, SearchScope } from '@/lib/api-types'

/** ~300ms, matching research.md §4's recommendation — long enough that ordinary
 * typing speed doesn't fire a request per keystroke (FR-021), short enough to still
 * feel responsive. */
const DEFAULT_DEBOUNCE_MS = 300

export interface UseMessageSearchResult {
  /** True once the debounced (trimmed) query is non-empty — i.e. a search is actually
   * active. `false` means `results` is intentionally empty because there's no search
   * in progress, not because a search came back with no matches. */
  hasActiveSearch: boolean
  results: SearchResult[]
  error: ApiError | Error | null
  loading: boolean
  /** Runs the current search again (no-op without one); a response for a query that
   * has since changed is still ignored. */
  refetch: () => void
}

export function useMessageSearch(
  accountId: string,
  query: string,
  scope: SearchScope,
  folder: string | null,
  debounceMs: number = DEFAULT_DEBOUNCE_MS,
): UseMessageSearchResult {
  const trimmed = query.trim()
  const [debounced, setDebounced] = useState({ query: trimmed, folder })
  useEffect(() => {
    const timer = setTimeout(() => setDebounced({ query: trimmed, folder }), debounceMs)
    return () => clearTimeout(timer)
  }, [trimmed, folder, debounceMs])
  const debouncedQuery = debounced.folder === folder ? debounced.query : ''
  const hasActiveSearch = debouncedQuery !== ''

  const [results, setResults] = useState<SearchResult[]>([])
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(false)
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])

  useEffect(() => {
    if (!hasActiveSearch) {
      setResults([])
      setError(null)
      setLoading(false)
      return
    }

    let cancelled = false
    setLoading(true)
    setError(null)

    searchMessages(accountId, { q: debouncedQuery, scope, folder: folder ?? undefined })
      .then((response) => {
        if (cancelled) return
        setResults(response.results)
        setError(null)
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setResults([])
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [accountId, debouncedQuery, hasActiveSearch, scope, folder, version])

  return { hasActiveSearch, results, error, loading, refetch }
}
