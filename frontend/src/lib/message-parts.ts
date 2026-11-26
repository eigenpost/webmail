/**
 * Helpers for showing a message from its structure: which parts are
 * attachments, what an attachment is called, which types may open in a tab, and the
 * embedded images the HTML references.
 */
import { t } from '@/i18n'
import type { MessagePart, MessageStructure } from '@/lib/api-types'
import { normalizeCid } from '@/lib/sanitize-mail'

/** Embedded images per message, and their total encoded size (research R4). */
export const INLINE_IMAGE_LIMIT = 100
export const INLINE_BYTES_LIMIT = 10 * 1024 * 1024
/** Embedded images fetched at once. */
export const INLINE_CONCURRENCY = 4

/** The part's Content-ID as `cid:` references are compared. */
function cidOf(part: MessagePart): string | null {
  return part.contentId ? normalizeCid(part.contentId) : null
}

/** Attachments, plus embedded images the shown HTML doesn't reference (so nothing
 * disappears). `referenced` holds normalized Content-IDs. */
export function listedAttachments(structure: MessageStructure, referenced: ReadonlySet<string>): MessagePart[] {
  return structure.parts.filter((part) => {
    if (part.role === 'attachment') return true
    if (part.role !== 'inline') return false
    const cid = cidOf(part)
    return cid === null || !referenced.has(cid)
  })
}

/** The image parts to fetch for `referenced`, in first-use order, within the limits;
 * the rest stay blank. */
export function pickInlineImages(parts: MessagePart[], referenced: string[]): MessagePart[] {
  const byCid = new Map<string, MessagePart>()
  for (const part of parts) {
    const cid = cidOf(part)
    if (cid !== null && part.type.startsWith('image/') && !byCid.has(cid)) byCid.set(cid, part)
  }
  const picked: MessagePart[] = []
  let total = 0
  for (const cid of referenced) {
    const part = byCid.get(cid)
    if (part === undefined) continue
    if (picked.length >= INLINE_IMAGE_LIMIT) break
    if (total + part.size > INLINE_BYTES_LIMIT) continue
    total += part.size
    picked.push(part)
  }
  return picked
}

/** Runs `task` over `items`, at most `limit` at a time. */
export async function eachLimited<T>(items: T[], limit: number, task: (item: T) => Promise<void>): Promise<void> {
  let next = 0
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (next < items.length) {
      const item = items[next]
      next += 1
      await task(item)
    }
  })
  await Promise.all(workers)
}

/** `bytes` as a `data:` URL of an image type (never an active type). */
export function imageDataUrl(bytes: Uint8Array<ArrayBuffer>, type: string): Promise<string> {
  const safeType = /^image\/[a-z0-9.+-]+$/.test(type) ? type : 'application/octet-stream'
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error ?? new Error('could not read image'))
    reader.readAsDataURL(new Blob([bytes], { type: safeType }))
  })
}

const VIEWABLE = /^(?:image\/(?:png|jpeg|gif|webp|avif|bmp)|application\/pdf|text\/plain|audio\/[a-z0-9.+-]+|video\/[a-z0-9.+-]+)$/

/**
 * The type to open `type` with in a new tab, or null when it must be downloaded
 * (research R6b): only raster images, PDF, plain text, audio and video can't run as
 * Imapio. HTML, SVG, XML and anything unknown download.
 */
export function viewableType(type: string): string | null {
  const base = type.split(';')[0].trim().toLowerCase()
  const normalized = base === 'image/jpg' ? 'image/jpeg' : base
  return VIEWABLE.test(normalized) ? normalized : null
}

const EXTENSIONS: Record<string, string> = {
  'image/jpeg': 'jpg',
  'image/svg+xml': 'svg',
  'text/plain': 'txt',
  'text/calendar': 'ics',
  'message/rfc822': 'eml',
  'application/octet-stream': 'bin',
  'application/msword': 'doc',
}

/** The part's file name, or one made from its type in the active language. */
export function attachmentName(part: MessagePart): string {
  if (part.filename) return part.filename
  const sub = part.type.split('/')[1] ?? ''
  const ext = EXTENSIONS[part.type] ?? sub.replace(/^(?:x-|vnd\.)/, '').replace(/\+.*$/, '').split('.').pop()
  const base = t('reading.parts.attachment')
  return ext ? `${base}.${ext}` : base
}

/** About the decoded size: binary parts are almost always base64 (76 of every 78
 * encoded bytes are data, 3 of 4 of those decode), text and messages rarely are. An
 * estimate; the contract only gives the encoded size. */
export function approxDecodedSize(part: MessagePart): number {
  if (part.type.startsWith('text/') || part.type.startsWith('message/')) return part.size
  return Math.round((part.size * 76 * 3) / (78 * 4))
}
