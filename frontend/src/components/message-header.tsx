/**
 * The reading pane's header pieces, shared by a single message and every message of a
 * conversation: the subject row, an open message's header and a folded message's line.
 *
 * An open message's header: the sender with avatar and name (address on hover), recipients on
 * one line ("to me", "to Alice, +2") and the friendly date beside the name. The name opens the
 * person menu, the recipients line reveals the full From/To/Cc. A folded message's line keeps
 * the avatar, name and date where the header has them, with a preview in place of the
 * recipients. `compact` (phones) uses a smaller avatar and subject, so the mail keeps most of the
 * screen. In a conversation the person's own messages are from `me`. The person's own messages
 * wear their account's avatar, as the account menu does, whatever name they were sent under.
 */
import { useId, useState, type ReactNode } from 'react'
import { ChevronDownIcon } from 'lucide-react'
import { PersonMenu } from '@/components/person-menu'
import { Avatar, AvatarFallback } from '@eigenpost/ui/components/avatar'
import { Skeleton } from '@eigenpost/ui/components/skeleton'
import { useClock } from '@/hooks/use-clock'
import { usePreference } from '@/hooks/use-preference'
import { accountName, formatInitials } from '@/lib/format-address'
import { formatFullDate, formatMessageDate } from '@eigenpost/i18n/format-date'
import { useT, type Translate } from '@/i18n'
import { decodeEncodedWords } from '@/lib/mime'
import { cn } from '@eigenpost/ui/lib/utils'

/** One mailbox as the header shows it; `name` is decoded and empty when there was none. */
export interface HeaderAddress {
  name: string
  email: string
}

export interface MessageHeaderProps {
  /** The sender's name opens the person menu (contacts, copy, search). */
  personMenu?: boolean
  /** The person menu's New message. */
  onWrite?: (person: HeaderAddress) => void
  /** `null` while the sender is not known yet (no envelope, structure still loading). */
  from: HeaderAddress[] | null
  to: HeaderAddress[]
  cc: HeaderAddress[]
  date: string
  /** Lower-cased addresses of every connected mailbox. */
  ownAddresses: string[]
  /** The phone header. */
  compact?: boolean
  /** In a conversation: the person's own messages are from `me`. */
  ownAsMe?: boolean
  /** Buttons on the sender's line, at its end. The details below get the full width under them,
   * so an address isn't cut short beside a column of buttons. */
  actions?: ReactNode
}

/** The name to show for an address: its display name, else the address itself. */
function displayName(address: HeaderAddress): string {
  return address.name.trim() || address.email
}

/** "Name <email>", or the bare email when the name adds nothing. */
function fullAddress(address: HeaderAddress): string {
  const name = address.name.trim()
  if (!name || name.toLowerCase() === address.email.toLowerCase()) return address.email
  return `${name} <${address.email}>`
}

/** The initials on a sender's avatar: the account's for the person's own messages. */
function senderInitials(sender: HeaderAddress | null, fallback: string, own: boolean): string {
  return formatInitials(own && sender !== null ? accountName(sender.email.trim()) : fallback)
}

/** Stands in for the name while the sentence is translated, so the name can be put back isolated. */
const NAME_SLOT = '\uE000'

/** "to Alice, +2": the name in a `<bdi>`, so a name in another script keeps its own direction
 * without reordering the sentence around it. */
function recipientSummary(recipients: HeaderAddress[], own: Set<string>, t: Translate): ReactNode {
  const [first, ...rest] = recipients
  if (!first) return null
  const name = own.has(first.email.toLowerCase()) ? t('reading.header.me') : displayName(first)
  const sentence =
    rest.length > 0
      ? t('reading.header.recipientsMore', { name: NAME_SLOT, more: rest.length })
      : t('reading.header.recipients', { name: NAME_SLOT })
  const [before, ...after] = sentence.split(NAME_SLOT)
  return (
    <>
      {before}
      <bdi>{name}</bdi>
      {after.join(name)}
    </>
  )
}

function DetailRow({
  label,
  addresses,
  own,
  personMenu,
  onWrite,
}: {
  label: string
  addresses: HeaderAddress[]
  own: Set<string>
  personMenu: boolean
  onWrite?: (person: HeaderAddress) => void
}) {
  if (addresses.length === 0) return null
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      {/* One person a line: the name, then the address muted, cut to fit. A click on a name
          opens the person's card, with the address in full; a right-click, their menu. */}
      <dd className="flex min-w-0 flex-col items-start text-foreground pointer-coarse:gap-2.5">
        {addresses.map((address, index) => {
          const name = address.name.trim()
          const email = address.email.trim()
          const line = (
            <>
              <span dir="auto" className="bidi-start max-w-full shrink-0 truncate">{name || email}</span>
              {name && email && <span dir="auto" className="bidi-start min-w-0 truncate text-muted-foreground">{email}</span>}
            </>
          )
          return personMenu && email !== '' ? (
            <PersonMenu
              key={index}
              person={address}
              onWrite={onWrite}
              own={own.has(email.toLowerCase())}
              trigger={
                <button
                  type="button"
                  className="relative -mx-1 flex max-w-full min-w-0 cursor-pointer items-baseline gap-1.5 rounded-md px-1 text-start outline-none after:absolute after:inset-0 hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:after:-inset-y-3"
                >
                  {line}
                </button>
              }
            />
          ) : (
            <span key={index} className="flex max-w-full min-w-0 items-baseline gap-1.5">
              {line}
            </span>
          )
        })}
      </dd>
    </>
  )
}

export function MessageHeader({
  from,
  to,
  cc,
  date,
  ownAddresses,
  compact = false,
  ownAsMe = false,
  personMenu = false,
  onWrite,
  actions,
}: MessageHeaderProps) {
  // Recipients expanded: the details start open.
  const recipientsExpanded = usePreference('recipientsExpanded')
  const [expanded, setExpanded] = useState(recipientsExpanded)
  const detailsId = useId()
  const clock = useClock()
  const t = useT()

  const sender = from?.[0] ?? null
  const senderName = sender ? displayName(sender) : t('reading.header.unknownSender')
  const own = new Set(ownAddresses.map((address) => address.trim().toLowerCase()))
  // A conversation names the person's own messages `me`, as its folded lines and the list do;
  // the address stays in the tooltip and the details.
  const isOwn = sender !== null && own.has(sender.email.trim().toLowerCase())
  const shownName = ownAsMe && isOwn ? t('reading.header.me') : senderName
  const recipients = [...to, ...cc]
  const summary = recipientSummary(recipients, own, t)
  const hasDetails = recipients.length > 0
  const dateLabel = date ? formatMessageDate(date, undefined, undefined, clock) : ''

  const lineButton =
    '-mx-1.5 flex max-w-full cursor-pointer min-w-0 rounded-md px-1.5 py-0.5 text-start outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 pointer-coarse:items-center'
  const nameClass = 'min-w-0 truncate font-medium text-foreground'
  const name =
    personMenu && sender !== null && sender.email.trim() !== '' ? (
      <PersonMenu
        person={sender}
        own={isOwn}
        onWrite={onWrite}
        trigger={
          // On touch its 44 px reach above the line into the header's padding, with the name at
          // its foot, so the recipients' target below it doesn't cover its lower part.
          <button
            type="button"
            title={fullAddress(sender)}
            className={cn(lineButton, 'shrink pointer-coarse:-mt-2.5 pointer-coarse:items-end', nameClass)}
          >
            {/* A flex button draws no ellipsis itself: its text does. */}
            <span dir="auto" className="bidi-start truncate">{shownName}</span>
          </button>
        }
      />
    ) : (
      <span dir="auto" className={nameClass} title={sender ? fullAddress(sender) : undefined}>
        {shownName}
      </span>
    )

  const senderLine = (
    <span className="flex max-w-full min-w-0 items-baseline gap-2">
      {name}
      {dateLabel && (
        <time
          dateTime={date}
          title={formatFullDate(date, undefined, clock)}
          className="shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
        >
          {dateLabel}
        </time>
      )}
    </span>
  )
  const summaryLine = summary && (
    <span className={cn('flex max-w-full min-w-0 items-center gap-0.5 text-muted-foreground', compact && 'text-xs')}>
      <span className="truncate">{summary}</span>
      {hasDetails && (
        <ChevronDownIcon
          aria-hidden
          className={cn('size-3.5 shrink-0 transition-transform duration-(--motion-fast) ease-motion', expanded && 'rotate-180')}
        />
      )}
    </span>
  )

  return (
    <div className={cn('flex min-w-0 flex-1 flex-col', compact ? 'gap-2' : 'gap-3')}>
      <div className={cn('flex min-w-0 items-center', compact ? 'gap-2.5' : 'gap-3')}>
        {from === null ? (
          <>
            <Skeleton className={cn('shrink-0 rounded-full', compact ? 'size-8' : 'size-10')} />
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <Skeleton className="h-3.5 w-40 max-w-full" />
              <Skeleton className="h-3 w-24 max-w-full" />
            </div>
            {/* In place while the sender loads, disabled until the message is there. */}
            {actions}
          </>
        ) : (
          <>
            <Avatar size={compact ? 'default' : 'lg'} aria-hidden>
              <AvatarFallback className="font-medium">{senderInitials(sender, senderName, isOwn)}</AvatarFallback>
            </Avatar>
            <div className="flex min-w-0 flex-1 flex-col items-start text-sm">
              {senderLine}
              {summaryLine &&
                (hasDetails ? (
                  <button
                    type="button"
                    aria-expanded={expanded}
                    aria-controls={expanded ? detailsId : undefined}
                    onClick={() => setExpanded((open) => !open)}
                    // On touch both lines are 44 px targets: this one starts where the
                    // name's ends, with its text at its top, and its lower half reaches over
                    // the block's padding instead of pushing the line down.
                    className={cn(lineButton, 'pointer-coarse:-mb-6 pointer-coarse:items-start')}
                  >
                    {summaryLine}
                  </button>
                ) : (
                  summaryLine
                ))}
            </div>
            {actions}
          </>
        )}
      </div>
      {expanded && hasDetails && (
        <dl
          id={detailsId}
          className={cn(
            // On touch a name's target reaches 12 px above and below its line without taking that space,
            // so the lines keep the spacing of text; the wider gap keeps neighbouring targets apart.
            'grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs select-text pointer-coarse:gap-y-2.5',
            compact ? 'ms-10.5' : 'ms-13',
          )}
        >
          <DetailRow label={t('reading.header.from')} addresses={sender ? [sender] : []} own={own} personMenu={personMenu} onWrite={onWrite} />
          <DetailRow label={t('reading.header.to')} addresses={to} own={own} personMenu={personMenu} onWrite={onWrite} />
          <DetailRow label={t('reading.header.cc')} addresses={cc} own={own} personMenu={personMenu} onWrite={onWrite} />
        </dl>
      )}
    </div>
  )
}

/** The subject row above the messages: the subject, then `children` (Expand all) centred on its
 * first line. On a phone it is clamped to two lines, the whole subject in its title. */
export function MessageSubject({
  subject,
  compact = false,
  mark,
  children,
}: {
  subject: string
  compact?: boolean
  /** A small state mark that follows the subject's last word (Muted). */
  mark?: ReactNode
  children?: ReactNode
}) {
  const decoded = decodeEncodedWords(subject)
  const size = compact ? 'text-lg' : 'text-2xl'
  return (
    <div className={cn('flex items-start gap-3 px-3', compact ? 'pt-2' : 'pt-3 pb-1')}>
      <h1
        title={compact ? decoded : undefined}
        dir="auto"
        className={cn(
          'bidi-start min-w-0 flex-1 leading-snug font-semibold tracking-tight wrap-break-word',
          size,
          compact ? 'line-clamp-2' : 'text-balance',
        )}
      >
        {decoded}
        {mark && <span className="ms-2 inline-flex align-[-0.05em]">{mark}</span>}
      </h1>
      {/* One line of the subject tall, however tall the button: the row is as tall with it as
          without, so a conversation's messages start where a single message's do. */}
      {children && <div className={cn('flex h-lh shrink-0 items-center leading-snug', size)}>{children}</div>}
    </div>
  )
}

/** A folded message: the header's avatar, name and date in the same places, and a one-line
 * preview where the recipients would be. Spans only, to sit inside the button that opens it. */
export function FoldedMessageHeader({
  from,
  date,
  preview,
  ownAddresses,
  compact = false,
  unread = false,
}: {
  from: HeaderAddress[]
  date: string
  preview: string
  ownAddresses: string[]
  compact?: boolean
  unread?: boolean
}) {
  const clock = useClock()
  const t = useT()
  const sender = from[0] ?? null
  const senderName = sender ? displayName(sender) : t('reading.header.unknownSender')
  const isOwn = sender !== null && ownAddresses.some((address) => address.trim().toLowerCase() === sender.email.trim().toLowerCase())
  const dateLabel = date ? formatMessageDate(date, undefined, undefined, clock) : ''
  return (
    <span className={cn('flex min-w-0 items-center', compact ? 'gap-2.5' : 'gap-3')}>
      <Avatar size={compact ? 'default' : 'lg'} aria-hidden>
        <AvatarFallback className="font-medium">{senderInitials(sender, senderName, isOwn)}</AvatarFallback>
      </Avatar>
      <span className="flex min-w-0 flex-1 flex-col items-start text-sm">
        {/* The same line heights as the header's name and recipients buttons. */}
        <span className="flex max-w-full min-w-0 items-baseline gap-2 py-0.5">
          {unread && (
            <span role="img" aria-label={t('reading.conversationView.unread')} className="inline-block size-2 shrink-0 self-center rounded-full bg-brand-text" />
          )}
          <span
            dir="auto"
            title={sender ? fullAddress(sender) : undefined}
            className={cn('bidi-start min-w-0 truncate text-foreground', unread ? 'font-semibold' : 'font-medium')}
          >
            {isOwn ? t('reading.header.me') : senderName}
          </span>
          {dateLabel && (
            <time
              dateTime={date}
              title={formatFullDate(date, undefined, clock)}
              className="shrink-0 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
            >
              {dateLabel}
            </time>
          )}
        </span>
        <span dir="auto" className={cn('bidi-start max-w-full truncate py-0.5 text-muted-foreground', compact && 'text-xs')}>
          {preview}
        </span>
      </span>
    </span>
  )
}
