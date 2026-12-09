/**
 * The mail server's domains, loaded once by the shell and shared by every page, and the domain a page
 * under `/domains/:domain/` is about.
 */
import { createContext, useContext } from 'react'
import { useParams } from 'react-router'
import type { AdminDomain } from '@eigenpost/api/types'
import type { Loaded } from '@/use-admin'

export const DomainsContext = createContext<Loaded<AdminDomain[]> | null>(null)

/** The mail server's domains, shared by every page. */
export function useDomains(): Loaded<AdminDomain[]> {
  const domains = useContext(DomainsContext)
  if (domains === null) throw new Error('useDomains outside DomainsProvider')
  return domains
}

/** The domain in the address (`/domains/:domain/...`), or `null` on a page that isn't about one. */
export function useRouteDomain(): string | null {
  const { domain } = useParams()
  return domain ? domain.toLowerCase() : null
}

/** The page a domain opens on. */
export const DOMAIN_HOME = 'mailboxes'

/** The address of one of a domain's pages. */
export function domainPath(domain: string, page: string = ''): string {
  const base = `/domains/${encodeURIComponent(domain)}`
  return page === '' ? base : `${base}/${page}`
}

/** The address of a mailbox's page, on one of its tabs. */
export function mailboxPath(address: string, tab: string = ''): string {
  const domain = address.split('@')[1] ?? ''
  const base = `${domainPath(domain, 'mailboxes')}/${encodeURIComponent(address)}`
  return tab === '' ? base : `${base}/${tab}`
}
