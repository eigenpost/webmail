/**
 * The domain the admin app is looking at, chosen in the top bar: kept in the address (`?domain=`) so a
 * link or reload keeps it, and on this device so it is there next time. Pages for one domain's things
 * (mailboxes, addresses, brand) always have one; server-wide pages can show all domains, or only what
 * concerns the one chosen. The domain list is loaded once here and shared, so a domain added on one
 * page is in the picker at once.
 */
import { useEffect, type ReactNode } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { ChevronsUpDownIcon, GlobeIcon } from 'lucide-react'
import { Combobox as ComboboxPrimitive } from '@base-ui/react/combobox'
import { getSettings, listDomains } from '@imapio/api'
import type { AdminDomain } from '@imapio/api/types'
import { Button } from '@imapio/ui/components/button'
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from '@imapio/ui/components/combobox'
import { Unavailable } from '@imapio/ui/components/unavailable'
import { cn } from '@imapio/ui/lib/utils'
import { isNoServer, useAdminLoad } from '@/use-admin'
import { DomainsContext, storeDomain, storedDomain, useDomains, useScope, type ScopeKind } from '@/scope-state'
import { useT } from '@/i18n'
import { useBundled } from '@/app-info-state'
import { isHostName } from '@/patterns'

/**
 * Without a mail server of its own the install has no domain list; the domains people may sign in
 * from stand in for it, so per-domain pages (Brand) and the filters still have domains to choose.
 */
async function signInDomains(): Promise<AdminDomain[]> {
  const settings = await getSettings()
  return settings.signIn.value.allow
    .filter(isHostName)
    .map((domain) => ({ domain, ready: null, checkedAt: null, mailboxes: 0, disabled: false, catchAll: null }))
}

export function DomainsProvider({ children }: { children: ReactNode }) {
  const bundled = useBundled()
  const domains = useAdminLoad(bundled === undefined ? null : bundled ? listDomains : signInDomains)
  return <DomainsContext.Provider value={domains}>{children}</DomainsContext.Provider>
}

/**
 * Puts the domain in the address when it isn't there: the one kept on this device, and on a page for
 * one domain's things, else the first. A domain the server no longer has is dropped.
 */
export function ScopeSync({ kind }: { kind: ScopeKind }) {
  const [params] = useSearchParams()
  const { pathname, search } = useLocation()
  const navigate = useNavigate()
  const { data } = useDomains()
  const asked = params.get('domain')?.toLowerCase() || null

  useEffect(() => {
    if (data === null) return
    const known = (domain: string | null) => domain !== null && data.some((item) => item.domain === domain)
    // A domain arriving by a link counts as chosen here too.
    if (known(asked) && asked !== storedDomain()) storeDomain(asked ?? '')
    let next: string | null = asked
    if (asked !== null && !known(asked)) next = null
    if (next === null) {
      const kept = storedDomain()
      if (known(kept)) next = kept
      else if (kind === 'domain') next = data[0]?.domain ?? null
    }
    if (next === asked) return
    const updated = new URLSearchParams(search)
    if (next === null) updated.delete('domain')
    else updated.set('domain', next)
    const query = updated.toString()
    void navigate({ pathname, search: query ? `?${query}` : '' }, { replace: true })
  }, [asked, data, kind, navigate, pathname, search])

  return null
}

// Not a domain name (no dots, no letters), so it can't clash with one.
const ALL = '*'

/** The domain picker in the top bar: searchable, "All domains" first where the page can show them. */
export function DomainScope({ kind }: { kind: ScopeKind }) {
  const t = useT()
  const { data, error } = useDomains()
  const { domain, setDomain } = useScope()
  const domains = (data ?? []).map((item) => item.domain)
  const items = kind === 'domain' ? domains : [ALL, ...domains]
  const value = domain ?? (kind === 'domain' ? null : ALL)
  const label = (item: string) => (item === ALL ? t('admin.scope.all') : item)

  const reason = isNoServer(error)
    ? t('admin.noServer')
    : kind === 'none'
      ? t('admin.scope.notPerDomain')
      : data !== null && data.length === 0
        ? t('admin.domains.none')
        : undefined

  const trigger = (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      aria-label={t('admin.scope.label', { domain: value === null ? '' : label(value) })}
      className="max-w-[min(18rem,45vw)] min-w-0 justify-between gap-1.5 px-2 font-normal data-popup-open:bg-muted"
    >
      <GlobeIcon data-icon="inline-start" className="text-muted-foreground" />
      <span className={cn('min-w-0 truncate', value === null && 'text-muted-foreground')}>
        {value === null ? t('admin.domain') : label(value)}
      </span>
      <ChevronsUpDownIcon data-icon="inline-end" className="text-muted-foreground" />
    </Button>
  )

  if (reason !== undefined) return <Unavailable reason={reason}>{trigger}</Unavailable>

  return (
    <Combobox
      items={items}
      value={value}
      itemToStringLabel={label}
      onValueChange={(next: string | null) => {
        if (next === null) return
        setDomain(next === ALL ? null : next)
      }}
    >
      <ComboboxPrimitive.Trigger render={trigger} />
      <ComboboxContent align="start" className="w-72 min-w-0">
        <ComboboxInput showTrigger={false} placeholder={t('admin.scope.search')} aria-label={t('admin.scope.search')} />
        <ComboboxEmpty>{t('admin.scope.noMatch')}</ComboboxEmpty>
        <ComboboxList>
          {(item: string) => (
            <ComboboxItem key={item} value={item}>
              {item === ALL ? (
                <span className="font-medium">{label(item)}</span>
              ) : (
                <span className="min-w-0 truncate">{item}</span>
              )}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
