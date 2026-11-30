/**
 * A zone file line split into what DNS hosting forms ask for: name, type and value. Lines this
 * can't read (comments aside) stay whole, so nothing the mail server asks for is lost.
 */

export type RecordLine =
  | { kind: 'record'; name: string; type: string; value: string }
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

export function parseRecordLine(line: string): RecordLine | null {
  const text = line.trim()
  if (text === '') return null
  if (text.startsWith(';')) return { kind: 'comment', text: text.replace(/^;+\s*/, '') }
  const match = LINE.exec(text)
  if (match === null) return { kind: 'raw', text }
  const type = match[2].toUpperCase()
  if (!TYPES.has(type)) return { kind: 'raw', text }
  const value = type === 'TXT' ? txtValue(match[3]) : match[3].trim()
  return { kind: 'record', name: match[1], type, value }
}
