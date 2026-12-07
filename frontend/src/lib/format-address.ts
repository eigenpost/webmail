/**
 * Formatting helpers for `EnvelopeAddress` (`@eigenpost/api/types`), the backend's parsed
 * `{name, mailbox, host, email}` shape for one From/To/Cc entry. `name` is the RFC 5322
 * display-name and, like Subject, may still be RFC 2047 encoded-word (the server doesn't
 * decode it) — every helper here decodes it before returning, matching how `message-view.tsx`
 * already decodes Subject via `decodeEncodedWords`. `formatInitials` is the one exception:
 * a generic display-name -> avatar-initials helper, not tied to `EnvelopeAddress`, kept here
 * anyway since it's still "formatting a name for display" and every call site already imports
 * from this file.
 */

import { decodeEncodedWords } from '@/lib/mime'
import type { EnvelopeAddress } from '@eigenpost/api/types'

/** The human-facing label for one address: its decoded display name, or the bare email if it had none. */
export function formatAddressName(addr: EnvelopeAddress): string {
  return addr.name ? decodeEncodedWords(addr.name) : addr.email
}

/** "Name <email>" when a name is present (and distinct from the email), else just the email — the form a From/To header line renders one address as. */
export function formatAddressWithEmail(addr: EnvelopeAddress): string {
  const name = addr.name ? decodeEncodedWords(addr.name) : ''
  if (!name || name === addr.email) return addr.email
  return `${name} <${addr.email}>`
}

/** Joins a list of addresses into one comma-separated header-line string (From/To/Cc). */
export function formatAddressListWithEmail(addrs: EnvelopeAddress[]): string {
  return addrs.map(formatAddressWithEmail).join(', ')
}

/** 1-2 uppercase initials for an avatar fallback, from any display-name-shaped string
 * (not `EnvelopeAddress`-specific — also used for account display names, which have no
 * structured address of their own). Two initials from the first two words when there
 * are at least two; otherwise the first two characters of the single word/string. */
export function formatInitials(displayName: string): string {
  const words = displayName.trim().split(/\s+/).filter(Boolean)
  if (words.length >= 2) return (words[0]![0]! + words[1]![0]!).toUpperCase()
  return displayName.slice(0, 2).toUpperCase()
}

/** The name an account goes by, from its address's local part ("alice.smith@example.com" ->
 * "Alice Smith"): the account menu's avatar, and the avatar of the person's own messages. */
export function accountName(email: string): string {
  const localPart = email.split('@')[0] ?? email
  const words = localPart.split(/[._-]+/).filter(Boolean)
  if (words.length === 0) return email
  return words.map((word) => word[0]!.toUpperCase() + word.slice(1)).join(' ')
}
