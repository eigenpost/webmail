/**
 * Client-side MIME parsing for the raw `message/rfc822` bytes `message-view.tsx`
 * streams from `GET .../parts/-` (contracts/rest-api.md: "whole body", not a parsed
 * structure — the backend does not expose `BODYSTRUCTURE` as JSON anywhere, so this is
 * the only place that distinction between "headers", "text body", "html body", and
 * "attachment" gets made).
 *
 * Byte-safety: every raw byte is carried through as a JS "binary string" (one char
 * code 0-255 per byte, produced by decoding the fetched bytes with the `iso-8859-1`
 * label, which is a lossless 1:1 byte<->code-unit mapping). All structural parsing
 * (header names, CRLF, boundary markers, encoded-word/Q-P escapes) is pure ASCII, so
 * it's safe to do with ordinary string ops on that representation regardless of what
 * charset the message body itself declares. Only the final leaf-part text gets
 * re-decoded through `TextDecoder(charset)` once its bytes are known, so ISO-8859-1/
 * Windows-1252/Shift-JIS/etc. bodies come out correct instead of mojibake — decoding
 * everything as UTF-8 up front (the previous approach) silently corrupted anything
 * that wasn't ASCII or already UTF-8.
 */

const CRLF_OR_LF = /\r\n|\n/

export interface MimePart {
  /** IMAP-style section path ("1", "2.1", ...) usable with `fetchBodyPartUrl`. */
  partPath: string
  mimeType: string
  charset: string
  /** From Content-Disposition/Content-Type `filename`/`name`, RFC 2047/2231-decoded. */
  filename: string | null
  disposition: 'inline' | 'attachment' | null
  /** Decoded byte length, best-effort (exact for base64, approximate otherwise). */
  approxSize: number
  /** Decoded text, only populated for text/* parts kept as candidates. */
  text?: string
}

export interface ParsedMessage {
  headers: Map<string, string>
  textPart: MimePart | null
  htmlPart: MimePart | null
  attachments: MimePart[]
}

function parseHeaderBlock(block: string): Map<string, string> {
  const headers = new Map<string, string>()
  // Unfold continuation lines (leading whitespace) before splitting on lines.
  const unfolded = block.replace(/\r\n[ \t]+/g, ' ').replace(/\n[ \t]+/g, ' ')
  for (const line of unfolded.split(CRLF_OR_LF)) {
    if (line === '') continue
    const colon = line.indexOf(':')
    if (colon === -1) continue
    const name = line.slice(0, colon).trim().toLowerCase()
    const value = line.slice(colon + 1).trim()
    // First occurrence wins for our purposes (Content-Type et al. are singular); later
    // duplicates (unusual, but real-world mail is messy) don't overwrite a good value.
    if (!headers.has(name)) headers.set(name, value)
  }
  return headers
}

/** RFC 2047 `=?charset?Q|B?...?=` encoded-word decoding, e.g. for Subject/From/filename. */
export function decodeEncodedWords(input: string): string {
  const pattern = /=\?([^?]+)\?([QqBb])\?([^?]*)\?=/g
  return input.replace(pattern, (_match, charset: string, enc: string, text: string) => {
    try {
      if (enc.toLowerCase() === 'b') {
        const binary = atob(text)
        const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0))
        return decodeBytes(bytes, charset)
      }
      // Q-encoding: like quoted-printable, but '_' means a literal space.
      const qp = text.replace(/_/g, ' ')
      const bytes = quotedPrintableToBytes(qp)
      return decodeBytes(bytes, charset)
    } catch {
      return text
    }
  })
}

function decodeBytes(bytes: Uint8Array, charset: string): string {
  const label = normalizeCharset(charset)
  try {
    return new TextDecoder(label, { fatal: false }).decode(bytes)
  } catch {
    return new TextDecoder('utf-8', { fatal: false }).decode(bytes)
  }
}

function normalizeCharset(charset: string): string {
  const trimmed = charset.trim().toLowerCase().replace(/^"|"$/g, '')
  return trimmed === '' ? 'utf-8' : trimmed
}

function parseHeaderParams(value: string): { primary: string; params: Record<string, string> } {
  const parts = value.split(';')
  const primary = (parts[0] ?? '').trim().toLowerCase()
  const params: Record<string, string> = {}
  for (const part of parts.slice(1)) {
    const eq = part.indexOf('=')
    if (eq === -1) continue
    const key = part.slice(0, eq).trim().toLowerCase()
    let val = part.slice(eq + 1).trim()
    if (val.startsWith('"') && val.endsWith('"') && val.length >= 2) {
      val = val.slice(1, -1)
    }
    // RFC 2231 continuation (`filename*0=`) and charset-tagged (`filename*=`) params
    // collapse to their base key name; good enough for display purposes here.
    const baseKey = key.replace(/\*\d+$/, '').replace(/\*$/, '')
    params[baseKey] = (params[baseKey] ?? '') + val
  }
  return { primary, params }
}

/** Converts a quoted-printable-encoded binary string into its decoded bytes. */
function quotedPrintableToBytes(input: string): Uint8Array {
  const out: number[] = []
  // Soft line breaks: "=\r\n" or "=\n" mean "no line break here at all".
  const joined = input.replace(/=\r\n/g, '').replace(/=\n/g, '')
  for (let i = 0; i < joined.length; i++) {
    const ch = joined[i]
    if (ch === '=' && i + 2 < joined.length) {
      const hex = joined.slice(i + 1, i + 3)
      if (/^[0-9A-Fa-f]{2}$/.test(hex)) {
        out.push(Number.parseInt(hex, 16))
        i += 2
        continue
      }
    }
    out.push(ch.charCodeAt(0) & 0xff)
  }
  return Uint8Array.from(out)
}

/** Decodes a base64 binary string (whitespace-tolerant) into its decoded bytes. */
function base64ToBytes(input: string): Uint8Array {
  const cleaned = input.replace(/[^A-Za-z0-9+/=]/g, '')
  if (cleaned === '') return new Uint8Array(0)
  const binary = atob(cleaned)
  return Uint8Array.from(binary, (c) => c.charCodeAt(0))
}

/** Binary-string body (still 1 char = 1 byte) → decoded bytes per Content-Transfer-Encoding. */
function decodeTransferEncoding(body: string, cte: string): Uint8Array {
  switch (cte.trim().toLowerCase()) {
    case 'base64':
      try {
        return base64ToBytes(body)
      } catch {
        return Uint8Array.from(body, (c) => c.charCodeAt(0) & 0xff)
      }
    case 'quoted-printable':
      return quotedPrintableToBytes(body)
    case '7bit':
    case '8bit':
    case 'binary':
    default:
      return Uint8Array.from(body, (c) => c.charCodeAt(0) & 0xff)
  }
}

interface RawEntity {
  headers: Map<string, string>
  body: string
}

function splitHeadersAndBody(entity: string): RawEntity {
  const match = /\r?\n\r?\n/.exec(entity)
  if (!match) {
    return { headers: parseHeaderBlock(entity), body: '' }
  }
  const headerBlock = entity.slice(0, match.index)
  const body = entity.slice(match.index + match[0].length)
  return { headers: parseHeaderBlock(headerBlock), body }
}

function filenameFrom(headers: Map<string, string>, typeParams: Record<string, string>): string | null {
  const disposition = headers.get('content-disposition')
  if (disposition) {
    const { params } = parseHeaderParams(disposition)
    if (params.filename) return decodeEncodedWords(params.filename)
  }
  if (typeParams.name) return decodeEncodedWords(typeParams.name)
  return null
}

function dispositionKind(headers: Map<string, string>): 'inline' | 'attachment' | null {
  const disposition = headers.get('content-disposition')
  if (!disposition) return null
  const { primary } = parseHeaderParams(disposition)
  return primary === 'attachment' ? 'attachment' : 'inline'
}

const MAX_MULTIPART_DEPTH = 12

function walk(
  headers: Map<string, string>,
  body: string,
  partPath: string,
  depth: number,
  textPart: { part: MimePart | null },
  htmlPart: { part: MimePart | null },
  attachments: MimePart[],
): void {
  const contentType = headers.get('content-type') ?? 'text/plain'
  const { primary, params } = parseHeaderParams(contentType)
  const [typeMain, typeSub] = primary.split('/')

  if (typeMain === 'multipart' && params.boundary && depth < MAX_MULTIPART_DEPTH) {
    const boundary = params.boundary
    const delimiter = `--${boundary}`
    const segments = body.split(delimiter)
    // segments[0] is preamble (ignored); the last segment starting with "--" is the
    // epilogue (also ignored). Everything between is one child entity, minus its
    // leading CRLF and (for all but a malformed trailing one) trailing CRLF.
    let childIndex = 0
    for (let i = 1; i < segments.length; i++) {
      const seg = segments[i]
      if (seg.startsWith('--')) break // closing delimiter reached
      const child = seg.replace(/^\r?\n/, '').replace(/\r?\n$/, '')
      if (child.trim() === '') continue
      childIndex += 1
      const childPath = partPath === '' ? String(childIndex) : `${partPath}.${childIndex}`
      const childEntity = splitHeadersAndBody(child)
      walk(childEntity.headers, childEntity.body, childPath, depth + 1, textPart, htmlPart, attachments)
    }
    return
  }

  const cte = headers.get('content-transfer-encoding') ?? '7bit'
  const disposition = dispositionKind(headers)
  const filename = filenameFrom(headers, params)
  const isAttachment = disposition === 'attachment' || (filename !== null && typeMain !== 'text')

  const resolvedPath = partPath === '' ? '1' : partPath

  if (!isAttachment && typeMain === 'text' && (typeSub === 'plain' || typeSub === 'html')) {
    const bytes = decodeTransferEncoding(body, cte)
    const charset = normalizeCharset(params.charset ?? 'utf-8')
    const text = decodeBytes(bytes, charset)
    const part: MimePart = {
      partPath: resolvedPath,
      mimeType: primary || 'text/plain',
      charset,
      filename,
      disposition,
      approxSize: bytes.length,
      text,
    }
    // First text/plain and first text/html found (document order) win — matches how
    // multipart/alternative lists "worst to best" and multipart/mixed's inline body
    // conventionally comes before attachments.
    if (typeSub === 'plain' && !textPart.part) textPart.part = part
    if (typeSub === 'html' && !htmlPart.part) htmlPart.part = part
    return
  }

  // Everything else (attachments, inline images, unknown types) is listed, not
  // rendered — `fetchBodyPartUrl(accountId, folder, uid, partPath)` can fetch it.
  const cteForSize = cte.trim().toLowerCase()
  const approxSize =
    cteForSize === 'base64' ? Math.floor((body.replace(/[^A-Za-z0-9+/=]/g, '').length * 3) / 4) : body.length
  attachments.push({
    partPath: resolvedPath,
    mimeType: primary || 'application/octet-stream',
    charset: normalizeCharset(params.charset ?? 'utf-8'),
    filename,
    disposition,
    approxSize,
  })
}

/**
 * Parses a full raw `message/rfc822` binary string (see the module doc comment for
 * why callers must pass a byte-safe binary string, not a UTF-8-decoded one).
 */
export function parseMimeMessage(raw: string): ParsedMessage {
  const { headers, body } = splitHeadersAndBody(raw)
  if (!headers.has('content-type')) {
    headers.set('content-type', 'text/plain; charset=us-ascii')
  }

  const textPart: { part: MimePart | null } = { part: null }
  const htmlPart: { part: MimePart | null } = { part: null }
  const attachments: MimePart[] = []

  walk(headers, body, '', 0, textPart, htmlPart, attachments)

  return { headers, textPart: textPart.part, htmlPart: htmlPart.part, attachments }
}

/** Decodes RFC 2047 encoded-words in a header value pulled straight off `headers`. */
export function headerText(headers: Map<string, string>, name: string): string | null {
  const value = headers.get(name.toLowerCase())
  return value === undefined ? null : decodeEncodedWords(value)
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB']
  let value = bytes / 1024
  let unitIndex = 0
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024
    unitIndex += 1
  }
  return `${value.toFixed(value < 10 ? 1 : 0)} ${units[unitIndex]}`
}
