/**
 * The quoted HTML original as one atomic editor block (specs/021 research R3): shown in a
 * sandboxed frame with the reading pane's sanitizer and CSP, removed whole by its button
 * or Backspace/Delete when selected. The frame has the editor's origin but no scripts
 * (`allow-same-origin` without `allow-scripts`), so nothing in it runs and the editor can
 * measure it: it grows with its content up to 60% of the viewport, then scrolls inside.
 * It starts folded behind "•••", as quoted history does in the reading pane.
 */
import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import { Node, NodeViewWrapper, ReactNodeViewRenderer, type ReactNodeViewProps } from '@tiptap/react'
import { XIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { buildMailDocument, sanitizeMail } from '@/lib/sanitize-mail'
import { QUOTE_PLACEHOLDER_ATTR, QuoteContext } from './quote-context'

export const QuotedOriginalNode = Node.create({
  name: 'quotedOriginal',
  group: 'block',
  atom: true,
  selectable: true,
  draggable: false,
  parseHTML() {
    return [{ tag: `div[${QUOTE_PLACEHOLDER_ATTR}]` }]
  },
  renderHTML() {
    return ['div', { [QUOTE_PLACEHOLDER_ATTR]: '' }]
  },
  addNodeView() {
    return ReactNodeViewRenderer(QuotedOriginalView)
  },
})

function QuotedOriginalView({ deleteNode, selected }: ReactNodeViewProps) {
  const quote = useContext(QuoteContext)
  const frameRef = useRef<HTMLIFrameElement>(null)
  const [height, setHeight] = useState(0)
  const [open, setOpen] = useState(false)
  const srcDoc = useMemo(() => {
    if (quote === null) return ''
    const { html } = sanitizeMail(quote.html, { allowRemote: quote.allowRemote, cidImages: quote.cidImages })
    return buildMailDocument(html, { remote: quote.allowRemote })
  }, [quote])

  useEffect(() => {
    const frame = frameRef.current
    if (!frame) return
    let observer: ResizeObserver | undefined
    const measure = () => {
      const body = frame.contentDocument?.body
      if (!body) return
      setHeight(body.scrollHeight)
      observer?.disconnect()
      observer = new ResizeObserver(() => setHeight(body.scrollHeight))
      observer.observe(body)
    }
    frame.addEventListener('load', measure)
    return () => {
      frame.removeEventListener('load', measure)
      observer?.disconnect()
    }
  }, [srcDoc, open])

  if (quote === null) return null
  if (!open) {
    return (
      <NodeViewWrapper contentEditable={false} data-selected={selected || undefined} className="my-3 flex items-center gap-1">
        <Button
          type="button"
          variant="secondary"
          size="xs"
          aria-label="Show quoted text"
          aria-expanded={false}
          onClick={() => setOpen(true)}
          className="h-4 rounded-full px-2 tracking-widest pointer-coarse:h-11 in-data-[selected]:ring-3 in-data-[selected]:ring-ring"
        >
          •••
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Remove quote"
          onClick={() => deleteNode()}
          className="rounded-full text-muted-foreground hover:text-foreground"
        >
          <XIcon />
        </Button>
      </NodeViewWrapper>
    )
  }
  return (
    <NodeViewWrapper
      contentEditable={false}
      data-selected={selected || undefined}
      className="relative my-3 rounded-lg border data-[selected]:ring-3 data-[selected]:ring-ring"
    >
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        aria-label="Remove quote"
        onClick={() => deleteNode()}
        className="absolute top-1 right-1 z-10 rounded-full bg-background/80 text-muted-foreground hover:text-foreground"
      >
        <XIcon />
      </Button>
      <iframe
        ref={frameRef}
        title="Quoted message"
        srcDoc={srcDoc}
        sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
        style={{ height: height > 0 ? `min(${height}px, 60vh)` : '12rem' }}
        className="block w-full rounded-lg border-0 bg-white scheme-light"
      />
    </NodeViewWrapper>
  )
}
