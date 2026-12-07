import type { Dispatch, RefObject } from 'react'
import type { useUndoKey, NotifyInput } from '@eigenpost/ui/lib/notify'
import type { useT } from '@/i18n'
import { ApiError, BULK_ACTION_MAX_TARGETS, bulkMessageAction, isUidValidityChanged, isUidValidityChangedResult } from '@/lib/api'
import type { BulkTarget, MessageRef } from '@eigenpost/api/types'
import type { AfterMove } from '@/lib/preferences'
import {
  buildBulkRequest,
  clearJunkKeyword,
  describeActionError,
  describeBulkFailures,
  describeMessagesMoved,
  describeMuteFailures,
  describeMove,
  isMoveKind,
} from './helpers'
import {
  displayMessage,
  keyOf,
  nextAfterRemoval,
  rowKey,
  type ConversationInfo,
  type ListEvent,
  type ListRow,
  type ListState,
} from './list-state'
import type { BulkActionKind, MessageListProps, MoveKind } from './types'
import { MUTED } from '@/lib/keywords'

/** The generation of the folder list and of the search results when an action started. */
export interface Generations {
  list: number
  search: number
}

/** A row of the folder list that is a conversation. */
export type ConversationListRow = ListRow & { conversation: ConversationInfo }

export function isConversationRow(row: ListRow | undefined): row is ConversationListRow {
  return row?.conversation !== undefined
}

/** A conversation move made from the list, kept only in its bottom message's Undo: each
 * restorable row and where each of its moved members went. */
export interface ConversationUndo {
  generation: number
  sourceFolder: string
  destFolder: string
  /** A Spam: Undo also removes `$Junk` from what it moves back. */
  spam: boolean
  rows: { row: ConversationListRow; moves: { member: MessageRef; newUid: number; destUidValidity?: number }[] }[]
}

/** Undo's target no longer exists where it was moved to (removed, or the destination's
 * numbering changed), so retrying cannot succeed. */
export function isUndoTargetGone(err: unknown): boolean {
  return (err instanceof ApiError && err.code === 'not_found') || isUidValidityChanged(err)
}

/** Actions on conversation rows: they act on the rows' members, through the bulk route. */
export function conversationActions({
  accountId,
  folder,
  specialFolders,
  list,
  latest,
  listDispatch,
  listGeneration,
  afterMove,
  undoSeconds,
  undoKey,
  t,
  report,
  setBulkPending,
  clearSelections,
  currentGenerations,
  reloadStale,
  reloadList,
  handleActionError,
  onMessageRemoved,
  onFoldersChanged,
  onReadStateChanged,
}: {
  accountId: string
  folder: string | null
  specialFolders: MessageListProps['specialFolders']
  list: ListState
  latest: RefObject<{ list: ListState; selectedKey: string | null }>
  listDispatch: Dispatch<ListEvent>
  listGeneration: RefObject<number>
  afterMove: AfterMove
  undoSeconds: number
  undoKey: ReturnType<typeof useUndoKey>
  t: ReturnType<typeof useT>
  report: (input: NotifyInput) => void
  setBulkPending: (pending: boolean) => void
  clearSelections: () => void
  currentGenerations: () => Generations
  reloadStale: (gens: Generations, fromSearch: boolean, rowFolders: string[]) => void
  reloadList: () => void
  handleActionError: (
    err: unknown,
    gens: Generations,
    fromSearch: boolean,
    rowFolder: string,
    startedAt: number,
    retry?: () => void,
  ) => void
  onMessageRemoved: MessageListProps['onMessageRemoved']
  onFoldersChanged: MessageListProps['onFoldersChanged']
  onReadStateChanged: MessageListProps['onReadStateChanged']
}) {
  /** The conversation row `rowFolder:uid` names in the folder list, if it is one. */
  function conversationRowOf(rowFolder: string, uid: number, isSearchRow: boolean): ConversationListRow | null {
    if (isSearchRow) return null
    const key = rowKey(rowFolder, uid)
    const row = list.rows.find((candidate) => keyOf(candidate) === key)
    return isConversationRow(row) ? row : null
  }

  /** The members an action on `row` touches : a move or delete takes the members in the folder read, leaving the
   * person's copies in Sent; read state and flags take every member. */
  function conversationTargets(row: ConversationListRow, kind: BulkActionKind): MessageRef[] {
    const moves = isMoveKind(kind)
    return row.conversation.members.filter((member) => !moves || member.folder === row.folder)
  }

  /** Runs `kind` on the members of `rows` through the bulk route, then updates the list:
   * rows whose members all moved leave it (with one Undo for them), flag changes mark
   * the rows. `moveKind` names a single row's move for its bottom message. */
  async function runConversationAction(
    kind: BulkActionKind,
    rows: ConversationListRow[],
    options: { destFolder?: string; moveKind?: MoveKind; fromSelection?: boolean } = {},
  ): Promise<void> {
    const moves = isMoveKind(kind)
    const targets: BulkTarget[] = rows.flatMap((row) => conversationTargets(row, kind))
    if (targets.length === 0) return
    const startedAt = Date.now()
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      report({ tone: 'danger', text: t('list.notices.maxMessages', { count: BULK_ACTION_MAX_TARGETS }), startedAt })
      return
    }
    setBulkPending(true)
    const gens = currentGenerations()
    const undoable = moves ? undoKey?.startUndoable() : undefined
    // Delete has no destination of its own (the server resolves Trash); Undo needs it.
    const destFolder = kind === 'delete' ? (options.destFolder ?? specialFolders?.trash ?? undefined) : options.destFolder
    try {
      const { results } = await bulkMessageAction(accountId, buildBulkRequest(kind, targets, options.destFolder))
      const succeeded = results.filter((r) => r.error === null)
      const failed = results.filter((r) => r.error !== null)
      const staleTargets = failed.filter(isUidValidityChangedResult)
      if (staleTargets.length > 0) {
        reloadStale(
          gens,
          false,
          staleTargets.map((r) => r.folder),
        )
      }
      const done = new Map(succeeded.map((r) => [rowKey(r.folder, r.uid), r] as const))
      let undo: ConversationUndo | null = null
      if (moves) {
        const movedRows = rows.filter((row) =>
          conversationTargets(row, kind).every((member) => done.has(rowKey(member.folder, member.uid))),
        )
        // Read after the await: the rows and the open message as they are now.
        const now = latest.current
        const movedKeys = new Set(movedRows.map(keyOf))
        const openKey = now.selectedKey
        const openRow =
          openKey === null
            ? undefined
            : movedRows.find(
                (row) =>
                  keyOf(row) === openKey ||
                  row.conversation.members.some((member) => rowKey(member.folder, member.uid) === openKey),
              )
        const next = openRow ? nextAfterRemoval(now.list.rows, movedKeys, keyOf(openRow), afterMove) : null
        if (movedKeys.size > 0) listDispatch({ type: 'moved', keys: [...movedKeys] })
        // A conversation only partly moved keeps a row for what is left: load it again.
        if (movedRows.length < rows.length && succeeded.length > 0) reloadList()
        if (openRow) onMessageRemoved?.(next ? { ...next, message: displayMessage(now.list.previews, next) } : null)
        if (destFolder !== undefined && folder !== null) {
          const restorable = movedRows.flatMap((row) => {
            const rowMoves = conversationTargets(row, kind).map((member) => {
              const result = done.get(rowKey(member.folder, member.uid))
              const newUid = result?.newUid ?? null
              return newUid === null ? null : { member, newUid, destUidValidity: result?.uidValidity }
            })
            return rowMoves.every((move) => move !== null) ? [{ row, moves: rowMoves.filter((m) => m !== null) }] : []
          })
          if (restorable.length > 0) {
            undo = { generation: gens.list, sourceFolder: folder, destFolder, spam: kind === 'spam', rows: restorable }
          }
        }
      } else if (succeeded.length > 0) {
        const change =
          kind === 'mark_read'
            ? { unread: false }
            : kind === 'mark_unread'
              ? { unread: true }
              : { flagged: kind === 'flag' }
        listDispatch({ type: 'conversationFlags', keys: [...done.keys()], ...change })
        if (kind === 'mark_read' || kind === 'mark_unread') {
          succeeded.forEach((r) => onReadStateChanged?.(r.folder, r.uid, kind === 'mark_read'))
        }
      }
      const undoNow = undoable?.undoRequested ?? false
      const action = undo === null ? undefined : conversationUndoAction(undo)
      if (failed.length > 0) {
        report({ tone: 'danger', text: describeBulkFailures(kind, failed.length), startedAt, action, runNow: undoNow })
      } else if (moves && succeeded.length > 0) {
        report({
          tone: 'neutral',
          text:
            options.moveKind !== undefined && rows.length === 1
              ? describeMove(options.moveKind, destFolder ?? '')
              : kind === 'spam' || kind === 'not_spam'
                ? describeMove(kind, destFolder ?? '')
                : describeMessagesMoved(kind === 'move' ? 'bulk_moved' : 'bulk_deleted', succeeded.length, 0),
          startedAt,
          action,
          duration: undoSeconds * 1000,
          runNow: undoNow,
        })
      }
      if (options.fromSelection && failed.length === 0) clearSelections()
      if (succeeded.length > 0) onFoldersChanged?.()
    } catch (err) {
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) {
        reloadStale(
          gens,
          false,
          targets.map((t) => t.folder),
        )
      }
    } finally {
      undoable?.done()
      setBulkPending(false)
    }
  }

  /** Mute or Unmute `rows`: `$Muted` on every member, Sent included, so other mail apps and
   * the server's check for new mail see the same. The rows change at once; a failure puts back
   * what the server still holds and says so. Success says so with an Undo, unless this is that
   * Undo. */
  async function runConversationMute(
    rows: ConversationListRow[],
    mute: boolean,
    options: { fromSelection?: boolean; undoing?: boolean } = {},
  ): Promise<void> {
    const targets: BulkTarget[] = rows.flatMap((row) => row.conversation.members)
    if (targets.length === 0) return
    const startedAt = Date.now()
    if (targets.length > BULK_ACTION_MAX_TARGETS) {
      report({ tone: 'danger', text: t('list.notices.maxMessages', { count: BULK_ACTION_MAX_TARGETS }), startedAt })
      return
    }
    const before = rows.map((row) => ({ keys: [keyOf(row)], muted: row.conversation.muted }))
    listDispatch({ type: 'conversationFlags', keys: rows.map(keyOf), muted: mute })
    const gens = currentGenerations()
    try {
      const { results } = await bulkMessageAction(accountId, {
        action: 'set_flags',
        targets,
        add: mute ? [MUTED] : [],
        remove: mute ? [] : [MUTED],
      })
      const failed = results.filter((r) => r.error !== null)
      const staleTargets = failed.filter(isUidValidityChangedResult)
      if (staleTargets.length > 0) {
        reloadStale(
          gens,
          false,
          staleTargets.map((r) => r.folder),
        )
      }
      if (failed.length > 0) {
        const done = new Set(results.filter((r) => r.error === null).map((r) => rowKey(r.folder, r.uid)))
        // A conversation is muted while any member is: a Mute that reached one member stands,
        // an Unmute that missed one does not.
        for (const row of rows) {
          const reached = row.conversation.members.map((member) => done.has(rowKey(member.folder, member.uid)))
          const muted = mute ? reached.some(Boolean) || row.conversation.muted : !reached.every(Boolean)
          listDispatch({ type: 'conversationFlags', keys: [keyOf(row)], muted })
        }
        report({ tone: 'danger', text: describeMuteFailures(mute, failed.length), startedAt })
        return
      }
      if (options.fromSelection) clearSelections()
      if (!options.undoing) {
        // Undo works on the rows as they are now, muted or not.
        const changed = rows.map((row) => ({ ...row, conversation: { ...row.conversation, muted: mute } }))
        report({
          tone: 'neutral',
          text: mute ? t('list.notices.muted') : t('list.notices.unmuted'),
          startedAt,
          action: { label: t('notices.undo'), onAction: () => runConversationMute(changed, !mute, { undoing: true }) },
          duration: undoSeconds * 1000,
        })
      }
    } catch (err) {
      for (const previous of before) listDispatch({ type: 'conversationFlags', ...previous })
      report({ tone: 'danger', text: describeActionError(err), startedAt })
      if (isUidValidityChanged(err)) {
        reloadStale(
          gens,
          false,
          targets.map((target) => target.folder),
        )
      }
    }
  }

  function conversationUndoAction(undo: ConversationUndo): NotifyInput['action'] {
    return { label: t('notices.undo'), onAction: () => handleConversationUndo(undo) }
  }

  /** Moves exactly what a conversation move moved back to the folder it was read in,
   * and puts the rows back with their members' new UIDs; a list that reloaded meanwhile,
   * or a row not wholly restored, loads its first page again. */
  async function handleConversationUndo(undo: ConversationUndo): Promise<void> {
    const startedAt = Date.now()
    const targets: BulkTarget[] = undo.rows.flatMap(({ moves }) =>
      moves.map((move) => ({ folder: undo.destFolder, uid: move.newUid, uidValidity: move.destUidValidity })),
    )
    try {
      const { results } = await bulkMessageAction(
        accountId,
        buildBulkRequest('move', targets, undo.sourceFolder),
      )
      const back = new Map(results.filter((r) => r.error === null).map((r) => [r.uid, r] as const))
      const failedCount = results.length - back.size
      const restored: ListRow[] = []
      let incomplete = false
      if (undo.spam) {
        clearJunkKeyword(
          accountId,
          [...back.values()].flatMap((r) =>
            r.newUid == null ? [] : [{ folder: undo.sourceFolder, uid: r.newUid, uidValidity: r.uidValidity }],
          ),
        )
      }
      for (const { row, moves } of undo.rows) {
        const refs = new Map<string, MessageRef>()
        for (const move of moves) {
          const result = back.get(move.newUid)
          if (result?.newUid == null) break
          refs.set(rowKey(move.member.folder, move.member.uid), {
            folder: undo.sourceFolder,
            uid: result.newUid,
            uidValidity: result.uidValidity ?? move.member.uidValidity,
          })
        }
        if (refs.size < moves.length) {
          incomplete = true
          continue
        }
        const latestRef = refs.get(keyOf(row))
        restored.push({
          ...row,
          message: { ...row.message, uid: latestRef?.uid ?? row.message.uid },
          uidValidity: latestRef?.uidValidity ?? row.uidValidity,
          conversation: {
            ...row.conversation,
            members: row.conversation.members.map((member) => refs.get(rowKey(member.folder, member.uid)) ?? member),
          },
        })
      }
      if (!incomplete && undo.generation === listGeneration.current) {
        listDispatch({ type: 'liveNew', generation: undo.generation, rows: restored })
      } else {
        reloadList()
      }
      if (failedCount > 0) report({ tone: 'danger', text: t('list.notices.notRestored', { count: failedCount }), startedAt })
      onFoldersChanged?.()
    } catch (err) {
      const retry = isUndoTargetGone(err) ? undefined : () => handleConversationUndo(undo)
      handleActionError(err, currentGenerations(), false, undo.destFolder, startedAt, retry)
    }
  }

  return { conversationRowOf, runConversationAction, runConversationMute }
}
