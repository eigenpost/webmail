/**
 * Reply and forward rules: who a
 * reply goes to, the Re:/Fwd: subject, the attribution line, the thread headers and the
 * forward header block. Pure functions over the structure's headers, which arrive
 * RFC 2047 decoded.
 */

import type { MessageStructureHeaders } from '@eigenpost/api/types'
import { type Clock, timeOptions } from '@eigenpost/i18n/format-date'
import { t, type TranslationKey } from '@/i18n'

/** One mailbox from an address header. `name` is empty when the header had none. */
export interface Address {
  name: string
  email: string
}

export type ReplyMode = 'reply' | 'replyAll'

/** The headers these rules read; `MessageStructureHeaders` satisfies it. */
export type ReplyOriginal = Pick<
  MessageStructureHeaders,
  'from' | 'to' | 'cc' | 'replyTo' | 'subject' | 'date' | 'messageId' | 'references'
>

// ---------------------------------------------------------------------------
// Address lists

interface Segment {
  /** The segment's text with quotes and escapes kept, comments removed. */
  text: string
  /** Text of the segment's comments, in order. */
  comments: string[]
}

/**
 * Splits an address list at top-level commas, outside quotes, angle brackets and
 * comments. A group ("Team: a@x, b@x;") yields its members; its name is dropped.
 */
function splitSegments(header: string): Segment[] {
  const segments: Segment[] = []
  let text = ''
  let comment = ''
  let comments: string[] = []
  let inQuote = false
  let angle = 0
  let paren = 0

  const flush = () => {
    segments.push({ text, comments })
    text = ''
    comments = []
  }

  for (let i = 0; i < header.length; i++) {
    const ch = header[i]!
    if (paren > 0) {
      if (ch === '\\' && i + 1 < header.length) {
        comment += header[++i]
      } else if (ch === '(') {
        paren++
        comment += ch
      } else if (ch === ')') {
        paren--
        if (paren === 0) {
          comments.push(comment.trim())
          comment = ''
          text += ' '
        } else {
          comment += ch
        }
      } else {
        comment += ch
      }
      continue
    }
    if (inQuote) {
      text += ch
      if (ch === '\\' && i + 1 < header.length) text += header[++i]
      else if (ch === '"') inQuote = false
      continue
    }
    if (ch === '"') {
      inQuote = true
      text += ch
    } else if (ch === '(') {
      paren = 1
    } else if (ch === '<') {
      angle++
      text += ch
    } else if (ch === '>') {
      if (angle > 0) angle--
      text += ch
    } else if (angle === 0 && ch === ',') {
      flush()
    } else if (angle === 0 && ch === ':') {
      // Group start: what came before is the group's name.
      text = ''
      comments = []
    } else if (angle === 0 && ch === ';') {
      flush()
    } else {
      text += ch
    }
  }
  flush()
  return segments
}

/** Removes the surrounding quotes and backslash escapes of a display name. */
function unquote(name: string): string {
  let out = ''
  for (let i = 0; i < name.length; i++) {
    const ch = name[i]!
    if (ch === '\\' && i + 1 < name.length) out += name[++i]
    else if (ch !== '"') out += ch
  }
  return out.replace(/\s+/g, ' ').trim()
}

function segmentAddress(segment: Segment): Address | null {
  const angled = /<([^<>]*)>/.exec(segment.text)
  if (angled !== null) {
    const email = angled[1]!.trim()
    if (!email.includes('@')) return null
    const before = unquote(segment.text.slice(0, angled.index))
    return { name: before || (segment.comments[0] ?? ''), email }
  }
  const email = segment.text.trim()
  if (!email.includes('@') || /\s/.test(email)) return null
  return { name: segment.comments[0] ?? '', email: unquote(email) }
}

/**
 * The mailboxes of an RFC 5322 address list (From, To, Cc, Reply-To). Quoted names may
 * contain commas; a group contributes its members. The structure's headers are already decoded,
 * so an encoded name with a comma arrives unquoted ("Doe, Alice <alice@example.com>"):
 * a piece with no address is joined to the next one instead of dropped.
 */
export function parseAddressList(header: string | undefined): Address[] {
  if (header === undefined) return []
  const out: Address[] = []
  let carry: Segment | null = null
  for (const segment of splitSegments(header)) {
    const merged: Segment =
      carry === null
        ? segment
        : { text: `${carry.text},${segment.text}`, comments: [...carry.comments, ...segment.comments] }
    if (merged.text.trim() === '' && merged.comments.length === 0) {
      carry = null
      continue
    }
    const address = segmentAddress(merged)
    if (address !== null) {
      out.push(address)
      carry = null
    } else {
      carry = /[<>@]/.test(merged.text) ? null : merged
    }
  }
  return out
}

/** "Name <email>", quoting the name when it holds RFC 5322 specials; bare email without a name. */
export function formatAddress(address: Address): string {
  const name = address.name.trim()
  if (name === '' || name.toLowerCase() === address.email.toLowerCase()) return address.email
  const quoted = /[()<>[\]:;@\\,."]/.test(name) ? `"${name.replace(/(["\\])/g, '\\$1')}"` : name
  return `${quoted} <${address.email}>`
}

/** Comma-separated header value for a list of addresses. */
export function formatAddressList(addresses: Address[]): string {
  return addresses.map(formatAddress).join(', ')
}

// ---------------------------------------------------------------------------
// Recipients

const key = (address: Address) => address.email.trim().toLowerCase()

function dedupe(addresses: Address[], exclude: Set<string>): Address[] {
  const seen = new Set(exclude)
  const out: Address[] = []
  for (const address of addresses) {
    const k = key(address)
    if (seen.has(k)) continue
    seen.add(k)
    out.push(address)
  }
  return out
}

/**
 * To and Cc for Reply or Reply All. Reply goes to every Reply-To address,
 * else From; a reply to the user's own mail (From is one of `ownAddresses`) goes to the
 * original To. Reply All adds the original To + Cc (only Cc for the user's own mail) as
 * Cc. Own addresses never appear, and nobody appears twice (case-insensitive), except
 * that a reply whose only recipient is the user goes to the user.
 */
export function replyRecipients(
  original: ReplyOriginal,
  mode: ReplyMode,
  ownAddresses: string[],
): { to: Address[]; cc: Address[] } {
  const own = new Set(ownAddresses.map((address) => address.trim().toLowerCase()))
  const from = parseAddressList(original.from)
  const fromOwn = from.some((address) => own.has(key(address)))
  const replyTo = parseAddressList(original.replyTo)
  const originalTo = parseAddressList(original.to)
  const originalCc = parseAddressList(original.cc)

  const base = fromOwn ? originalTo : replyTo.length > 0 ? replyTo : from
  let to = dedupe(base, own)
  if (to.length === 0 && base.length > 0) to = [base[0]!]
  if (mode === 'reply') return { to, cc: [] }

  const exclude = new Set([...own, ...to.map(key)])
  const cc = dedupe(fromOwn ? originalCc : [...originalTo, ...originalCc], exclude)
  return { to, cc }
}

// ---------------------------------------------------------------------------
// Subjects (docs/api/compose-and-drafts.md#test-vectors-reply-and-forward)

// A prefix: the word, an optional bracketed counter ("Re[2]"), the colon.
const prefix = (words: string) => new RegExp(`^(?:${words})\\s*(?:\\[\\d+\\])?\\s*:`, 'i')
const replyPrefix = prefix('re|aw|sv|vs|antw|rif|r')
const forwardPrefix = prefix('fwd|fw|wg')

/** "Re: x", unless x already starts with a reply prefix in any of the common languages. */
export function replySubject(subject: string | undefined): string {
  const trimmed = (subject ?? '').trim()
  return replyPrefix.test(trimmed) ? trimmed : `Re: ${trimmed}`
}

/** "Fwd: x", unless x already starts with a forward prefix; "Re: x" becomes "Fwd: Re: x". */
export function forwardSubject(subject: string | undefined): string {
  const trimmed = (subject ?? '').trim()
  return forwardPrefix.test(trimmed) ? trimmed : `Fwd: ${trimmed}`
}

// ---------------------------------------------------------------------------
// Quoting

/** The sender's display name, else address, else the header as written. */
function senderName(fromHeader: string | undefined): string {
  const first = parseAddressList(fromHeader)[0]
  if (first !== undefined) return first.name || first.email
  return fromHeader?.trim() || t('compose.reply.unknownSender')
}

/** A Date header as a time, or null when it can't be read. Comments ("(UTC)") are dropped. */
function parseDateHeader(dateHeader: string | undefined): Date | null {
  if (dateHeader === undefined) return null
  const cleaned = dateHeader.replace(/\([^)]*\)/g, ' ').trim()
  if (cleaned === '') return null
  const time = Date.parse(cleaned)
  return Number.isNaN(time) ? null : new Date(time)
}

/** "On {date}, {name} wrote:", or "{name} wrote:" when the date can't be read, in the sender's
 * language: it is written into the outgoing mail. */
export function attributionLine(
  dateHeader: string | undefined,
  fromHeader: string | undefined,
  locale: string | undefined,
  timeZone: string | undefined,
  clock?: Clock,
): string {
  const name = senderName(fromHeader)
  const date = parseDateHeader(dateHeader)
  if (date === null) return t('compose.reply.attributionNoDate', { name })
  // With no clock the locale's own medium date + short time stands. With a clock the time
  // uses the same options as every other time (format-date.ts), so 12h never pads the hour.
  const formatted = clock
    ? `${new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeZone }).format(date)}, ${new Intl.DateTimeFormat(locale, { ...timeOptions(locale, clock), timeZone }).format(date)}`
    : new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone }).format(date)
  return t('compose.reply.attribution', { date: formatted, name })
}

/** The header lines that open a forwarded message, in the sender's language; absent headers are
 * left out. */
export function forwardHeaderBlock(original: ReplyOriginal): string {
  const lines = [t('compose.forward.header')]
  const add = (key: TranslationKey, value: string | undefined) => {
    const trimmed = value?.trim()
    if (trimmed) lines.push(t(key, { value: trimmed }))
  }
  add('compose.forward.from', original.from)
  add('compose.forward.date', original.date)
  add('compose.forward.subject', original.subject)
  add('compose.forward.to', original.to)
  add('compose.forward.cc', original.cc)
  return lines.join('\n')
}

// ---------------------------------------------------------------------------
// Thread headers (References vectors in docs/api/compose-and-drafts.md#test-vectors-reply-and-forward)

const messageIdPattern = /<[^<>\s@]+@[^<>\s]+>/g
const MAX_REFERENCES = 11

/** The first message-id in a header value; a bare "local@domain" is bracketed. */
function firstMessageId(value: string | undefined): string | undefined {
  if (value === undefined) return undefined
  const match = value.match(messageIdPattern)
  if (match !== null) return match[0]
  const bare = value.trim()
  return /^[^<>\s@]+@[^<>\s]+$/.test(bare) ? `<${bare}>` : undefined
}

/**
 * In-Reply-To and References for a reply or forward: the original's References
 * followed by its Message-Id, keeping the first and the last 10 when there are more than
 * 11. Both undefined when the original has no usable Message-Id.
 */
export function conversationReferences(original: ReplyOriginal): { inReplyTo?: string; references?: string[] } {
  const messageId = firstMessageId(original.messageId)
  if (messageId === undefined) return {}
  const earlier = (original.references?.match(messageIdPattern) ?? []).filter((id) => id !== messageId)
  const all = [...earlier, messageId]
  const references = all.length > MAX_REFERENCES ? [all[0]!, ...all.slice(-(MAX_REFERENCES - 1))] : all
  return { inReplyTo: messageId, references }
}
