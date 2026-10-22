/**
 * The open message's header (spec 019 R6): the subject first, then the sender with avatar
 * and name (address on hover and in the details), recipients on one line ("to me",
 * "to Alice, +2") and the friendly date. One disclosure reveals the full From/To/Cc.
 */
import { useId, useState } from 'react'
import { ChevronDownIcon } from 'lucide-react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Skeleton } from '@/components/ui/skeleton'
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
  subject: string
  /** `null` while the sender is not known yet (no envelope, structure still loading). */
  from: HeaderAddress[] | null
  to: HeaderAddress[]
  cc: HeaderAddress[]
  date: string
  /** Lower-cased addresses of every connected mailbox. */
  ownAddresses: string[]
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

export function MessageHeader({ subject, from, to, cc, date, ownAddresses }: MessageHeaderProps) {
  const [expanded, setExpanded] = useState(false)
  const detailsId = useId()

  const sender = from?.[0] ?? null
  const senderName = sender ? displayName(sender) : 'Unknown sender'
  const own = new Set(ownAddresses.map((address) => address.trim().toLowerCase()))
  const recipients = [...to, ...cc]
  const summary = recipientSummary(recipients, own)
  const hasDetails = recipients.length > 0 || (sender !== null && senderName !== sender.email)
  const dateLabel = date ? formatMessageDate(date) : ''

  const senderText = (
    <>
      <span className="max-w-full truncate font-medium text-foreground" title={sender ? fullAddress(sender) : undefined}>
        {senderName}
      </span>
      {summary && (
        <span className="flex max-w-full min-w-0 items-center gap-0.5 text-muted-foreground">
          <span className="truncate">{summary}</span>
          {hasDetails && (
            <ChevronDownIcon
              aria-hidden
              className={cn('size-3.5 shrink-0 transition-transform', expanded && 'rotate-180')}
            />
          )}
        </span>
      )}
    </>
  )

  return (
    <div className="flex flex-col gap-4 px-1 pt-3 pb-1">
      <h1 className="text-xl leading-snug font-semibold tracking-tight text-balance wrap-break-word">
        {decodeEncodedWords(subject)}
      </h1>
      <div className="flex flex-col gap-3">
        <div className="flex min-w-0 items-center gap-3">
          {from === null ? (
            <>
              <Skeleton className="size-10 shrink-0 rounded-full" />
              <div className="flex min-w-0 flex-1 flex-col gap-2">
                <Skeleton className="h-3.5 w-40 max-w-full" />
                <Skeleton className="h-3 w-24 max-w-full" />
              </div>
            </>
          ) : (
            <>
              <Avatar size="lg" aria-hidden>
                <AvatarFallback className="font-medium">{formatInitials(senderName)}</AvatarFallback>
              </Avatar>
              {hasDetails ? (
                <button
                  type="button"
                  aria-expanded={expanded}
                  aria-controls={expanded ? detailsId : undefined}
                  onClick={() => setExpanded((open) => !open)}
                  className="-mx-1.5 flex min-w-0 flex-1 flex-col items-start rounded-md px-1.5 py-0.5 text-left text-sm outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring pointer-coarse:min-h-11 pointer-coarse:justify-center"
                >
                  {senderText}
                </button>
              ) : (
                <div className="flex min-w-0 flex-1 flex-col text-sm">{senderText}</div>
              )}
            </>
          )}
          {dateLabel && (
            <time
              dateTime={date}
              title={formatFullDate(date)}
              className="shrink-0 self-start pt-0.5 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
            >
              {dateLabel}
            </time>
          )}
        </div>
        {expanded && hasDetails && (
          <dl
            id={detailsId}
            className="ml-13 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs select-text"
          >
            <DetailRow label="From" addresses={sender ? [sender] : []} />
            <DetailRow label="To" addresses={to} />
            <DetailRow label="Cc" addresses={cc} />
          </dl>
        )}
      </div>
    </div>
  )
}
