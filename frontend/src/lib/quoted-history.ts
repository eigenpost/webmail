/**
 * A message's trailing quoted history: the quote a reply carries
 * of the conversation before it, so a card can hide it when that history is already in
 * the conversation. Found by structure, never by comparing text: in HTML the last
 * `div.gmail_quote`, Outlook's `#divRplyFwdMsg` and what follows it, or the last cited
 * `blockquote`, with the attribution line just above; in plain text the last run of `>`
 * lines with its attribution line. Only a quote at the end counts: one followed by the
 * person's own words is part of their message (an inline reply).
 */

import { QUOTE_CLASS } from '@/components/compose/quote-context'

/** "On … wrote:" in the languages mail apps commonly write it. German, Dutch, Swedish and
 * Finnish put the verb before the name or date ("Am … schrieb Bob <…>:"). */
const ATTRIBUTION =
  /(?:(?:wrote|a écrit|escribió|ha scritto|napisał(?:\(a\))?|написал\(а\)|написал)\s*:|(?:schrieb|schreef|skrev|kirjoitti)\s.*:)\s*$/i

export interface QuoteSplit {
  /** The message without its trailing quote. */
  body: string
  /** The quote, with its attribution line. */
  quote: string
}

function hasText(node: Node): boolean {
  if (node.nodeType === Node.ELEMENT_NODE && (node as Element).matches('img, video, table')) return true
  return (node.textContent ?? '').trim() !== ''
}

/** Whether anything after `node`, up to the body, has words or media. */
function hasContentAfter(node: Node, body: HTMLElement): boolean {
  for (let at: Node | null = node; at !== null && at !== body; at = at.parentNode) {
    for (let next = at.nextSibling; next !== null; next = next.nextSibling) if (hasText(next)) return true
  }
  return false
}

/** The trailing quote of sanitized HTML, or `null` when there is none. */
export function splitHtmlQuote(html: string): QuoteSplit | null {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const body = doc.body
  const outlook = body.querySelector('#divRplyFwdMsg')
  const candidates: Element[] = []
  if (outlook !== null) candidates.push(outlook)
  const gmail = Array.from(body.querySelectorAll('div.gmail_quote')).filter((node) => node.parentElement?.closest('div.gmail_quote') == null)
  if (gmail.length > 0) candidates.push(gmail[gmail.length - 1])
  const cited = Array.from(body.querySelectorAll(`blockquote[type="cite"], blockquote.${QUOTE_CLASS}`)).filter(
    (node) => node.parentElement?.closest('blockquote') == null,
  )
  if (cited.length > 0) candidates.push(cited[cited.length - 1])

  for (const start of candidates) {
    // Outlook's header block is followed by the original as siblings: all of it goes.
    const isOutlook = start === outlook
    if (!isOutlook && hasContentAfter(start, body)) continue
    const removed: Node[] = []
    if (isOutlook) for (let node: Node | null = start; node !== null; node = node.nextSibling) removed.push(node)
    else removed.push(start)
    // The attribution line just above, if it reads like one.
    let previous = start.previousSibling
    while (previous !== null && !hasText(previous)) previous = previous.previousSibling
    if (previous !== null && ATTRIBUTION.test((previous.textContent ?? '').trim())) removed.unshift(previous)
    const quoteDoc = doc.implementation.createHTMLDocument('')
    for (const node of removed) quoteDoc.body.appendChild(quoteDoc.importNode(node, true))
    for (const node of removed) node.parentNode?.removeChild(node)
    if (!hasText(body)) return null
    return { body: doc.documentElement.outerHTML, quote: quoteDoc.body.innerHTML }
  }
  return null
}

/** The trailing quote of plain text, or `null` when there is none. */
export function splitPlainQuote(text: string): QuoteSplit | null {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  let end = lines.length
  while (end > 0 && lines[end - 1].trim() === '') end--
  let start = end
  while (start > 0 && (/^\s*>/.test(lines[start - 1]) || (lines[start - 1].trim() === '' && start - 1 > 0 && /^\s*>/.test(lines[start - 2])))) {
    start--
  }
  if (start === end) return null
  let cut = start
  let above = start - 1
  while (above >= 0 && lines[above].trim() === '') above--
  if (above >= 0 && ATTRIBUTION.test(lines[above].trim())) cut = above
  const body = lines.slice(0, cut).join('\n').replace(/\s+$/, '')
  if (body.trim() === '') return null
  return { body, quote: lines.slice(cut, end).join('\n') }
}

/** The attribution's verb anywhere in a line, for a one-line preview. */
const ATTRIBUTION_INLINE =
  /(?:wrote|a écrit|escribió|ha scritto|napisał(?:\(a\))?|написал\(а\)|написал)\s*:|(?:schrieb|schreef|skrev|kirjoitti)\s[^:]*:/i
/** The words an attribution line starts with, in the same languages ("On …", "Le …",
 * "Am …"): where a preview's attribution begins. */
const ATTRIBUTION_OPENER = /(?:^|\s)(?:On|Le|El|Il|W dniu|Am|Op|Den|В)\s/g
/** A quoted line's `>` in a preview whose lines were joined: at the start or after a space. */
const QUOTE_MARK = /(?:^|\s)>/

/**
 * A one-line preview (the server's snippet: whitespace collapsed, cut short) without its
 * trailing quote: it ends where the attribution line ("On … wrote:") or the first `>`
 * starts. A preview that would be left empty (an inline reply that opens with a quote)
 * is returned whole.
 */
export function snippetBeforeQuote(snippet: string): string {
  let cut = snippet.length
  const mark = QUOTE_MARK.exec(snippet)
  if (mark !== null) cut = mark.index
  const verb = ATTRIBUTION_INLINE.exec(snippet)
  if (verb !== null) {
    let opener = -1
    for (const match of snippet.slice(0, verb.index).matchAll(ATTRIBUTION_OPENER)) opener = match.index
    if (opener >= 0) cut = Math.min(cut, opener)
  }
  const before = snippet.slice(0, cut).trim()
  return before === '' ? snippet : before
}
