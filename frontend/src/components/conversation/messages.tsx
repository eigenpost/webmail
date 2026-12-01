// The conversation's messages: an open one is the single message's component with its own
// actions; a folded one is its header line with a preview; a run of them folds into one line.
import { useEffect, useEffectEvent } from 'react'
import {
  CopyIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileCodeIcon,
  ForwardIcon,
  MoreVerticalIcon,
  PaperclipIcon,
  PrinterIcon,
  ReplyAllIcon,
  ReplyIcon,
} from 'lucide-react'
import type { ConversationMember, Folder } from '@imapio/api/types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { FoldedMessageHeader } from '@/components/message-header'
import { MessageItem } from '@/components/message-item'
import { ScheduledBar } from '@/components/scheduled-bar'
import { useMessageContent } from '@/hooks/use-message-content'
import { PaneMenu, ToolbarIconButton } from '@/components/pane-toolbar'
import {
  LOCAL_MESSAGE_ACTIONS,
  MESSAGE_MENU_GROUPS,
  paneCommand,
  paneMenuGroups,
  regroup,
  type PaneAction,
} from '@/components/pane-action'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { useFilterLikeThisAction } from '@/components/filter-like-this-action'
import { useCopyTo } from '@/hooks/use-copy-to'
import type { ComposeMode } from '@/components/message-list/types'
import { Button } from '@imapio/ui/components/button'
import type { NotifyInput } from '@imapio/ui/lib/notify'
import { useClock } from '@/hooks/use-clock'
import { useT, type Translate } from '@/i18n'
import { folderRole } from '@/lib/folder-role'
import { formatAddressName } from '@/lib/format-address'
import { formatMessageDate } from '@imapio/i18n/format-date'
import { snippetBeforeQuote } from '@/lib/quoted-history'
import { formatAddress } from '@/lib/reply'
import { cn } from '@imapio/ui/lib/utils'
import { lastReference, memberKey, normalizeId } from './helpers'

/** Reply, Reply all and Forward of one open message, for the R, A and F keys. */
export interface MessageHandle {
  reply: () => boolean
  replyAll: () => boolean
  forward: () => boolean
}

/** The name a message is known by: `me` for the person's own addresses. */
function senderLabel(member: ConversationMember, ownAddresses: string[], t: Translate): string {
  const sender = member.envelope.from[0]
  if (!sender) return t('reading.message.unknownSender')
  if (ownAddresses.includes(sender.email.trim().toLowerCase())) return t('reading.header.me')
  return formatAddressName(sender).trim() || sender.email
}

/** The padding of a folded line: the open header's, without the room for its details. */
const lineClass = (compact: boolean) => cn('px-3', compact ? 'py-2' : 'py-3')

/** A folded message: its header line, a button that opens it. The preview stops where its
 * trailing quote starts. */
export function FoldedMessage({
  member,
  ownAddresses,
  unread,
  compact,
  onExpand,
}: {
  member: ConversationMember
  ownAddresses: string[]
  unread: boolean
  compact: boolean
  onExpand: () => void
}) {
  return (
    <button
      type="button"
      aria-expanded={false}
      data-message-toggle=""
      onClick={onExpand}
      className={cn(
        'block w-full min-w-0 text-start outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
        lineClass(compact),
      )}
    >
      <FoldedMessageHeader
        from={member.envelope.from.map((address) => ({ name: formatAddressName(address), email: address.email }))}
        date={member.envelope.date}
        preview={snippetBeforeQuote(member.snippet)}
        ownAddresses={ownAddresses}
        compact={compact}
        unread={unread}
      />
    </button>
  )
}

/** The messages between the second and the last, folded into one line that shows them. */
export function EarlierMessages({ count, compact, onReveal }: { count: number; compact: boolean; onReveal: () => void }) {
  const t = useT()
  return (
    <button
      type="button"
      onClick={onReveal}
      className={cn(
        'flex w-full min-w-0 items-center text-start text-sm text-muted-foreground outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
        compact ? 'gap-2.5' : 'gap-3',
        lineClass(compact),
      )}
    >
      {/* Where the avatars sit: the count, in a circle of the same size. */}
      <span
        aria-hidden
        className={cn(
          'flex shrink-0 items-center justify-center rounded-full border font-medium text-foreground tabular-nums',
          compact ? 'size-8' : 'size-10',
        )}
      >
        {count}
      </span>
      <span>{t('reading.conversationView.earlierMessages', { count })}</span>
    </button>
  )
}

/** An open message of the conversation: the single message's component, with Reply, Reply all,
 * Forward and More of its own on its header. On a phone the header keeps only More, as a single
 * message's does; Reply is in More too, except for the message the bottom bar's Reply answers. */
export function OpenMessage({
  accountId,
  member,
  folder,
  folders,
  ownAddresses,
  messageIds,
  compact,
  replyInBar,
  onCollapse,
  onReply,
  report,
  onLoaded,
  onUidValidityChanged,
  register,
  composeOnLoad,
  onComposeStarted,
  onOpenInWindow,
  onFoldersChanged,
}: {
  accountId: string
  member: ConversationMember
  folder: string
  folders: Folder[] | null
  ownAddresses: string[]
  /** Every member's normalized Message-ID. */
  messageIds: ReadonlySet<string>
  compact: boolean
  /** On a phone, the bottom bar's Reply answers this message. */
  replyInBar: boolean
  /** In a conversation of several: folds it back to its line. */
  onCollapse?: () => void
  onReply?: (initialValues: ComposeInitialValues) => void
  report: (input: NotifyInput) => void
  onLoaded: () => void
  onUidValidityChanged?: (folder?: string) => void
  register: (key: string, handle: MessageHandle | null) => void
  /** A reply chosen on the row, started here once this message has loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  onOpenInWindow?: () => void
  onFoldersChanged?: () => void
}) {
  const key = memberKey(member)
  const clock = useClock()
  const t = useT()
  const offlineReason = useOfflineReason()
  const reportUidValidity = () => onUidValidityChanged?.(member.folder === folder ? undefined : member.folder)
  const copyAction = useCopyTo({
    accountId,
    folder: member.folder,
    uid: member.uid,
    uidValidity: member.uidValidity,
    folders,
    icon: <CopyIcon />,
    onUidValidityChanged: reportUidValidity,
  })
  const content = useMessageContent({
    accountId,
    folder: member.folder,
    uid: member.uid,
    uidValidity: member.uidValidity,
    envelope: member.envelope,
    ownAddresses,
    onReply,
    report,
    onLoaded,
    onUidValidityChanged: reportUidValidity,
  })
  // A member still waiting in Scheduled isn't received mail: its bar acts on it instead.
  const isScheduled =
    folderRole(member.folder, folders?.find((candidate) => candidate.name === member.folder)?.attributes ?? []) === 'scheduled'
  const loaded = content.loaded
  const answerable = loaded && !isScheduled
  const filterLikeAction = useFilterLikeThisAction(content.headerFrom?.[0])

  // R, A and F reach the newest open message through the conversation.
  useEffect(() => {
    register(key, {
      reply: () => {
        if (answerable) void content.reply('reply')
        return answerable
      },
      replyAll: () => {
        if (answerable) void content.reply('replyAll')
        return answerable
      },
      forward: () => {
        if (answerable) void content.forward()
        return answerable
      },
    })
  })
  useEffect(() => () => register(key, null), [key, register])
  const startCompose = useEffectEvent((mode: ComposeMode) => {
    onComposeStarted?.()
    if (mode === 'forward') void content.forward()
    else void content.reply(mode)
  })
  useEffect(() => {
    if (composeOnLoad !== undefined && answerable) startCompose(composeOnLoad)
  }, [composeOnLoad, answerable])

  // It answers another message of the conversation: its repeat of that message's text (the
  // trailing quote) folds away.
  const ownId = normalizeId(member.messageId)
  const parentId = normalizeId(member.inReplyTo) || lastReference(content.headers?.references)
  const foldQuote = parentId !== '' && parentId !== ownId && messageIds.has(parentId)

  const replyAction = paneCommand('reply', t('reading.actions.reply'), <ReplyIcon className="rtl:-scale-x-100" />, () => void content.reply('reply'), {
    disabled: !loaded,
    unavailableReason: offlineReason,
  })
  const replyActions: PaneAction[] = isScheduled
    ? []
    : needingServer([
        paneCommand('replyAll', t('reading.actions.replyAll'), <ReplyAllIcon className="rtl:-scale-x-100" />, () => void content.reply('replyAll'), { disabled: !loaded }),
        paneCommand('forward', t('reading.actions.forward'), <ForwardIcon className="rtl:-scale-x-100" />, () => void content.forward(), { disabled: !loaded }),
      ], offlineReason)
  const forwardAttachment = paneCommand('forwardAttachment', t('reading.actions.forwardAttachment'), <PaperclipIcon />, content.forwardAsAttachment, {
    disabled: !loaded,
  })
  const filing = [...(copyAction ? [copyAction] : []), ...(filterLikeAction ? [filterLikeAction] : [])]
  const menu: PaneAction[][] = ([
    // A phone gathers the replies first, then what files this one message.
    ...(compact
      ? [
          isScheduled ? [] : [...(replyInBar ? [] : [replyAction]), ...replyActions, forwardAttachment],
          isScheduled ? [] : filing,
        ]
      : [isScheduled ? [] : [forwardAttachment, ...filing]]),
    [
      // A phone has no windows to open.
      ...(onOpenInWindow && !compact
        ? [paneCommand('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, onOpenInWindow)]
        : []),
      paneCommand('download', t('reading.actions.download'), <DownloadIcon />, () => void content.download(), { disabled: !loaded }),
      paneCommand('print', t('reading.actions.print'), <PrinterIcon />, content.print, { disabled: !loaded }),
      paneCommand('raw', t('reading.actions.viewSource'), <FileCodeIcon />, () => void content.viewRaw()),
    ],
  ] satisfies PaneAction[][])
    .filter((group) => group.length > 0)
    .map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))

  const more = (
    <PaneMenu
      label={t('reading.actions.more')}
      groups={menu}
      trigger={(props) => (
        <Button type="button" variant="ghost" size="icon-sm" aria-label={t('reading.actions.more')} {...props}>
          <MoreVerticalIcon />
        </Button>
      )}
    />
  )

  const date = member.envelope.date
  return (
    <MessageItem
      label={[senderLabel(member, ownAddresses, t), date ? formatMessageDate(date, undefined, undefined, clock) : '']
        .filter(Boolean)
        .join(', ')}
      content={content}
      ownAddresses={ownAddresses}
      compact={compact}
      ownAsMe
      onWrite={onReply ? (person) => onReply({ to: formatAddress(person) }) : undefined}
      menu={paneMenuGroups(
        regroup([...(isScheduled ? [] : [replyAction]), ...replyActions, ...menu.slice(compact && !isScheduled ? 1 : 0).flat()], MESSAGE_MENU_GROUPS),
      )}
      onCollapse={onCollapse}
      actions={
        <div role="toolbar" aria-label={t('reading.actions.messageActions')} className="flex shrink-0 items-center gap-0.5 self-start">
          {!compact &&
            [...(isScheduled ? [] : [replyAction]), ...replyActions].map((action) =>
              action.kind === 'command' ? (
                <ToolbarIconButton
                  key={action.id}
                  label={action.label}
                  onClick={action.onSelect}
                  disabled={action.disabled}
                  unavailableReason={action.unavailableReason}
                >
                  {action.icon}
                </ToolbarIconButton>
              ) : null,
            )}
          {more}
        </div>
      }
      notice={
        isScheduled && (
          <ScheduledBar
            accountId={accountId}
            folder={member.folder}
            uid={member.uid}
            uidValidity={member.uidValidity}
            folders={folders}
            onEdit={onReply}
            onFoldersChanged={onFoldersChanged}
            className="mx-3 mt-3 py-2"
          />
        )
      }
      frame="fit"
      foldQuote={foldQuote}
    />
  )
}
