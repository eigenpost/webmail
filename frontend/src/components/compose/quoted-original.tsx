/**
 * The quoted original as one atomic editor block: an HTML one shown
 * in a sandboxed frame with the reading pane's sanitizer and CSP, a plain-text one as text;
 * either starts folded behind `•••` and is removed whole by its button or
 * Backspace/Delete when selected. The frame has the editor's origin but no scripts
 * (`allow-same-origin` without `allow-scripts`), so nothing in it runs and the editor can
 * measure it: it grows with its content up to half of the compose's scrolling body (60% of
 * the viewport outside one), then scrolls inside, so a stacked tile keeps room to write.
 */
import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import { Node, NodeViewWrapper, ReactNodeViewRenderer, type ReactNodeViewProps } from '@tiptap/react'
import { XIcon } from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import { useMailColours } from '@/hooks/use-mail-colours'
import { useMailTheme } from '@/hooks/use-mail-theme'
import { buildMailDocument, mailAppearance, sanitizeMail } from '@/lib/sanitize-mail'
import { cn } from '@eigenpost/ui/lib/utils'
import { useT } from '@/i18n'
import { PlainQuote } from './plain-quote'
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
  const t = useT()
  const quote = useContext(QuoteContext)
  const frameRef = useRef<HTMLIFrameElement>(null)
  const [height, setHeight] = useState(0)
  // Folded until asked for; sent whole either way.
  const [open, setOpen] = useState(false)
  // Half the height of the compose body the quote scrolls in, followed as the tile resizes.
  const [cap, setCap] = useState<number | null>(null)
  useEffect(() => {
    const scroller = frameRef.current?.closest<HTMLElement>('[data-compose-body]')
    if (!scroller) return
    const update = () => setCap(Math.round(scroller.clientHeight / 2))
    update()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(update)
    observer.observe(scroller)
    return () => observer.disconnect()
  }, [open])
  // In dark mode, an original that sets no colours takes the theme's; one that does is recoloured.
  const mailTheme = useMailTheme()
  const { srcDoc, dark, adapt } = useMemo(() => {
    if (quote === null || quote.text !== undefined) return { srcDoc: '', dark: false, adapt: null }
    const { html } = sanitizeMail(quote.html, { allowRemote: quote.allowRemote, cidImages: quote.cidImages })
    const { theme, ownDark, dark, adapt } = mailAppearance(html, mailTheme)
    return { srcDoc: buildMailDocument(html, { remote: quote.allowRemote, theme, ownDark }), dark, adapt }
  }, [quote, mailTheme])
  // Only while shown: the frame exists only then.
  const coloured = useMailColours(frameRef, srcDoc, open ? adapt : null)

  useEffect(() => {
    const frame = frameRef.current
    if (!open || !frame) return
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
      <NodeViewWrapper
        contentEditable={false}
        data-selected={selected || undefined}
        className="my-3 flex items-center gap-1 rounded-lg data-[selected]:ring-3 data-[selected]:ring-ring"
      >
        <Button
          type="button"
          variant="secondary"
          size="xs"
          aria-label={t('compose.quote.show')}
          aria-expanded={false}
          onClick={() => setOpen(true)}
          className="h-5 px-2 tracking-widest pointer-coarse:min-w-11"
        >
          •••
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={t('compose.quote.remove')}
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
        aria-label={t('compose.quote.remove')}
        onClick={() => deleteNode()}
        className="absolute top-1 end-1 z-10 rounded-full bg-background/80 text-muted-foreground hover:text-foreground"
      >
        <XIcon />
      </Button>
      {quote.text !== undefined ? (
        <PlainQuote text={quote.text} />
      ) : (
        <iframe
          ref={frameRef}
          title={t('compose.quote.frame')}
          srcDoc={srcDoc}
          sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
          style={{ height: height > 0 ? `min(${height}px, ${cap !== null && cap > 0 ? `${cap}px` : '60vh'})` : '12rem' }}
          className={cn('block w-full rounded-lg border-0', dark ? 'bg-background scheme-dark' : 'bg-white scheme-light', !coloured && 'invisible')}
        />
      )}
    </NodeViewWrapper>
  )
}
