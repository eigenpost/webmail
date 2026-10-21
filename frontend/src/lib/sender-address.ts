/**
 * The address of a decoded From header ("Alice Example <alice@example.com>" or a bare
 * address), lower-cased, for matching trusted senders (spec 017 FR-008). The first
 * address when there are several; `null` when there is none.
 */
export function senderAddress(from: string | undefined): string | null {
  if (from === undefined) return null
  const bracketed = /<([^<>\s]+@[^<>\s]+)>/.exec(from)
  if (bracketed !== null) return bracketed[1].toLowerCase()
  const bare = /(?:^|[\s,;])([^\s<>",;]+@[^\s<>",;]+)/.exec(from)
  return bare === null ? null : bare[1].toLowerCase()
}
