/**
 * One account's filter rules, read when the account changes. An account without a filter
 * server, or whose server can't run filters, gets its own status rather than an error, so the
 * screen can say Filters is unavailable there.
 *
 * `save` shows the new list at once and puts it back if the server refuses it; it then
 * rejects with the `ApiError` for the caller to show. Only the newest save may put a list
 * back, so an older failure can't undo a later change. The state carries the account it was
 * read for, so a switch of account never shows the previous account's rules.
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useOffline } from '@/context/connection-context'
import { activateFilters, ApiError, getFilters, putFilters } from '@/lib/api'
import { t } from '@/i18n'
import type { FiltersResponse, Rule } from '@eigenpost/api/types'

export type FiltersStatus = 'loading' | 'ready' | 'not-configured' | 'unsupported' | 'error'

export interface UseFiltersResult {
  /** `null` until the first load for the account, or when it failed. */
  data: FiltersResponse | null
  status: FiltersStatus
  error: ApiError | null
  refetch: () => void
  /** Saves every rule, in order. */
  save: (rules: Rule[]) => Promise<void>
  /** Makes Eigenpost's script the one the server runs. */
  activate: () => Promise<void>
}

interface FiltersState {
  for: string
  data: FiltersResponse | null
  status: FiltersStatus
  error: ApiError | null
}

function toApiError(err: unknown): ApiError {
  return err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
}

function failedStatus(error: ApiError): FiltersStatus {
  if (error.code === 'sieve_not_configured') return 'not-configured'
  if (error.code === 'sieve_unsupported' || error.code === 'unsupported_extension') return 'unsupported'
  return 'error'
}

export function useFilters(accountId: string): UseFiltersResult {
  const [state, setState] = useState<FiltersState>({ for: '', data: null, status: 'loading', error: null })
  const [version, setVersion] = useState(0)
  const refetch = useCallback(() => setVersion((v) => v + 1), [])
  /** What the server last confirmed for the account; a refused save goes back to it. */
  const confirmedRef = useRef<{ for: string; data: FiltersResponse } | null>(null)
  /** Counts saves, so only the newest one rolls back. */
  const saveSeqRef = useRef(0)

  // Offline there's nothing to ask; coming back reads it again.
  const offline = useOffline()
  useEffect(() => {
    if (!accountId || offline) return
    const controller = new AbortController()
    getFilters(accountId, undefined, controller.signal)
      .then((value) => {
        confirmedRef.current = { for: accountId, data: value }
        setState({ for: accountId, data: value, status: 'ready', error: null })
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        const error = toApiError(err)
        setState({ for: accountId, data: null, status: failedStatus(error), error })
      })
    return () => controller.abort()
  }, [accountId, version, offline])

  const save = useCallback(
    async (rules: Rule[]) => {
      const confirmed = confirmedRef.current?.for === accountId ? confirmedRef.current.data : null
      if (!confirmed) throw new ApiError({ status: 0, code: undefined, message: t('settings.filters.loadFailed') })
      const seq = ++saveSeqRef.current
      setState((prev) =>
        prev.for === accountId && prev.data ? { ...prev, data: { ...prev.data, rules } } : prev,
      )
      try {
        const value = await putFilters(accountId, rules)
        if (confirmedRef.current?.for === accountId) confirmedRef.current = { for: accountId, data: value }
        if (seq === saveSeqRef.current) {
          setState((prev) => (prev.for === accountId ? { ...prev, data: value, status: 'ready', error: null } : prev))
        }
      } catch (err) {
        if (seq === saveSeqRef.current) {
          const back = confirmedRef.current?.for === accountId ? confirmedRef.current.data : confirmed
          setState((prev) => (prev.for === accountId ? { ...prev, data: back } : prev))
        }
        throw toApiError(err)
      }
    },
    [accountId],
  )

  const activate = useCallback(async () => {
    try {
      const value = await activateFilters(accountId)
      confirmedRef.current = { for: accountId, data: value }
      setState((prev) => (prev.for === accountId ? { ...prev, data: value, status: 'ready', error: null } : prev))
    } catch (err) {
      throw toApiError(err)
    }
  }, [accountId])

  const current = state.for === accountId
  return {
    data: current ? state.data : null,
    status: current ? state.status : 'loading',
    error: current ? state.error : null,
    refetch,
    save,
    activate,
  }
}
