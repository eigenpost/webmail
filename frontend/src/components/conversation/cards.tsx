// The conversation pane's cards: one line while collapsed, the whole message when expanded.
import { Fragment, useEffect, useEffectEvent } from 'react'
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
import type { ConversationMember, Folder } from '@/lib/api-types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { MessageHeader } from '@/components/message-header'
import { MessageBody } from '@/components/message-content'
import { ScheduledBar } from '@/components/scheduled-bar'
import { useMessageContent } from '@/hooks/use-message-content'
import { ActionItem, ToolbarIconButton } from '@/components/pane-toolbar'
import {
  LOCAL_MESSAGE_ACTIONS,
  MESSAGE_MENU_GROUPS,
  paneCommand,
  paneMenuGroups,
  regroup,
  type PaneAction,
} from '@/components/pane-action'
import { needingServer, useOfflineReason } from '@/context/connection-context'
import { ActionMenu } from '@/components/action-menu'
import { useFilterLikeThisAction } from '@/components/filter-like-this-action'
import { useCopyTo } from '@/hooks/use-copy-to'
import type { ComposeMode } from '@/components/message-list/types'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { NotifyInput } from '@/context/notify-context'
import { useClock } from '@/hooks/use-clock'
import { useT, type Translate } from '@/i18n'
import { folderRole } from '@/lib/folder-role'
import { formatAddressName } from '@/lib/format-address'
import { formatFullDate, formatMessageDate } from '@/lib/format-date'
import { snippetBeforeQuote } from '@/lib/quoted-history'
import { formatAddress } from '@/lib/reply'
import { cn } from '@/lib/utils'
import { lastReference, memberKey, normalizeId } from './helpers'

/** Reply, Reply all and Forward of one expanded card, for the R, A and F keys. */
export interface CardHandle {
  reply: () => boolean
  replyAll: () => boolean
  forward: () => boolean
}

/** The name a card shows for its sender: `me` for the person's own addresses. */
function senderLabel(member: ConversationMember, ownAddresses: string[], t: Translate): string {
  const sender = member.envelope.from[0]
  if (!sender) return t('reading.message.unknownSender')
  if (ownAddresses.includes(sender.email.trim().toLowerCase())) return t('reading.header.me')
  return formatAddressName(sender).trim() || sender.email
}

/** A card's date as the expanded header shows it, and in full for its title. */
function cardDate(date: string, clock: ReturnType<typeof useClock>): { label: string; full: string } {
  if (!date) return { label: '', full: '' }
  return { label: formatMessageDate(date, undefined, undefined, clock), full: formatFullDate(date, undefined, clock) }
}

/** A collapsed card: a button that expands it. One line (sender, preview, date) in a wide
 * pane; on a phone-width one the preview takes a second line. The preview stops where its
 * trailing quote starts. */
export function CollapsedCard({
  member,
  ownAddresses,
  unread,
  onExpand,
}: {
  member: ConversationMember
  ownAddresses: string[]
  unread: boolean
  onExpand: () => void
}) {
  const clock = useClock()
  const t = useT()
  const date = member.envelope.date
  const { label: dateLabel, full } = cardDate(date, clock)
  const preview = snippetBeforeQuote(member.snippet)
  return (
    <button
      type="button"
      aria-expanded={false}
      data-card-toggle=""
      onClick={onExpand}
      className="grid w-full min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 rounded-xl px-3 py-2.5 text-start text-sm ring-1 ring-foreground/10 outline-none transition-colors hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 @sm:flex"
    >
      <span className="flex min-w-0 items-center gap-1.5 @sm:w-32 @sm:shrink-0 @min-[36rem]:w-44">
        {unread && (
          <span role="img" aria-label={t('reading.conversationView.unread')} className="inline-block size-2 shrink-0 rounded-full bg-brand-text" />
        )}
        <span dir="auto" className={cn('bidi-start min-w-0 truncate text-foreground', unread ? 'font-semibold' : 'font-medium')}>
          {senderLabel(member, ownAddresses, t)}
        </span>
      </span>
      <span dir="auto" className="bidi-start col-span-2 row-start-2 min-w-0 truncate text-muted-foreground @sm:flex-1">
        {preview}
      </span>
      {dateLabel && (
        <time
          dateTime={date}
          title={full}
          className="col-start-2 row-start-1 shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
        >
          {dateLabel}
        </time>
      )}
    </button>
  )
}

/** An expanded card: the message's header, body and attachments with its own Reply,
 * Reply all, Forward and More. */
export function ExpandedCard({
  flat,
  accountId,
  member,
  folder,
  folders,
  ownAddresses,
  messageIds,
  compact,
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
  /** The only message shown: no card, since the pane already frames it. */
  flat: boolean
  accountId: string
  member: ConversationMember
  folder: string
  folders: Folder[] | null
  ownAddresses: string[]
  /** Every member's normalized Message-ID. */
  messageIds: ReadonlySet<string>
  compact: boolean
  onCollapse: () => void
  onReply?: (initialValues: ComposeInitialValues) => void
  report: (input: NotifyInput) => void
  onLoaded: () => void
  onUidValidityChanged?: (folder?: string) => void
  register: (key: string, handle: CardHandle | null) => void
  /** A reply chosen on the row, started here once this card has loaded. */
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

  // R, A and F reach the newest expanded card through the conversation.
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

  // The card answers another message of the conversation: its repeat of that message's
  // text (the trailing quote) folds away.
  const ownId = normalizeId(member.messageId)
  const parentId = normalizeId(member.inReplyTo) || lastReference(content.headers?.references)
  const foldQuote = parentId !== '' && parentId !== ownId && messageIds.has(parentId)

  const replyAction = paneCommand('reply', t('reading.actions.reply'), <ReplyIcon className="rtl:-scale-x-100" />, () => void content.reply('reply'), {
    disabled: !loaded,
    unavailableReason: offlineReason,
  })
  // Phones keep Reply beside the header; Reply all and Forward move into More.
  const replyActions: PaneAction[] = isScheduled
    ? []
    : needingServer([
        paneCommand('replyAll', t('reading.actions.replyAll'), <ReplyAllIcon className="rtl:-scale-x-100" />, () => void content.reply('replyAll'), { disabled: !loaded }),
        paneCommand('forward', t('reading.actions.forward'), <ForwardIcon className="rtl:-scale-x-100" />, () => void content.forward(), { disabled: !loaded }),
      ], offlineReason)
  const menu: PaneAction[][] = ([
    ...(compact && !isScheduled ? [replyActions] : []),
    isScheduled
      ? []
      : [
          paneCommand('forwardAttachment', t('reading.actions.forwardAttachment'), <PaperclipIcon />, content.forwardAsAttachment, {
            disabled: !loaded,
          }),
          ...(copyAction ? [copyAction] : []),
          ...(filterLikeAction ? [filterLikeAction] : []),
        ],
    [
      ...(onOpenInWindow
        ? [paneCommand('openWindow', t('reading.actions.openInWindow'), <ExternalLinkIcon className="rtl:-scale-x-100" />, onOpenInWindow)]
        : []),
      paneCommand('download', t('reading.actions.download'), <DownloadIcon />, () => void content.download(), { disabled: !loaded }),
      paneCommand('print', t('reading.actions.print'), <PrinterIcon />, content.print, { disabled: !loaded }),
      paneCommand('raw', t('reading.actions.viewSource'), <FileCodeIcon />, () => void content.viewRaw()),
    ],
  ] satisfies PaneAction[][])
    .filter((group) => group.length > 0)
    .map((group) => needingServer(group, offlineReason, LOCAL_MESSAGE_ACTIONS))

  return (
    <article
      aria-label={[senderLabel(member, ownAddresses, t), cardDate(member.envelope.date, clock).label].filter(Boolean).join(', ')}
      className={cn('flex flex-col overflow-hidden', !flat && 'rounded-xl ring-1 ring-foreground/10')}
    >
      <ActionMenu
        groups={paneMenuGroups(
          regroup([...(isScheduled ? [] : [replyAction]), ...replyActions, ...menu.slice(compact && !isScheduled ? 1 : 0).flat()], MESSAGE_MENU_GROUPS),
        )}
      >
      {/* Alone, the line under the sender, as in the message view; a card's border does
          that job when there are several. */}
      <div className={cn('p-3', flat && 'border-b pb-4')}>
        <MessageHeader
          personMenu
          onWrite={onReply ? (person) => onReply({ to: formatAddress(person) }) : undefined}
          card
          from={content.headerFrom}
          to={content.headerTo}
          cc={content.headerCc}
          date={content.rawDate}
          ownAddresses={ownAddresses}
          compact={compact}
          onCollapse={flat ? undefined : onCollapse}
          actions={
            <div role="toolbar" aria-label={t('reading.actions.messageActions')} className="flex shrink-0 items-center gap-0.5 self-start">
              {!isScheduled && (
                <ToolbarIconButton
                  label={t('reading.actions.reply')}
                  onClick={() => void content.reply('reply')}
                  disabled={!loaded}
                  unavailableReason={offlineReason}
                >
                  <ReplyIcon className="rtl:-scale-x-100" />
                </ToolbarIconButton>
              )}
              {!compact &&
                replyActions.map((action) =>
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
              <DropdownMenu>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <DropdownMenuTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label={t('reading.actions.more')} />} />
                    }
                  >
                    <MoreVerticalIcon />
                  </TooltipTrigger>
                  <TooltipContent>{t('reading.actions.more')}</TooltipContent>
                </Tooltip>
                <DropdownMenuContent align="end" className="w-auto">
                  {menu.map((group, index) => (
                    <Fragment key={group[0]?.id ?? index}>
                      {index > 0 && <DropdownMenuSeparator />}
                      {group.map((action) => (
                        <ActionItem key={action.id} action={action} />
                      ))}
                    </Fragment>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          }
        />

      </div>
      </ActionMenu>
      {isScheduled && (
        <ScheduledBar
          accountId={accountId}
          folder={member.folder}
          uid={member.uid}
          uidValidity={member.uidValidity}
          folders={folders}
          onEdit={onReply}
          onFoldersChanged={onFoldersChanged}
          className="mx-3 mb-3 py-2"
        />
      )}
      <MessageBody content={content} frame="fit" foldQuote={foldQuote} />
    </article>
  )
}
