/**
 * Link addresses compose accepts (specs/021 contracts/ui.md "Link dialog"): `http:`,
 * `https:` and `mailto:`; a bare `example.com` becomes `https://example.com`.
 */

const ALLOWED = /^(https?:\/\/|mailto:)/i
const SCHEME = /^[a-z][a-z0-9+.-]*:/i

/** The link to store for `input`, or `null` when it isn't an allowed address. */
export function normalizeLink(input: string): string | null {
  const value = input.trim()
  if (value === '' || /\s/.test(value)) return null
  if (ALLOWED.test(value)) return value
  if (SCHEME.test(value)) return null
  // A bare host (with an optional path), e.g. "example.com/page".
  if (/^[^/@]+\.[a-z]{2,}(\/|$)/i.test(value)) return `https://${value}`
  return null
}

/** Whether a stored link (from paste or a draft) may stay a link. */
export function isAllowedLink(href: string): boolean {
  return ALLOWED.test(href.trim())
}
