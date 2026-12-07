/**
 * The administration pages' data: loads that drop answers a newer one has overtaken, and the error
 * text for a failed call. Without a mail server of its own the install answers the mail routes
 * `404 not_found`.
 */
import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '@eigenpost/api'
import { t as translate, type TranslationKey } from '@/i18n'

/** The text for a failed admin call: the server's message for a refusal, else `fallback`. */
export function adminErrorText(err: unknown, fallback: TranslationKey): string {
  if (isMailServerDown(err)) return translate('admin.mailServerUnavailable')
  // A fault on the server's side says nothing useful ("internal error"); the page's own line does.
  if (err instanceof ApiError && err.status < 500 && err.message) return err.message
  return translate(fallback)
}

/**
 * The text for a failed change the mail server makes: its own refusal comes as `invalid_request` naming no
 * field, in its words, so it is said in ours; anything else as `adminErrorText`.
 */
export function mailChangeErrorText(err: unknown, fallback: TranslationKey): string {
  if (err instanceof ApiError && err.code === 'invalid_request' && err.field === undefined) return translate('admin.mailServerRefused')
  return adminErrorText(err, fallback)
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
  /** A load is on its way; the last answer still shows meanwhile. */
  loading: boolean
  /** When the shown answer arrived. */
  loadedAt: Date | null
}

/**
 * Runs `load` now and on `reload`, dropping answers that a newer load has overtaken. A reload keeps
 * the last answer showing until the new one is in; a new `load` starts empty, so one domain's list
 * never shows under another's name.
 */
export function useAdminLoad<T>(load: (() => Promise<T>) | null): Loaded<T> {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [loadedAt, setLoadedAt] = useState<Date | null>(null)
  const [round, setRound] = useState(0)
  const [loading, setLoading] = useState(load !== null)
  const [shown, setShown] = useState<{ load: typeof load; round: number }>({ load, round })
  if (shown.load !== load || shown.round !== round) {
    if (shown.load !== load) {
      setData(null)
      setLoadedAt(null)
    }
    setError(null)
    setLoading(load !== null)
    setShown({ load, round })
  }

  useEffect(() => {
    if (load === null) return
    let current = true
    load()
      .then((value) => {
        if (!current) return
        setData(value)
        setLoadedAt(new Date())
        setLoading(false)
      })
      .catch((err: unknown) => {
        console.warn('Administration load failed', err)
        if (!current) return
        setError(err)
        setLoading(false)
      })
    return () => {
      current = false
    }
  }, [load, round])

  const reload = useCallback(() => setRound((value) => value + 1), [])
  return { data, error, reload, loading, loadedAt }
}
