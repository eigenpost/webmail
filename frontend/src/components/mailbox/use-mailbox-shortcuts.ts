import { useEffect, type RefObject } from 'react'
import type { MessageListHandle } from '@/components/message-list'
import { keyOf, type ListRow } from '@/components/message-list/list-state'
import type { RowAction } from '@/components/message-list/types'
import type { MessageViewHandle } from '@/components/message-view'
import { useUndoKey } from '@eigenpost/ui/lib/notify'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { useGlobalShortcuts } from '@/hooks/use-global-shortcuts'

/** The mail screen's keyboard shortcuts. */
export function useMailboxShortcuts({
  online,
  messageShown,
  listShown,
  selectedMessage,
  messageOrder,
  openRowKey,
  messageViewRef,
  messageListRef,
  onCompose,
  stepMessage,
  onEscape,
  onToggleSheet,
}: {
  /** Offline, the keys for what needs the server do nothing, as their buttons do. */
  online: boolean
  /** The reading pane's reply group is reachable while its toolbar is on screen. */
  messageShown: boolean
  listShown: boolean
  selectedMessage: ListRow | null
  messageOrder: ListRow[]
  openRowKey: string | null
  messageViewRef: RefObject<MessageViewHandle | null>
  messageListRef: RefObject<MessageListHandle | null>
  onCompose: (inNewWindow?: boolean) => void
  stepMessage: (direction: 1 | -1, held: boolean) => void
  onEscape: () => void
  /** `]` */
  onToggleSheet?: () => void
}) {
  /** E # U X: on the open message through the reading pane's toolbar
   * handlers (X ticks its row), else on the list's focused row through the row's. */
  function actOnMessage(action: RowAction) {
    if (messageShown && selectedMessage !== null) {
      const view = messageViewRef.current
      // The open message's row: in a list of conversations, its conversation's.
      const openRow = messageOrder.find((row) => keyOf(row) === openRowKey)
      const target = openRow
        ? { folder: openRow.folder, uid: openRow.message.uid }
        : { folder: selectedMessage.folder, uid: selectedMessage.message.uid }
      switch (action) {
        case 'archive':
          view?.archive()
          return
        case 'delete':
          view?.delete()
          return
        case 'toggleRead':
          // A read message is marked unread from the pane, which then goes back to the list.
          // An unread one toggles through its row, which reads its current flags; a message
          // not in the list can only be marked unread from the pane.
          if (!openRow || openRow.message.flags.includes('\\Seen')) view?.markUnread()
          else if (!messageListRef.current?.rowAction('toggleRead', target)) view?.markUnread()
          return
        case 'toggleSelect':
          messageListRef.current?.rowAction('toggleSelect', target)
          return
        case 'spam':
          view?.spam()
          return
      }
    }
    if (listShown) messageListRef.current?.rowAction(action)
  }

  /** M: the ticked conversations, else the open conversation, else the focused row. */
  function toggleMute() {
    if (messageListRef.current?.muteSelection()) return
    if (messageShown && selectedMessage !== null) {
      messageViewRef.current?.toggleMute()
      return
    }
    if (listShown) messageListRef.current?.rowAction('toggleMute')
  }

  // The keyboard shortcuts list (`?`); the dialog lives in the app shell's
  // `ShortcutsProvider` so the user menu opens the same one.
  const showShortcuts = useShowShortcuts()
  // Z runs the bottom message's Undo; registered so Undo buttons show the key.
  const undoKey = useUndoKey()
  useEffect(() => undoKey?.registerUndoKey(), [undoKey])
  useGlobalShortcuts({
    onCompose: online ? () => onCompose() : undefined,
    onComposeInNewWindow: online ? () => onCompose(true) : undefined,
    onReply: online && messageShown ? () => messageViewRef.current?.reply() : undefined,
    onReplyAll: online && messageShown ? () => messageViewRef.current?.replyAll() : undefined,
    onForward: online && messageShown ? () => messageViewRef.current?.forward() : undefined,
    onArchive: online ? () => actOnMessage('archive') : undefined,
    onDelete: online ? () => actOnMessage('delete') : undefined,
    onToggleRead: online ? () => actOnMessage('toggleRead') : undefined,
    onToggleSelect: () => actOnMessage('toggleSelect'),
    onSpam: online ? () => actOnMessage('spam') : undefined,
    onToggleMute: online ? toggleMute : undefined,
    onUndo: online && undoKey ? () => void undoKey.undoCurrent() : undefined,
    onFocusSearch: listShown ? () => messageListRef.current?.focusSearch() : undefined,
    onOpenFilters: listShown ? () => messageListRef.current?.openFilters() : undefined,
    onShowShortcuts: showShortcuts ?? undefined,
    // J/K: next/previous from anywhere on the mail screen, like the pane's arrows.
    onNextMessage: (held) => stepMessage(1, held),
    onPreviousMessage: (held) => stepMessage(-1, held),
    // N/P/O: within the open conversation.
    onNextInConversation: messageShown ? () => messageViewRef.current?.nextMessage() : undefined,
    onPreviousInConversation: messageShown ? () => messageViewRef.current?.previousMessage() : undefined,
    onToggleMessage: messageShown ? () => messageViewRef.current?.toggleMessage() : undefined,
    onToggleSheet,
    onEscape,
  })
}
