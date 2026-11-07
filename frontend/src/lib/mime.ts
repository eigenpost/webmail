/**
 * Client-side MIME parsing for the raw `message/rfc822` bytes `message-view.tsx`
 * streams from `GET .../parts/-` (contracts/rest-api.md: "whole body", not a parsed
 * structure — the backend does not expose `BODYSTRUCTURE` as JSON anywhere, so this is
 * the only place that distinction between "headers", "text body", "html body", and
 * "attachment" gets made).
 *
 * Byte-safety: every raw byte is carried through as a JS "binary string" (one char
 * code 0-255 per byte, built by `bytesToBinaryString`). Never build it with a
 * `TextDecoder` label: the Encoding Standard maps `iso-8859-1` to windows-1252, which
 * turns bytes 0x80-0x9F into other code points and corrupts UTF-8 (spec 017, R1).
 * All structural parsing (header names, CRLF, boundary markers, encoded-word/Q-P
 * escapes) is pure ASCII, so it's safe on that representation whatever charset the
 * body declares. Only the final leaf-part text is decoded through
 * `TextDecoder(charset)` once its bytes are known.
 */

const CRLF_OR_LF = /\r\n|\n/

const BINARY_CHUNK = 0x8000

/** Bytes → binary string, one char code (0-255) per byte. */
export function bytesToBinaryString(bytes: Uint8Array): string {
  let out = ''
  for (let i = 0; i < bytes.length; i += BINARY_CHUNK) {
    out += String.fromCharCode(...bytes.subarray(i, i + BINARY_CHUNK))
  }
  return out
}

/** Inverse of `bytesToBinaryString`. */
export function binaryStringToBytes(binary: string): Uint8Array {
  const out = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i)
  return out
}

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
        return decodeBytes(binaryStringToBytes(atob(text)), charset)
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

// Windows-1252 code points for bytes 0x80-0x9F (WHATWG index); every other byte maps to
// itself. Decoded here rather than by `TextDecoder` because some runtimes (Node 22)
// report `windows-1252` yet decode those bytes as ISO-8859-1 C1 controls.
const WINDOWS_1252_C1 = [
  0x20ac, 0x81, 0x201a, 0x192, 0x201e, 0x2026, 0x2020, 0x2021, 0x2c6, 0x2030, 0x160, 0x2039, 0x152, 0x8d, 0x17d, 0x8f,
  0x90, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014, 0x2dc, 0x2122, 0x161, 0x203a, 0x153, 0x9d, 0x17e, 0x178,
]

function decodeWindows1252(bytes: Uint8Array): string {
  const codes = new Uint16Array(bytes.length)
  for (let i = 0; i < bytes.length; i++) {
    const b = bytes[i]
    codes[i] = b >= 0x80 && b <= 0x9f ? WINDOWS_1252_C1[b - 0x80] : b
  }
  let out = ''
  for (let i = 0; i < codes.length; i += BINARY_CHUNK) {
    out += String.fromCharCode(...codes.subarray(i, i + BINARY_CHUNK))
  }
  return out
}

/**
 * Decodes a leaf part's bytes. A declared charset goes to `TextDecoder`, falling back
 * to UTF-8 for a label it doesn't know; no charset means strict UTF-8, then
 * windows-1252.
 */
function decodeBytes(bytes: Uint8Array, charset: string | null): string {
  if (charset === null) {
    try {
      return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
    } catch (err) {
      if (!(err instanceof TypeError)) throw err
      return decodeWindows1252(bytes)
    }
  }
  let decoder: TextDecoder
  try {
    decoder = new TextDecoder(charset)
  } catch (err) {
    if (!(err instanceof RangeError)) throw err
    decoder = new TextDecoder('utf-8')
  }
  // Labels such as iso-8859-1, latin1 and us-ascii resolve to windows-1252 too.
  if (decoder.encoding === 'windows-1252') return decodeWindows1252(bytes)
  return decoder.decode(bytes)
}

/** Lower-cased, unquoted charset label, or null when none is declared. */
function normalizeCharset(charset: string | undefined): string | null {
  const trimmed = (charset ?? '').trim().toLowerCase().replace(/^"|"$/g, '')
  return trimmed === '' ? null : trimmed
}

/**
 * Decodes one fetched text part's bytes with its declared charset (spec 017, R1).
 * `us-ascii` counts as undeclared: it is the IMAP default when a part names none, so
 * the bytes get strict UTF-8, then windows-1252.
 */
export function decodePartText(bytes: Uint8Array, charset: string | undefined): string {
  const label = normalizeCharset(charset)
  return decodeBytes(bytes, label === 'us-ascii' ? null : label)
}

/** The `charset` parameter of a `Content-Type` header value, if any. */
export function charsetOf(contentType: string): string | undefined {
  return parseHeaderParams(contentType).params.charset || undefined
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
    out.push(ch.charCodeAt(0))
  }
  return Uint8Array.from(out)
}

/** Decodes a base64 binary string (whitespace-tolerant) into its decoded bytes. */
function base64ToBytes(input: string): Uint8Array {
  const cleaned = input.replace(/[^A-Za-z0-9+/=]/g, '')
  if (cleaned === '') return new Uint8Array(0)
  return binaryStringToBytes(atob(cleaned))
}

/** Binary-string body (still 1 char = 1 byte) → decoded bytes per Content-Transfer-Encoding. */
function decodeTransferEncoding(body: string, cte: string): Uint8Array {
  switch (cte.trim().toLowerCase()) {
    case 'base64':
      try {
        return base64ToBytes(body)
      } catch {
        return binaryStringToBytes(body)
      }
    case 'quoted-printable':
      return quotedPrintableToBytes(body)
    case '7bit':
    case '8bit':
    case 'binary':
    default:
      return binaryStringToBytes(body)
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
    const declared = normalizeCharset(params.charset)
    const text = decodeBytes(bytes, declared)
    const charset = declared ?? 'utf-8'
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
    charset: normalizeCharset(params.charset) ?? 'utf-8',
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
    // No charset: decodeBytes sniffs UTF-8, then windows-1252 (a superset of US-ASCII).
    headers.set('content-type', 'text/plain')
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

/** The bytes of a base64 `data:` URL (an embedded image already fetched for display, or a
 * signature picture). */
export function dataUrlBytes(dataUrl: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(dataUrl.slice(dataUrl.indexOf(',') + 1).replace(/\s/g, '')), (c) => c.charCodeAt(0))
}
