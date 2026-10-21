/**
 * Splits a plain-text body into text and links (spec 017): `http(s)://` URLs and email
 * addresses. The pieces are rendered as React text and `<a>` elements, never as HTML,
 * so nothing in the body is ever parsed as markup.
 */

export type TextPiece = { kind: 'text'; text: string } | { kind: 'link'; text: string; href: string }

const LINK = /\bhttps?:\/\/[^\s<>"']+|[a-z0-9._%+-]+@[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}/gi

/** Sentence punctuation after a URL, which isn't part of it. */
const TRAILING = /[.,;:!?'"]+$/

/** Drops trailing punctuation and closing brackets that don't close one in the URL. */
function trimUrl(url: string): string {
  let out = url.replace(TRAILING, '')
  for (const [open, close] of [
    ['(', ')'],
    ['[', ']'],
  ]) {
    while (out.endsWith(close) && out.split(close).length > out.split(open).length) {
      out = out.slice(0, -1).replace(TRAILING, '')
    }
  }
  return out
}

export function linkify(text: string): TextPiece[] {
  const pieces: TextPiece[] = []
  let at = 0
  for (const match of text.matchAll(LINK)) {
    const start = match.index
    const isUrl = /^https?:/i.test(match[0])
    const value = isUrl ? trimUrl(match[0]) : match[0]
    if (start > at) pieces.push({ kind: 'text', text: text.slice(at, start) })
    pieces.push({ kind: 'link', text: value, href: isUrl ? value : `mailto:${value}` })
    at = start + value.length
  }
  if (at < text.length) pieces.push({ kind: 'text', text: text.slice(at) })
  return pieces
}
