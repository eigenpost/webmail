/**
 * `useSieveScripts` wraps the five Sieve wrappers from `@/lib/api` with UI-friendly
 * status tracking. `sieve_not_configured` and `unsupported_extension` are surfaced as
 * their own distinct statuses (not a generic `'error'`) so a caller can distinguish
 * "this account has no Sieve" from "this account has Sieve but something failed" — per
 * plan.md's amendment constraint that `sieve_not_configured` is an entry-point-level
 * affordance, not a panel-level error.
 *
 * `save`/`activate`/`remove` each `refresh()` the list on success. On failure — notably
 * `script_rejected` — they reject with the `ApiError` for the caller to render inline,
 * WITHOUT touching `scripts` or `status`: a rejected operation on an already-working
 * panel shouldn't blank the list.
 *
 * Results are scoped to `accountId` (spec 012 FR-003, F17): a change of account or an
 * unmount aborts the in-flight list request, and any response for an account that is no
 * longer current is dropped. State records the account it was loaded for, so the
 * previous account's scripts are never returned for the next one.
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { activateScript, ApiError, deleteScript, listScripts, putScript } from '@/lib/api'
import type { ScriptSummary } from '@/lib/api-types'

export type SieveScriptsStatus = 'idle' | 'loading' | 'ready' | 'not-configured' | 'unsupported' | 'error'

export interface UseSieveScriptsResult {
  scripts: ScriptSummary[]
  status: SieveScriptsStatus
  error: ApiError | null
  refresh: () => Promise<void>
  save: (name: string, content: string) => Promise<void>
  activate: (name: string) => Promise<void>
  remove: (name: string) => Promise<void>
}

interface ScriptsState {
  /** The account this state was loaded for. */
  accountId: string
  scripts: ScriptSummary[]
  status: SieveScriptsStatus
  error: ApiError | null
}

function toApiError(err: unknown): ApiError {
  return err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
}

export function useSieveScripts(accountId: string): UseSieveScriptsResult {
  const [state, setState] = useState<ScriptsState>(() => ({ accountId, scripts: [], status: 'idle', error: null }))
  /** The account the mounted hook currently shows; null after unmount. Set by the effect below. */
  const activeAccountRef = useRef<string | null>(null)
  const controllerRef = useRef<AbortController | null>(null)

  const refresh = useCallback(async () => {
    if (activeAccountRef.current !== accountId) {
      return
    }
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const isCurrent = () => !controller.signal.aborted && activeAccountRef.current === accountId

    setState((prev) => ({
      accountId,
      scripts: prev.accountId === accountId ? prev.scripts : [],
      status: 'loading',
      error: null,
    }))
    try {
      const result = await listScripts(accountId, undefined, controller.signal)
      if (!isCurrent()) {
        return
      }
      setState({ accountId, scripts: result, status: 'ready', error: null })
    } catch (err) {
      // An aborted or superseded request belongs to an account no longer shown (FR-003).
      if (!isCurrent()) {
        return
      }
      const apiError = toApiError(err)
      if (apiError.code === 'sieve_not_configured') {
        setState((prev) => ({ ...prev, accountId, status: 'not-configured' }))
        return
      }
      if (apiError.code === 'unsupported_extension') {
        setState((prev) => ({ ...prev, accountId, status: 'unsupported' }))
        return
      }
      setState((prev) => ({ ...prev, accountId, status: 'error', error: apiError }))
    } finally {
      if (controllerRef.current === controller) {
        controllerRef.current = null
      }
    }
  }, [accountId])

  useEffect(() => {
    activeAccountRef.current = accountId
    void refresh()
    return () => {
      activeAccountRef.current = null
      controllerRef.current?.abort()
      controllerRef.current = null
    }
  }, [accountId, refresh])

  const save = useCallback(
    async (name: string, content: string) => {
      try {
        await putScript(accountId, name, content)
        await refresh()
      } catch (err) {
        throw toApiError(err)
      }
    },
    [accountId, refresh],
  )

  const activate = useCallback(
    async (name: string) => {
      try {
        await activateScript(accountId, name)
        await refresh()
      } catch (err) {
        throw toApiError(err)
      }
    },
    [accountId, refresh],
  )

  const remove = useCallback(
    async (name: string) => {
      try {
        await deleteScript(accountId, name)
        await refresh()
      } catch (err) {
        throw toApiError(err)
      }
    },
    [accountId, refresh],
  )

  const shown: Pick<ScriptsState, 'scripts' | 'status' | 'error'> =
    state.accountId === accountId ? state : { scripts: [], status: 'loading', error: null }

  return { scripts: shown.scripts, status: shown.status, error: shown.error, refresh, save, activate, remove }
}
