/**
 * One message's body as the reading pane and a conversation card show it:
 * the loading and error states, the remote-content bar, the body (HTML in a sandboxed
 * frame, or plain text), the attachments and the raw source, from `useMessageContent`.
 *
 * HTML goes through `lib/sanitize-mail.ts` and into a sandboxed `srcdoc` frame without
 * scripts, under a CSP that blocks remote loads until "Load images".
 */
import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react'
import { DownloadIcon, ExternalLinkIcon, FileArchiveIcon, FileIcon, FileTextIcon, ImageIcon, XIcon } from 'lucide-react'
import { ActionMenu } from '@/components/action-menu'
import { UnavailableIf } from '@imapio/ui/components/unavailable'
import { useT } from '@/i18n'
import { formatBytes } from '@/lib/mime'
import { buildMailDocument, type MailTheme } from '@/lib/sanitize-mail'
import { useMailColours } from '@/hooks/use-mail-colours'
import { approxDecodedSize, attachmentName, viewableType } from '@/lib/message-parts'
import { usePreference } from '@/hooks/use-preference'
import type { MessageContent } from '@/hooks/use-message-content'
import { linkify } from '@/lib/linkify'
import { quoteBlocks } from '@/lib/quote-blocks'
import { splitHtmlQuote, splitPlainQuote } from '@/lib/quoted-history'
import { Button } from '@imapio/ui/components/button'
import { Notice } from '@imapio/ui/components/notice'
import { useOfflineReason } from '@/context/connection-context'
import { Skeleton } from '@imapio/ui/components/skeleton'
import { cn } from '@imapio/ui/lib/utils'

/** A plain-text body with its URLs and addresses as links opening a new tab. Each line
 * takes the direction of its own first letter (`unicode-bidi: plaintext`), so a reply in
 * Arabic above an English quote reads right in both. */
function PlainTextBody({ text }: { text: string }) {
  const blocks = useMemo(() => quoteBlocks(text), [text])
  const font = usePreference('plainTextFont')
  return (
    // 15 px in rem so the text size preference scales it.
    <div
      dir="auto"
      className={cn(
        'max-w-[72ch] text-[0.9375rem] leading-relaxed whitespace-pre-wrap wrap-break-word [unicode-bidi:plaintext]',
        font === 'monospace' && 'font-mono',
      )}
    >
      {blocks.map((block, index) => (
        <QuotedRun key={index} depth={block.depth} text={block.text} />
      ))}
    </div>
  )
}

/** One run of lines at `depth`: inside one bar per quote level, its links live. */
function QuotedRun({ depth, text }: { depth: number; text: string }) {
  const pieces = useMemo(() => linkify(text), [text])
  let content: ReactNode = <LinkedText pieces={pieces} />
  for (let level = 0; level < depth; level++) {
    content = (
      <div dir="auto" className="border-s-2 border-border ps-3 text-muted-foreground [unicode-bidi:plaintext]">
        {content}
      </div>
    )
  }
  // Unquoted text flows in the body itself; quoted runs are blocks of their own.
  return content
}

function LinkedText({ pieces }: { pieces: ReturnType<typeof linkify> }) {
  return (
    <>
      {pieces.map((piece, index) =>
        piece.kind === 'text' ? (
          <Fragment key={index}>{piece.text}</Fragment>
        ) : (
          <a
            key={index}
            href={piece.href}
            target="_blank"
            rel="noopener noreferrer"
            className="text-brand-text underline underline-offset-2"
          >
            {piece.text}
          </a>
        ),
      )}
    </>
  )
}

/** Stands in for a value while its sentence is translated, so the value can be put back isolated. */
const VALUE_SLOT = '\uE000'

/** `phrase` with `value` in place of its slot, in a `<bdi>`: an address keeps its own direction
 * without reordering the sentence around it. */
function SentenceWith({ phrase, value }: { phrase: string; value: string }) {
  const [before, ...after] = phrase.split(VALUE_SLOT)
  return (
    <>
      {before}
      <bdi>{value}</bdi>
      {after.join(value)}
    </>
  )
}

/** The icon for an attachment's type, shown on a neutral tile: the icon alone tells
 * the type. */
function attachmentIcon(mimeType: string, filename: string | null): typeof FileIcon {
  const name = (filename ?? '').toLowerCase()
  if (mimeType === 'application/pdf' || name.endsWith('.pdf')) return FileTextIcon
  if (
    mimeType.includes('zip') ||
    mimeType.includes('compressed') ||
    mimeType.includes('tar') ||
    /\.(zip|rar|7z|tar|gz)$/.test(name)
  ) {
    return FileArchiveIcon
  }
  if (mimeType.startsWith('image/')) return ImageIcon
  if (mimeType.startsWith('text/') || mimeType.includes('word') || mimeType.includes('document')) return FileTextIcon
  return FileIcon
}

/** Mail built at a fixed width wider than the frame (a 600 or 742 pixel newsletter table, often
 * kept by a forward) is scaled down to fit, as phone mail apps do: no CSS limit can shrink a table
 * whose cells have pixel widths. The width is measured at full size each time, so a wider pane
 * scales it back up. Below a quarter it would be unreadable, so it scrolls sideways instead.
 * Calls `onFitted` after each fit, for a frame that follows its mail's height. */
function useFitToWidth(frameRef: RefObject<HTMLIFrameElement | null>, srcDoc: string, onFitted?: (doc: Document) => void) {
  useEffect(() => {
    const frame = frameRef.current
    if (!frame) return
    let observer: ResizeObserver | undefined
    const start = () => {
      const doc = frame.contentDocument
      const body = doc?.body
      if (!doc || !body) return
      const fit = () => {
        body.style.removeProperty('zoom')
        const available = doc.documentElement.clientWidth
        const natural = doc.documentElement.scrollWidth
        if (natural > available + 1 && available > 0) {
          body.style.setProperty('zoom', String(Math.max(available / natural, 0.25)))
        }
        onFitted?.(doc)
      }
      fit()
      observer?.disconnect()
      if (typeof ResizeObserver === 'undefined') return
      // The frame for a narrower or wider pane, the body for images that arrive late.
      observer = new ResizeObserver(fit)
      observer.observe(frame)
      observer.observe(body)
    }
    frame.addEventListener('load', start)
    return () => {
      frame.removeEventListener('load', start)
      observer?.disconnect()
    }
  }, [frameRef, srcDoc, onFitted])
}

/** The message's HTML in a frame without scripts: links (forced to `target="_blank"`) open a
 * normal tab through `allow-popups-to-escape-sandbox`. It has the app's origin but nothing in it
 * runs, so its width can be read to fit the mail. The frame fills the reading column and scrolls
 * inside. Its canvas is transparent: the mail's white sheet ends where the mail ends. The frame's
 * scheme matches its document's (light, or dark for mail drawn in the theme's colours); a mismatch
 * makes browsers paint an opaque canvas behind the frame. */
function MailFrame({ srcDoc, dark, adapt }: { srcDoc: string; dark: boolean; adapt: MailTheme | null }) {
  const t = useT()
  const frameRef = useRef<HTMLIFrameElement>(null)
  const ready = useMailColours(frameRef, srcDoc, adapt)
  useFitToWidth(frameRef, srcDoc)
  return (
    <iframe
      ref={frameRef}
      title={t('reading.content.frameTitle')}
      srcDoc={srcDoc}
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      className={cn('h-full w-full border-0 bg-transparent', dark ? 'scheme-dark' : 'scheme-light', !ready && 'invisible')}
    />
  )
}

/** The frame of a conversation card, as tall as its mail: a stack of cards
 * scrolls as one. Like compose's quote it has the app's origin but no scripts
 * (`allow-same-origin` without `allow-scripts`), so nothing in it runs and its height
 * can be read. */
function FittedMailFrame({ srcDoc, dark, adapt }: { srcDoc: string; dark: boolean; adapt: MailTheme | null }) {
  const frameRef = useRef<HTMLIFrameElement>(null)
  const ready = useMailColours(frameRef, srcDoc, adapt)
  const [height, setHeight] = useState(0)
  const t = useT()
  const followHeight = useCallback((doc: Document) => {
    const body = doc.body
    // The frame grows to fit the mail, so it never scrolls down itself: a few empty pixels past
    // the mail's last line would otherwise show a second scrollbar inside the pane's. Important,
    // to win over the frame's own rule that lets mail too wide scroll sideways, which it still does.
    doc.documentElement.style.setProperty('overflow-y', 'hidden', 'important')
    // The body's drawn box and its own margins. Not the document's height, which never drops below
    // the frame's, so a mail that gets shorter (a wider pane) would keep the empty space. A mail
    // scaled to fit is measured by its drawn box, which is shorter than its laid-out height.
    const style = doc.defaultView?.getComputedStyle(body)
    const margins = style ? Number.parseFloat(style.marginTop) + Number.parseFloat(style.marginBottom) : 0
    const drawn = body.style.getPropertyValue('zoom') === '' ? body.scrollHeight : body.getBoundingClientRect().height
    setHeight(Math.ceil(drawn + (Number.isFinite(margins) ? margins : 0)))
  }, [])
  useFitToWidth(frameRef, srcDoc, followHeight)
  return (
    <iframe
      ref={frameRef}
      title={t('reading.content.frameTitle')}
      srcDoc={srcDoc}
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      style={{ height: height > 0 ? `${height}px` : '8rem' }}
      className={cn('block w-full border-0 bg-transparent', dark ? 'scheme-dark' : 'scheme-light', !ready && 'invisible')}
    />
  )
}

/** Shown when the sanitizer held back remote content. `trustAction` is the slot for
 * "Always from <sender>". */
function RemoteContentBar({ onLoad, trustAction }: { onLoad: () => void; trustAction?: ReactNode }) {
  const t = useT()
  return (
    <Notice
      tone="neutral"
      className="mx-3 mt-3 py-2"
      action={
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
          <Button type="button" variant="outline" size="xs" onClick={onLoad}>
            {t('reading.content.loadImages')}
          </Button>
          {trustAction}
        </div>
      }
    >
      {t('reading.content.remoteHidden')}
    </Notice>
  )
}

/** The quote toggle under a card's own words. */
function QuoteToggle({ shown, onToggle }: { shown: boolean; onToggle: () => void }) {
  const t = useT()
  return (
    <Button
      type="button"
      variant="secondary"
      size="xs"
      aria-label={shown ? t('reading.content.hideQuote') : t('reading.content.showQuote')}
      aria-expanded={shown}
      onClick={onToggle}
      // Looks pressed while the quote shows; 44 px wide as well as tall on touch.
      className="h-5 px-2 tracking-widest pointer-coarse:min-w-11 aria-expanded:bg-foreground/15 aria-expanded:text-foreground"
    >
      •••
    </Button>
  )
}

export interface MessageBodyProps {
  content: MessageContent
  /** `fill`: the reading pane's frame fills the column and scrolls inside; `fit`: a
   * card's frame is as tall as its mail. */
  frame?: 'fill' | 'fit'
  /** The message's trailing quote repeats another message of its conversation: it
   * hides behind `•••`. */
  foldQuote?: boolean
}

/** The loading and error states, the remote-content bar, the body, the attachments and
 * the raw source of `content`. */
export function MessageBody({ content, frame = 'fill', foldQuote = false }: MessageBodyProps) {
  const { state, sanitized, attachments, showRemoteBar, sender, trustingFor, openKey, showRaw, raw } = content
  const [quoteShown, setQuoteShown] = useState(false)
  const t = useT()
  const offlineReason = useOfflineReason()
  const offline = offlineReason !== undefined
  const htmlSplit = useMemo(
    () => (foldQuote && sanitized !== null ? splitHtmlQuote(sanitized.html) : null),
    [foldQuote, sanitized],
  )
  const textBody = state.status === 'done' && state.body.kind === 'text' ? state.body.text : null
  const textSplit = useMemo(
    () => (foldQuote && textBody !== null ? splitPlainQuote(textBody) : null),
    [foldQuote, textBody],
  )
  // The document shown: without its trailing quote while that is folded.
  const shownDocument = useMemo(() => {
    if (sanitized === null) return null
    if (htmlSplit === null || quoteShown) return sanitized.document
    return buildMailDocument(htmlSplit.body, { remote: content.allowRemote, theme: sanitized.theme, ownDark: sanitized.ownDark })
  }, [sanitized, htmlSplit, quoteShown, content.allowRemote])

  return (
    <>
      {state.status === 'loading' && !state.checking && (
        <div className="flex min-h-0 flex-1 flex-col gap-4 p-3" role="status">
          <span className="sr-only">{t('reading.message.loading')}</span>
          {/* Two loose "paragraphs" of varied-width bars — reads as body text still
              streaming in, rather than a single uniform block. */}
          <div className="flex flex-col gap-2">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-5/6" />
            <Skeleton className="h-3 w-full" />
          </div>
          <div className="flex flex-col gap-2">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        </div>
      )}

      {/* Offline, a fetch that got no answer means the message isn't kept on this device:
          a plain state, not an error. */}
      {state.status === 'error' && offline && state.code === 'imap_unavailable' && (
        <div className="min-h-0 flex-1 p-3 text-sm text-muted-foreground" role="status">
          {t('reading.message.notAvailableOffline')}
        </div>
      )}

      {state.status === 'error' && !(offline && state.code === 'imap_unavailable') && (
        <div className="min-h-0 flex-1 p-3 text-sm text-destructive" role="alert">
          {state.code === 'imap_unavailable'
            ? t('reading.message.serverUnreachable')
            : state.code === 'reauth_required'
              ? t('reading.message.passwordChanged')
              : state.code === 'not_found'
                ? t('reading.message.notFound')
                : t('reading.message.loadFailed')}
        </div>
      )}

      {state.status === 'done' && (
        <>
          {showRemoteBar && (
            <RemoteContentBar
              onLoad={content.loadImages}
              trustAction={
                sender !== null && (
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    className="max-w-56"
                    disabled={trustingFor === openKey}
                    onClick={() => void content.trustSender(sender)}
                  >
                    <span className="truncate">
                      <SentenceWith phrase={t('reading.content.alwaysFrom', { sender: VALUE_SLOT })} value={sender} />
                    </span>
                  </Button>
                )
              }
            />
          )}
          {/* HTML fills the column and scrolls in its frame, whose 8px body padding plus
              `px-1` lines its text up with the header's; text keeps its height so the pane
              scrolls instead of the text running under the attachments. A card's frame is
              as tall as its mail. */}
          {frame === 'fit' ? (
            <div className={cn(state.body.kind === 'html' && sanitized !== null ? 'p-1' : 'p-3')}>
              {state.body.kind === 'html' && sanitized !== null && shownDocument !== null ? (
                <>
                  <FittedMailFrame srcDoc={shownDocument} dark={sanitized.dark} adapt={sanitized.adapt} />
                  {htmlSplit !== null && (
                    <div className="px-2 pb-2">
                      <QuoteToggle shown={quoteShown} onToggle={() => setQuoteShown((shown) => !shown)} />
                    </div>
                  )}
                </>
              ) : state.body.kind === 'text' ? (
                textSplit !== null ? (
                  <div className="flex flex-col items-start gap-2">
                    <PlainTextBody text={textSplit.body} />
                    <QuoteToggle shown={quoteShown} onToggle={() => setQuoteShown((shown) => !shown)} />
                    {quoteShown && <PlainTextBody text={textSplit.quote} />}
                  </div>
                ) : (
                  <PlainTextBody text={state.body.text} />
                )
              ) : attachments.length > 0 ? null : (
                <p className="text-sm text-muted-foreground">{t('reading.content.noContent')}</p>
              )}
            </div>
          ) : (
            <div className={cn('flex-1', state.body.kind === 'html' && sanitized !== null ? 'min-h-0 p-1' : 'p-3')}>
              {state.body.kind === 'html' && sanitized !== null ? (
                <MailFrame srcDoc={sanitized.document} dark={sanitized.dark} adapt={sanitized.adapt} />
              ) : state.body.kind === 'text' ? (
                <PlainTextBody text={state.body.text} />
              ) : attachments.length > 0 ? null : (
                <p className="text-sm text-muted-foreground">{t('reading.content.noContent')}</p>
              )}
            </div>
          )}

          {attachments.length > 0 && (
            <div className="flex flex-col gap-1.5 border-t p-3">
              <h2 className="text-xs font-medium text-muted-foreground">
                {t('reading.content.attachments', { count: attachments.length })}
              </h2>
              <ul className="flex flex-wrap gap-2">
                {attachments.map((part) => {
                  const Icon = attachmentIcon(part.type, part.filename ?? null)
                  const name = attachmentName(part)
                  // Safe types open in a tab (with a separate Download); the rest download.
                  const opens = viewableType(part.type) !== null
                  return (
                    <ActionMenu
                      key={part.path}
                      groups={[
                        opens
                          ? [
                              { id: 'open', label: t('reading.content.open'), icon: <ExternalLinkIcon className="rtl:-scale-x-100" />, run: () => void content.openAttachment(part), unavailableReason: offlineReason },
                              { id: 'download', label: t('reading.content.download'), icon: <DownloadIcon />, run: () => void content.saveAttachment(part), unavailableReason: offlineReason },
                            ]
                          : [],
                      ]}
                    >
                    <li className="flex w-56 items-center rounded-lg border bg-muted/40 hover:bg-muted/70">
                      {/* Buttons, not links: the part URL needs the `Authorization`
                          header (see `downloadAuthorizedFile` in `@imapio/api`). The parts
                          aren't kept on this device, so offline they wait. */}
                      <UnavailableIf reason={offlineReason}>
                        <button
                          type="button"
                          onClick={() => void (opens ? content.openAttachment(part) : content.saveAttachment(part))}
                          aria-label={opens ? t('reading.content.openNamed', { name }) : t('reading.content.downloadNamed', { name })}
                          className="flex min-w-0 flex-1 items-center gap-2.5 p-2 text-start"
                        >
                          <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-foreground">
                            <Icon className="size-4" aria-hidden="true" />
                          </span>
                          <span className="flex min-w-0 flex-1 flex-col">
                            <span dir="auto" className="truncate text-sm font-medium text-foreground">
                              {name}
                            </span>
                            <span className="text-xs text-muted-foreground">{formatBytes(approxDecodedSize(part))}</span>
                          </span>
                          {!opens && (
                            <DownloadIcon className="size-3.5 shrink-0 text-muted-foreground/70" aria-hidden="true" />
                          )}
                        </button>
                      </UnavailableIf>
                      {opens && (
                        <UnavailableIf reason={offlineReason}>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label={t('reading.content.downloadNamed', { name })}
                            onClick={() => void content.saveAttachment(part)}
                            className="me-1.5 text-muted-foreground"
                          >
                            <DownloadIcon />
                          </Button>
                        </UnavailableIf>
                      )}
                    </li>
                    </ActionMenu>
                  )
                })}
              </ul>
            </div>
          )}

          {showRaw && (
            <div className="border-t">
              <div className="flex items-center justify-between gap-2 border-b p-1.5 ps-3">
                <span className="text-xs font-medium text-muted-foreground">{t('reading.content.rawSource')}</span>
                <Button type="button" variant="ghost" size="icon-sm" onClick={content.closeRaw} aria-label={t('reading.content.closeRaw')}>
                  <XIcon />
                </Button>
              </div>
              {raw?.key === openKey && raw.text !== null ? (
                <pre dir="auto" className="max-h-96 overflow-auto p-3 text-xs whitespace-pre-wrap wrap-break-word">{raw.text}</pre>
              ) : raw?.key === openKey && raw.failed ? (
                <p role="alert" className="p-3 text-sm text-destructive">
                  {t('reading.content.rawFailed')}
                </p>
              ) : (
                <div role="status" className="p-3">
                  <span className="sr-only">{t('reading.content.loadingSource')}</span>
                  <Skeleton className="h-3 w-2/3" />
                </div>
              )}
            </div>
          )}
        </>
      )}
    </>
  )
}
