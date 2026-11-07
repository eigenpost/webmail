/**
 * Plain-text mail split into runs of lines by quote depth (specs/021), so the reading
 * pane can draw `>` quotes as bars like other mail apps: `> ` is depth 1, `>> ` or
 * `> > ` depth 2, and so on. The markers and the one space after them are removed.
 */

export interface QuoteBlock {
  depth: number
  text: string
}

const MARKERS = /^((?:> ?)+)/

/** `text` as consecutive runs of lines at the same quote depth. */
export function quoteBlocks(text: string): QuoteBlock[] {
  const blocks: QuoteBlock[] = []
  for (const line of text.replace(/\r\n?/g, '\n').split('\n')) {
    const match = MARKERS.exec(line)
    const depth = match ? (match[1].match(/>/g) ?? []).length : 0
    const rest = match ? line.slice(match[1].length) : line
    const last = blocks[blocks.length - 1]
    if (last !== undefined && last.depth === depth) last.text += `\n${rest}`
    else blocks.push({ depth, text: rest })
  }
  return blocks
}
