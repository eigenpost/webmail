/**
 * A `mailto:` link (RFC 6068) as the fields a new message starts with. Only the recipients, the
 * subject and the body are taken: other headers a link names (In-Reply-To, From and the like) could
 * make a message look like something it isn't. Values are plain text.
 */

export interface MailtoFields {
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  body: string
}

/** Percent-decoded, or null when the encoding is broken: that field is dropped, not guessed. */
function decode(value: string): string | null {
  try {
    return decodeURIComponent(value)
  } catch {
    return null
  }
}

function addresses(value: string): string[] {
  return value
    .split(',')
    .map((address) => address.trim())
    .filter((address) => address !== '')
}

/** The fields of `link`, or null when it isn't a `mailto:` link. `+` stays a plus, as the RFC says. */
export function parseMailto(link: string): MailtoFields | null {
  const match = /^mailto:([^?]*)(?:\?(.*))?$/is.exec(link.trim())
  if (!match) return null
  const fields: MailtoFields = { to: [], cc: [], bcc: [], subject: '', body: '' }
  const path = decode(match[1])
  if (path !== null) fields.to.push(...addresses(path))
  let subjectSeen = false
  let bodySeen = false
  for (const pair of (match[2] ?? '').split('&')) {
    if (pair === '') continue
    const at = pair.indexOf('=')
    const name = decode(at < 0 ? pair : pair.slice(0, at))?.toLowerCase()
    const value = decode(at < 0 ? '' : pair.slice(at + 1))
    if (name === undefined || value === null) continue
    if (name === 'to' || name === 'cc' || name === 'bcc') fields[name].push(...addresses(value))
    else if (name === 'subject' && !subjectSeen) {
      subjectSeen = true
      fields.subject = value
    } else if (name === 'body' && !bodySeen) {
      bodySeen = true
      // Links write line breaks as CRLF; compose's text uses plain newlines.
      fields.body = value.replace(/\r\n?/g, '\n')
    }
  }
  return fields
}
