/**
 * IMAP keywords match without regard to case, and servers hand them back differently: mox returns
 * `$Muted` as `$muted`, Dovecot as stored. Every check on a keyword goes through these.
 */
export const MUTED = '$Muted'

export function hasKeyword(flags: readonly string[], keyword: string): boolean {
  const wanted = keyword.toLowerCase()
  return flags.some((flag) => flag.toLowerCase() === wanted)
}

export function withoutKeywords(flags: readonly string[], keywords: readonly string[]): string[] {
  return flags.filter((flag) => !hasKeyword(keywords, flag))
}
