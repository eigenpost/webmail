/** A plain-text quote as it reads: runs of `> ` lines as a quote, the rest as text. */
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
    <div className="max-h-[60vh] overflow-auto px-3 py-2 pr-9 text-sm wrap-break-word whitespace-pre-wrap">
      {blocks.map((block, index) =>
        block.cited ? (
          <blockquote key={index} className="border-l-2 pl-3 text-muted-foreground">
            {block.lines.join('\n')}
          </blockquote>
        ) : (
          <div key={index}>{block.lines.join('\n').trim()}</div>
        ),
      )}
    </div>
  )
}
