/** How a domain, address or service shows on an access list, and why typing one offers nothing. */
import { AtSignIcon, Building2Icon, GlobeIcon, NetworkIcon } from 'lucide-react'
import { SERVICE_NAME, serviceOfMatch, typedMatch } from '@/access-rules'
import { EntryName, ServiceDetail, type ListEntry } from '@/sections/access-rows'
import type { useT } from '@/i18n'

/** A domain, address or service entry as a list shows it: what kind it is, its name and what it covers. */
export function matchEntry(match: string, t: ReturnType<typeof useT>, detail?: string): ListEntry {
  const service = serviceOfMatch(match)
  if (service !== null) return { key: match, label: SERVICE_NAME[service], name: SERVICE_NAME[service], detail: <ServiceDetail service={service} />, icon: Building2Icon }
  const kind = match.includes('@') ? 'address' : match.startsWith('*.') ? 'subdomains' : 'domain'
  const icon = { address: AtSignIcon, subdomains: NetworkIcon, domain: GlobeIcon }[kind]
  const kindName = { address: t('admin.access.kind.address'), subdomains: t('admin.access.kind.subdomains'), domain: t('admin.access.kind.domain') }[kind]
  return { key: match, label: match, name: <EntryName match={match} />, detail: detail ?? kindName, icon }
}

/** Why a domain, address or service typed for a list offers nothing: already on it, already yours, or none of these. */
export function noneFor(typed: string, listed: readonly string[], ownDomains: readonly string[], t: ReturnType<typeof useT>): string {
  const match = typedMatch(typed)
  if (listed.includes(match)) return t('admin.access.duplicate')
  if (ownDomains.includes(match)) return t('admin.access.ownAlready')
  return t('admin.access.invalidEntry')
}
