/**
 * The administration sections' data: loads that drop answers a newer one has overtaken, the
 * domain list, and the domain picked in the URL (`?domain=`). Without a mail server of its own the
 * install answers the mail routes `404 not_found`.
 */
import { useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ApiError, listDomains } from '@imapio/api'
import type { AdminDomain } from '@imapio/api/types'
import { t as translate, type TranslationKey } from '@/i18n'

/** The text for a failed admin call: the server's message for a refusal, else `fallback`. */
export function adminErrorText(err: unknown, fallback: TranslationKey): string {
  if (isMailServerDown(err)) return translate('admin.mailServerUnavailable')
  // A fault on the server's side says nothing useful ("internal error"); the page's own line does.
  if (err instanceof ApiError && err.status < 500 && err.message) return err.message
  return translate(fallback)
}

/** The mail server didn't answer: not a fault in what was asked, so said plainly. */
export function isMailServerDown(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'mail_server_unavailable'
}

/** A load that answered `404 not_found`: this install has no mail server to manage. */
export function isNoServer(err: unknown): boolean {
  return err instanceof ApiError && err.status === 404 && err.code === 'not_found'
}

export interface Loaded<T> {
  data: T | null
  error: unknown
  reload: () => void
}

/** Runs `load` now and on `reload`, dropping answers that a newer load has overtaken. */
export function useAdminLoad<T>(load: (() => Promise<T>) | null): Loaded<T> {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [round, setRound] = useState(0)
  const [shown, setShown] = useState<{ load: typeof load; round: number }>({ load, round })
  // A new source starts empty, so one domain's list never shows under another's name.
  if (shown.load !== load || shown.round !== round) {
    if (shown.load !== load) setData(null)
    setError(null)
    setShown({ load, round })
  }

  useEffect(() => {
    if (load === null) return
    let current = true
    load()
      .then((value) => {
        if (current) setData(value)
      })
      .catch((err: unknown) => {
        console.warn('Administration load failed', err)
        if (current) setError(err)
      })
    return () => {
      current = false
    }
  }, [load, round])

  const reload = useCallback(() => setRound((value) => value + 1), [])
  return { data, error, reload }
}

export function useAdminDomains(): Loaded<AdminDomain[]> {
  return useAdminLoad(listDomains)
}

/**
 * The domain the section shows: `?domain=` when it's one of `domains`, else the first. Changing it
 * replaces the URL entry, so Back leaves the section rather than stepping through domains.
 */
export function useDomainParam(domains: AdminDomain[] | null): [string, (domain: string) => void] {
  const [params, setParams] = useSearchParams()
  const asked = params.get('domain')
  const domain = domains?.some((item) => item.domain === asked) ? (asked ?? '') : (domains?.[0]?.domain ?? '')
  const pick = useCallback(
    (next: string) =>
      setParams(
        (previous) => {
          const updated = new URLSearchParams(previous)
          updated.set('domain', next)
          return updated
        },
        { replace: true },
      ),
    [setParams],
  )
  return [domain, pick]
}
