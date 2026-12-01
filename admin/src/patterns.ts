/** The names the lists in Settings and setup take: host names, and patterns of who may. */

const DOMAIN = /^(?=.{1,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/
const LOCAL = /^[^\s@]+$/

/** A host name: `admin.example.com`. */
export function isHostName(value: string): boolean {
  return DOMAIN.test(value)
}

/** A pattern as the operator file takes them: `example.com`, `*.example.net`, `alice@example.org`. */
export function isPattern(value: string): boolean {
  if (value.startsWith('*.')) return DOMAIN.test(value.slice(2))
  const at = value.lastIndexOf('@')
  if (at === -1) return DOMAIN.test(value)
  return LOCAL.test(value.slice(0, at)) && DOMAIN.test(value.slice(at + 1))
}

/** The domain of an address, or `''`. */
export function domainOf(address: string): string {
  const at = address.lastIndexOf('@')
  return at === -1 ? '' : address.slice(at + 1).toLowerCase()
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/

/** An IPv4 address in dotted form: `192.0.2.10`. */
export function isIPv4(value: string): boolean {
  return IPV4.test(value)
}

/** An IPv6 address, without brackets: `2001:db8::10`. */
export function isIPv6(value: string): boolean {
  if (!value.includes(':') || !/^[0-9a-f:.]+$/i.test(value)) return false
  try {
    // The URL parser knows IPv6 in all its shortened forms.
    return new URL(`http://[${value}]/`).hostname !== ''
  } catch {
    return false
  }
}

/** What the admin app's address list takes: a host name or an IP address. */
export function isAdminHost(value: string): boolean {
  return isHostName(value) || isIPv4(value) || isIPv6(value)
}

/** The host this page is open on, as the address list writes it: lower case, IPv6 without brackets. */
export function currentHost(): string {
  return window.location.hostname.toLowerCase().replace(/^\[(.*)\]$/, '$1')
}

/** Names that only this machine or a private network resolve: no public record can point them here. */
export function isPrivateName(name: string): boolean {
  if (!name.includes('.')) return true
  return /(^|\.)(localhost|local|internal|lan|home|corp|intranet|home\.arpa|test|invalid|example)$/.test(name)
}

/** Addresses no one outside can reach: loopback, private, link-local, shared and multicast ranges. */
export function isPrivateAddress(address: string): boolean {
  if (isIPv4(address)) {
    const [a, b] = address.split('.').map(Number)
    return (
      a === 0 ||
      a === 10 ||
      a === 127 ||
      (a === 100 && b >= 64 && b <= 127) ||
      (a === 169 && b === 254) ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      a >= 224
    )
  }
  const lower = address.toLowerCase()
  return lower === '::' || lower === '::1' || /^f[cd]/.test(lower) || /^fe[89ab]/.test(lower) || lower.startsWith('::ffff:')
}

/**
 * `*` in a pattern matches any run of characters, none included, within the part it is in; every
 * other character matches itself.
 */
function glob(pattern: string, text: string): boolean {
  let p = 0
  let s = 0
  let star = -1
  let mark = 0
  while (s < text.length) {
    if (p < pattern.length && pattern[p] === '*') {
      star = p
      mark = s
      p++
    } else if (p < pattern.length && pattern[p] === text[s]) {
      p++
      s++
    } else if (star >= 0) {
      mark++
      p = star + 1
      s = mark
    } else {
      return false
    }
  }
  while (p < pattern.length && pattern[p] === '*') p++
  return p === pattern.length
}

/** A pattern split into its two parts; a bare domain stands for `*@domain`, so `*` alone matches everyone. */
function partsOf(pattern: string): { local: string; domain: string } {
  const lower = pattern.trim().toLowerCase()
  const at = lower.indexOf('@')
  return at === -1 ? { local: '*', domain: lower } : { local: lower.slice(0, at), domain: lower.slice(at + 1) }
}

/**
 * Whether `pattern` from an allow or block list matches `address`, as the server decides it: the address
 * trimmed and lower-cased first; something that isn't an address only matches a pattern for everyone.
 */
export function patternMatches(pattern: string, address: string): boolean {
  const { local, domain } = partsOf(pattern)
  const lower = address.trim().toLowerCase()
  const at = lower.indexOf('@')
  if (at <= 0 || at === lower.length - 1 || lower.indexOf('@', at + 1) !== -1) {
    return local.replaceAll('*', '') === '' && domain.replaceAll('*', '') === ''
  }
  return glob(local, lower.slice(0, at)) && glob(domain, lower.slice(at + 1))
}

/**
 * Which list refuses `address`: `block` wins; an empty allow list lets everyone else in, and so does one of
 * `allowedDomains` (the bundled server's, allowed as if listed). `null` when the address may pass.
 */
export function refusingList(lists: { allow: readonly string[]; block: readonly string[] }, address: string, allowedDomains: readonly string[] = []): 'allow' | 'block' | null {
  if (lists.block.some((pattern) => patternMatches(pattern, address))) return 'block'
  if (lists.allow.length === 0) return null
  if (allowedDomains.includes(domainOf(address.trim()))) return null
  return lists.allow.some((pattern) => patternMatches(pattern, address)) ? null : 'allow'
}
