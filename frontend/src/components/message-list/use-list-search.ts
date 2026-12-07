import { useLayoutEffect, type Dispatch } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { useMessageSearch } from '@/hooks/use-message-search'
import type { SearchFilters, SearchScope } from '@eigenpost/api/types'
import { hasFilters, searchOf, withSearch } from '@/lib/mail-route'
import type { ListEvent } from './list-state'

/**
 * The list's search: the query, scope and filters from the address, their results, and the
 * changes the header makes to them. Results land in the search list's reducer.
 */
export function useListSearch({
  accountId,
  folder,
  resetSearch,
  listDispatch,
  searchDispatch,
  setLastToggledKey,
}: {
  accountId: string
  folder: string | null
  resetSearch: () => number
  listDispatch: Dispatch<ListEvent>
  searchDispatch: Dispatch<ListEvent>
  setLastToggledKey: (key: string | null) => void
}) {
  // The search lives in the URL (`?q=`, `&scope=all`): starting one pushes
  // an entry, editing or clearing it replaces the current one.
  const location = useLocation()
  const navigate = useNavigate()
  const { query: searchQuery, scope: searchScope, filters: searchFilters } = searchOf(location.search)
  function setSearch(query: string, scope: SearchScope, filters: SearchFilters | undefined) {
    const wasSearching = searchQuery !== '' || hasFilters(searchFilters)
    const replace = wasSearching || (query === '' && !hasFilters(filters))
    navigate(
      { pathname: location.pathname, search: withSearch(location.search, { query, scope, filters }) },
      { replace, state: replace ? location.state : undefined },
    )
  }

  const {
    hasActiveSearch,
    results: searchResultsData,
    skipped: searchSkipped,
    error: searchError,
    loading: searchLoading,
    refetch: refetchSearch,
  } = useMessageSearch(accountId, searchQuery, searchScope, folder, undefined, searchFilters)

  // Each new set of search results is a fresh list: rows, selection and all. Before paint, so
  // the frame after results land never shows the empty "no match" state ahead of the rows.
  useLayoutEffect(() => {
    const generation = resetSearch()
    searchDispatch({ type: 'pageLoaded', generation, rows: searchResultsData, hasMore: false })
  }, [searchResultsData, resetSearch, searchDispatch])

  // A changed query or scope clears the selection in both lists, so a bulk
  // action never acts on messages that are no longer shown.
  function clearSelections() {
    listDispatch({ type: 'selectionCleared' })
    searchDispatch({ type: 'selectionCleared' })
    setLastToggledKey(null)
  }
  function changeSearchQuery(value: string) {
    setSearch(value, searchScope, searchFilters)
    clearSelections()
  }
  function changeSearchScope(scope: SearchScope) {
    setSearch(searchQuery, scope, searchFilters)
    clearSelections()
  }
  function changeSearchFilters(filters: SearchFilters | undefined) {
    setSearch(searchQuery, searchScope, filters)
    clearSelections()
  }


  return {
    searchQuery,
    searchScope,
    searchFilters,
    hasActiveSearch,
    searchSkipped,
    searchError,
    searchLoading,
    refetchSearch,
    clearSelections,
    changeSearchQuery,
    changeSearchScope,
    changeSearchFilters,
  }
}
