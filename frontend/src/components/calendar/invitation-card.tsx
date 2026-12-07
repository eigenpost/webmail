/**
 * The invitation a message carries, between its header and its body: a request to answer, a guest's
 * reply to record, or a cancellation to apply. Answers go to the account's own calendar; there is
 * no calendar to pick. The card follows what the server answers, and tells the calendar views to
 * load again.
 */
import { useContext, useEffect, useState } from 'react'
import { useNavigate } from 'react-router'
import { CalendarIcon, CheckIcon } from 'lucide-react'
import type { AttendeeStatus, CalendarEvent, Invitation } from '@eigenpost/api/types'
import { Button } from '@eigenpost/ui/components/button'
import { UnavailableIf } from '@eigenpost/ui/components/unavailable'
import { useNotify } from '@eigenpost/ui/lib/notify'
import { cn } from '@eigenpost/ui/lib/utils'
import { CalendarContext } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { useT, type TranslationKey } from '@/i18n'
import { useDefaultCalendar } from './calendar-hooks'
import { ApiError, answerInvitation, applyInvitation, listEvents } from '@/lib/api'
import { addDays, dayKey, eventEnd, eventStart, startOfDay } from '@/lib/calendar-dates'
import { formatEventWhen } from '@/lib/calendar-format'
import { rememberInvitation } from '@/lib/mail-cache/read-through'
import { CALENDAR_PATH } from './calendar-panel'

type Answer = 'accepted' | 'tentative' | 'declined'

const REPLIED: Record<AttendeeStatus, TranslationKey> = {
  accepted: 'calendar.invitation.replied.accepted',
  tentative: 'calendar.invitation.replied.tentative',
  declined: 'calendar.invitation.replied.declined',
  needs_action: 'calendar.invitation.replied.needs_action',
}

const ANSWERS = [
  { value: 'accepted', label: 'calendar.invitation.accept' },
  { value: 'tentative', label: 'calendar.invitation.maybe' },
  { value: 'declined', label: 'calendar.invitation.decline' },
] as const

export interface InvitationCardProps {
  accountId: string
  folder: string
  uid: number
  uidValidity?: number
  invitation: Invitation
  /** The message's sender, for a reply's "Bob accepted". */
  sender?: { name: string; email: string }
}

/** When the occurrence the invitation is about starts: the event's start for the whole event. */
function occurrenceStart(invitation: Invitation): Date {
  return eventStart({ start: invitation.occurrence ?? invitation.start, allDay: invitation.allDay })
}

/** The calendar's copy of the invited event, `null` when the calendar hasn't got it, `undefined`
 * while asking or when asking failed. Asked again whenever the calendar changes. */
function useCalendarCopy(accountId: string, invitation: Invitation, version: number, enabled: boolean) {
  const [result, setResult] = useState<{ key: string; event: CalendarEvent | null; failed: boolean } | null>(null)
  const eventId = invitation.eventId
  const occurrence = invitation.occurrence
  const start = occurrenceStart(invitation).getTime()
  const key = `${accountId}|${eventId ?? ''}|${occurrence ?? ''}|${start}|${version}`
  useEffect(() => {
    if (!enabled || eventId === null) return
    const controller = new AbortController()
    // A day either side: all-day events are read in the calendar's zone, which can differ from this one.
    const day = startOfDay(new Date(start))
    const range = { from: addDays(day, -1).toISOString(), to: addDays(day, 2).toISOString() }
    const ask = async () => {
      try {
        const events = await listEvents(accountId, range, { signal: controller.signal })
        const found =
          events.find((event) => event.eventId === eventId && (occurrence === null || event.occurrence === occurrence)) ??
          null
        setResult({ key, event: found, failed: false })
      } catch (err) {
        if (controller.signal.aborted) return
        console.warn('Reading the invited event failed', err)
        setResult({ key, event: null, failed: true })
      }
    }
    void ask()
    return () => controller.abort()
  }, [accountId, eventId, occurrence, start, key, enabled])
  return result !== null && result.key === key ? result : undefined
}

export function InvitationCard({ accountId, folder, uid, uidValidity, invitation: received, sender }: InvitationCardProps) {
  const t = useT()
  const clock = useClock()
  const notify = useNotify()
  const navigate = useNavigate()
  // Read without the throwing hook: a message can render outside the signed-in app (its own window).
  const calendar = useContext(CalendarContext)
  const defaultOf = useDefaultCalendar()
  const [invitation, setInvitation] = useState(received)
  const [busy, setBusy] = useState<Answer | 'apply' | null>(null)
  const [applied, setApplied] = useState(false)
  const [noServer, setNoServer] = useState(false)

  const account = calendar?.sources.find((entry) => entry.kind === 'account' && entry.id === accountId)
  const accountStatus = account?.status
  const unavailable = noServer || accountStatus === 'unavailable'
  const copy = useCalendarCopy(
    accountId,
    invitation,
    calendar?.version ?? 0,
    !unavailable && invitation.inCalendar && invitation.method !== 'cancel',
  )

  async function act(run: () => Promise<Invitation>, kind: Answer | 'apply') {
    setBusy(kind)
    try {
      const next = await run()
      setInvitation(next)
      if (kind === 'apply') setApplied(true)
      calendar?.eventsChanged()
      rememberInvitation({ accountId, folder, uid, uidValidity }, next).catch((err: unknown) => {
        // Reopening the message shows the answer from before until it is fetched again.
        console.warn('Keeping the invitation failed', err)
      })
    } catch (err) {
      if (err instanceof ApiError && err.code === 'no_calendar_server') setNoServer(true)
      if (err instanceof ApiError && err.code === 'invitation_outdated') setInvitation((prev) => ({ ...prev, outdated: true }))
      notify({ tone: 'danger', text: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(null)
    }
  }

  // A new event goes to the person's default calendar; without a known one the server picks the first writable.
  const target = account?.status === 'ready' ? defaultOf(accountId, account.calendars) : undefined
  const answer = (value: Answer) =>
    void act(
      () => answerInvitation(accountId, folder, uid, { answer: value, ...(target !== undefined ? { calendarId: target.id } : {}) }),
      value,
    )
  const apply = () => void act(() => applyInvitation(accountId, folder, uid), 'apply')

  function openInCalendar() {
    if (copy?.event) {
      calendar?.openEditor({ kind: 'edit', event: { ...copy.event, sourceId: accountId, sourceKind: 'account' } })
      return
    }
    void navigate(`${CALENDAR_PATH}?day=${dayKey(occurrenceStart(invitation))}`)
  }

  const start = occurrenceStart(invitation)
  const end = new Date(start.getTime() + (eventEnd(invitation).getTime() - eventStart(invitation).getTime()))
  const organizer = invitation.organizer
  // The organiser's own copy, in Sent: there is nothing for them to answer.
  const ownInvitation =
    organizer !== null && account !== undefined && organizer.address.toLowerCase() === account.name.toLowerCase()
  const reason = unavailable
    ? t('calendar.sheet.unavailable')
    : invitation.outdated
      ? t('calendar.invitation.outdated')
      : undefined
  const person =
    sender !== undefined && sender.email.toLowerCase() === invitation.from.toLowerCase() && sender.name.trim() !== ''
      ? sender.name
      : invitation.from

  // A reply is worth recording while the calendar shows another answer for its sender.
  const replyStatus: AttendeeStatus = invitation.status ?? 'needs_action'
  const recorded = copy?.event?.attendees.find((attendee) => attendee.address.toLowerCase() === invitation.from.toLowerCase())
  const replyNeedsUpdate =
    invitation.inCalendar && !applied && copy !== undefined && (copy.failed || (copy.event !== null && recorded?.status !== replyStatus))
  const cancelNeedsRemoval = invitation.inCalendar && !applied

  const applyButton = (label: string) => (
    <UnavailableIf reason={reason}>
      <Button type="button" variant="outline" size="sm" disabled={busy !== null} onClick={apply}>
        {label}
      </Button>
    </UnavailableIf>
  )

  return (
    <section
      aria-label={t('calendar.invitation.label')}
      className="mx-3 mt-3 flex flex-col gap-3 rounded-xl p-3 ring-1 ring-foreground/10"
    >
      <div className="flex min-w-0 items-start gap-2.5">
        <CalendarIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        <div className="flex min-w-0 flex-col gap-0.5 text-sm">
          <p dir="auto" className="font-medium break-words">
            {invitation.title.trim() === '' ? t('calendar.event.untitled') : invitation.title}
          </p>
          <p className="text-muted-foreground tabular-nums">{formatEventWhen(start, end, invitation.allDay, clock)}</p>
          {organizer !== null && (
            <p className="truncate text-muted-foreground">
              {t('calendar.invitation.organizer', { person: organizer.name.trim() || organizer.address })}
            </p>
          )}
        </div>
      </div>

      {invitation.method === 'request' && (
        <div className="flex flex-wrap items-center gap-2">
          {!ownInvitation && (
            <div role="group" aria-label={t('calendar.invitation.answer')} className="flex flex-wrap gap-1.5">
              {ANSWERS.map((item) => {
                const pressed = invitation.status === item.value
                return (
                  <UnavailableIf key={item.value} reason={reason}>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      aria-pressed={pressed}
                      disabled={busy !== null}
                      onClick={() => {
                        if (!pressed) answer(item.value)
                      }}
                      className={cn(pressed && 'border-foreground/30 bg-muted text-foreground hover:bg-muted dark:bg-input/60')}
                    >
                      {pressed && <CheckIcon data-icon="inline-start" aria-hidden="true" />}
                      {t(item.label)}
                    </Button>
                  </UnavailableIf>
                )
              })}
            </div>
          )}
          {invitation.inCalendar && !unavailable && calendar !== null && (
            <Button type="button" variant="ghost" size="sm" className="ms-auto" onClick={openInCalendar}>
              {t('calendar.invitation.open')}
            </Button>
          )}
        </div>
      )}

      {/* Without a calendar server the buttons stay, disabled with the reason. */}
      {invitation.method === 'reply' && (
        <div className="flex flex-wrap items-center gap-2">
          <p dir="auto" className="min-w-0 flex-1 text-sm">
            {t(REPLIED[replyStatus], { person })}
          </p>
          {(replyNeedsUpdate || unavailable) && applyButton(t('calendar.invitation.update'))}
        </div>
      )}

      {invitation.method === 'cancel' && (
        <div className="flex flex-wrap items-center gap-2">
          <p className="min-w-0 flex-1 text-sm font-medium text-destructive">{t('calendar.invitation.cancelled')}</p>
          {(cancelNeedsRemoval || unavailable) && applyButton(t('calendar.invitation.remove'))}
        </div>
      )}

      {reason !== undefined && <p className="-mt-1 text-sm text-muted-foreground">{reason}</p>}
    </section>
  )
}
