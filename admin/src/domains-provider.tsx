/**
 * Loads the domain list once and shares it, so a domain added on one page shows everywhere at once.
 * While the server is checking a domain the list is asked for again every few seconds, so each row's
 * state fills in when its result arrives; once nothing is being checked it stops.
 */
import { useEffect, type ReactNode } from 'react'
import { getSettings, listDomains } from '@eigenpost/api'
import type { AdminDomain } from '@eigenpost/api/types'
import { useAdminLoad } from '@/use-admin'
import { DomainsContext } from '@/domains-state'
import { useBundled } from '@/app-info-state'
import { isHostName } from '@/patterns'

/** How often the list is asked for again while a domain is being checked. */
const CHECKING_REFRESH_MS = 4000

/**
 * Without a mail server of its own the install has no domain list; the domains people may sign in
 * from stand in for it, so brands still have domains to be given to.
 */
async function signInDomains(): Promise<AdminDomain[]> {
  const settings = await getSettings()
  // The plain domains a rule lets sign in, as the server reads them (older lists included).
  return settings.access.value.rules
    .filter((rule) => rule.signIn && isHostName(rule.match))
    .map((rule) => rule.match)
    .map((domain) => ({ domain, ready: null, checkedAt: null, mailboxes: 0, disabled: false, catchAll: null, checking: false, signInAt: '' }))
}

export function DomainsProvider({ children }: { children: ReactNode }) {
  const bundled = useBundled()
  const domains = useAdminLoad(bundled === undefined ? null : bundled ? listDomains : signInDomains)
  const { data, loadedAt, reload } = domains
  const checking = (data ?? []).some((item) => item.checking === true)

  useEffect(() => {
    if (!checking) return
    const timer = window.setTimeout(reload, CHECKING_REFRESH_MS)
    return () => window.clearTimeout(timer)
  }, [checking, loadedAt, reload])

  return <DomainsContext.Provider value={domains}>{children}</DomainsContext.Provider>
}
