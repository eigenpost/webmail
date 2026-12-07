// The conversation pane's pieces that need no React: member keys, threading ids and the fold of
// earlier messages.
import type { ConversationMember, Envelope, MessageRef } from '@eigenpost/api/types'
import { rowKey } from '@/components/message-list/list-state'

/** Past this many messages, the folded ones between the second and the last fold into one
 * "N earlier messages" line. */
export const FOLD_PAST = 4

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

/** A message the pane shows: a conversation's member, or a message read alone, whose
 * folder's UIDVALIDITY and envelope may not be known yet. */
export type ShownMember = Omit<ConversationMember, 'uidValidity' | 'envelope'> & { uidValidity?: number; envelope?: Envelope }

/** The open conversation: its members (oldest first, as the server sends them), which are
 * open, which members it has shown before (a refetch opens only new ones by the opening rule),
 * and the folded ones "N earlier messages" revealed. `key` is the message it was opened for;
 * `source` is where the members came from (`row`: only the anchor, from the list's row). */
export interface OpenConversation {
  key: string
  source: 'row' | 'cache' | 'server'
  members: ConversationMember[]
  expanded: ReadonlySet<string>
  known: ReadonlySet<string>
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
  return { key, source: 'row', members: [member], expanded: only, known: only, revealed: new Set<string>() }
}

/** One line of the pane: a message, or a run of folded messages as "N earlier messages". */
export type MessageSlot = { kind: 'message'; member: ShownMember } | { kind: 'fold'; members: ShownMember[] }

/** The messages newest first, with each run of two or more folded (and not revealed) messages
 * between the second and the last folded into one slot, once there are more than four. */
export function foldEarlier(
  newestFirst: ShownMember[],
  expanded: ReadonlySet<string>,
  revealed: ReadonlySet<string>,
): MessageSlot[] {
  const slots: MessageSlot[] = []
  let run: ShownMember[] = []
  const flush = () => {
    if (run.length > 1) slots.push({ kind: 'fold', members: run })
    else for (const member of run) slots.push({ kind: 'message', member })
    run = []
  }
  const folds = newestFirst.length > FOLD_PAST
  newestFirst.forEach((member, index) => {
    const key = memberKey(member)
    const middle = folds && index > 1 && index < newestFirst.length - 1
    if (middle && !expanded.has(key) && !revealed.has(key)) {
      run.push(member)
      return
    }
    flush()
    slots.push({ kind: 'message', member })
  })
  flush()
  return slots
}

/** A conversation move from the pane, kept only in its bottom message's Undo. */
export interface ConversationMove {
  /** One message of the conversation moved alone: Undo brings it back into the conversation. */
  single: boolean
  sourceFolder: string
  destFolder: string
  /** A Spam: Undo also removes `$Junk` from what it moves back. */
  spam: boolean
  /** Each member moved: its UID in the source folder, and the new one in `destFolder`. */
  moves: { uid: number; newUid: number; destUidValidity?: number }[]
}
