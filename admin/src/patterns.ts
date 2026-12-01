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
