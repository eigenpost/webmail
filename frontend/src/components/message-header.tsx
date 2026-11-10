/**
 * The open message's header: the subject first, then the sender with avatar
 * and name (address on hover and in the details), recipients on one line ("to me",
 * "to Alice, +2") and the friendly date beside the name. One disclosure reveals the full
 * From/To/Cc. `compact` (phones, R15) clamps the subject to two lines and uses a smaller
 * avatar, so the mail keeps most of the screen. In a conversation card the person's own
 * messages are from `me`.
 */
import { useId, useState } from 'react'
import { ChevronDownIcon } from 'lucide-react'
import { AddToContacts } from '@/components/add-to-contacts'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Skeleton } from '@/components/ui/skeleton'
import { useClock } from '@/hooks/use-clock'
import { usePreference } from '@/hooks/use-preference'
import { formatInitials } from '@/lib/format-address'
import { formatFullDate, formatMessageDate } from '@/lib/format-date'
import { decodeEncodedWords } from '@/lib/mime'
import { cn } from '@/lib/utils'

/** One mailbox as the header shows it; `name` is decoded and empty when there was none. */
export interface HeaderAddress {
  name: string
  email: string
}

export interface MessageHeaderProps {
  /** Offers "Add to contacts" for the sender in the details. */
  addContact?: boolean
  /** Absent in a conversation card: the conversation's header carries it. */
  subject?: string
  /** `null` while the sender is not known yet (no envelope, structure still loading). */
  from: HeaderAddress[] | null
  to: HeaderAddress[]
  cc: HeaderAddress[]
  date: string
  /** Lower-cased addresses of every connected mailbox. */
  ownAddresses: string[]
  /** The phone header. */
  compact?: boolean
  /** An expanded conversation card's header: the sender line collapses the
   * card, and the recipients line alone opens the details. */
  onCollapse?: () => void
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

function recipientSummary(recipients: HeaderAddress[], own: Set<string>): string {
  const [first, ...rest] = recipients
  if (!first) return ''
  const firstLabel = own.has(first.email.toLowerCase()) ? 'me' : displayName(first)
  return rest.length > 0 ? `to ${firstLabel}, +${rest.length}` : `to ${firstLabel}`
}

function DetailRow({ label, addresses }: { label: string; addresses: HeaderAddress[] }) {
  if (addresses.length === 0) return null
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 wrap-break-word text-foreground">{addresses.map(fullAddress).join(', ')}</dd>
    </>
  )
}

export function MessageHeader({
  subject,
  from,
  to,
  cc,
  date,
  ownAddresses,
  compact = false,
  onCollapse,
  addContact = false,
}: MessageHeaderProps) {
  // Recipients expanded: the details start open.
  const recipientsExpanded = usePreference('recipientsExpanded')
  const [expanded, setExpanded] = useState(recipientsExpanded)
  const detailsId = useId()
  const clock = useClock()

  const sender = from?.[0] ?? null
  const senderName = sender ? displayName(sender) : 'Unknown sender'
  const own = new Set(ownAddresses.map((address) => address.trim().toLowerCase()))
  // A card names the person's own messages `me`, as its collapsed line and the list do;
  // the address stays in the tooltip and the details.
  const shownName = onCollapse && sender !== null && own.has(sender.email.trim().toLowerCase()) ? 'me' : senderName
  const recipients = [...to, ...cc]
  const summary = recipientSummary(recipients, own)
  const hasDetails = recipients.length > 0 || (sender !== null && senderName !== sender.email)
  const dateLabel = date ? formatMessageDate(date, undefined, undefined, clock) : ''
  const decodedSubject = subject === undefined ? null : decodeEncodedWords(subject)

  const senderLine = (
    <span className="flex max-w-full min-w-0 items-baseline gap-2">
      <span className="min-w-0 truncate font-medium text-foreground" title={sender ? fullAddress(sender) : undefined}>
        {shownName}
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
  )
  const summaryLine = summary && (
    <span className={cn('flex max-w-full min-w-0 items-center gap-0.5 text-muted-foreground', compact && 'text-xs')}>
      <span className="truncate">{summary}</span>
      {hasDetails && (
        <ChevronDownIcon
          aria-hidden
          className={cn('size-3.5 shrink-0 transition-transform', expanded && 'rotate-180')}
        />
      )}
    </span>
  )
  const senderText = (
    <>
      {senderLine}
      {summaryLine}
    </>
  )
  const lineButton =
    '-mx-1.5 flex max-w-full cursor-pointer min-w-0 rounded-md px-1.5 py-0.5 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 pointer-coarse:items-center'

  return (
    <div className={cn('flex flex-col', decodedSubject === null ? 'min-w-0 flex-1' : compact ? 'gap-2' : 'gap-4 pt-3 pb-1')}>
      {decodedSubject !== null && (
        <h1
          title={compact ? decodedSubject : undefined}
          className={cn(
            'leading-snug font-semibold tracking-tight wrap-break-word',
            compact ? 'line-clamp-2 text-lg' : 'text-2xl text-balance',
          )}
        >
          {decodedSubject}
        </h1>
      )}
      <div className={cn('flex flex-col', compact ? 'gap-2' : 'gap-3')}>
        <div className={cn('flex min-w-0 items-center', compact ? 'gap-2.5' : 'gap-3')}>
          {from === null ? (
            <>
              <Skeleton className={cn('shrink-0 rounded-full', compact ? 'size-8' : 'size-10')} />
              <div className="flex min-w-0 flex-1 flex-col gap-2">
                <Skeleton className="h-3.5 w-40 max-w-full" />
                <Skeleton className="h-3 w-24 max-w-full" />
              </div>
            </>
          ) : (
            <>
              <Avatar size={compact ? 'default' : 'lg'} aria-hidden>
                <AvatarFallback className="font-medium">{formatInitials(senderName)}</AvatarFallback>
              </Avatar>
              {onCollapse ? (
                <div className="flex min-w-0 flex-1 flex-col items-start text-sm">
                  <button type="button" aria-expanded={true} data-card-toggle="" onClick={onCollapse} className={lineButton}>
                    {senderLine}
                  </button>
                  {summaryLine &&
                    (hasDetails ? (
                      <button
                        type="button"
                        aria-expanded={expanded}
                        aria-controls={expanded ? detailsId : undefined}
                        onClick={() => setExpanded((open) => !open)}
                        className={lineButton}
                      >
                        {summaryLine}
                      </button>
                    ) : (
                      summaryLine
                    ))}
                </div>
              ) : hasDetails ? (
                <button
                  type="button"
                  aria-expanded={expanded}
                  aria-controls={expanded ? detailsId : undefined}
                  onClick={() => setExpanded((open) => !open)}
                  className="-mx-1.5 flex min-w-0 flex-1 flex-col items-start rounded-md px-1.5 py-0.5 text-left text-sm outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 pointer-coarse:justify-center"
                >
                  {senderText}
                </button>
              ) : (
                <div className="flex min-w-0 flex-1 flex-col text-sm">{senderText}</div>
              )}
            </>
          )}
        </div>
        {expanded && hasDetails && (
          <dl
            id={detailsId}
            className={cn(
              'grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs select-text',
              compact ? 'ml-10.5' : 'ml-13',
            )}
          >
            <DetailRow label="From" addresses={sender ? [sender] : []} />
            <DetailRow label="To" addresses={to} />
            <DetailRow label="Cc" addresses={cc} />
          </dl>
        )}
        {addContact && expanded && sender !== null && !own.has(sender.email.trim().toLowerCase()) && (
          <AddToContacts sender={sender} className={compact ? 'ml-10.5' : 'ml-13'} />
        )}
      </div>
    </div>
  )
}
