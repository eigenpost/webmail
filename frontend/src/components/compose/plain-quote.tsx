/** A plain-text quote as it reads: runs of `> ` lines as a quote, the rest as text. Each line
 * keeps the direction of its own first letter, whatever the interface's. */
export function PlainQuote({ text }: { text: string }) {
  const blocks: { cited: boolean; lines: string[] }[] = []
  for (const line of text.replace(/\r\n?/g, '\n').split('\n')) {
    const cited = /^>( |$)/.test(line)
    const last = blocks[blocks.length - 1]
    const shown = cited ? line.replace(/^> ?/, '') : line
    if (last !== undefined && last.cited === cited) last.lines.push(shown)
    else blocks.push({ cited, lines: [shown] })
  }
  return (
    // The blocks carry the direction, not this box: its padding leaves room for the remove
    // button, which sits on the interface's end side.
    <div className="max-h-[60vh] overflow-auto px-3 py-2 pe-9 text-sm wrap-break-word whitespace-pre-wrap">
      {blocks.map((block, index) =>
        block.cited ? (
          <blockquote key={index} dir="auto" className="border-s-2 ps-3 text-muted-foreground [unicode-bidi:plaintext]">
            {block.lines.join('\n')}
          </blockquote>
        ) : (
          <div key={index} dir="auto" className="[unicode-bidi:plaintext]">
            {block.lines.join('\n').trim()}
          </div>
        ),
      )}
    </div>
  )
}
