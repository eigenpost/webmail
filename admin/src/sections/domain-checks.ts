/**
 * Domain DNS checks as state. The server keeps the last result and answers it at once, starting a
 * fresh check in the background when it is old; while one runs (`checking`) the page asks again every
 * few seconds and stops once it is done. Check again asks for a fresh check and waits for it.
 */
import { useCallback, useEffect, useState } from 'react'
import { getDomainChecks, recheckDomain } from '@eigenpost/api'
import type { AdminDomain, DomainCheck, DomainChecks } from '@eigenpost/api/types'
import type { StatusTone } from '@/sections/admin-shared'
import type { Translate } from '@/i18n'

/** How often a running check is asked about. */
const CHECKING_REFRESH_MS = 3000

/** The areas the server needs for a domain to count as ready; the rest are good to have. */
export const REQUIRED = new Set(['reverse_dns', 'mx', 'tls', 'spf', 'dkim', 'dmarc'])

export interface CheckState {
  /** The last result, `null` before the first answer. */
  data: DomainChecks | null
  /** A check runs now: the server's, or Check again's. */
  checking: boolean
  /** The last request failed. */
  error: unknown
}

export function failing(check: DomainCheck): boolean {
  return !check.ok || check.errors.length > 0
}

/** One domain's checks, as its Checks page shows them. */
export function useDomainCheck(domain: string) {
  const [data, setData] = useState<DomainChecks | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [rechecking, setRechecking] = useState(false)
  const [round, setRound] = useState(0)
  const [shown, setShown] = useState(domain)
  if (shown !== domain) {
    setShown(domain)
    setData(null)
    setError(null)
  }

  useEffect(() => {
    let current = true
    getDomainChecks(domain)
      .then((answer) => {
        if (!current) return
        setData(answer)
        setError(null)
      })
      .catch((err: unknown) => {
        console.warn(`Loading the checks of ${domain} failed`, err)
        if (current) setError(err)
      })
    return () => {
      current = false
    }
  }, [domain, round])

  // Asked again only while the server says a check runs; never once it is done.
  const serverChecking = data?.checking === true && error === null
  useEffect(() => {
    if (!serverChecking) return
    const timer = window.setTimeout(() => setRound((value) => value + 1), CHECKING_REFRESH_MS)
    return () => window.clearTimeout(timer)
  }, [serverChecking, data])

  const recheck = useCallback(() => {
    setRechecking(true)
    setError(null)
    recheckDomain(domain)
      .then((answer) => setData(answer))
      .catch((err: unknown) => {
        console.warn(`Checking ${domain} failed`, err)
        setError(err)
      })
      .finally(() => setRechecking(false))
  }, [domain])

  const state: CheckState = { data, checking: rechecking || serverChecking || (data === null && error === null), error }
  return { state, recheck, reload: () => setRound((value) => value + 1) }
}

/**
 * How a domain stands, as its badge says it: off, checking, ready, or how many required areas fail. Without
 * a result to count from it is "Not ready", the word the overview's attention line uses too.
 */
export function domainStatus(
  domain: AdminDomain,
  t: Translate,
  result: DomainChecks | null = null,
): { tone: StatusTone; text: string; checking: boolean } {
  const checking = domain.checking === true || result?.checking === true
  if (domain.disabled) return { tone: 'neutral', text: t('admin.domains.off'), checking: false }
  const ready = result !== null && result.checkedAt !== null ? result.ready : domain.ready
  if (ready === null) return { tone: 'neutral', text: checking ? t('admin.domains.checking') : t('admin.domains.notChecked'), checking }
  if (ready) return { tone: 'good', text: t('admin.domains.ready'), checking }
  const count = result?.checks.filter((check) => REQUIRED.has(check.area) && failing(check)).length ?? 0
  return { tone: 'bad', text: count > 0 ? t('admin.domains.failingCount', { count }) : t('admin.domains.notReady'), checking }
}
