import type { Dispatch, RefObject } from 'react'
import type { NotifyInput, useUndoKey } from '@eigenpost/ui/lib/notify'
import type { useT } from '@/i18n'
import { isUidValidityChanged, moveMessage, permanentlyDeleteMessage, setMessageFlags } from '@/lib/api'
import type { BulkTarget, MessageSummary } from '@eigenpost/api/types'
import type { ConfirmDelete } from '@/lib/preferences'
import { isUndoTargetGone, type conversationActions, type Generations } from './conversation-actions'
import { clearJunkKeyword, markOneSpam } from './helpers'
import { rowKey, type ListEvent, type ListRow, type ListState } from './list-state'
import type { MessageListProps, MoveKind, PendingBulkUndo, PendingUndo } from './types'

/** A single row's move to Trash waiting on "Delete message?". */
export interface PendingDelete {
  message: MessageSummary
  messageFolder: string
  isSearchRow: boolean
  /** Trash, which may have been made a moment ago and not be in the folder list yet. */
  destFolder: string
}

/** A row in Trash waiting on its permanent delete, which always asks: there's no Undo. */
export interface PendingPermanentDelete {
  message: MessageSummary
  messageFolder: string
  isSearchRow: boolean
}

type ConversationActions = ReturnType<typeof conversationActions>

interface RowActionDeps {
  accountId: string
  latest: RefObject<{ list: ListState; search: ListState; selectedKey: string | null; showingSearch: boolean }>
  listDispatch: Dispatch<ListEvent>
  searchDispatch: Dispatch<ListEvent>
  listGeneration: RefObject<number>
  searchGeneration: RefObject<number>
  confirmDelete: ConfirmDelete
  undoKey: ReturnType<typeof useUndoKey>
  t: ReturnType<typeof useT>
  report: (input: NotifyInput) => void
  pendingDelete: PendingDelete | null
  setPendingDelete: (pending: PendingDelete | null) => void
  pendingPermanentDelete: PendingPermanentDelete | null
  setPendingPermanentDelete: (pending: PendingPermanentDelete | null) => void
  currentGenerations: () => Generations
  dispatchTo: (isSearchRow: boolean) => (event: ListEvent) => void
  handleActionError: (
    err: unknown,
    gens: Generations,
    fromSearch: boolean,
    rowFolder: string,
    startedAt: number,
    retry?: () => void,
  ) => void
  ignoresReadState: (messageFolder: string) => boolean
  reloadList: () => void
  reloadSearch: () => void
  removeEverywhere: (from: ListState, key: string) => ListRow | null
  reportMoved: (undo: PendingUndo | PendingBulkUndo, startedAt: number, undoNow: boolean) => void
  uidValidityOf: (rowFolder: string, uid: number, isSearchRow: boolean) => number | undefined
  conversationRowOf: ConversationActions['conversationRowOf']
  runConversationAction: ConversationActions['runConversationAction']
  onMessageRemoved: MessageListProps['onMessageRemoved']
  onFoldersChanged: MessageListProps['onFoldersChanged']
  onReadStateChanged: MessageListProps['onReadStateChanged']
}

/** Actions on one row: read, flag, move and delete, and the Undo of a move. */
export function rowActions({
  accountId,
  latest,
  listDispatch,
  searchDispatch,
  listGeneration,
  searchGeneration,
  confirmDelete,
  undoKey,
  t,
  report,
  pendingDelete,
  setPendingDelete,
  pendingPermanentDelete,
  setPendingPermanentDelete,
  currentGenerations,
  dispatchTo,
  handleActionError,
  ignoresReadState,
  reloadList,
  reloadSearch,
  removeEverywhere,
  reportMoved,
  uidValidityOf,
  conversationRowOf,
  runConversationAction,
  onMessageRemoved,
  onFoldersChanged,
  onReadStateChanged,
}: RowActionDeps) {
  /** Toggles read/unread for `message`, which lives in `messageFolder` — the
   * currently-open `folder` prop for a normal row, or the result's own `folder` field
   * for a search-result row (`isSearchRow`), since those can differ. */
  async function handleToggleRead(
    message: MessageSummary,
    messageFolder: string,
    isSearchRow: boolean,
    // `React.SyntheticEvent`, not `React.MouseEvent`: any caller's event (a button's
    // click, a key) needs `stopPropagation`/`preventDefault`; the U shortcut and swipes
    // pass none.
    event?: React.SyntheticEvent,
  ) {
    if (ignoresReadState(messageFolder)) return
    event?.stopPropagation()
    event?.preventDefault()
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(conversationRow.conversation.unread ? 'mark_read' : 'mark_unread', [conversationRow])
    }
    const isUnread = !message.flags.includes('\\Seen')
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    try {
      if (isUnread) {
        await setMessageFlags(accountId, messageFolder, message.uid, ['\\Seen'], [], uidValidity)
      } else {
        await setMessageFlags(accountId, messageFolder, message.uid, [], ['\\Seen'], uidValidity)
      }
      dispatchTo(isSearchRow)({
        type: 'flagsSet',
        keys: [rowKey(messageFolder, message.uid)],
        add: isUnread ? ['\\Seen'] : [],
        remove: isUnread ? [] : ['\\Seen'],
      })
      // `isUnread` is the *pre*-toggle state, so the row is now the opposite — tell
      // `App.tsx` which way this went so it can keep its explicit-unread protection
      // set in sync with this row toggle too, not just `message-view.tsx`'s button.
      onReadStateChanged?.(messageFolder, message.uid, isUnread)
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Moves `message` (living in `messageFolder`) to `destFolder` — same
   * normal-row-vs-search-row distinction as `handleToggleRead` above. `event` is
   * optional: not every caller has a DOM event to stop. */
  async function handleMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    // Same reasoning as `handleToggleRead` above; the E # shortcuts and Delete key
    // pass none.
    event?: React.SyntheticEvent,
  ) {
    event?.stopPropagation()
    event?.preventDefault()
    const isSpam = kind === 'spam' || kind === 'not_spam'
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(isSpam ? kind : 'move', [conversationRow], { destFolder, moveKind: kind })
    }
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    const undoable = undoKey?.startUndoable()
    try {
      // Spam and Not spam go through the bulk route's own actions.
      const moved = isSpam
        ? await markOneSpam(accountId, messageFolder, message.uid, uidValidity, kind === 'spam')
        : await moveMessage(accountId, messageFolder, message.uid, destFolder, uidValidity)
      const key = rowKey(messageFolder, message.uid)
      // Read after the await: the rows and the open message as they are now. The next
      // row comes from the list the action started in, and opens in its own folder.
      const now = latest.current
      const next = removeEverywhere(isSearchRow ? now.search : now.list, key)
      if (key === now.selectedKey) {
        onMessageRemoved?.(next)
      }
      reportMoved(
        {
          type: 'single',
          message,
          kind,
          sourceFolder: messageFolder,
          destFolder,
          uidInDestFolder: moved.newUid,
          destUidValidity: moved.uidValidity,
          fromSearch: isSearchRow,
        },
        startedAt,
        undoable?.undoRequested ?? false,
      )
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    } finally {
      undoable?.done()
    }
  }

  /** A single row's move: a move to Trash asks first with confirm delete "always";
   * everything else goes straight to `handleMove`. */
  function requestMove(
    message: MessageSummary,
    messageFolder: string,
    destFolder: string,
    kind: MoveKind,
    isSearchRow: boolean,
    event?: React.SyntheticEvent,
  ): Promise<void> {
    if (kind === 'deleted' && confirmDelete === 'always') {
      event?.stopPropagation()
      event?.preventDefault()
      setPendingDelete({ message, messageFolder, isSearchRow, destFolder })
      return Promise.resolve()
    }
    return handleMove(message, messageFolder, destFolder, kind, isSearchRow, event)
  }

  function handleConfirmDelete() {
    const pending = pendingDelete
    setPendingDelete(null)
    if (!pending) return
    void handleMove(pending.message, pending.messageFolder, pending.destFolder, 'deleted', pending.isSearchRow)
  }

  async function handleConfirmPermanentDelete() {
    const pending = pendingPermanentDelete
    setPendingPermanentDelete(null)
    if (!pending) return
    const { message, messageFolder, isSearchRow } = pending
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    try {
      await permanentlyDeleteMessage(accountId, message.uid, uidValidity)
      const key = rowKey(messageFolder, message.uid)
      // Read after the await: the rows and the open message as they are now.
      const now = latest.current
      const next = removeEverywhere(isSearchRow ? now.search : now.list, key)
      if (key === now.selectedKey) {
        onMessageRemoved?.(next)
      }
      report({ tone: 'neutral', text: t('list.notices.deleted'), startedAt })
      onFoldersChanged?.()
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Flags or unflags `message` (a row swipe); no Undo, like the
   * read toggle. */
  async function handleToggleFlag(message: MessageSummary, messageFolder: string, isSearchRow: boolean) {
    const conversationRow = conversationRowOf(messageFolder, message.uid, isSearchRow)
    if (conversationRow) {
      return runConversationAction(conversationRow.conversation.flagged ? 'unflag' : 'flag', [conversationRow])
    }
    const isFlagged = message.flags.includes('\\Flagged')
    const uidValidity = uidValidityOf(messageFolder, message.uid, isSearchRow)
    const gens = currentGenerations()
    const startedAt = Date.now()
    const add = isFlagged ? [] : ['\\Flagged']
    const remove = isFlagged ? ['\\Flagged'] : []
    try {
      await setMessageFlags(accountId, messageFolder, message.uid, add, remove, uidValidity)
      dispatchTo(isSearchRow)({ type: 'flagsSet', keys: [rowKey(messageFolder, message.uid)], add, remove })
    } catch (err) {
      handleActionError(err, gens, isSearchRow, messageFolder, startedAt)
    }
  }

  /** Moves `undo`'s message back. Runs from its message's Undo (or a failed Undo's
   * Retry), so it can only run while that message shows. */
  async function handleUndo(undo: PendingUndo): Promise<void> {
    // uidInDestFolder is required: without a UID the server actually confirmed for
    // this message in destFolder, there is no reliable target to move back — moving
    // undo.message.uid would address whatever message now holds that UID number.
    if (undo.uidInDestFolder === null) return
    const gens = currentGenerations()
    const generation = undo.fromSearch ? gens.search : gens.list
    const startedAt = Date.now()
    try {
      const restored = await moveMessage(
        accountId,
        undo.destFolder,
        undo.uidInDestFolder,
        undo.sourceFolder,
        undo.destUidValidity,
      )
      // The restored message gets yet another new UID back in `sourceFolder` (moving
      // it back is still a move) — reflect that rather than resurrecting the stale
      // pre-move UID, which would desync this row from what's really in the mailbox.
      const restoredMessage = restored.newUid !== null ? { ...undo.message, uid: restored.newUid } : undo.message
      if (undo.kind === 'spam' && restored.newUid !== null) {
        clearJunkKeyword(accountId, [
          { folder: undo.sourceFolder, uid: restored.newUid, uidValidity: restored.uidValidity },
        ])
      }
      // The list reloaded meanwhile: its page may predate the move, so load it again.
      if (generation !== (undo.fromSearch ? searchGeneration.current : listGeneration.current)) {
        if (undo.fromSearch) reloadSearch()
        else reloadList()
        onFoldersChanged?.()
        return
      }
      dispatchTo(undo.fromSearch)({
        type: 'liveNew',
        generation,
        rows: [{ folder: undo.sourceFolder, message: restoredMessage, uidValidity: restored.uidValidity }],
      })
      onFoldersChanged?.()
    } catch (err) {
      // Retry only while the message can still be at `uidInDestFolder`.
      const retry = isUndoTargetGone(err) ? undefined : () => handleUndo(undo)
      handleActionError(err, gens, undo.fromSearch, undo.destFolder, startedAt, retry)
    }
  }

  /** Undo for a bulk move/delete — moves every restorable item back to
   * its own `sourceFolder` in parallel, then puts each restored message back into the
   * list(s) it was removed from, at its sorted position. Restores as many items as it
   * can rather than all-or-nothing: one failed move shouldn't strand every other
   * message that undid successfully back in the wrong folder. */
  async function handleUndoBulk(bulkUndo: PendingBulkUndo): Promise<void> {
    const generations = currentGenerations()
    const startedAt = Date.now()
    const outcomes = await Promise.allSettled(
      bulkUndo.items.map((item) =>
        moveMessage(accountId, bulkUndo.destFolder, item.uidInDestFolder, item.sourceFolder, item.destUidValidity),
      ),
    )
    const failure = (i: number): unknown => {
      const outcome = outcomes[i]
      return outcome.status === 'rejected' ? outcome.reason : null
    }
    const stale = bulkUndo.items.filter((_, i) => isUidValidityChanged(failure(i)))
    if (stale.some((item) => item.inSearch)) searchDispatch({ type: 'uidValidityChanged', generation: generations.search })
    if (stale.some((item) => item.inList)) listDispatch({ type: 'uidValidityChanged', generation: generations.list })
    // Items that failed for another reason (e.g. the server was unreachable) can be
    // undone again; those whose destination message is gone cannot.
    const retry = bulkUndo.items.filter((_, i) => outcomes[i].status === 'rejected' && !isUndoTargetGone(failure(i)))

    const restoredToList: ListRow[] = []
    const restoredToSearch: ListRow[] = []
    const unmarked: BulkTarget[] = []
    let failedCount = 0

    outcomes.forEach((outcome, i) => {
      const item = bulkUndo.items[i]
      if (outcome.status === 'rejected') {
        failedCount += 1
        return
      }
      // Same reasoning as the single-message path: the restored message gets yet
      // another new UID back in `sourceFolder`.
      const restoredMessage = outcome.value.newUid !== null ? { ...item.message, uid: outcome.value.newUid } : item.message
      if (outcome.value.newUid !== null) {
        unmarked.push({ folder: item.sourceFolder, uid: outcome.value.newUid, uidValidity: outcome.value.uidValidity })
      }
      const row = { folder: item.sourceFolder, message: restoredMessage, uidValidity: outcome.value.uidValidity }
      if (item.inList) restoredToList.push(row)
      if (item.inSearch) restoredToSearch.push(row)
    })

    if (bulkUndo.kind === 'bulk_spam') clearJunkKeyword(accountId, unmarked)

    // A list that reloaded meanwhile would drop these rows as stale, and its page may
    // predate the moves: load it again instead.
    if (restoredToList.length > 0) {
      if (generations.list === listGeneration.current) {
        listDispatch({ type: 'liveNew', generation: generations.list, rows: restoredToList })
      } else {
        reloadList()
      }
    }
    if (restoredToSearch.length > 0) {
      if (generations.search === searchGeneration.current) {
        searchDispatch({ type: 'liveNew', generation: generations.search, rows: restoredToSearch })
      } else {
        reloadSearch()
      }
    }

    if (failedCount > 0) {
      const again: PendingBulkUndo = { ...bulkUndo, items: retry, succeededCount: retry.length }
      report({
        tone: 'danger',
        text: t('list.notices.notRestored', { count: failedCount }),
        startedAt,
        action: retry.length === 0 ? undefined : { label: t('list.notices.retry'), onAction: () => handleUndoBulk(again) },
      })
    }
    onFoldersChanged?.()
  }

  return {
    handleToggleRead,
    requestMove,
    handleConfirmDelete,
    handleConfirmPermanentDelete,
    handleToggleFlag,
    handleUndo,
    handleUndoBulk,
  }
}
