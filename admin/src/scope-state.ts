/**
 * The domain the admin app is looking at, as state: read from the address, kept on this device, and
 * the shared domain list. The components that show and change it are in `scope.tsx`.
 */
import { createContext, useCallback, useContext } from 'react'
import { useSearchParams } from 'react-router'
import type { AdminDomain } from '@imapio/api/types'
import type { Loaded } from '@/use-admin'

/**
 * How a page uses the domain: `domain` pages show one domain's things and always have one; `all` pages
 * show the whole server or only the chosen domain's part; `none` pages are the same for every domain.
 */
export type ScopeKind = 'domain' | 'all' | 'none'

const DOMAIN_KEY = 'imapio-admin-domain'

export function storedDomain(): string {
  try {
    return localStorage.getItem(DOMAIN_KEY) ?? ''
  } catch (err) {
    console.warn("Couldn't read the domain from this device", err)
    return ''
  }
}

export function storeDomain(domain: string): void {
  try {
    localStorage.setItem(DOMAIN_KEY, domain)
  } catch (err) {
    console.warn("Couldn't keep the domain on this device", err)
  }
}

export const DomainsContext = createContext<Loaded<AdminDomain[]> | null>(null)

/** The mail server's domains, shared by every page. */
export function useDomains(): Loaded<AdminDomain[]> {
  const domains = useContext(DomainsContext)
  if (domains === null) throw new Error('useDomains outside DomainsProvider')
  return domains
}

/**
 * The chosen domain, or `null` for all; `setDomain` changes it in the address (a step Back undoes) and
 * on this device. A domain the server doesn't have counts as none.
 */
export function useScope(): { domain: string | null; setDomain: (domain: string | null) => void } {
  const [params, setParams] = useSearchParams()
  const { data } = useDomains()
  const asked = params.get('domain')?.toLowerCase() || null
  const domain = asked !== null && (data === null || data.some((item) => item.domain === asked)) ? asked : null
  const setDomain = useCallback(
    (next: string | null) => {
      storeDomain(next ?? '')
      setParams((previous) => {
        const updated = new URLSearchParams(previous)
        if (next === null) updated.delete('domain')
        else updated.set('domain', next)
        // What was open belongs to the old domain.
        updated.delete('mailbox')
        return updated
      })
    },
    [setParams],
  )
  return { domain, setDomain }
}

/** `path` with the chosen domain carried along, for links between pages. */
export function useScopedPath(): (path: string) => string {
  const { domain } = useScope()
  return useCallback(
    (path: string) => {
      if (domain === null) return path
      const [pathname, search = ''] = path.split('?')
      const params = new URLSearchParams(search)
      if (!params.has('domain')) params.set('domain', domain)
      return `${pathname}?${params.toString()}`
    },
    [domain],
  )
}

