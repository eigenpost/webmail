/**
 * Domain DNS checks as state: each domain's last result, fetched when missing or out of date, and the
 * state word a domain's badge shows.
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { getDomainChecks, recheckDomain } from '@imapio/api'
import type { AdminDomain, DomainCheck, DomainChecks } from '@imapio/api/types'
import type { StatusTone } from '@/sections/admin-shared'
import type { Translate } from '@/i18n'

/** A result older than this is checked again, as the server itself does. */
const STALE_MS = 5 * 60 * 1000

/** The areas the server needs for a domain to count as ready; the rest are good to have. */
export const REQUIRED = new Set(['reverse_dns', 'mx', 'tls', 'spf', 'dkim', 'dmarc'])

export type CheckState =
  | { status: 'checking'; last: DomainChecks | null }
  | { status: 'done'; data: DomainChecks }
  | { status: 'failed'; error: unknown; last: DomainChecks | null }

export function lastResult(state: CheckState | undefined): DomainChecks | null {
  if (state === undefined) return null
  return state.status === 'done' ? state.data : state.last
}

function isStale(checkedAt: string | null): boolean {
  if (checkedAt === null) return true
  const at = Date.parse(checkedAt)
  return Number.isNaN(at) || Date.now() - at > STALE_MS
}

export function failing(check: DomainCheck): boolean {
  return !check.ok || check.errors.length > 0
}

/**
 * Each domain's checks, fetched one request per domain after the list has shown, and only for a
 * domain never checked or out of date. Check again asks the server to check afresh.
 */
export function useDomainChecks(domains: AdminDomain[] | null) {
  const [states, setStates] = useState<Record<string, CheckState>>({})
  const asked = useRef(new Set<string>())

  const run = useCallback((domain: string, fresh: boolean) => {
    asked.current.add(domain)
    setStates((previous) => ({ ...previous, [domain]: { status: 'checking', last: lastResult(previous[domain]) } }))
    ;(fresh ? recheckDomain(domain) : getDomainChecks(domain))
      .then((data) => setStates((previous) => ({ ...previous, [domain]: { status: 'done', data } })))
      .catch((error: unknown) => {
        console.warn(`Checking ${domain} failed`, error)
        setStates((previous) => ({ ...previous, [domain]: { status: 'failed', error, last: lastResult(previous[domain]) } }))
      })
  }, [])

  useEffect(() => {
    if (domains === null) return
    for (const item of domains) {
      if (asked.current.has(item.domain)) continue
      if (item.ready !== null && !isStale(item.checkedAt)) continue
      run(item.domain, false)
    }
  }, [domains, run])

  /** A domain's page needs the full checks, which the list doesn't carry: fetched once when opened. */
  const ensure = useCallback(
    (domain: string) => {
      if (!asked.current.has(domain)) run(domain, false)
    },
    [run],
  )
  const recheck = useCallback((domain: string) => run(domain, true), [run])
  return { states, ensure, recheck }
}

/** How a domain stands, as its badge says it: off, checking, ready, or how many required areas fail. */
export function domainStatus(domain: AdminDomain, state: CheckState | undefined, t: Translate): { tone: StatusTone; text: string } {
  if (domain.disabled) return { tone: 'neutral', text: t('admin.domains.off') }
  const result = lastResult(state)
  const ready = result?.ready ?? domain.ready
  if (ready === null) {
    return { tone: 'neutral', text: state?.status === 'failed' ? t('admin.domains.notChecked') : t('admin.domains.checking') }
  }
  if (ready) return { tone: 'good', text: t('admin.domains.ready') }
  const count = result?.checks.filter((check) => REQUIRED.has(check.area) && failing(check)).length ?? 0
  return { tone: 'bad', text: count > 0 ? t('admin.domains.failingCount', { count }) : t('admin.domains.notReady') }
}

