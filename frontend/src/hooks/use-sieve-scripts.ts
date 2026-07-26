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
 */
import { useCallback, useEffect, useState } from 'react'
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

export function useSieveScripts(accountId: string): UseSieveScriptsResult {
  const [scripts, setScripts] = useState<ScriptSummary[]>([])
  const [status, setStatus] = useState<SieveScriptsStatus>('idle')
  const [error, setError] = useState<ApiError | null>(null)

  const refresh = useCallback(async () => {
    setStatus('loading')
    setError(null)
    try {
      const result = await listScripts(accountId)
      setScripts(result)
      setStatus('ready')
    } catch (err) {
      const apiError = err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
      if (apiError.code === 'sieve_not_configured') {
        setStatus('not-configured')
        return
      }
      if (apiError.code === 'unsupported_extension') {
        setStatus('unsupported')
        return
      }
      setError(apiError)
      setStatus('error')
    }
  }, [accountId])

  useEffect(() => {
    void refresh()
  }, [refresh])

  const save = useCallback(
    async (name: string, content: string) => {
      try {
        await putScript(accountId, name, content)
        await refresh()
      } catch (err) {
        throw err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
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
        throw err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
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
        throw err instanceof ApiError ? err : new ApiError({ status: 0, code: undefined, message: String(err) })
      }
    },
    [accountId, refresh],
  )

  return { scripts, status, error, refresh, save, activate, remove }
}
