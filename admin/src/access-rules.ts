/**
 * Who may use this webmail, decided here as the server decides it, so the Accounts card can say before saving
 * which rule would sign the administrator out. Services are recognised by their known domains only: the server
 * also asks DNS for Google's and Microsoft's hosted domains, which a page can't.
 * The services, by name and the addresses they are known by, are here for the card too.
 */
import type { AccessRule, ExternalService, SignInProvider } from '@eigenpost/api/types'
import { SIGN_IN_PROVIDERS } from '@eigenpost/session/provider-sign-in'
import { domainOf, isPattern, patternMatches } from '@/patterns'

/** The order the settings answer them in. */
export const EXTERNAL_SERVICES: readonly ExternalService[] = ['google', 'microsoft', 'yahoo', 'icloud', 'fastmail', 'zoho', 'aol', 'gmx']

/** Names of companies and products: the same in every language. */
export const SERVICE_NAME: Record<ExternalService, string> = {
  google: 'Google',
  microsoft: 'Microsoft',
  yahoo: 'Yahoo',
  icloud: 'iCloud',
  fastmail: 'Fastmail',
  zoho: 'Zoho',
  aol: 'AOL',
  gmx: 'GMX',
}

/** The addresses a service is known by, for recognising it at a glance; not the full list. */
export const SERVICE_ADDRESSES: Record<ExternalService, string> = {
  google: 'gmail.com, googlemail.com',
  microsoft: 'outlook.com, hotmail.com, live.com, msn.com',
  yahoo: 'yahoo.com, ymail.com, rocketmail.com',
  icloud: 'icloud.com, me.com, mac.com',
  fastmail: 'fastmail.com, fastmail.fm',
  zoho: 'zoho.com, zohomail.com, zoho.eu',
  aol: 'aol.com, aim.com',
  gmx: 'gmx.com, gmx.net, gmx.de',
}

export function isSignInProvider(service: ExternalService): service is SignInProvider {
  return (SIGN_IN_PROVIDERS as readonly string[]).includes(service)
}

const TWO_LETTERS = '[a-z]{2}'
/** `name.com`, `name.xx`, `name.co.xx` or `name.com.xx`. */
const endings = (names: string) => new RegExp(`^(${names})\\.(com|${TWO_LETTERS}|co\\.${TWO_LETTERS}|com\\.${TWO_LETTERS})$`)

const KNOWN: Record<ExternalService, (domain: string) => boolean> = {
  google: (domain) => domain === 'gmail.com' || domain === 'googlemail.com',
  microsoft: (domain) => domain === 'msn.com' || endings('outlook|hotmail|live').test(domain),
  yahoo: (domain) => ['ymail.com', 'rocketmail.com'].includes(domain) || endings('yahoo').test(domain),
  icloud: (domain) => ['icloud.com', 'me.com', 'mac.com'].includes(domain),
  fastmail: (domain) => ['fastmail.com', 'fastmail.fm'].includes(domain),
  zoho: (domain) => ['zoho.com', 'zohomail.com', 'zoho.eu', 'zohomail.eu'].includes(domain),
  aol: (domain) => ['aol.com', 'aim.com'].includes(domain),
  gmx: (domain) => ['gmx.com', 'gmx.net', 'gmx.de', 'gmx.at', 'gmx.ch', 'gmx.us'].includes(domain),
}

/** The service a domain is known to belong to; this install's own domains never are one. */
export function serviceOf(domain: string, ownDomains: readonly string[]): ExternalService | null {
  if (ownDomains.includes(domain)) return null
  return EXTERNAL_SERVICES.find((service) => KNOWN[service](domain)) ?? null
}

/**
 * How specific a rule is for an address it covers, most specific first: an address, an address with `*`, a
 * domain (and `own`), a domain with `*`, a service, then everything else. `*@example.net` counts as the domain.
 */
function level(match: string): number {
  if (match === '*') return 6
  if (match.startsWith('service:')) return 5
  if (match === 'own') return 3
  const at = match.indexOf('@')
  const local = at === -1 ? '*' : match.slice(0, at)
  const domain = at === -1 ? match : match.slice(at + 1)
  if (local !== '*') return local.includes('*') || domain.includes('*') ? 2 : 1
  return domain.includes('*') ? 4 : 3
}

function covers(rule: AccessRule, address: string, domain: string | null, ownDomains: readonly string[]): boolean {
  if (rule.match === '*') return true
  // Something that isn't an address is for everything else alone.
  if (domain === null) return false
  if (rule.match === 'own') return ownDomains.includes(domain)
  if (rule.match.startsWith('service:')) return serviceOf(domain, ownDomains) === rule.match.slice('service:'.length)
  return patternMatches(rule.match, address)
}

/**
 * The index of the rule that decides `use` for `address`, and what it decides: the most specific rule covering
 * it, and between rules equally specific the one refusing. `null` when no rule covers it (no `*` given).
 */
export function decide(rules: readonly AccessRule[], address: string, use: 'signIn' | 'addAccount', ownDomains: readonly string[]): { index: number; allowed: boolean } | null {
  const lower = address.trim().toLowerCase()
  const at = lower.indexOf('@')
  const domain = at > 0 && at < lower.length - 1 && lower.indexOf('@', at + 1) === -1 ? lower.slice(at + 1) : null
  let best: { index: number; allowed: boolean; level: number } | null = null
  for (const [index, rule] of rules.entries()) {
    if (!covers(rule, lower, domain, ownDomains)) continue
    const ruleLevel = level(rule.match.toLowerCase())
    const allowed = rule[use]
    if (best === null || ruleLevel < best.level || (ruleLevel === best.level && best.allowed && !allowed)) best = { index, allowed, level: ruleLevel }
  }
  return best === null ? null : { index: best.index, allowed: best.allowed }
}

/** Whether a rule is one every value has (your domains, a service, Everything else) rather than an entry added. */
export const isBuiltIn = (match: string) => match === 'own' || match === '*' || match.startsWith('service:')
export const serviceMatch = (service: ExternalService) => `service:${service}`

/** What an address or domain entry looks like. */
export const PLAIN_EXAMPLE = 'example.com, *.example.org, alice@example.net'

/** The service a row stands for, when it stands for one. */
export function serviceOfMatch(match: string): ExternalService | null {
  return EXTERNAL_SERVICES.find((service) => serviceMatch(service) === match) ?? null
}

/** What's typed in a list's field as a rule's match: a service by its name, else the address or domain as typed. */
export function typedMatch(typed: string): string {
  const text = typed.trim().toLowerCase()
  const service = EXTERNAL_SERVICES.find((item) => SERVICE_NAME[item].toLowerCase() === text)
  return service === undefined ? text : serviceMatch(service)
}

/** The entry of list covering address, by the same reading as the rules: the list as rules refusing both. */
export function blockingEntry(list: readonly string[], address: string | null): string | null {
  if (address === null || address === '') return null
  const asRules: AccessRule[] = [...list.map((match) => ({ match, signIn: false, addAccount: false })), { match: '*', signIn: true, addAccount: true }]
  const decided = decide(asRules, address, 'signIn', [])
  return decided !== null && !decided.allowed ? (list[decided.index] ?? null) : null
}

/**
 * What a list's field offers for what's typed, as entries, each once and none already listed: the services whose
 * name starts with it or that own its domain, then the address and everyone at its domain, or the domain and every
 * subdomain of it. Empty when it can be none of these.
 */
export function entryChoices(typed: string, list: readonly string[]): string[] {
  const text = typed.trim().toLowerCase()
  if (text === '') return []
  const domain = text.includes('@') ? domainOf(text) : text.replace(/^\*\./, '')
  const owner = serviceOf(domain, [])
  const services = EXTERNAL_SERVICES.filter((service) => service === owner || SERVICE_NAME[service].toLowerCase().startsWith(text)).map(serviceMatch)
  let plain: string[] = []
  if (text.includes('@')) plain = [text, domain]
  else if (text.startsWith('*.')) plain = [text]
  else plain = [text, `*.${text}`]
  const choices = [...services, ...plain.filter(isPattern)]
  return choices.filter((match, index) => choices.indexOf(match) === index && !list.includes(match))
}
