/**
 * `useMessageSearch` wraps `searchMessages` (`@/lib/api`) with debounced input
 * (research.md §4), following `use-folders.ts`'s
 * data/loading/error shape. An empty (or whitespace-only) query with no filter on is
 * "no active search" — this hook never calls `searchMessages` in that case, matching
 * the backend's own `400 bad_request` with neither words nor filters. Filters alone are
 * a search.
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
import type { SearchFilters, SearchResult, SearchScope } from '@/lib/api-types'
import { searchOf, withSearch } from '@/lib/mail-route'

/** ~300ms, matching research.md §4's recommendation — long enough that ordinary
 * typing speed doesn't fire a request per keystroke, short enough to still
 * feel responsive. */
const DEFAULT_DEBOUNCE_MS = 300

export interface UseMessageSearchResult {
  /** True once the debounced (trimmed) query is non-empty or a filter is on — i.e. a
   * search is actually active. `false` means `results` is intentionally empty because there's no search
   * in progress, not because a search came back with no matches. */
  hasActiveSearch: boolean
  results: SearchResult[]
  /** Filters the server refused and the results ignore; empty when none. */
  skipped: string[]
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
  filters?: SearchFilters,
): UseMessageSearchResult {
  const trimmed = query.trim()
  // The filters as their address text: a stable value to debounce and compare, where the object
  // is new on every render.
  const filtersKey = withSearch('', { query: '', scope: 'folder', filters })
  const [debounced, setDebounced] = useState({ query: trimmed, folder, filtersKey })
  useEffect(() => {
    const timer = setTimeout(() => setDebounced({ query: trimmed, folder, filtersKey }), debounceMs)
    return () => clearTimeout(timer)
  }, [trimmed, folder, filtersKey, debounceMs])
  const sameFolder = debounced.folder === folder
  const debouncedQuery = sameFolder ? debounced.query : ''
  const debouncedFiltersKey = sameFolder ? debounced.filtersKey : ''
  const hasActiveSearch = debouncedQuery !== '' || debouncedFiltersKey !== ''

  const [results, setResults] = useState<SearchResult[]>([])
  const [skipped, setSkipped] = useState<string[]>([])
  const [error, setError] = useState<ApiError | Error | null>(null)
  const [loading, setLoading] = useState<boolean>(false)
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])

  useEffect(() => {
    if (!hasActiveSearch) {
      setResults([])
      setSkipped([])
      setError(null)
      setLoading(false)
      return
    }

    let cancelled = false
    setLoading(true)
    setError(null)

    const activeFilters = searchOf(debouncedFiltersKey).filters
    searchMessages(accountId, {
      q: debouncedQuery,
      scope,
      folder: folder ?? undefined,
      ...(activeFilters ? { filters: activeFilters } : {}),
    })
      .then((response) => {
        if (cancelled) return
        setResults(response.results)
        setSkipped(response.skipped ?? [])
        setError(null)
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setResults([])
        setSkipped([])
        setError(err instanceof Error ? err : new Error(String(err)))
        setLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [accountId, debouncedQuery, debouncedFiltersKey, hasActiveSearch, scope, folder, version])

  return { hasActiveSearch, results, skipped, error, loading, refetch }
}
