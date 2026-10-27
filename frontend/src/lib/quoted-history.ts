/**
 * A message's trailing quoted history (specs/022 research R5): the quote a reply carries
 * of the conversation before it, so a card can hide it when that history is already in
 * the conversation. Found by structure, never by comparing text: in HTML the last
 * `div.gmail_quote`, Outlook's `#divRplyFwdMsg` and what follows it, or the last cited
 * `blockquote`, with the attribution line just above; in plain text the last run of `>`
 * lines with its attribution line. Only a quote at the end counts: one followed by the
 * person's own words is part of their message (an inline reply).
 */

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
  const cited = Array.from(body.querySelectorAll('blockquote[type="cite"], blockquote.imapio-quote')).filter(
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
