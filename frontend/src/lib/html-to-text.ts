/**
 * The plain-text alternative of a formatted message (vectors in
 * docs/api/compose-and-drafts.md#test-vectors-html-to-plain-text).
 * Paragraphs are separated by a blank line, lists become `- ` / `1. `
 * lines (nested ones indented two spaces), links `text <url>`, quotes `> ` lines, tables
 * one line per row, and the signature follows a `-- ` line.
 */

/** The class the compose editor gives its signature block. */
export const SIGNATURE_CLASS = 'imapio-signature' // Stored name, kept from before the rename.

const SKIPPED = new Set(['head', 'style', 'script', 'title', 'template', 'noscript'])
const BLOCKS = new Set([
  'p', 'div', 'section', 'article', 'header', 'footer', 'main', 'nav', 'aside', 'center',
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'body', 'html', 'figure', 'figcaption', 'address',
])

/** `html`'s plain-text form. */
export function htmlToText(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  return render(doc.body)
}

/** Renders `root`'s content as blocks joined by blank lines. */
function render(root: Node): string {
  const blocks: string[] = []
  let line = ''

  const flush = () => {
    const text = line
      .split('\n')
      .map((l) => l.replace(/ +/g, ' ').trim())
      .join('\n')
      .replace(/^\n+|\n+$/g, '')
    if (text) blocks.push(text)
    line = ''
  }

  const walk = (node: Node) => {
    if (node.nodeType === Node.TEXT_NODE) {
      line += (node.textContent ?? '').replace(/\s+/g, ' ')
      return
    }
    if (!(node instanceof Element)) return
    const tag = node.tagName.toLowerCase()
    if (SKIPPED.has(tag)) return

    if (tag === 'br') {
      line += '\n'
    } else if (tag === 'a') {
      const text = render(node).replace(/\n+/g, ' ')
      const href = node.getAttribute('href') ?? ''
      line += !href || href === text || href === `mailto:${text}` ? text || href : text ? `${text} <${href}>` : href
    } else if (tag === 'ul' || tag === 'ol') {
      flush()
      const list = listText(node, 0)
      if (list) blocks.push(list)
    } else if (tag === 'blockquote') {
      flush()
      const inner = render(node)
      if (inner) blocks.push(inner.split('\n').map((l) => (l ? `> ${l}` : '>')).join('\n'))
    } else if (tag === 'table') {
      flush()
      const rows = Array.from(node.querySelectorAll('tr'))
        .map((tr) =>
          Array.from(tr.children)
            .map((cell) => render(cell).replace(/\n+/g, ' '))
            .filter(Boolean)
            .join(' '),
        )
        .filter(Boolean)
      if (rows.length) blocks.push(rows.join('\n'))
    } else if (tag === 'pre') {
      flush()
      const text = (node.textContent ?? '').replace(/^\n+|\n+$/g, '')
      if (text) blocks.push(text)
    } else if (node.classList.contains(SIGNATURE_CLASS)) {
      flush()
      const signature = render(node)
      if (signature) blocks.push(`-- \n${signature}`)
    } else if (BLOCKS.has(tag) || tag === 'li') {
      flush()
      node.childNodes.forEach(walk)
      flush()
    } else {
      node.childNodes.forEach(walk)
    }
  }

  root.childNodes.forEach(walk)
  flush()
  return blocks.join('\n\n')
}

/** One list's lines: `- ` or `n. ` per item, nested lists indented two spaces more. */
function listText(list: Element, depth: number): string {
  const ordered = list.tagName.toLowerCase() === 'ol'
  const indent = '  '.repeat(depth)
  const lines: string[] = []
  let n = 0
  for (const item of Array.from(list.children)) {
    if (item.tagName.toLowerCase() !== 'li') continue
    n += 1
    const nested = Array.from(item.children).filter((c) => ['ul', 'ol'].includes(c.tagName.toLowerCase()))
    const own = item.cloneNode(true) as Element
    own.querySelectorAll(':scope > ul, :scope > ol').forEach((c) => c.remove())
    const marker = ordered ? `${n}. ` : '- '
    const text = render(own).split('\n').filter(Boolean)
    lines.push(`${indent}${marker}${text[0] ?? ''}`)
    for (const rest of text.slice(1)) lines.push(`${indent}${' '.repeat(marker.length)}${rest}`)
    for (const sub of nested) {
      const subText = listText(sub, depth + 1)
      if (subText) lines.push(subText)
    }
  }
  return lines.join('\n')
}
