/**
 * Decoding for what the backend hands over as text: RFC 2047 encoded-words in headers
 * and fetched text parts in their declared charset. The backend parses the MIME
 * structure (spec 017). Never rely on a `TextDecoder` `iso-8859-1` label for raw bytes:
 * the Encoding Standard maps it to windows-1252 (spec 017, R1).
 */

const BINARY_CHUNK = 0x8000

/** A binary string (one char code 0-255 per byte) → its bytes. */
function binaryStringToBytes(binary: string): Uint8Array {
  const out = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i)
  return out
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
