/**
 * Plain text as editor HTML (specs/021): blank-line-separated blocks become paragraphs,
 * line breaks `<br>`, and runs of `> ` lines a quote (one level; deeper `>` stay text).
 * Used to open plain-text seeds (a reply's quote, a plain draft) in formatted compose.
 */

function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

function paragraphs(lines: string[]): string {
  const out: string[] = []
  let block: string[] = []
  const flush = () => {
    if (block.length) out.push(`<p>${block.map(escapeHtml).join('<br>')}</p>`)
    block = []
  }
  for (const line of lines) {
    if (line.trim() === '') flush()
    else block.push(line)
  }
  flush()
  return out.join('')
}

/** `text` as HTML the editor schema keeps. */
export function plainToHtml(text: string): string {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  const out: string[] = []
  let plain: string[] = []
  let quote: string[] = []
  const flushPlain = () => {
    if (plain.length) out.push(paragraphs(plain))
    plain = []
  }
  const flushQuote = () => {
    if (quote.length) out.push(`<blockquote>${paragraphs(quote)}</blockquote>`)
    quote = []
  }
  for (const line of lines) {
    if (/^>( |$)/.test(line)) {
      flushPlain()
      quote.push(line.replace(/^> ?/, ''))
    } else {
      flushQuote()
      plain.push(line)
    }
  }
  flushPlain()
  flushQuote()
  return out.join('') || '<p></p>'
}
