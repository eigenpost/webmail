// The reading pane's messages: an open one is the single message's component with its own
// actions; a folded one is its header line with a preview; a run of them folds into one line.
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'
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
import type { Folder } from '@eigenpost/api/types'
import type { ComposeInitialValues } from '@/components/compose-view'
import { FoldedMessageHeader, type HeaderAddress } from '@/components/message-header'
import { MessageItem } from '@/components/message-item'
import { InvitationCard } from '@/components/calendar/invitation-card'
import { ScheduledBar } from '@/components/scheduled-bar'
import { useMessageContent } from '@/hooks/use-message-content'
import { PaneMenu, ToolbarIconButton } from '@/components/pane-toolbar'
import {
  FOLDS,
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
import { Button } from '@eigenpost/ui/components/button'
import type { NotifyInput } from '@eigenpost/ui/lib/notify'
import { useClock } from '@/hooks/use-clock'
import { useT, type Translate } from '@/i18n'
import { folderRole } from '@/lib/folder-role'
import { formatAddressName } from '@/lib/format-address'
import { formatMessageDate, type Clock } from '@eigenpost/i18n/format-date'
import { snippetBeforeQuote } from '@/lib/quoted-history'
import { formatAddress } from '@/lib/reply'
import { cn } from '@eigenpost/ui/lib/utils'
import { lastReference, memberKey, normalizeId, type ShownMember } from './helpers'

/** Reply, Reply all and Forward of one open message, for the R, A and F keys. */
export interface MessageHandle {
  reply: () => boolean
  replyAll: () => boolean
  forward: () => boolean
}

/** The name a message is known by: `me` for the person's own addresses. */
function senderLabel(sender: HeaderAddress | undefined, ownAddresses: string[], t: Translate): string {
  if (!sender) return t('reading.message.unknownSender')
  if (ownAddresses.includes(sender.email.trim().toLowerCase())) return t('reading.header.me')
  return sender.name.trim() || sender.email
}

/** "me, Yesterday 09:18": who and when, for a message's heading and its toggles' names. */
function messageLabel(sender: HeaderAddress | undefined, date: string, ownAddresses: string[], t: Translate, clock: Clock | undefined) {
  return [senderLabel(sender, ownAddresses, t), date ? formatMessageDate(date, undefined, undefined, clock) : '']
    .filter(Boolean)
    .join(', ')
}

function envelopeSender(member: ShownMember): HeaderAddress | undefined {
  const sender = member.envelope?.from[0]
  return sender && { name: formatAddressName(sender), email: sender.email }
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
  member: ShownMember
  ownAddresses: string[]
  unread: boolean
  compact: boolean
  onExpand: () => void
}) {
  const t = useT()
  const clock = useClock()
  const preview = snippetBeforeQuote(member.snippet)
  const date = member.envelope?.date ?? ''
  // Spoken with its separators: "me, Yesterday 09:18, Ten is fine…".
  const label = [unread ? t('reading.conversationView.unread') : '', messageLabel(envelopeSender(member), date, ownAddresses, t, clock), preview]
    .filter(Boolean)
    .join(', ')
  return (
    <button
      type="button"
      aria-expanded={false}
      aria-label={label}
      data-message-toggle=""
      onClick={onExpand}
      className={cn(
        'block w-full min-w-0 text-start outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
        lineClass(compact),
      )}
    >
      <FoldedMessageHeader
        from={(member.envelope?.from ?? []).map((address) => ({ name: formatAddressName(address), email: address.email }))}
        date={date}
        preview={preview}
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
      data-message-toggle=""
      aria-label={t('reading.conversationView.earlierMessages', { count })}
      onClick={onReveal}
      className={cn(
        'flex w-full min-w-0 items-center text-start text-sm text-muted-foreground outline-none transition-colors hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
        compact ? 'gap-2.5' : 'gap-3',
        lineClass(compact),
      )}
    >
      {/* Where the avatars sit: the count, in a circle filled as they are; the words beside it
          don't repeat it. */}
      <span
        aria-hidden
        className={cn(
          'flex shrink-0 items-center justify-center rounded-full bg-muted font-medium text-foreground tabular-nums',
          compact ? 'size-8' : 'size-10',
        )}
      >
        {count}
      </span>
      <span aria-hidden>{t('reading.conversationView.earlier', { count })}</span>
    </button>
  )
}

/** An open message: the single message's component, with Reply, Reply all, Forward and More of
 * its own on its header. On a phone the header keeps only More; Reply is in More too, except for
 * the message the bottom bar's Reply answers. */
export function OpenMessage({
  accountId,
  member,
  folder,
  folders,
  ownAddresses,
  messageIds,
  compact,
  several,
  target,
  replyInBar,
  ownActions = [],
  paneActions = [],
  onCollapse,
  onReply,
  report,
  onLoaded,
  onNotFound,
  onUidValidityChanged,
  register,
  composeOnLoad,
  onComposeStarted,
  onOpenInWindow,
  onFoldersChanged,
  onScheduledLeft,
  onSubject,
}: {
  accountId: string
  member: ShownMember
  folder: string
  folders: Folder[] | null
  ownAddresses: string[]
  /** Every member's normalized Message-ID. */
  messageIds: ReadonlySet<string>
  compact: boolean
  /** One of a conversation of several: space, not a line, between its header and its body. */
  several: boolean
  /** What R, A and F answer, among several open: its header is marked. */
  target: boolean
  /** On a phone, the bottom bar's Reply answers this message. */
  replyInBar: boolean
  /** What files this message alone (an earlier message's Move to, Archive, Delete): in its More
   * and its right-click menu. */
  ownActions?: PaneAction[]
  /** The pane bar's actions, when they act on this message alone: in its right-click menu too. */
  paneActions?: PaneAction[]
  /** Folds it back to its line; absent where it can't fold (the newest). */
  onCollapse?: () => void
  onReply?: (initialValues: ComposeInitialValues) => void
  report: (input: NotifyInput) => void
  onLoaded: () => void
  /** Its body request returned 404. */
  onNotFound?: () => void
  onUidValidityChanged?: (folder?: string) => void
  register: (key: string, handle: MessageHandle | null) => void
  /** A reply chosen on the row, started here once this message has loaded. */
  composeOnLoad?: ComposeMode
  onComposeStarted?: () => void
  onOpenInWindow?: () => void
  onFoldersChanged?: () => void
  /** A scheduled message left Scheduled from its bar (sent, or back in Drafts). */
  onScheduledLeft?: () => void
  /** Its subject, for a message whose envelope the pane didn't have. */
  onSubject?: (subject: string) => void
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
    onNotFound: onNotFound && (() => onNotFound()),
    onUidValidityChanged: reportUidValidity,
  })
  // A member still waiting in Scheduled isn't received mail: its bar acts on it instead.
  const isScheduled =
    folderRole(member.folder, folders?.find((candidate) => candidate.name === member.folder)?.attributes ?? []) === 'scheduled'
  const loaded = content.loaded
  const answerable = loaded && !isScheduled
  const filterLikeAction = useFilterLikeThisAction(content.headerFrom?.[0])
  const invitation = content.state.status === 'done' ? (content.state.structure.invitation ?? null) : null

  const subject = content.subject
  const reportSubject = useEffectEvent((shown: string) => onSubject?.(shown))
  // Before paint, so the title never shows one subject while the header shows the next.
  useLayoutEffect(() => {
    reportSubject(subject)
  }, [subject])

  // R, A and F reach the open message they answer through the pane. Registered at commit, so
  // a key pressed the moment the body shows finds it answerable.
  useLayoutEffect(() => {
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
  useLayoutEffect(() => () => register(key, null), [key, register])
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
    // Forward as attachment names the original by its folder's numbering.
    disabled: !loaded || member.uidValidity === undefined,
  })
  const filing = [...(isScheduled ? [] : ownActions), ...(copyAction ? [copyAction] : []), ...(filterLikeAction ? [filterLikeAction] : [])]
  const menu: PaneAction[][] = ([
    // A phone gathers the replies first, then what files this one message.
    ...(compact
      ? [
          isScheduled ? [] : [...(replyInBar ? [] : [replyAction]), ...replyActions, forwardAttachment],
          isScheduled ? ownActions.filter((action) => action.id === 'delete') : filing,
        ]
      : [isScheduled ? ownActions.filter((action) => action.id === 'delete') : [forwardAttachment, ...filing]]),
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

  // Reply all and Forward fold into More as the pane narrows, as the pane bar's actions do; More
  // lists the ones its width hid when it last opened.
  const foldingButtons = useRef(new Map<string, HTMLButtonElement>())
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set())
  const more = (
    <PaneMenu
      label={t('reading.actions.more')}
      groups={compact ? menu : [replyActions.filter((action) => folded.has(action.id)), ...menu]}
      onOpen={() => {
        const hidden = new Set<string>()
        for (const [id, button] of foldingButtons.current) {
          if (window.getComputedStyle(button).display === 'none') hidden.add(id)
        }
        setFolded(hidden)
      }}
      trigger={(props) => (
        <Button type="button" variant="ghost" size="icon-sm" aria-label={t('reading.actions.more')} {...props}>
          <MoreVerticalIcon />
        </Button>
      )}
    />
  )

  // Its own actions first, so the pane bar's same ids (a message read alone) don't repeat them.
  const menuActions = [...(isScheduled ? [] : [replyAction]), ...replyActions, ...menu.slice(compact && !isScheduled ? 1 : 0).flat()]
  const ids = new Set(menuActions.map((action) => action.id))
  return (
    <MessageItem
      label={messageLabel(content.headerFrom?.[0] ?? envelopeSender(member), content.rawDate, ownAddresses, t, clock)}
      content={content}
      ownAddresses={ownAddresses}
      compact={compact}
      ownAsMe
      divided={!several}
      target={target}
      onWrite={onReply ? (person) => onReply({ to: formatAddress(person) }) : undefined}
      menu={paneMenuGroups(regroup([...menuActions, ...paneActions.filter((action) => !ids.has(action.id))], MESSAGE_MENU_GROUPS))}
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
                  className={action.id === 'replyAll' || action.id === 'forward' ? FOLDS[action.id] : undefined}
                  buttonRef={
                    action.id === 'replyAll' || action.id === 'forward'
                      ? (button) => {
                          if (button) foldingButtons.current.set(action.id, button)
                          else foldingButtons.current.delete(action.id)
                        }
                      : undefined
                  }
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
            onLeft={onScheduledLeft}
            onFoldersChanged={onFoldersChanged}
            className="mx-3 mt-3 py-2"
          />
        )
      }
      invitation={
        invitation !== null && (
          <InvitationCard
            key={key}
            accountId={accountId}
            folder={member.folder}
            uid={member.uid}
            uidValidity={member.uidValidity}
            invitation={invitation}
            sender={content.headerFrom?.[0]}
          />
        )
      }
      foldQuote={foldQuote}
    />
  )
}
