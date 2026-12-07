/**
 * One message in a browser window of its own (`/read/<folder>/<uid>`): the message, or its conversation
 * where its folder shows conversations, with its toolbar and nothing else. Reply and forward write in the
 * same window. The window exists for this message, so it closes once the message is moved or deleted, and
 * after a reply is sent or discarded. A window the browser won't let the page close (an address pasted
 * into a tab) shows the folder instead, or the message again after compose.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { ComposeView, type ComposeHandle, type ComposeInitialValues } from '@/components/compose-view'
import { ConversationView } from '@/components/conversation-view'
import { FilterLikeThisProvider } from '@/components/filter-like-this-provider'
import { MessageView, type MessageViewHandle } from '@/components/message-view'
import type { ListRow } from '@/components/message-list/list-state'
import { NoticeSlot } from '@eigenpost/ui/components/notice-host'
import { useOfflineReason } from '@/context/connection-context'
import { useNotify, useUndoKey } from '@eigenpost/ui/lib/notify'
import { useShowShortcuts } from '@/context/shortcuts-context'
import { useFolders } from '@/hooks/use-folders'
import { useGlobalShortcuts } from '@/hooks/use-global-shortcuts'
import { usePreference } from '@/hooks/use-preference'
import { useSignatures } from '@/hooks/use-signatures'
import { useT, type Translate } from '@/i18n'
import { accountAddress } from '@/lib/account-address'
import { ApiError, isUidValidityChanged, listMessagesByUid, setMessageFlags } from '@/lib/api'
import type { AccountListItem } from '@eigenpost/api/types'
import { brand } from '@eigenpost/session/brand'
import { folderGroupsConversations, folderIgnoresReadState } from '@/lib/folder-role'
import { loadFailureCode } from '@/lib/load-failure'
import { readCachedRow } from '@/lib/mail-cache/store'
import { mailPath } from '@/lib/mail-route'
import { rememberedUidValidity, rememberUidValidity } from '@/lib/opened-uidvalidity'
import { cn } from '@eigenpost/ui/lib/utils'

export interface MessageWindowProps {
  /** The person's accounts, loaded by the entry above. */
  accounts: AccountListItem[]
  /** The tab's account, one of `accounts`. */
  accountId: string
  folder: string
  uid: number
}

/** Keyed by account and message, so another address in the same window starts clean. */
export function MessageWindow(props: MessageWindowProps) {
  return (
    <FilterLikeThisProvider key={props.accountId} accountId={props.accountId}>
      <MessageWindowView key={`${props.accountId}\n${props.folder}\n${props.uid}`} {...props} />
    </FilterLikeThisProvider>
  )
}

function MessageWindowView({ accounts, accountId, folder, uid }: MessageWindowProps) {
  const t = useT()
  const navigate = useNavigate()
  const notify = useNotify()
  // Opened by the mailbox (it has an opener), or an address typed or pasted into a tab.
  const [opened] = useState(() => window.opener !== null)

  const { data: folders, specialFolders, error: foldersError, refetch: refetchFolders } = useFolders(accountId)
  const conversationsOn = usePreference('conversations')
  const markRead = usePreference('markRead')
  const markReadSeconds = usePreference('markReadSeconds')

  // The message as the folder lists it (envelope, flags, the folder's UIDVALIDITY), or why it can't be.
  const [row, setRow] = useState<ListRow | null>(null)
  const [missing, setMissing] = useState<string | null>(null)
  // Going offline or coming back looks again: offline the cache is all there is, and back
  // online the server has the answer.
  const offline = useOfflineReason() !== undefined
  useEffect(() => {
    let cancelled = false
    let answered = false
    let painted = false
    const remembered = rememberedUidValidity(accountId, folder, uid)
    // The cached row paints the message at once, and is all there is offline; the reply
    // below still decides whether it exists.
    const cachedRow = remembered === null ? Promise.resolve(null) : readCachedRow(accountId, folder, uid, remembered)
    void cachedRow.then((cached) => {
      if (cancelled || answered || cached === null) return
      painted = true
      setMissing(null)
      setRow(cached)
    })
    listMessagesByUid(accountId, folder, [uid])
      .then(({ messages, uidValidity }) => {
        if (cancelled) return
        answered = true
        const message = messages.find((m) => m.uid === uid)
        // The folder was renumbered since the tab saw it: this UID is another message, or none.
        if (message === undefined || (remembered !== null && uidValidity !== remembered)) {
          setRow(null)
          setMissing(t('shell.mailbox.messageNotFound'))
          return
        }
        rememberUidValidity(accountId, folder, uid, uidValidity)
        setMissing(null)
        setRow({ folder, message, uidValidity })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        console.warn('Opening the message window failed', err)
        // Not `answered`: offline the lookup fails before the cache is read, and the cached
        // row should still paint over the error.
        if (!painted) setMissing(openErrorText(err, t, offline))
      })
    return () => {
      cancelled = true
    }
  }, [accountId, folder, uid, t, offline])

  const subject = row === null ? null : row.message.envelope.subject.trim() || t('reading.message.noSubject')
  useEffect(() => {
    document.title = subject ?? brand.name
  }, [subject])
  useEffect(
    () => () => {
      document.title = brand.name
    },
    [],
  )

  /** Closes the window; where the browser refuses (a window the page didn't open), `otherwise` runs. */
  function closeOr(otherwise: () => void) {
    window.close()
    if (!window.closed) otherwise()
  }

  /** The message left this folder or can't be shown: the window has nothing left to show. */
  function leave() {
    closeOr(() => void navigate(mailPath(folder), { replace: true }))
  }

  const backToMail = opened ? undefined : () => void navigate(mailPath(folder, uid))

  // Marked read by the same setting as the mailbox's open message. A conversation does this itself.
  const markTimer = useRef<number | null>(null)
  useEffect(
    () => () => {
      if (markTimer.current !== null) window.clearTimeout(markTimer.current)
    },
    [],
  )
  function handleLoaded() {
    if (row === null || markRead === 'manual') return
    if (folderIgnoresReadState(folder, folders) || row.message.flags.includes('\\Seen')) return
    const { uidValidity } = row
    const run = () => {
      setMessageFlags(accountId, folder, uid, ['\\Seen'], [], uidValidity)
        .then(() => refetchFolders())
        .catch((err: unknown) => {
          // It reads fine either way, so log, don't show.
          console.warn('Mark-as-read in the message window failed', err)
        })
    }
    if (markRead === 'open') run()
    else markTimer.current = window.setTimeout(run, markReadSeconds * 1000)
  }

  // Reply, Reply all and Forward fill the window with compose; the message stays mounted beneath.
  const [compose, setCompose] = useState<ComposeInitialValues | null>(null)
  const composeHandle = useRef<ComposeHandle | null>(null)
  const [composeDirty, setComposeDirty] = useState(false)

  function handleReply(values: ComposeInitialValues) {
    setCompose((open) => open ?? values)
  }

  /** Sent or discarded: the reply was what the window was left open for. */
  function composeDone() {
    closeOr(() => {
      setCompose(null)
      setComposeDirty(false)
    })
  }

  /** Close in compose's header: back to the message once its changes are in Drafts. */
  function requestCloseCompose() {
    const handle = composeHandle.current
    const finish = () => {
      setCompose(null)
      setComposeDirty(false)
      if (handle?.draftUid() !== undefined) {
        notify({ tone: 'neutral', text: t('shell.mailbox.savedToDrafts') })
      }
    }
    if (handle === null || !composeDirty) {
      finish()
      return
    }
    void handle.flush().then((saved) => {
      if (saved) finish()
      else notify({ tone: 'danger', text: t('shell.mailbox.draftNotSaved') })
    })
  }

  const activeAccount = accounts.find((account) => account.id === accountId)
  const fromAddress = activeAccount ? accountAddress(activeAccount) : ''
  const { data: signatures } = useSignatures()
  const fromAccounts = useMemo(
    () =>
      accounts.map((account) => ({
        id: account.id,
        address: accountAddress(account),
        newSignatureId: account.newSignatureId,
        replySignatureId: account.replySignatureId,
      })),
    [accounts],
  )
  const ownAddresses = useMemo(
    () => accounts.map((account) => accountAddress(account).trim().toLowerCase()),
    [accounts],
  )

  // The mailbox's keys for the open message, while it shows.
  const viewRef = useRef<MessageViewHandle>(null)
  const showShortcuts = useShowShortcuts()
  const undoKey = useUndoKey()
  useEffect(() => undoKey?.registerUndoKey(), [undoKey])
  const reading = compose === null && row !== null
  useGlobalShortcuts({
    onReply: reading ? () => viewRef.current?.reply() : undefined,
    onReplyAll: reading ? () => viewRef.current?.replyAll() : undefined,
    onForward: reading ? () => viewRef.current?.forward() : undefined,
    onArchive: reading ? () => viewRef.current?.archive() : undefined,
    onDelete: reading ? () => viewRef.current?.delete() : undefined,
    onToggleRead: reading ? () => viewRef.current?.markUnread() : undefined,
    onSpam: reading ? () => viewRef.current?.spam() : undefined,
    onNextInConversation: reading ? () => viewRef.current?.nextMessage() : undefined,
    onPreviousInConversation: reading ? () => viewRef.current?.previousMessage() : undefined,
    onToggleMessage: reading ? () => viewRef.current?.toggleMessage() : undefined,
    onUndo: undoKey ? () => void undoKey.undoCurrent() : undefined,
    onShowShortcuts: showShortcuts ?? undefined,
    onEscape: compose !== null ? requestCloseCompose : undefined,
  })

  // What the folder shows decides message or conversation, so the folder list comes first.
  const foldersSettled = folders !== null || foldersError !== null
  const conversation = conversationsOn && folderGroupsConversations(folder, folders, specialFolders?.rejects ?? null)
  const backLabel = backToMail ? t('settings.view.back') : undefined

  let view
  if (missing !== null) {
    view = (
      <MessageView
        accountId={accountId}
        folder={null}
        uid={null}
        missing={missing}
        // "Back to the list" would close a window the mailbox opened; its own close does that.
        onBackToList={opened ? undefined : leave}
        showNavigation={false}
      />
    )
  } else if (row === null || !foldersSettled) {
    view = (
      <div role="status" className="flex flex-1 items-center justify-center">
        <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      </div>
    )
  } else if (conversation) {
    view = (
      <ConversationView
        ref={viewRef}
        accountId={accountId}
        folder={folder}
        anchor={{ folder, uid, uidValidity: row.uidValidity }}
        envelope={row.message.envelope}
        refreshKey={0}
        specialFolders={specialFolders}
        folders={folders}
        ownAddresses={ownAddresses}
        onReply={handleReply}
        onMoved={leave}
        onFoldersChanged={refetchFolders}
        onUidValidityChanged={(other) => {
          if (other === undefined) setMissing(t('shell.mailbox.messageNotFound'))
        }}
        onBackToList={leave}
        onBack={backToMail}
        backLabel={backLabel}
        showNavigation={false}
      />
    )
  } else {
    view = (
      <MessageView
        ref={viewRef}
        accountId={accountId}
        folder={folder}
        uid={uid}
        uidValidity={row.uidValidity}
        envelope={row.message.envelope}
        flags={row.message.flags}
        specialFolders={specialFolders}
        folders={folders}
        ownAddresses={ownAddresses}
        onReply={handleReply}
        onMessageMoved={leave}
        onLoaded={handleLoaded}
        onNotFound={() => setMissing(t('shell.mailbox.messageNotFound'))}
        onFoldersChanged={refetchFolders}
        onUidValidityChanged={(other) => {
          if (other === undefined) setMissing(t('shell.mailbox.messageNotFound'))
        }}
        onBackToList={leave}
        onBack={backToMail}
        backLabel={backLabel}
        showNavigation={false}
      />
    )
  }

  return (
    // The notices are placed against this box, which never scrolls.
    <div className="relative flex h-app min-w-0 flex-col">
      <div inert={compose !== null} className={cn('flex min-h-0 flex-1 flex-col', compose !== null && 'invisible')}>
        {view}
      </div>
      {compose !== null && (
        <div data-compose="" className="absolute inset-0 flex flex-col bg-background">
          <ComposeView
            ref={composeHandle}
            accountId={accountId}
            fromAddress={fromAddress}
            signatures={signatures}
            fromAccounts={fromAccounts}
            initialValues={compose}
            onClose={composeDone}
            onRequestClose={requestCloseCompose}
            onDirtyChange={(dirty) => {
              setComposeDirty(dirty)
              if (!dirty) refetchFolders()
            }}
          />
        </div>
      )}
      <NoticeSlot />
    </div>
  )
}

/** What shows when the message couldn't be looked up. */
function openErrorText(err: unknown, t: Translate, offline: boolean): string {
  if (err instanceof ApiError && err.code === 'not_found') return t('shell.mailbox.messageNotFound')
  if (offline && loadFailureCode(err) === 'imap_unavailable') return t('reading.message.notAvailableOffline')
  if (err instanceof ApiError && err.code === 'imap_unavailable') return t('shell.mailbox.serverUnreachable')
  if (isUidValidityChanged(err)) return t('shell.mailbox.messageNotFound')
  return t('shell.mailbox.messageNotLoaded')
}
