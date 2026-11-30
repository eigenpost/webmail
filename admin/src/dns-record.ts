/**
 * A zone file line split into what DNS hosting forms ask for: name, type and value. Lines this
 * can't read (comments aside) stay whole, so nothing the mail server asks for is lost. Names drop the
 * zone file's trailing dot: hosting forms want the name as people write it, and a pasted dot can
 * turn into a doubled domain there.
 */

export type RecordLine =
  | { kind: 'record'; name: string; type: string; value: string; area: string | null }
  | { kind: 'comment'; text: string }
  | { kind: 'raw'; text: string }

const TYPES = new Set(['A', 'AAAA', 'CAA', 'CNAME', 'MX', 'NS', 'PTR', 'SRV', 'TLSA', 'TXT'])

// `<name> [ttl] [IN] <TYPE> <value>`
const LINE = /^(\S+)\s+(?:\d+\s+)?(?:IN\s+)?([A-Za-z]+)\s+(.+)$/

/**
 * A TXT value as forms want it: the text of its quoted strings joined into one, since a long
 * value (a DKIM key) comes split into several. Anything not wholly quoted strings is kept as is.
 */
function txtValue(value: string): string {
  let inner = value.trim()
  if (inner.startsWith('(') && inner.endsWith(')')) inner = inner.slice(1, -1).trim()
  const parts = inner.match(/"(?:[^"\\]|\\.)*"/g)
  if (parts === null || parts.join('').length === 0) return value.trim()
  const rest = inner.replace(/"(?:[^"\\]|\\.)*"/g, '').trim()
  if (rest !== '') return value.trim()
  return parts.map((part) => part.slice(1, -1).replace(/\\(.)/g, '$1')).join('')
}

/** `example.org.` → `example.org`; the root `.` stays as it is. */
export function withoutTrailingDot(name: string): string {
  return name.length > 1 && name.endsWith('.') ? name.slice(0, -1) : name
}

/**
 * The check area a record belongs to, by its name and type, so a failing check can show the
 * records that fix it. `domain` tells the domain's own TLS reporting record from the mail host's.
 * `null` for a record no check covers.
 */
export function recordArea(name: string, type: string, value: string, domain: string): string | null {
  const lower = name.toLowerCase()
  if (type === 'MX') return 'mx'
  if (type === 'TLSA') return 'dane'
  if (type === 'CAA') return 'tls'
  if (type === 'TXT' && value.toLowerCase().startsWith('v=spf1')) return 'spf'
  if (lower.includes('._domainkey.')) return 'dkim'
  if (lower.startsWith('_dmarc.')) return 'dmarc'
  if (lower.startsWith('_smtp._tls.')) return lower === `_smtp._tls.${domain.toLowerCase()}` ? 'domain_tls_rpt' : 'host_tls_rpt'
  if (lower.startsWith('_mta-sts.') || lower.startsWith('mta-sts.')) return 'mta_sts'
  if (lower.startsWith('_autodiscover.') || lower.startsWith('autodiscover.')) return 'autodiscover'
  if (lower.startsWith('autoconfig.')) return 'autoconfig'
  if (type === 'SRV') return 'srv'
  return null
}

export function parseRecordLine(line: string, domain: string): RecordLine | null {
  const text = line.trim()
  if (text === '') return null
  if (text.startsWith(';')) return { kind: 'comment', text: text.replace(/^;+\s*/, '') }
  const match = LINE.exec(text)
  if (match === null) return { kind: 'raw', text }
  const type = match[2].toUpperCase()
  if (!TYPES.has(type)) return { kind: 'raw', text }
  const value = type === 'TXT' ? txtValue(match[3]) : match[3].trim()
  const name = withoutTrailingDot(match[1])
  return { kind: 'record', name, type, value, area: recordArea(name, type, value, domain) }
}
