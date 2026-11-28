// Compose's pieces that need no React state: address parsing, signatures, the quote as sent, and texts.
import { FileArchiveIcon, FileIcon, FileTextIcon, ImageIcon } from 'lucide-react'
import { getLanguage, type Translate, type TranslationKey } from '@/i18n'
import type { ApiError } from '@/lib/api'
import { htmlToText, SIGNATURE_CLASS } from '@/lib/html-to-text'
import { plainToHtml } from '@/lib/plain-to-html'
import { quoteForSending } from '@/lib/sanitize-mail'
import { QUOTE_CLASS, QUOTE_PLACEHOLDER_ATTR } from '@/components/compose/quote-context'
import type { ComposeInitialValues, ComposeQuote } from '@/components/compose-view'

/** `html` with the editor's quote placeholder replaced by the original as it is sent;
 * null when the person removed the quote. */
export function withQuote(html: string, quote: ComposeQuote): string | null {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const placeholder = doc.body.querySelector(`[${QUOTE_PLACEHOLDER_ATTR}]`)
  if (placeholder === null) return null
  if (quote.text !== undefined) {
    const holder = doc.createElement('div')
    holder.innerHTML = plainToHtml(quote.text)
    placeholder.replaceWith(...Array.from(holder.childNodes))
    return doc.body.innerHTML
  }
  const blockquote = doc.createElement('blockquote')
  blockquote.setAttribute('type', 'cite')
  blockquote.className = QUOTE_CLASS
  // The bar other mail apps draw for a quote, inline so every reader shows it.
  blockquote.setAttribute('style', 'margin:0 0 0 .8ex;border-left:1px solid #ccc;padding-left:1ex')
  blockquote.innerHTML = quoteForSending(quote.html)
  placeholder.replaceWith(blockquote)
  return doc.body.innerHTML
}

/** Value of the None choice in the signature picker. */
export const NO_SIGNATURE = 'none'

/** FNV-1a of `text` as 8 hex digits: a picture's Content-ID, the same for the same picture. */
export function hashText(text: string): string {
  let hash = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193)
  }
  return (hash >>> 0).toString(16).padStart(8, '0')
}

export const SAVE_STATUS: Partial<Record<string, TranslationKey>> = {
  saving: 'compose.draft.saving',
  saved: 'compose.draft.saved',
  failed: 'compose.draft.notSaved',
}

/**
 * Splits a comma-or-newline-separated address field into a trimmed, non-empty list. A comma inside a
 * quoted name ("Doe, Alice" <alice@example.com>) or inside angle brackets doesn't split. Entries are
 * kept as typed, even unparseable ones, so the server refuses a bad recipient rather than it vanishing.
 */
export function parseAddressList(value: string): string[] {
  const out: string[] = []
  let current = ''
  let quoted = false
  let angled = false
  for (let i = 0; i < value.length; i++) {
    const char = value[i]!
    if (quoted && char === '\\' && i + 1 < value.length) {
      current += char + value[++i]
      continue
    }
    if (char === '"') quoted = !quoted
    else if (!quoted && char === '<') angled = true
    else if (!quoted && char === '>') angled = false
    if (!quoted && !angled && (char === ',' || char === '\n')) {
      out.push(current)
      current = ''
      continue
    }
    current += char
  }
  out.push(current)
  return out.map((address) => address.trim()).filter((address) => address.length > 0)
}

export const initialFormState = {
  to: '',
  cc: '',
  bcc: '',
  subject: '',
  body: '',
}

export function formatFileSize(t: Translate, bytes: number): string {
  // In the language's own digits, without grouping ("1000 B") and with one decimal always ("2.0 KB").
  if (bytes < 1024) return t('compose.size.bytes', { size: new Intl.NumberFormat(getLanguage(), { useGrouping: false }).format(bytes) })
  const oneDecimal = new Intl.NumberFormat(getLanguage(), { minimumFractionDigits: 1, maximumFractionDigits: 1 })
  if (bytes < 1024 * 1024) return t('compose.size.kilobytes', { size: oneDecimal.format(bytes / 1024) })
  return t('compose.size.megabytes', { size: oneDecimal.format(bytes / (1024 * 1024)) })
}

/** Picks a file-type icon from a `File`'s MIME type/extension for the staged-attachment
 * cards below — a quick visual sort (image vs archive vs document) beats the same flat
 * paperclip glyph repeated for every attachment. */
export function fileIcon(file: File) {
  const type = file.type
  const name = file.name.toLowerCase()
  if (type.startsWith('image/')) return ImageIcon
  if (type.includes('zip') || type.includes('tar') || type.includes('compressed') || /\.(zip|rar|7z|tar|gz)$/.test(name))
    return FileArchiveIcon
  if (type.startsWith('text/') || type === 'application/pdf' || /\.(pdf|doc|docx|txt|md)$/.test(name))
    return FileTextIcon
  return FileIcon
}

/** "Not delivered to {a}, {b}, {c} +{n}": the first three refused addresses, no reasons. */
export function notDeliveredText(t: Translate, rejected: Record<string, string>): string {
  const addresses = Object.keys(rejected)
  const rest = addresses.length - 3
  const first = addresses.slice(0, 3).join(', ')
  return rest > 0
    ? t('compose.status.notDeliveredMore', { addresses: first, more: rest })
    : t('compose.status.notDelivered', { addresses: first })
}

/** The bottom message for a send failure, or `null` when it stays inline in compose. */
export function sendErrorText(t: Translate, error: ApiError): string | null {
  switch (error.code) {
    case 'send_rejected':
    case 'invalid_request':
      return null
    case 'imap_unavailable':
      return t('compose.error.serverUnreachable')
    case 'reauth_required':
      return t('compose.error.passwordChanged')
    case 'smtp_not_configured':
      return t('compose.error.noOutgoingServer')
    default:
      return error.message
  }
}

/** The starting formatted body: an empty line, the signature, then the quote (or the
 * reply's plain-text quote); a reopened draft starts from its own body. */
export function initialHtml(initialValues: ComposeInitialValues | undefined, body: string, signature: string): string {
  if (initialValues?.html !== undefined) return initialValues.html
  const sig = signature ? `<div class="${SIGNATURE_CLASS}">${signature}</div>` : ''
  if (initialValues?.quote) {
    return `<p></p>${sig}${plainToHtml(initialValues.quote.header)}<div ${QUOTE_PLACEHOLDER_ATTR}></div>`
  }
  if (!sig) return plainToHtml(body)
  return body.trim() === '' ? `<p></p>${sig}` : `<p></p>${sig}${plainToHtml(body)}`
}

/** `body` with the plain-text signature `before` swapped for `after`, when it is there as
 * inserted (unedited); `force` adds `after` at the top when `before` isn't found. */
export function swapPlainSignature(body: string, before: string, after: string, force = false): string {
  const text = (html: string) => (html ? htmlToText(`<div class="${SIGNATURE_CLASS}">${html}</div>`) : '')
  const old = text(before)
  if (old && body.includes(old)) return body.replace(old, text(after))
  if ((!old || force) && text(after)) return `\n\n${text(after)}${body.startsWith('\n') ? body : body ? `\n\n${body}` : ''}`
  return body
}

/** The starting plain-text body: the signature after `-- `, above the quote. */
export function initialPlainBody(initialValues: ComposeInitialValues | undefined, signature: string): string {
  const body = initialValues?.body ?? ''
  if (!signature || initialValues?.draft) return body
  const text = htmlToText(`<div class="${SIGNATURE_CLASS}">${signature}</div>`)
  return `\n\n${text}${body.startsWith('\n') ? body : body ? `\n\n${body}` : ''}`
}

export function initialForm(initialValues: ComposeInitialValues | undefined) {
  return {
    ...initialFormState,
    to: initialValues?.to ?? initialFormState.to,
    cc: initialValues?.cc ?? initialFormState.cc,
    bcc: initialValues?.bcc ?? initialFormState.bcc,
    subject: initialValues?.subject ?? initialFormState.subject,
    body: initialValues?.body ?? initialFormState.body,
  }
}

/** One header row: label, field, actions, and a hairline below. */
export const HEADER_ROW = 'flex min-h-10 items-center gap-3 border-b px-3 py-1 transition-colors focus-within:bg-muted/30'
export const HEADER_LABEL = 'w-14 shrink-0 text-xs text-muted-foreground'
