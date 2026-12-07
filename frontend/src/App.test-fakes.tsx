/** The stand-ins App's tests render for the sidebar, the list and the reading panes: buttons
 * that call App's handlers. ComposeView is the real one. */
import {
  forwardRef,
  useCallback,
  useEffect,
  useEffectEvent,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react'
import { Link } from 'react-router'
import type { AppSidebarProps } from '@/components/app-sidebar'
import type { MessageListHandle, MessageListProps } from '@/components/message-list'
import type { MessageViewProps } from '@/components/message-view'
import type { ConversationViewProps } from '@/components/conversation-view'
import { useAccountSwitch } from '@/context/account-switch-context'
import { useConnection, useMailConnection } from '@/context/connection-context'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { useSidebar } from '@eigenpost/ui/components/sidebar'
import { fakes, messages } from './App.test-state'

// The sidebar's name says what App's real sidebar provider makes of the width: the icon rail,
// or the phone's sheet.
export function FakeSidebar({ folders, onSelectFolder, onCompose }: AppSidebarProps) {
  const { isMobile } = useSidebar()
  return (
    <nav aria-label={isMobile ? 'Sheet' : 'Rail'}>
      <button type="button" onClick={() => onCompose(false)}>
        New message
      </button>
      <SwitchToBob />
      <MarkMailDown />
      <MarkEigenpostDown />
      <Link to="/login">Go to login</Link>
      {folders?.map((folder) => (
        <button key={folder.name} type="button" onClick={() => onSelectFolder(folder.name)}>
          {`Folder ${folder.name}`}
        </button>
      ))}
    </nav>
  )
}

export const FakeMessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    accountId,
    folder,
    selectedKey,
    highlightKey,
    onSelectMessage,
    onMessagesChanged,
    menuButton,
    notices,
    onSelectionSizeChanged,
    conversations,
    onRowDrag,
  },
  ref,
) {
  const [rows, setRows] = useState(messages)
  // Stands in for an all-folders search: shown instead of the folder's rows.
  const [results, setResults] = useState(fakes.searchResults)
  // Stands in for the real list's Undo after an archive: a bottom message the list
  // closes when it goes away, as the real one does.
  const notify = useNotify()
  const closeUndo = useRef<(() => void) | null>(null)
  const closeOnUnmount = useCallback(() => closeUndo.current?.(), [])
  useEffect(() => closeOnUnmount, [closeOnUnmount])
  fakes.listAccountIds.push(accountId)
  // A folder in `fakes.slowFolders` hasn't loaded until "Rows arrive" is pressed: it shows no
  // rows (`loading`) or still the INBOX's (`stale`).
  const [arrived, setArrived] = useState<string[]>([])
  const slow = folder !== null && !arrived.includes(folder) ? fakes.slowFolders.get(folder) : undefined
  const shown = useMemo(
    () =>
      results ??
      (slow === 'loading'
        ? []
        : rows.map((message) => ({ folder: slow === 'stale' ? 'INBOX' : (folder ?? ''), message, uidValidity: 7 }))),
    [results, rows, folder, slow],
  )
  const loading = slow === 'loading'
  useEffect(
    () => onMessagesChanged?.(shown, results !== null, loading),
    [shown, results, loading, onMessagesChanged],
  )
  useImperativeHandle(ref, () => ({
    removeMessage: (rowFolder, uid) => {
      const index = shown.findIndex((row) => row.folder === rowFolder && row.message.uid === uid)
      if (index === -1) return null
      if (results) setResults(results.filter((_, i) => i !== index))
      else setRows(rows.filter((row) => row.uid !== uid))
      return shown[index + 1] ?? shown[index - 1] ?? null
    },
    removeConversation: () => null,
    conversationChanged: () => {},
    markRead: () => {},
    markUnread: () => {},
    setFlags: () => {},
    markAllRead: () => {},
    canDropOn: () => false,
    dropOn: () => {},
    uidValidityChanged: (changedFolder) => {
      fakes.listReloads += 1
      fakes.staleFolders.push(changedFolder)
    },
    restoreMessage: (...args) => {
      fakes.restoredRows.push(args)
    },
    reloadIfFailed: () => {
      fakes.failedListReloads += 1
    },
    focusSearch: () => fakes.listFocusSearch(),
    openFilters: () => {},
    focusAfterRemoval: () => fakes.listFocusSearch(),
    focusList: () => false,
    rowAction: (action, target) => fakes.listRowAction(action, target),
    muteSelection: () => false,
    applyLive: {
      insert: () => {},
      previews: () => {},
      remove: (uids) => setRows((prev) => prev.filter((row) => !uids.includes(row.uid))),
      flags: () => {},
      reload: () => {},
    },
  }))
  return (
    <>
      {menuButton}
      {notices}
      <ul aria-label={`List ${folder}`} data-conversations={conversations ? 'on' : 'off'}>
        {shown.map((row) => (
          <li
            key={`${row.folder}:${row.message.uid}`}
            data-open={selectedKey === `${row.folder}:${row.message.uid}` || undefined}
            data-highlight={highlightKey === `${row.folder}:${row.message.uid}` || undefined}
            // Like the real list: a row's drag tells the mailbox which row it carries.
            draggable
            onDragStart={() => onRowDrag?.(row)}
            onDragEnd={() => onRowDrag?.(null)}
          >
            <button type="button" onClick={() => onSelectMessage(row)}>
              {results ? `Open ${row.folder} ${row.message.envelope.subject}` : `Open ${row.message.envelope.subject}`}
            </button>
          </li>
        ))}
      </ul>
      <button
        type="button"
        onClick={() => {
          closeUndo.current = notify({ tone: 'neutral', text: 'Archived', action: { label: 'Undo', onAction: () => fakes.listUndo() } })
        }}
      >
        Archive
      </button>
      {/* The real list reports its selection size whenever it changes. */}
      <button type="button" onClick={() => onSelectionSizeChanged?.(1)}>
        Tick a row
      </button>
      <button type="button" onClick={() => onSelectionSizeChanged?.(0)}>
        Untick all
      </button>
      <button type="button" onClick={() => folder !== null && setArrived((done) => [...done, folder])}>
        Rows arrive
      </button>
    </>
  )
})

/** The conversation pane: which message it opened, and its Close. */
export function FakeConversationView({ anchor, onClose }: ConversationViewProps) {
  if (anchor === null) return null
  return (
    <article aria-label={`Conversation ${anchor.uid}`} data-folder={anchor.folder}>
      {onClose && (
        <button type="button" onClick={onClose}>
          Close conversation
        </button>
      )}
    </article>
  )
}

// Loads the body through `fakes.fetchBody` with no cancellation of its own, like a request
// that is still in flight when the account changes. A rejected body is a 404.
export function FakeMessageView({
  ref,
  missing,
  accountId,
  folder,
  uid,
  uidValidity,
  gone,
  onReply,
  onUidValidityChanged,
  onMoveStart,
  onMessageMoved,
  onMessageRestored,
  onBackToList,
  onLoaded,
  onNotFound,
  onPrevious,
  onNext,
  onBack,
  positionLabel,
  ownAddresses,
  listSelecting,
}: MessageViewProps) {
  const [body, setBody] = useState<string | null>(null)
  // The toolbar's actions for App's shortcuts.
  useImperativeHandle(ref, () => fakes.viewHandle, [])
  // Like the real pane: its Undo is a bottom message that closes when the pane unmounts.
  const notify = useNotify()
  const lastNotice = useRef<(() => void) | null>(null)
  useEffect(() => {
    const notices = lastNotice
    return () => notices.current?.()
  }, [])
  const loaded = useEffectEvent((loadedFolder: string, loadedUid: number) => onLoaded?.(loadedFolder, loadedUid))
  const notFound = useEffectEvent((loadedFolder: string, loadedUid: number) => onNotFound?.(loadedFolder, loadedUid))
  useEffect(() => {
    if (uid === null || folder === null) return
    void fakes.fetchBody(accountId, folder, uid).then(
      (text) => {
        setBody(text)
        loaded(folder, uid)
      },
      () => notFound(folder, uid),
    )
  }, [accountId, folder, uid])
  if (missing !== undefined && (uid === null || folder === null)) return <p role="status">{missing}</p>
  if (uid === null || folder === null) return null
  if (gone) return <p>Gone</p>
  return (
    <article
      aria-label={`Message ${uid}`}
      data-folder={folder}
      data-uid-validity={uidValidity}
      data-own-addresses={ownAddresses?.join(' ')}
    >
      {body && <p>{body}</p>}
      {positionLabel && <p>{positionLabel}</p>}
      <button type="button" onClick={() => onReply?.({ to: 'bob@example.com', subject: `Re: ${uid}`, body: '> hi' })}>
        Reply
      </button>
      <button type="button" onClick={() => onReply?.({ subject: `Fwd: ${uid}`, body: '> hi' })}>
        Forward
      </button>
      <button
        type="button"
        onClick={() => {
          onMoveStart?.(folder, uid)
          void fakes.pendingMove.promise.then(() => onMessageMoved?.(folder, uid))
        }}
      >
        Delete
      </button>
      <button type="button" onClick={onPrevious}>
        Previous
      </button>
      <button type="button" onClick={onNext}>
        Next
      </button>
      <button type="button" onClick={onBackToList}>
        Back
      </button>
      {onBack && (
        <button type="button" onClick={onBack}>
          Header back
        </button>
      )}
      {/* Like the real pane: the message actions go while the list has a selection. */}
      {!listSelecting && (
        <button
          type="button"
          onClick={() => {
            onMoveStart?.(folder, uid)
            void fakes.pendingMove.promise.then(() => {
              onMessageMoved?.(folder, uid)
              lastNotice.current = notify({
                tone: 'neutral',
                text: 'Archived',
                // Like the real pane's Undo: the message comes back under a new UID.
                action: { label: 'Undo', onAction: () => onMessageRestored?.(folder, uid, 900, 7) },
              })
            })
          }}
        >
          Archive message
        </button>
      )}
      <button type="button" onClick={() => onUidValidityChanged?.()}>
        Stale
      </button>
      <button type="button" onClick={() => onUidValidityChanged?.('Archive')}>
        Stale undo
      </button>
      <button type="button" onClick={() => onMessageRestored?.(folder, uid, 900, 7)}>
        Undone
      </button>
    </article>
  )
}

function SwitchToBob() {
  const { requestAccountSwitch } = useAccountSwitch()
  return (
    <button type="button" onClick={() => requestAccountSwitch('acct-2')}>
      Switch to acct-2
    </button>
  )
}

function MarkMailDown() {
  const { setMailDown } = useMailConnection()
  return (
    <button type="button" onClick={() => setMailDown(true)}>
      Mark mail down
    </button>
  )
}

function MarkEigenpostDown() {
  const { setEigenpostDown } = useConnection()
  return (
    <button type="button" onClick={() => setEigenpostDown(true)}>
      Mark Eigenpost down
    </button>
  )
}
