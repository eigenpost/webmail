/**
 * Reopens a draft from the Drafts folder for compose. Reads the
 * structure and only the parts it needs (never the whole message): the HTML or text body
 * and the `cid:` pictures it shows, as `data:` URLs for display. Attachments are not
 * downloaded: they are listed from the structure and kept by part path when the draft
 * saves again or sends. Pictures in the body (a signature's) show as `data:` URLs that
 * remember their part (`data-cid`). A quote Eigenpost wrote (`blockquote.imapio-quote`) becomes the
 * framed quote again; HTML the editor can't keep (a draft from another mail app) is also
 * kept whole as `original.html`.
 */
import { fetchMessagePart, fetchStructure } from '@/lib/api'
import type { MessagePart, MessageStructure } from '@eigenpost/api/types'
import { charsetOf, decodePartText } from '@/lib/mime'
import {
  attachmentName,
  eachLimited,
  imageDataUrl,
  INLINE_CONCURRENCY,
  pickInlineImages,
} from '@/lib/message-parts'
import { findCidReferences, normalizeCid } from '@/lib/sanitize-mail'
import { formatAddressList, parseAddressList } from '@/lib/reply'
import type { DraftAttachmentItem } from '@/hooks/use-draft-autosave'
import { QUOTE_CLASS, QUOTE_PLACEHOLDER_ATTR } from '@/components/compose/quote-context'
import type { ComposeInitialValues } from '@/components/compose-view'

/** Elements the editor schema keeps (plus the containers it unwraps). */
const KEPT_TAGS = new Set(['p', 'br', 'strong', 'b', 'em', 'i', 'u', 'ul', 'ol', 'li', 'blockquote', 'a', 'div', 'span'])

/** The body part at `path`, decoded with its charset. */
async function bodyText(accountId: string, folder: string, uid: number, uidValidity: number | undefined, structure: MessageStructure, path: string) {
  const part = structure.parts.find((candidate) => candidate.path === path)
  const fetched = await fetchMessagePart(accountId, folder, uid, path, uidValidity)
  return decodePartText(fetched.bytes, part?.charset ?? charsetOf(fetched.contentType))
}

/** Whether `body` has content outside the editor schema (styles, tables, remote pictures…). */
function loses(body: HTMLElement): boolean {
  for (const element of Array.from(body.querySelectorAll('*'))) {
    if (element.closest(`blockquote.${QUOTE_CLASS}`)) continue
    const tag = element.tagName.toLowerCase()
    if (tag === 'img' && element.getAttribute('src')?.startsWith('data:')) continue
    if (!KEPT_TAGS.has(tag)) return true
    if (element.hasAttribute('style') && tag !== 'a') return true
  }
  return false
}

/** Compose's starting values for draft `uid` in `folder`. */
export async function loadDraft(
  accountId: string,
  folder: string,
  uid: number,
  uidValidity: number | undefined,
): Promise<ComposeInitialValues> {
  const structure = await fetchStructure(accountId, folder, uid, uidValidity)
  const { headers } = structure

  const kept: DraftAttachmentItem[] = structure.parts
    .filter((part) => part.role === 'attachment' || part.role === 'inline')
    .map((part: MessagePart) => ({
      filename: attachmentName(part),
      mimeType: part.type,
      contentId: part.role === 'inline' ? part.contentId : undefined,
      kept: {
        path: part.path,
        filename: attachmentName(part),
        mimeType: part.type,
        size: part.size,
        contentId: part.role === 'inline' ? (part.contentId ?? null) : null,
      },
    }))

  // As compose writes them: "Name <address>", or the bare address.
  const addresses = (header: string | undefined) => (header ? formatAddressList(parseAddressList(header)) : '')
  const values: ComposeInitialValues = {
    to: addresses(headers.to),
    cc: addresses(headers.cc) || undefined,
    bcc: addresses(headers.bcc) || undefined,
    subject: headers.subject ?? '',
    inReplyTo: headers.inReplyTo || undefined,
    references: headers.references ? headers.references.split(/\s+/).filter(Boolean) : undefined,
    draft: { uid, folder, kept, madeBy: structure.madeBy ?? null },
  }

  if (structure.html === undefined) {
    values.body = structure.text === undefined ? '' : await bodyText(accountId, folder, uid, uidValidity, structure, structure.text)
    return values
  }

  const html = await bodyText(accountId, folder, uid, uidValidity, structure, structure.html)
  const cidImages = new Map<string, string>()
  await eachLimited(pickInlineImages(structure.parts, findCidReferences(html)), INLINE_CONCURRENCY, async (image) => {
    try {
      const { bytes } = await fetchMessagePart(accountId, folder, uid, image.path, uidValidity)
      cidImages.set(normalizeCid(image.contentId ?? ''), await imageDataUrl(bytes, image.type))
    } catch (err) {
      console.warn(`draft: embedded image ${image.path} failed`, err)
    }
  })

  const doc = new DOMParser().parseFromString(html, 'text/html')
  for (const img of Array.from(doc.body.querySelectorAll('img[src^="cid:"]'))) {
    if (img.closest(`blockquote.${QUOTE_CLASS}`)) continue
    const cid = img.getAttribute('src')?.slice(4) ?? ''
    const dataUrl = cidImages.get(normalizeCid(cid))
    if (dataUrl === undefined) continue
    img.setAttribute('src', dataUrl)
    img.setAttribute('data-cid', cid)
  }
  if (loses(doc.body)) {
    values.attachments = [new File([html], 'original.html', { type: 'text/html' })]
  }
  const quote = doc.body.querySelector(`blockquote.${QUOTE_CLASS}`)
  if (quote !== null) {
    values.quote = { html: quote.innerHTML, allowRemote: false, cidImages, header: '', inlineFiles: [] }
    const placeholder = doc.createElement('div')
    placeholder.setAttribute(QUOTE_PLACEHOLDER_ATTR, '')
    quote.replaceWith(placeholder)
  }
  values.html = doc.body.innerHTML
  // Plain compose gets the text part the draft was saved with, else nothing to lose.
  values.body =
    structure.text === undefined ? '' : await bodyText(accountId, folder, uid, uidValidity, structure, structure.text)
  return values
}
