/**
 * One message's content, for the reading pane and a conversation card
 * (specs/022): reads `GET .../structure`, then only the part to show (the HTML body,
 * else the text body) and the embedded images that HTML references, each through the
 * local cache, and holds the per-message actions (reply, forward, download, print, raw source, attachments).
 * `components/message-content.tsx` renders it.
 */
import { useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import { downloadAuthorizedFile, fetchMessagePart, isUidValidityChanged, messagePartUrl } from '@/lib/api'
import { loadFailureCode } from '@/lib/load-failure'
import { cacheAvailable } from '@/lib/mail-cache/db'
import { cachedPart, cachedStructure, type MessageIdentity, type ReadOptions } from '@/lib/mail-cache/read-through'
import { beginAsking } from '@/lib/mail-cache/request-activity'
import { charsetOf, dataUrlBytes, decodeEncodedWords, decodePartText, formatBytes } from '@/lib/mime'
import { buildMailDocument, findCidReferences, mailAppearance, normalizeCid, sanitizeMail } from '@/lib/sanitize-mail'
import { useMailTheme } from '@/hooks/use-mail-theme'
import {
  INLINE_CONCURRENCY,
  approxDecodedSize,
  attachmentName,
  eachLimited,
  imageDataUrl,
  listedAttachments,
  pickInlineImages,
  viewableType,
} from '@/lib/message-parts'
import { formatAddressListWithEmail } from '@/lib/format-address'
import { formatFullDate } from '@/lib/format-date'
import { useClock } from '@/hooks/use-clock'
import { useT } from '@/i18n'
import { usePreference } from '@/hooks/use-preference'
import type { HeaderAddress } from '@/components/message-header'
import {
  attributionLine,
  conversationReferences,
  forwardHeaderBlock,
  forwardSubject,
  formatAddressList,
  parseAddressList,
  replyRecipients,
  replySubject,
  type ReplyMode,
  type ReplyOriginal,
} from '@/lib/reply'
import type { ComposeInitialValues, ComposeQuote } from '@/components/compose-view'
import { htmlToText as formattedText } from '@/lib/html-to-text'
import type {
  ApiErrorCode,
  Envelope,
  EnvelopeAddress,
  MessagePart,
  MessageStructure,
  OriginAction,
} from '@/lib/api-types'
import { rowKey } from '@/components/message-list/list-state'
import type { NotifyInput } from '@/context/notify-context'
import { isTrusted, useTrustedSenders } from '@/context/trusted-senders-context'
import { useContacts } from '@/hooks/use-contacts'
import { senderAddress } from '@/lib/sender-address'

/** An envelope address as the header shows it, its name decoded. */
function envelopeAddress(address: EnvelopeAddress): HeaderAddress {
  return { name: address.name ? decodeEncodedWords(address.name) : '', email: address.email }
}

/** The structure headers `lib/reply.ts` reads. */
const REPLY_HEADERS = ['from', 'to', 'cc', 'replyTo', 'subject', 'date', 'messageId', 'references'] as const

/** The shown body: decoded HTML with its embedded images as `data:` URLs, or text. */
type MailBody =
  | {
      kind: 'html'
      html: string
      /** Normalized Content-ID → `data:` URL, for the images that were fetched. */
      cidImages: Map<string, string>
      /** Every Content-ID the HTML references (fetched or not). */
      referenced: Set<string>
    }
  | { kind: 'text'; text: string }
  | { kind: 'none' }

export type ViewState =
  /** `checking`: the local cache hasn't answered yet, so nothing shows; a hit never flashes
   * a skeleton. */
  | { status: 'loading'; checking?: boolean }
  | { status: 'done'; structure: MessageStructure; body: MailBody }
  | { status: 'error'; code: ApiErrorCode | undefined; message: string }

/** A message just opened: `checking` while the cache could still have it. */
function openingView(uidValidity: number | undefined): ViewState {
  return { status: 'loading', checking: uidValidity !== undefined && cacheAvailable() }
}

/** How long a `blob:` URL opened in a tab stays valid. */
const OPEN_URL_LIFETIME_MS = 60_000

/** Reads the part `structure` names to show (HTML, else text), decoded with its charset,
 * and for HTML the embedded images it references (research R2, R4), through the local cache.
 * A missing or failing image stays blank. */
async function loadBody(message: MessageIdentity, structure: MessageStructure, options: ReadOptions): Promise<MailBody> {
  const { signal } = options
  const path = structure.html ?? structure.text
  if (path === undefined) return { kind: 'none' }
  const part = structure.parts.find((candidate) => candidate.path === path)
  const fetched = await cachedPart(message, path, part, options)
  const text = decodePartText(fetched.bytes, part?.charset ?? charsetOf(fetched.contentType))
  if (path !== structure.html) return { kind: 'text', text }

  const referenced = findCidReferences(text)
  const cidImages = new Map<string, string>()
  await eachLimited(pickInlineImages(structure.parts, referenced), INLINE_CONCURRENCY, async (image) => {
    try {
      const { bytes } = await cachedPart(message, image.path, image, options)
      cidImages.set(normalizeCid(image.contentId ?? ''), await imageDataUrl(bytes, image.type))
    } catch (err) {
      if (signal?.aborted) return
      console.warn(`embedded image ${image.path} failed`, err)
    }
  })
  return { kind: 'html', html: text, cidImages, referenced: new Set(referenced) }
}

/** Plain text of an HTML body, for quoting when the message has no text part (lists,
 * links and quotes kept as text, specs/021 R2). */
function htmlToText(html: string): string {
  return formattedText(sanitizeMail(html).html)
}

/** A `text/plain` blob type with the part's charset, when it is a plain label. */
function viewBlobType(type: string, charset: string | undefined): string {
  if (type === 'text/plain' && charset && /^[a-z0-9._-]+$/i.test(charset)) return `text/plain;charset=${charset}`
  return type
}

export interface MessageContentOptions {
  accountId: string
  /** The folder the message lives in; `null` (with `uid`) when none is shown. */
  folder: string | null
  uid: number | null
  /** `folder`'s UIDVALIDITY when `uid` was listed. */
  uidValidity?: number
  /** The envelope the list already has; preferred over the structure's headers. */
  envelope?: Envelope
  /** Every connected mailbox's address, lower-cased (specs/018 research R3). */
  ownAddresses: string[]
  /** Reply, Reply all, Forward and Forward as attachment open compose with these. */
  onReply?: (initialValues: ComposeInitialValues) => void
  /** Puts a result in the bottom message. */
  report: (input: NotifyInput) => void
  /** The structure request for `folder:uid` succeeded (the message exists). */
  onLoaded?: (folder: string, uid: number) => void
  /** The structure or body request returned 404. */
  onNotFound?: (folder: string, uid: number) => void
  /** A request was refused with `uid_validity_changed`. */
  onUidValidityChanged?: () => void
}

/** One message's content and its per-message actions; everything resets when another
 * message opens. */
export function useMessageContent({
  accountId,
  folder,
  uid,
  uidValidity,
  envelope,
  ownAddresses,
  onReply,
  report,
  onLoaded,
  onNotFound,
  onUidValidityChanged,
}: MessageContentOptions) {
  // The body and the message (`rowKey(folder, uid)`) it was fetched for: a body is
  // shown only while its message is the open one, never for a later message.
  const [body, setBody] = useState<{ key: string | null; view: ViewState }>({ key: null, view: { status: 'loading' } })
  const openKey = folder === null || uid === null ? null : rowKey(folder, uid)
  const state: ViewState = body.key !== null && body.key === openKey ? body.view : openingView(uidValidity)
  const reportLoaded = useEffectEvent((loadedFolder: string, loadedUid: number) => onLoaded?.(loadedFolder, loadedUid))
  const reportNotFound = useEffectEvent((loadedFolder: string, loadedUid: number) =>
    onNotFound?.(loadedFolder, loadedUid),
  )
  const reportUidValidityChanged = useEffectEvent(() => onUidValidityChanged?.())
  const [showRaw, setShowRaw] = useState(false)
  // The whole message as text for "View raw source", fetched only when asked.
  const [raw, setRaw] = useState<{ key: string; text: string | null; failed: boolean } | null>(null)
  // The message whose remote content the user chose to load ("Load images", or
  // "Always from" once saved); a trusted sender's mail loads it at once.
  const [remoteFor, setRemoteFor] = useState<string | null>(null)
  const trustedSenders = useTrustedSenders()
  const sender = state.status === 'done' ? senderAddress(state.structure.headers.from) : null
  // A contact's mail counts as trusted only when the server confirmed it came from them: a From line
  // alone is easy to fake. Contacts are only looked up for such mail.
  const verified = state.status === 'done' && state.structure.senderVerified === true
  const contacts = useContacts(verified)
  const confirmedContact =
    verified &&
    sender !== null &&
    contacts.some((contact) => contact.addresses.includes(sender))
  const senderTrusted = isTrusted(trustedSenders.state, sender) || confirmedContact
  // Remote images "always" loads them for every sender, as "Load images" does.
  const remoteImages = usePreference('remoteImages')
  const allowRemote = remoteImages === 'always' || (remoteFor !== null && remoteFor === openKey) || senderTrusted
  // The message whose "Always from" is being saved.
  const [trustingFor, setTrustingFor] = useState<string | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  const clock = useClock()
  const t = useT()

  useEffect(() => {
    abortRef.current?.abort()
    setShowRaw(false)
    setRaw(null)
    setRemoteFor(null)

    if (uid === null || folder === null) return
    const requestFolder = folder
    const requestUid = uid
    const key = rowKey(requestFolder, requestUid)

    const controller = new AbortController()
    const signal = controller.signal
    abortRef.current = controller
    const opened = openingView(uidValidity)
    setBody({ key, view: opened })
    const message = { accountId, folder: requestFolder, uid: requestUid, uidValidity }
    // The cache didn't have something: this one will take a while, so say so, once.
    let checking = opened.status === 'loading' && opened.checking === true
    const options: ReadOptions = {
      signal,
      onRequest: () => {
        if (!checking || signal.aborted) return
        checking = false
        setBody({ key, view: { status: 'loading' } })
      },
    }

    async function run() {
      // A part's headers are in long before its bytes: fetching ahead waits for those too.
      const finished = beginAsking()
      try {
        const structure = await cachedStructure(message, options)
        if (signal.aborted) return
        const mailBody = await loadBody(message, structure, options)
        if (signal.aborted) return
        setBody({ key, view: { status: 'done', structure, body: mailBody } })
        // The body is on screen: mark-as-read's clock starts here, not while it still loads.
        reportLoaded(requestFolder, requestUid)
      } catch (err) {
        if (signal.aborted) return
        const code = loadFailureCode(err)
        setBody({
          key,
          view: {
            status: 'error',
            code,
            message: err instanceof Error ? err.message : 'Failed to load message body.',
          },
        })
        if (code === 'not_found') reportNotFound(requestFolder, requestUid)
        if (isUidValidityChanged(err)) reportUidValidityChanged()
      } finally {
        finished()
      }
    }

    void run()

    return () => {
      controller.abort()
    }
  }, [accountId, folder, uid, uidValidity])

  // The sanitized document for the frame (and Print); "Load images" re-sanitizes the
  // same HTML with remote content allowed, without refetching.
  const htmlBody = state.status === 'done' && state.body.kind === 'html' ? state.body : null
  // In dark mode, mail that sets no colours of its own takes the theme's.
  const mailTheme = useMailTheme()
  const sanitized = useMemo(() => {
    if (htmlBody === null) return null
    const result = sanitizeMail(htmlBody.html, { allowRemote, cidImages: htmlBody.cidImages })
    const { theme, ownDark, dark } = mailAppearance(result.html, mailTheme)
    return {
      blockedCount: result.blockedCount,
      html: result.html,
      theme,
      ownDark,
      document: buildMailDocument(result.html, { remote: allowRemote, theme, ownDark }),
      dark,
    }
  }, [htmlBody, allowRemote, mailTheme])

  const headers = state.status === 'done' ? state.structure.headers : null
  const subject = envelope?.subject || headers?.subject || t('reading.message.noSubject')
  const from = envelope ? formatAddressListWithEmail(envelope.from) : (headers?.from ?? t('reading.message.unknownSender'))
  const to = envelope ? formatAddressListWithEmail(envelope.to) : headers?.to
  const rawDate = envelope?.date ?? headers?.date ?? ''
  // formatFullDate returns unparseable input unchanged.
  const dateLabel = rawDate ? formatFullDate(rawDate, undefined, clock) : ''
  const headerFrom = envelope ? envelope.from.map(envelopeAddress) : headers ? parseAddressList(headers.from) : null
  const headerTo = envelope ? envelope.to.map(envelopeAddress) : parseAddressList(headers?.to)
  const headerCc = envelope ? (envelope.cc ?? []).map(envelopeAddress) : parseAddressList(headers?.cc)
  const attachments =
    state.status === 'done'
      ? listedAttachments(state.structure, state.body.kind === 'html' ? state.body.referenced : new Set())
      : []
  // Not while the trusted list is still loading, so a trusted sender's mail doesn't
  // flash the bar.
  const showRemoteBar =
    sanitized !== null &&
    sanitized.blockedCount > 0 &&
    !allowRemote &&
    !(sender !== null && trustedSenders.state.status === 'loading')
  const loaded = state.status === 'done'

  /** The original's text for quoting: the text body (fetched now when HTML is
   * shown), else the HTML's text. Null while loading or with no body. */
  async function originalText(): Promise<string | null> {
    if (state.status !== 'done' || folder === null || uid === null) return null
    const { structure, body: shown } = state
    if (shown.kind === 'text') return shown.text
    if (shown.kind === 'none') return null
    const textPath = structure.text
    if (textPath !== undefined) {
      try {
        const part = structure.parts.find((candidate) => candidate.path === textPath)
        const fetched = await cachedPart({ accountId, folder, uid, uidValidity }, textPath, part)
        return decodePartText(fetched.bytes, part?.charset ?? charsetOf(fetched.contentType))
      } catch (err) {
        console.warn(`quote: could not fetch text part ${textPath}`, err)
      }
    }
    return htmlToText(shown.html)
  }

  /** The original's headers for `lib/reply.ts`: the 017 structure headers, with the
   * list envelope filling what they lack. */
  function replyOriginal(): ReplyOriginal {
    const fromEnvelope: ReplyOriginal = envelope
      ? {
          from: formatAddressListWithEmail(envelope.from),
          to: formatAddressListWithEmail(envelope.to),
          cc: envelope.cc && envelope.cc.length > 0 ? formatAddressListWithEmail(envelope.cc) : undefined,
          subject: decodeEncodedWords(envelope.subject),
          date: envelope.date,
        }
      : {}
    const merged: ReplyOriginal = { ...fromEnvelope }
    for (const name of REPLY_HEADERS) {
      const value = headers?.[name]
      if (value) merged[name] = value
    }
    return merged
  }

  /** The thread headers and the 012 identity of the open message, for `action`. Without
   * the folder's UIDVALIDITY the original isn't named (nothing to mark). */
  function threadValues(original: ReplyOriginal, action: OriginAction): ComposeInitialValues {
    return {
      ...conversationReferences(original),
      origin:
        uidValidity === undefined || folder === null || uid === null
          ? undefined
          : { folder, uid, uidValidity, action },
    }
  }

  /** The HTML original for formatted compose to quote with `header` above
   * it, and its shown embedded pictures as files to send inline; null for a text body. */
  async function htmlQuote(header: string): Promise<ComposeQuote | null> {
    if (state.status !== 'done' || state.body.kind !== 'html') return null
    const { body: shown, structure } = state
    const inlineFiles: ComposeQuote['inlineFiles'] = []
    for (const part of structure.parts) {
      if (part.role !== 'inline' || !part.contentId) continue
      const dataUrl = shown.cidImages.get(normalizeCid(part.contentId))
      if (dataUrl === undefined) continue
      try {
        inlineFiles.push({ file: new File([dataUrlBytes(dataUrl)], attachmentName(part), { type: part.type }), contentId: part.contentId })
      } catch (err) {
        console.warn(`quote: could not include embedded image ${part.path}`, err)
      }
    }
    return { html: shown.html, allowRemote, cidImages: shown.cidImages, header, inlineFiles }
  }

  /** A plain-text original for formatted compose to quote folded, as plain
   * compose writes it (`text`), with `header` above it. */
  function plainQuote(header: string, text: string): ComposeQuote {
    return { html: '', text, allowRemote: false, cidImages: new Map(), header, inlineFiles: [] }
  }

  /** Reply and Reply all: recipients from `lib/reply.ts`, the
   * attribution line in the browser's locale and time zone, the text quoted. */
  async function reply(mode: ReplyMode) {
    const original = replyOriginal()
    const { to: replyTo, cc } = replyRecipients(original, mode, ownAddresses)
    const text = await originalText()
    const attribution = attributionLine(original.date, original.from, undefined, undefined, clock)
    const cited =
      text === null
        ? null
        : text
            .split(/\r?\n/)
            .map((line) => `> ${line}`)
            .join('\n')
    const quoted = cited === null ? '' : `\n\n${attribution}\n${cited}`
    const quote = (await htmlQuote(attribution)) ?? (cited === null ? null : plainQuote(attribution, cited))
    onReply?.({
      to: formatAddressList(replyTo),
      cc: cc.length > 0 ? formatAddressList(cc) : undefined,
      subject: replySubject(original.subject),
      body: quoted,
      ...(quote ? { quote } : {}),
      ...threadValues(original, 'reply'),
      openedAs: mode,
    })
  }

  /** Forward: the forward header block, the original text, and each
   * listed attachment fetched by its part path, repackaged as `File`s for
   * `ComposeView`'s attachments (research R6). An attachment that fails to fetch is
   * left out; one warning covers the forward. */
  async function forward() {
    if (state.status !== 'done' || folder === null || uid === null) return

    const original = replyOriginal()
    const startedAt = Date.now()
    const originalBody = (await originalText()) ?? ''
    const header = forwardHeaderBlock(original)
    const text = `\n\n${header}\n\n${originalBody}`
    const quote = (await htmlQuote(header)) ?? (originalBody.trim() === '' ? null : plainQuote(header, originalBody))

    const files: File[] = []
    const missing: string[] = []
    for (const part of attachments) {
      const name = attachmentName(part)
      try {
        const { bytes } = await fetchMessagePart(accountId, folder, uid, part.path, uidValidity)
        files.push(new File([bytes], name, { type: part.type }))
      } catch (err) {
        console.warn(`forward: could not fetch attachment ${part.path}`, err)
        missing.push(name)
      }
    }

    onReply?.({
      subject: forwardSubject(original.subject),
      body: text,
      attachments: files,
      ...(quote ? { quote } : {}),
      ...threadValues(original, 'forward'),
      openedAs: 'forward',
    })
    if (missing.length > 0) {
      report({
        tone: 'warning',
        text:
          missing.length === 1
            ? t('reading.messageContent.includeFailedNamed', { name: missing[0] })
            : t('reading.messageContent.includeFailed', { count: missing.length }),
        startedAt,
      })
    }
  }

  /** Forward as attachment: the server attaches the original whole, so
   * nothing is fetched here; compose starts empty but for the subject. */
  function forwardAsAttachment() {
    if (state.status !== 'done' || uidValidity === undefined || folder === null || uid === null) return
    const original = replyOriginal()
    onReply?.({
      subject: forwardSubject(original.subject),
      body: '',
      ...threadValues(original, 'forward'),
      openedAs: 'forwardAttachment',
      attachOriginal: {
        folder,
        uid,
        uidValidity,
        filename: `${original.subject?.trim() || t('reading.messageContent.fileName')}.eml`,
      },
    })
  }

  /** Download: the whole message, through `downloadAuthorizedFile` (a bare
   * `<a href download>` can't carry the `Authorization` header). */
  async function download() {
    if (folder === null || uid === null) return
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(
        messagePartUrl(accountId, folder, uid, '', uidValidity),
        `${decodeEncodedWords(subject) || t('reading.messageContent.fileName')}.eml`,
      )
    } catch (err) {
      console.warn('download message failed', err)
      report({ tone: 'danger', text: t('reading.messageContent.downloadFailed'), startedAt })
    }
  }

  /** Saves one attachment: fetches only its part. */
  async function saveAttachment(part: MessagePart) {
    if (folder === null || uid === null) return
    const name = attachmentName(part)
    const startedAt = Date.now()
    try {
      await downloadAuthorizedFile(messagePartUrl(accountId, folder, uid, part.path, uidValidity), name)
    } catch (err) {
      console.warn(`download attachment ${part.path} failed`, err)
      report({ tone: 'danger', text: t('reading.messageContent.downloadFailedNamed', { name }), startedAt })
    }
  }

  /** Opens one attachment in a new tab when its type can't run as Imapio, else saves
   * it (research R6b). The tab opens on the click (no pop-up block) and is pointed at
   * a `blob:` carrying the safe type, never the part's own. */
  async function openAttachment(part: MessagePart) {
    const type = viewableType(part.type)
    if (type === null || folder === null || uid === null) return saveAttachment(part)
    const tab = window.open('', '_blank')
    if (tab === null) return saveAttachment(part)
    tab.opener = null
    const name = attachmentName(part)
    const startedAt = Date.now()
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, part.path, uidValidity)
      const url = URL.createObjectURL(new Blob([bytes], { type: viewBlobType(type, part.charset) }))
      tab.location.href = url
      setTimeout(() => URL.revokeObjectURL(url), OPEN_URL_LIFETIME_MS)
    } catch (err) {
      tab.close()
      console.warn(`open attachment ${part.path} failed`, err)
      report({ tone: 'danger', text: t('reading.messageContent.openFailedNamed', { name }), startedAt })
    }
  }

  /** "Always from <sender>": saves the sender as trusted and loads this message's images. */
  async function trustSender(address: string) {
    const key = openKey
    if (key === null) return
    setTrustingFor(key)
    try {
      await trustedSenders.trust(address)
      setRemoteFor(key)
    } catch (err) {
      console.warn('Saving trusted sender failed', err)
      report({ tone: 'danger', text: t('reading.messageContent.saveFailed') })
    } finally {
      setTrustingFor((trusting) => (trusting === key ? null : trusting))
    }
  }

  /** "View raw source": fetches the whole message once per opening. */
  async function viewRaw() {
    setShowRaw(true)
    if (folder === null || uid === null || openKey === null || raw?.key === openKey) return
    const key = openKey
    setRaw({ key, text: null, failed: false })
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, '', uidValidity)
      setRaw((current) => (current?.key === key ? { key, text: decodePartText(bytes, undefined), failed: false } : current))
    } catch (err) {
      console.warn('raw source failed', err)
      setRaw((current) => (current?.key === key ? { key, text: null, failed: true } : current))
    }
  }

  /** Print: writes only this message (never the app shell) into a hidden
   * iframe in this page and prints that frame, so no pop-up is needed. The frame is
   * removed after printing. Header text goes in through `textContent`, never
   * `innerHTML`; an HTML body gets the same sanitized document and sandboxed frame
   * as on screen. */
  function print() {
    if (state.status !== 'done') return
    const shown = state.body
    const mailDocument = sanitized?.document ?? null

    document.querySelector('iframe[data-print-frame]')?.remove()
    const frame = document.createElement('iframe')
    frame.setAttribute('data-print-frame', '')
    frame.setAttribute('aria-hidden', 'true')
    frame.tabIndex = -1
    Object.assign(frame.style, { position: 'fixed', right: '0', bottom: '0', width: '0', height: '0', border: '0' })
    document.body.appendChild(frame)

    const frameWindow = frame.contentWindow
    const frameDocument = frame.contentDocument
    if (!frameWindow || !frameDocument) {
      frame.remove()
      report({ tone: 'danger', text: t('reading.messageContent.printFailed') })
      return
    }
    // Non-null rebinds: the guard's narrowing doesn't reach the nested functions below.
    const win: Window = frameWindow
    const doc: Document = frameDocument
    win.addEventListener('afterprint', () => frame.remove(), { once: true })
    doc.title = decodeEncodedWords(subject) || t('reading.messageContent.printTitle')
    // The page around the mail reads like the app; the mail's own text keeps its direction.
    doc.documentElement.lang = document.documentElement.lang
    doc.documentElement.dir = document.documentElement.dir

    function addLine(label: string | null, value: string) {
      const p = doc.createElement('p')
      if (label) {
        const strong = doc.createElement('strong')
        strong.textContent = t('reading.print.label', { label })
        p.appendChild(strong)
      }
      const bdi = doc.createElement('bdi')
      bdi.textContent = value
      p.appendChild(bdi)
      doc.body.appendChild(p)
    }

    const h1 = doc.createElement('h1')
    h1.dir = 'auto'
    h1.textContent = decodeEncodedWords(subject)
    doc.body.appendChild(h1)
    addLine(t('reading.header.from'), decodeEncodedWords(from))
    if (to) addLine(t('reading.header.to'), decodeEncodedWords(to))
    if (dateLabel) addLine(null, dateLabel)
    doc.body.appendChild(doc.createElement('hr'))

    function appendAttachmentListing() {
      if (attachments.length === 0) return
      const h2 = doc.createElement('h2')
      h2.textContent = t('reading.messageContent.printAttachments')
      doc.body.appendChild(h2)
      const ul = doc.createElement('ul')
      for (const part of attachments) {
        const li = doc.createElement('li')
        const name = doc.createElement('bdi')
        name.textContent = attachmentName(part)
        li.append(name, ` (${formatBytes(approxDecodedSize(part))})`)
        ul.appendChild(li)
      }
      doc.body.appendChild(ul)
    }

    function finishAndPrint() {
      appendAttachmentListing()
      win.focus()
      win.print()
    }

    if (mailDocument !== null) {
      const frameBody = doc.createElement('iframe')
      frameBody.setAttribute('sandbox', 'allow-popups allow-popups-to-escape-sandbox')
      frameBody.style.width = '100%'
      frameBody.style.border = '0'
      // Print once the sanitized HTML has loaded, not before.
      frameBody.addEventListener('load', finishAndPrint, { once: true })
      doc.body.appendChild(frameBody)
      frameBody.srcdoc = mailDocument
    } else {
      const pre = doc.createElement('pre')
      pre.style.whiteSpace = 'pre-wrap'
      pre.style.fontFamily = 'inherit'
      // Each line in the direction of its own first letter, as on screen.
      pre.dir = 'auto'
      pre.style.unicodeBidi = 'plaintext'
      pre.textContent = shown.kind === 'text' ? shown.text : ''
      doc.body.appendChild(pre)
      finishAndPrint()
    }
  }

  return {
    state,
    openKey,
    headers,
    subject,
    rawDate,
    headerFrom,
    headerTo,
    headerCc,
    attachments,
    sanitized,
    allowRemote,
    showRemoteBar,
    sender,
    trustingFor,
    loaded,
    showRaw,
    raw,
    loadImages: () => setRemoteFor(openKey),
    closeRaw: () => setShowRaw(false),
    reply,
    forward,
    forwardAsAttachment,
    download,
    print,
    saveAttachment,
    openAttachment,
    trustSender,
    viewRaw,
  }
}

export type MessageContent = ReturnType<typeof useMessageContent>

