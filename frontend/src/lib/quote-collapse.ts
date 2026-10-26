/**
 * Quoted history at the end of a message folds behind a "Quoted text" row, as in compose
 * (owner, 2026-10-26). The attribution line above it ("On …, Bob wrote:") stays as the
 * sender wrote it. HTML mail is folded with `<details>`, which needs no script in the
 * sandboxed frame; `message-view.tsx` does the same for plain text. Only trailing history
 * folds: inline answers between quotes stay as they are. Showing the earlier messages
 * themselves is the conversation view's job (its own spec).
 */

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

/** `html` (a sanitized document) with its trailing quoted history folded behind a
 * "Quoted text" row. Unchanged when it has no trailing history. */
export function foldQuotedHtml(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const quote = findQuote(doc)
  if (quote === null) return html

  const details = doc.createElement('details')
  details.className = 'imapio-quoted'
  const summary = doc.createElement('summary')
  summary.innerHTML = 'Quoted text<span class="imapio-chevron" aria-hidden="true"></span>'
  details.append(summary)
  quote.before(details)
  // The quote and every later sibling (Outlook's history runs to the end).
  for (let node: ChildNode | null = quote; node !== null; ) {
    const next: ChildNode | null = node.nextSibling
    details.append(node)
    node = next
  }
  return '<!doctype html>' + doc.documentElement.outerHTML
}
