/**
 * Quoted history, read the modern way (owner, 2026-10-26): the history at the end of a
 * message folds behind a "•••" button, and an "On …, Bob wrote:" line reads as a compact
 * "Bob · date" header. HTML mail is folded with `<details>`, which needs no script in the
 * sandboxed frame; `message-view.tsx` does the same for plain text. Only trailing history
 * folds: inline answers between quotes stay as they are.
 */

export interface Attribution {
  name: string
  date: string
}

/** "On <date>, <who> wrote:" in the languages mail apps most often write it. */
const ON_WROTE =
  /^(?:On|Le|El|Il|Op|Em|W dniu)\s+(.+),\s+(.+?)\s+(?:wrote|a écrit|escribió|ha scritto|schreef|escreveu|napisał)\s*:?\s*$/i
/** German and Dutch-style "Am <date> schrieb <who>:". */
const AM_SCHRIEB = /^(?:Am|Op)\s+(.+?)\s+(?:schrieb|schreef)\s+(.+?)\s*:?\s*$/i

/** The person and date of an attribution line, or null when `line` isn't one. */
export function parseAttribution(line: string): Attribution | null {
  const text = line.replace(/\s+/g, ' ').trim()
  if (text.length > 300) return null
  const on = ON_WROTE.exec(text)
  const am = on === null ? AM_SCHRIEB.exec(text) : null
  const date = on?.[1] ?? am?.[1]
  const who = on?.[2] ?? am?.[2]
  if (date === undefined || who === undefined) return null
  // "Bob Example <bob@example.net>" reads as "Bob Example"; a bare address stays.
  const named = /^"?(.+?)"?\s*<[^>]+>$/.exec(who)
  return { name: (named?.[1] ?? who).trim(), date: date.trim() }
}

/** Escapes text for HTML. */
function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

/** The fold's label: who wrote the hidden message and when, or "Quoted text", and a
 * chevron that turns when open. */
function summaryHtml(label: Attribution | null): string {
  const text =
    label === null
      ? '<span class="imapio-who">Quoted text</span>'
      : `<span class="imapio-who">${escapeHtml(label.name)}</span><span class="imapio-when">${escapeHtml(label.date)}</span>`
  return `${text}<span class="imapio-chevron" aria-hidden="true"></span>`
}

/** The compact header's HTML for an attribution. */
function attributionHtml({ name, date }: Attribution): string {
  return `<span class="imapio-attr"><b>${escapeHtml(name)}</b> · ${escapeHtml(date)}</span>`
}

/** Whether `node` holds nothing a reader would see. */
function isBlank(node: Node): boolean {
  if (node.nodeType === Node.TEXT_NODE) return (node.textContent ?? '').trim() === ''
  if (!(node instanceof Element)) return true
  if (node.matches('br')) return true
  return node.textContent?.trim() === '' && node.querySelector('img, table, video') === null
}

/** Whether everything after `node` in the document is blank. */
function trailing(node: Element): boolean {
  for (let at: Element | null = node; at !== null && at.tagName !== 'BODY'; at = at.parentElement) {
    for (let next = at.nextSibling; next !== null; next = next.nextSibling) {
      if (!isBlank(next)) return false
    }
  }
  return true
}

/** The quote that starts a message's trailing history, if any. */
function findQuote(doc: Document): Element | null {
  const outlook = doc.querySelector('#divRplyFwdMsg, #appendonsend')
  if (outlook !== null) return outlook
  const candidates = doc.querySelectorAll('blockquote.imapio-quote, div.gmail_quote, blockquote[type="cite"]')
  for (const candidate of Array.from(candidates)) {
    // The outermost one: a quote inside another quote folds with it.
    if (candidate.parentElement?.closest('blockquote, div.gmail_quote') != null) continue
    if (trailing(candidate)) return candidate
  }
  return null
}

/** Rewrites every attribution line under `root` as a compact header. */
function compactAttributions(root: Element) {
  for (const element of Array.from(root.querySelectorAll('div.gmail_attr, p, div'))) {
    // A line, not a container of other blocks (Gmail's holds a link and a <br>).
    if (element.querySelector('p, div, blockquote, table') !== null) continue
    const attribution = parseAttribution(element.textContent ?? '')
    if (attribution !== null) element.innerHTML = attributionHtml(attribution)
  }
}

/** `html` (a sanitized document) with its trailing quoted history folded and its
 * attribution lines compact. Unchanged when it has no trailing history. */
export function foldQuotedHtml(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const quote = findQuote(doc)
  if (quote === null) return html

  // The attribution line just before the quote labels the fold and leaves the content.
  const previous = quote.previousElementSibling
  const attribution = previous === null ? null : parseAttribution(previous.textContent ?? '')
  // Gmail's attribution sits inside its quote, first.
  const inner = quote.querySelector(':scope > div.gmail_attr')
  const innerAttribution = attribution === null && inner !== null ? parseAttribution(inner.textContent ?? '') : null
  const label = attribution ?? innerAttribution

  const details = doc.createElement('details')
  details.className = 'imapio-quoted'
  const summary = doc.createElement('summary')
  summary.innerHTML = summaryHtml(label)
  details.append(summary)
  quote.before(details)
  // The quote and every later sibling (Outlook's history runs to the end).
  for (let node: ChildNode | null = quote; node !== null; ) {
    const next: ChildNode | null = node.nextSibling
    details.append(node)
    node = next
  }
  if (attribution !== null) previous?.remove()
  if (innerAttribution !== null) inner?.remove()
  compactAttributions(details)
  return '<!doctype html>' + doc.documentElement.outerHTML
}
