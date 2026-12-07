/**
 * A guest's answer as a small icon, and guests shown as chips that can't be changed (an event
 * someone else organises). The editable guests use the compose address field with this icon.
 */
import { CircleCheckIcon, CircleHelpIcon, CircleXIcon, ClockIcon } from 'lucide-react'
import type { Attendee, AttendeeStatus } from '@eigenpost/api/types'
import { useT } from '@/i18n'
import { ANSWER_LABELS, useGuestTitle } from './guest-title'

const ICONS: Record<AttendeeStatus, typeof ClockIcon> = {
  accepted: CircleCheckIcon,
  tentative: CircleHelpIcon,
  declined: CircleXIcon,
  needs_action: ClockIcon,
}

export function GuestStatusIcon({ status }: { status: AttendeeStatus }) {
  const t = useT()
  const Icon = ICONS[status]
  return (
    <span className="flex shrink-0 text-muted-foreground">
      <Icon aria-hidden="true" className="size-3.5" />
      <span className="sr-only">{t(ANSWER_LABELS[status])}</span>
    </span>
  )
}

export function GuestList({ guests }: { guests: Attendee[] }) {
  const title = useGuestTitle()
  return (
    <ul className="flex flex-wrap gap-1">
      {guests.map((guest) => (
        <li
          key={guest.address.toLowerCase()}
          title={title(guest, guest.status)}
          className="flex max-w-full items-center gap-1 rounded-md bg-muted px-2 py-0.5 text-xs"
        >
          <GuestStatusIcon status={guest.status} />
          <span dir="auto" className="truncate">
            {guest.name || guest.address}
          </span>
        </li>
      ))}
    </ul>
  )
}
