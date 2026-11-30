// The conversation pane's pieces that need no React: member keys, threading ids and the card fold.
import type { ConversationMember, Envelope, MessageRef } from '@imapio/api/types'
import { rowKey } from '@/components/message-list/list-state'

/** Cards shown at first, and how many more "Show N earlier" adds. */
export const CARDS_SHOWN = 20
/** More collapsed cards than this in a row, between the first card and the last two,
 * fold into one "N more". */
export const MIDDLE_FOLD_AFTER = 4

/** A member's key: `rowKey(folder, uid)`. */
export function memberKey(member: { folder: string; uid: number }): string {
  return rowKey(member.folder, member.uid)
}

/** A Message-ID without its angle brackets, lower-cased, for comparing. */
export function normalizeId(id: string | undefined): string {
  return (id ?? '').trim().replace(/^<|>$/g, '').trim().toLowerCase()
}

/** The last id of a References header. */
export function lastReference(references: string | undefined): string {
  if (!references) return ''
  const ids = references.match(/<[^>]*>/g)
  if (ids && ids.length > 0) return normalizeId(ids[ids.length - 1])
  const words = references.trim().split(/\s+/)
  return normalizeId(words[words.length - 1])
}

/** The open conversation: its members, which cards are expanded, which members it has
 * shown before (a refetch expands only new ones by the opening rule), how many of the
 * newest show, and the collapsed cards "N more" revealed. `key` is the message it was
 * opened for; `source` is where the members came from (`row`: only the anchor, from the
 * list's row). */
export interface OpenConversation {
  key: string
  source: 'row' | 'cache' | 'server'
  members: ConversationMember[]
  expanded: ReadonlySet<string>
  known: ReadonlySet<string>
  shown: number
  revealed: ReadonlySet<string>
}

/** The conversation as far as the list's row knows it: the anchor alone. Its flags aren't
 * known here, so it counts as read until the members arrive. */
export function rowConversation(key: string, anchor: MessageRef, envelope: Envelope): OpenConversation {
  const member: ConversationMember = {
    ...anchor,
    envelope,
    flags: ['\\Seen'],
    snippet: '',
    hasAttachments: false,
    messageId: '',
    inReplyTo: '',
  }
  const only = new Set([memberKey(member)])
  return { key, source: 'row', members: [member], expanded: only, known: only, shown: CARDS_SHOWN, revealed: new Set<string>() }
}

/** One entry of the card list: a card, or a run of collapsed cards folded into "N more". */
export type CardSlot = { kind: 'card'; member: ConversationMember } | { kind: 'fold'; members: ConversationMember[] }

/** The shown cards with each run of more than 4 collapsed (and not revealed) cards between
 * the first card and the last two folded into one slot. */
export function foldMiddle(
  visible: ConversationMember[],
  expanded: ReadonlySet<string>,
  revealed: ReadonlySet<string>,
): CardSlot[] {
  const slots: CardSlot[] = []
  let run: ConversationMember[] = []
  const flush = () => {
    if (run.length > MIDDLE_FOLD_AFTER) slots.push({ kind: 'fold', members: run })
    else for (const member of run) slots.push({ kind: 'card', member })
    run = []
  }
  visible.forEach((member, index) => {
    const key = memberKey(member)
    const middle = index > 0 && index < visible.length - 2
    if (middle && !expanded.has(key) && !revealed.has(key)) {
      run.push(member)
      return
    }
    flush()
    slots.push({ kind: 'card', member })
  })
  flush()
  return slots
}

/** A conversation move from the pane, kept only in its bottom message's Undo. */
export interface ConversationMove {
  sourceFolder: string
  destFolder: string
  /** A Spam: Undo also removes `$Junk` from what it moves back. */
  spam: boolean
  /** Each member moved: its UID in the source folder, and the new one in `destFolder`. */
  moves: { uid: number; newUid: number; destUidValidity?: number }[]
}
