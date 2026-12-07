/**
 * The event editor: a dialog (a sheet from the bottom on phones) for a new event or an occurrence.
 * A repeating occurrence asks whether a change or a delete covers this event or all of them. When
 * the server holds a newer copy, the person's edits stay in the fields until they choose: take the
 * newer copy, or save theirs over it.
 */
import { useId, useMemo, useState, type FormEvent, type ReactNode } from 'react'
import type {
  AttendeeStatus,
  Calendar,
  CalendarEvent,
  CalendarEventInput,
  CalendarPerson,
  EventColor,
  EventScope,
  Repeat,
} from '@eigenpost/api/types'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { Button } from '@eigenpost/ui/components/button'
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from '@eigenpost/ui/components/combobox'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Notice } from '@eigenpost/ui/components/notice'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { Sheet, SheetContent, SheetTitle } from '@eigenpost/ui/components/sheet'
import { Switch } from '@eigenpost/ui/components/switch'
import { Textarea } from '@eigenpost/ui/components/textarea'
import { Unavailable } from '@eigenpost/ui/components/unavailable'
import { AddressField } from '@/components/compose/address-field'
import { ownerOf, useCalendar, type EditorRequest } from '@/context/calendar-context'
import { useClock } from '@/hooks/use-clock'
import { useContacts, withContactsFirst } from '@/hooks/use-contacts'
import { useCorrespondents } from '@/hooks/use-correspondents'
import { useLayoutMode } from '@/hooks/use-layout-mode'
import { useT } from '@/i18n'
import { ApiError, createEvent, deleteEvent, updateEvent } from '@/lib/api'
import {
  addDays,
  atMinutes,
  calendarKey,
  dayKey,
  eventEnd,
  eventStart,
  fromZoned,
  localTimeZone,
  parseDayKey,
  zonedParts,
  type SourceEvent,
} from '@/lib/calendar-dates'
import { formatDayMonth, formatTime, formatWeekdayLong } from '@/lib/calendar-format'
import { formatAddressList, parseAddressList } from '@/lib/reply'
import { NEW_EVENT_REMINDER, useDefaultCalendar } from './calendar-hooks'
import { eventColour, SWATCHES } from './colours'
import { GuestList, GuestStatusIcon } from './guest-status'
import { useGuestTitle } from './guest-title'

export const LAST_CALENDAR_KEY = 'imapio-last-calendar' // Stored name, kept from before the rename.
const REMINDERS = [null, 0, 5, 10, 30, 60, 1440] as const

type RepeatChoice = 'none' | 'daily' | 'weekly' | 'monthly' | 'yearly' | 'custom' | 'kept'
type Freq = 'daily' | 'weekly' | 'monthly' | 'yearly'
type Ends = 'never' | 'until' | 'count'

interface Draft {
  title: string
  allDay: boolean
  startDay: string
  startMinutes: number
  /** All-day: the last day, inclusive; the server's end is the day after. */
  endDay: string
  endMinutes: number
  /** The event's length in minutes while the start date is half typed, for the end to keep. */
  heldLength?: number
  timeZone: string
  repeat: RepeatChoice
  freq: Freq
  interval: number
  ends: Ends
  until: string
  count: number
  /** `sourceId/calendarId`: where the event is, or goes. */
  calendar: string
  color: EventColor | null
  location: string
  notes: string
  reminder: number | null
  guests: CalendarPerson[]
}

function readLastCalendar(): string | null {
  try {
    return window.localStorage.getItem(LAST_CALENDAR_KEY)
  } catch (err) {
    console.warn('Reading the last calendar failed', err)
    return null
  }
}

function storeLastCalendar(key: string) {
  try {
    window.localStorage.setItem(LAST_CALENDAR_KEY, key)
  } catch (err) {
    // The next new event starts in the first calendar instead.
    console.warn('Saving the last calendar failed', err)
  }
}

function minutesOf(date: Date): number {
  return date.getHours() * 60 + date.getMinutes()
}

/** The day and minutes `date` reads in `timeZone`. */
function wallClock(date: Date, timeZone: string): { day: string; minutes: number } {
  const parts = zonedParts(date, timeZone)
  return { day: dayKey(new Date(parts.year, parts.month - 1, parts.day)), minutes: parts.hour * 60 + parts.minute }
}

function repeatFields(repeat: Repeat | null): Pick<Draft, 'repeat' | 'freq' | 'interval' | 'ends' | 'until' | 'count'> {
  const base = { freq: 'weekly' as Freq, interval: 1, ends: 'never' as Ends, until: '', count: 10 }
  if (repeat === null) return { ...base, repeat: 'none' }
  if ('custom' in repeat) return { ...base, repeat: 'kept' }
  const simple = repeat.interval === 1 && repeat.until === undefined && repeat.count === undefined
  return {
    repeat: simple ? repeat.freq : 'custom',
    freq: repeat.freq,
    interval: repeat.interval,
    ends: repeat.until !== undefined ? 'until' : repeat.count !== undefined ? 'count' : 'never',
    until: repeat.until ?? '',
    count: repeat.count ?? 10,
  }
}

function draftOf(event: SourceEvent): Draft {
  const zone = event.timeZone ?? localTimeZone()
  const start = eventStart(event)
  const end = eventEnd(event)
  const from = event.allDay ? { day: event.start, minutes: 9 * 60 } : wallClock(start, zone)
  const to = event.allDay ? { day: dayKey(addDays(end, -1)), minutes: 10 * 60 } : wallClock(end, zone)
  return {
    title: event.title,
    allDay: event.allDay,
    startDay: from.day,
    startMinutes: from.minutes,
    endDay: to.day,
    endMinutes: to.minutes,
    timeZone: zone,
    ...repeatFields(event.repeat),
    calendar: calendarKey(event.sourceId, event.calendarId),
    color: event.color,
    location: event.location,
    notes: event.notes,
    reminder: event.reminderMinutes,
    guests: event.attendees.map((attendee) => ({ address: attendee.address, name: attendee.name })),
  }
}

function newDraft(start: Date, end: Date, allDay: boolean, calendar: string, reminder: number | null): Draft {
  return {
    title: '',
    allDay,
    startDay: dayKey(start),
    startMinutes: minutesOf(start),
    endDay: dayKey(allDay ? addDays(end, -1) : end),
    endMinutes: minutesOf(end),
    timeZone: localTimeZone(),
    ...repeatFields(null),
    calendar,
    color: null,
    location: '',
    notes: '',
    reminder: allDay ? null : reminder,
    guests: [],
  }
}

/** The draft's start and end as instants (all-day: local midnights, end exclusive). */
function instants(draft: Draft): { start: Date; end: Date } | null {
  const startDay = parseDayKey(draft.startDay)
  const endDay = parseDayKey(draft.endDay)
  if (startDay === null || endDay === null) return null
  if (draft.allDay) return { start: startDay, end: addDays(endDay, 1) }
  return { start: fromZoned(startDay, draft.startMinutes, draft.timeZone), end: fromZoned(endDay, draft.endMinutes, draft.timeZone) }
}

function repeatOf(draft: Draft): Repeat | null {
  switch (draft.repeat) {
    case 'none':
      return null
    case 'kept':
      return { custom: true }
    case 'custom':
      return {
        freq: draft.freq,
        interval: draft.interval,
        ...(draft.ends === 'until' && draft.until !== '' ? { until: draft.until } : {}),
        ...(draft.ends === 'count' ? { count: draft.count } : {}),
      }
    default:
      return { freq: draft.repeat, interval: 1 }
  }
}

function inputOf(draft: Draft): CalendarEventInput | null {
  const times = instants(draft)
  if (times === null) return null
  const calendarId = draft.calendar.slice(draft.calendar.indexOf('/') + 1)
  return {
    calendarId,
    title: draft.title.trim(),
    start: draft.allDay ? draft.startDay : times.start.toISOString(),
    end: draft.allDay ? dayKey(times.end) : times.end.toISOString(),
    allDay: draft.allDay,
    timeZone: draft.allDay ? null : draft.timeZone,
    location: draft.location.trim(),
    color: draft.color,
    notes: draft.notes,
    reminderMinutes: draft.reminder,
    repeat: repeatOf(draft),
    attendees: draft.guests,
  }
}

/** The draft with its start moved, the end following so the length stays. While the start date is
 * half typed the end stays put, and the length it had waits for the date to be whole. */
function moveStart(draft: Draft, day: string, minutes: number): Draft {
  const oldStart = parseDayKey(draft.startDay)
  const newStart = parseDayKey(day)
  const oldEnd = parseDayKey(draft.endDay)
  const length =
    oldStart !== null && oldEnd !== null
      ? Math.round((oldEnd.getTime() - oldStart.getTime()) / 86_400_000) * 1440 + draft.endMinutes - draft.startMinutes
      : draft.heldLength
  if (newStart === null || length === undefined) return { ...draft, startDay: day, startMinutes: minutes, heldLength: length }
  const endTotal = minutes + length
  const endDays = Math.floor(endTotal / 1440)
  return {
    ...draft,
    startDay: day,
    startMinutes: minutes,
    endDay: dayKey(addDays(newStart, endDays)),
    endMinutes: endTotal - endDays * 1440,
    heldLength: undefined,
  }
}

type Pending = { op: 'save' | 'delete'; scope: EventScope }

export function EventEditor({ request, onClose }: { request: EditorRequest; onClose: () => void }) {
  const t = useT()
  const phone = useLayoutMode() === 'phone'
  const { sources, calendarOf, eventsChanged } = useCalendar()
  const defaultOf = useDefaultCalendar()
  const existing = request.kind === 'edit' ? request.event : null
  // The accounts and linked accounts that take new events, each with the calendar its new events go
  // to (the person's default); never a subscription, which is read-only. The account is a choice
  // only when there are several.
  const targets = sources.flatMap((source) => {
    if (source.kind === 'subscription' || source.status !== 'ready') return []
    const target = defaultOf(source.id, source.calendars)
    return target === undefined ? [] : [{ sourceId: source.id, address: source.name, key: calendarKey(source.id, target.id) }]
  })
  const showAccount = existing === null && targets.length > 1
  const [draft, setDraft] = useState<Draft>(() => {
    if (existing !== null) return draftOf(existing)
    // The last account used, in its default calendar: the last calendar itself may since have
    // stopped being the default.
    const last = readLastCalendar()
    const lastAccount = last === null ? null : last.slice(0, last.indexOf('/'))
    const calendar = targets.find((entry) => entry.sourceId === lastAccount)?.key ?? targets[0]?.key ?? ''
    return request.kind === 'new'
      ? newDraft(request.start, request.end, request.allDay, calendar, NEW_EVENT_REMINDER)
      : newDraft(new Date(), new Date(), false, calendar, NEW_EVENT_REMINDER)
  })
  const [etag, setEtag] = useState(existing?.etag ?? '')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [conflict, setConflict] = useState<{ newer: CalendarEvent; retry: Pending } | null>(null)
  const [asking, setAsking] = useState<'save' | 'delete' | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  // Grows when the fields take the server's copy, so the guest field starts again from it.
  const [fieldsKey, setFieldsKey] = useState(0)
  const formId = useId()
  const sourceId = existing?.sourceId ?? draft.calendar.slice(0, draft.calendar.indexOf('/'))
  const source = sources.find((entry) => entry.id === sourceId)
  const sourceKind = existing?.sourceKind ?? source?.kind ?? 'account'
  // A subscription's event is only shown: no Save, no Delete, its calendar named.
  const subscribed = sourceKind === 'subscription'
  const sourceAddress = source?.name.toLowerCase()
  // Someone else's event: its guests are theirs to change, not this account's.
  const guestsReadOnly =
    subscribed ||
    (existing !== null &&
      existing.myStatus !== null &&
      existing.organizer !== null &&
      existing.organizer.address.toLowerCase() !== sourceAddress)

  const readOnly =
    existing !== null && (subscribed || (calendarOf(existing.sourceId, existing.calendarId)?.readOnly ?? false))
  const repeating = existing !== null && existing.occurrence !== null
  const draftCalendarId = draft.calendar.slice(draft.calendar.indexOf('/') + 1)
  // The account's calendars to pick from when it has several. Not on a repeating occurrence: moving
  // to another calendar takes the whole series, which "This event" can't.
  const writableCalendars = (subscribed ? [] : (source?.calendars ?? [])).filter(
    (calendar) => !calendar.readOnly,
  )
  const calendarChoices =
    !readOnly && !repeating && writableCalendars.length > 1 && writableCalendars.some((calendar) => calendar.id === draftCalendarId)
      ? writableCalendars
      : null
  const calendarColor = calendarOf(sourceId, draftCalendarId)?.color ?? null
  const owner = ownerOf({ kind: sourceKind, id: sourceId })
  const saveReason = readOnly
    ? t('calendar.editor.readOnly')
    : existing === null && targets.length === 0
      ? t('calendar.sheet.unavailable')
      : undefined

  const set = <K extends keyof Draft>(field: K, value: Draft[K]) => setDraft((prev) => ({ ...prev, [field]: value }))

  function validate(): boolean {
    const errors: Record<string, string> = {}
    if (draft.title.trim() === '') errors.title = t('calendar.error.required')
    const times = instants(draft)
    if (times === null || times.end <= times.start) errors.end = t('calendar.error.endBeforeStart')
    setFieldErrors(errors)
    return Object.keys(errors).length === 0
  }

  async function run({ op, scope }: Pending, useEtag: string) {
    setPending(true)
    setError(null)
    try {
      if (op === 'delete' && existing !== null) {
        await deleteEvent(owner, existing.eventId, useEtag, scope)
      } else {
        const input = inputOf(draft)
        if (input === null) return
        if (existing === null) await createEvent(owner, input)
        else await updateEvent(owner, existing.eventId, { ...input, etag: useEtag }, scope)
        storeLastCalendar(draft.calendar)
      }
      eventsChanged()
      onClose()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'event_changed' && err.event !== undefined) {
        setConflict({ newer: err.event, retry: { op, scope } })
        setEtag(err.event.etag)
      } else if (err instanceof ApiError && err.code === 'invalid_request' && err.field !== undefined) {
        setFieldErrors({ [err.field]: err.message })
      } else {
        setError(err instanceof Error ? err.message : String(err))
      }
    } finally {
      setPending(false)
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saveReason !== undefined || pending || !validate()) return
    if (repeating) setAsking('save')
    else void run({ op: 'save', scope: { scope: 'all' } }, etag)
  }

  function requestDelete() {
    if (repeating) setAsking('delete')
    else setConfirmDelete(true)
  }

  function answerScope(scope: 'this' | 'all') {
    const op = asking
    setAsking(null)
    if (op === null || existing === null) return
    void run({ op, scope: scope === 'this' ? { scope: 'this', occurrence: existing.occurrence ?? undefined } : { scope: 'all' } }, etag)
  }

  const title = existing === null ? t('calendar.newEvent') : t('calendar.editor.editEvent')

  const body = (
    <>
      {conflict !== null && (
        <Notice
          tone="warning"
          action={
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => {
                  setDraft(draftOf({ ...conflict.newer, sourceId, sourceKind }))
                  setEtag(conflict.newer.etag)
                  setConflict(null)
                  setFieldErrors({})
                  setFieldsKey((n) => n + 1)
                }}
              >
                {t('calendar.editor.useNewer')}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={pending}
                onClick={() => {
                  const retry = conflict.retry
                  setConflict(null)
                  void run(retry, conflict.newer.etag)
                }}
              >
                {conflict.retry.op === 'delete' ? t('calendar.editor.deleteAnyway') : t('calendar.editor.saveMine')}
              </Button>
            </div>
          }
        >
          {t('calendar.editor.changedElsewhere')}
        </Notice>
      )}
      <EditorFields
        key={fieldsKey}
        formId={formId}
        draft={draft}
        set={set}
        setDraft={setDraft}
        disabled={pending || readOnly}
        errors={fieldErrors}
        targets={targets}
        showAccount={showAccount}
        calendars={calendarChoices}
        calendarColor={calendarColor}
        sourceId={sourceId}
        mailAccountId={sourceKind === 'account' ? sourceId : null}
        subscriptionName={subscribed ? (source?.name ?? null) : null}
        attendees={existing?.attendees ?? []}
        guestsReadOnly={guestsReadOnly}
        onSubmit={submit}
      />
      {error !== null && (
        <Notice tone="danger" role="alert">
          {error}
        </Notice>
      )}
    </>
  )

  const footer = subscribed ? (
    <Button type="button" variant="outline" onClick={onClose}>
      {t('common.close')}
    </Button>
  ) : (
    <>
      {existing !== null && !readOnly && (
        <Button type="button" variant="destructive" className="sm:me-auto" disabled={pending} onClick={requestDelete}>
          {t('calendar.editor.delete')}
        </Button>
      )}
      <Button type="button" variant="outline" onClick={onClose} disabled={pending}>
        {t('common.cancel')}
      </Button>
      {saveReason !== undefined ? (
        <Unavailable reason={saveReason}>
          <Button type="button">{t('common.save')}</Button>
        </Unavailable>
      ) : (
        <Button type="submit" form={formId} disabled={pending}>
          {pending ? t('calendar.editor.saving') : t('common.save')}
        </Button>
      )}
    </>
  )

  const dialogs = (
    <>
      <AlertDialog open={asking !== null} onOpenChange={(open) => !open && setAsking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {asking === 'delete' ? t('calendar.scope.deleteTitle') : t('calendar.scope.saveTitle')}
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant={asking === 'delete' ? 'destructive' : 'outline'} onClick={() => answerScope('this')}>
              {t('calendar.scope.thisEvent')}
            </AlertDialogAction>
            <AlertDialogAction variant={asking === 'delete' ? 'destructive' : 'default'} onClick={() => answerScope('all')}>
              {t('calendar.scope.allEvents')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('calendar.editor.deleteTitle')}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setConfirmDelete(false)
                void run({ op: 'delete', scope: { scope: 'all' } }, etag)
              }}
            >
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )

  const onOpenChange = (open: boolean) => {
    if (!open && !pending) onClose()
  }

  if (phone) {
    return (
      <Sheet open onOpenChange={onOpenChange}>
        <SheetContent side="bottom" className="max-h-[calc(100dvh-2rem)] gap-0 rounded-t-xl p-0">
          <div className="flex min-h-0 flex-col gap-4 overflow-y-auto p-4">
            <SheetTitle>{title}</SheetTitle>
            {body}
          </div>
          <div className="flex flex-col-reverse gap-2 border-t bg-muted/50 p-4 pb-[calc(1rem+env(safe-area-inset-bottom))]">
            {footer}
          </div>
          {dialogs}
        </SheetContent>
      </Sheet>
    )
  }
  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] grid-rows-[auto_minmax(0,1fr)_auto] sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <div className="-mx-4 flex min-h-0 flex-col gap-4 overflow-y-auto px-4 pb-1">{body}</div>
        <DialogFooter>{footer}</DialogFooter>
        {dialogs}
      </DialogContent>
    </Dialog>
  )
}

function FieldError({ id, text }: { id: string; text: string | undefined }) {
  if (text === undefined) return null
  return (
    <p id={id} className="text-sm text-destructive">
      {text}
    </p>
  )
}

function Field({ label, htmlFor, children }: { label: string; htmlFor?: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
    </div>
  )
}

function EditorFields({
  formId,
  draft,
  set,
  setDraft,
  disabled,
  errors,
  targets,
  showAccount,
  calendars,
  calendarColor,
  sourceId,
  mailAccountId,
  subscriptionName,
  attendees,
  guestsReadOnly,
  onSubmit,
}: {
  formId: string
  draft: Draft
  set: <K extends keyof Draft>(field: K, value: Draft[K]) => void
  setDraft: (change: (prev: Draft) => Draft) => void
  disabled: boolean
  errors: Record<string, string>
  targets: { sourceId: string; address: string; key: string }[]
  showAccount: boolean
  /** The account's calendars to choose from, or `null` when there is no choice. */
  calendars: Calendar[] | null
  /** The colour of the event's calendar, which an event without its own is drawn in. */
  calendarColor: EventColor | null
  sourceId: string
  /** The mail account whose correspondents are suggested as guests; `null` for a linked account. */
  mailAccountId: string | null
  /** A subscription's event names its calendar, the subscription; `null` otherwise. */
  subscriptionName: string | null
  /** The event's guests as the server holds them, with their answers. */
  attendees: CalendarEvent['attendees']
  guestsReadOnly: boolean
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}) {
  const t = useT()
  const clock = useClock()
  const [zoneOpen, setZoneOpen] = useState(draft.timeZone !== localTimeZone())
  const id = (name: string) => `${formId}-${name}`
  const startDate = parseDayKey(draft.startDay) ?? new Date()
  const errorFor = (name: string) => (errors[name] === undefined ? undefined : id(`${name}-error`))

  const repeatItems: { value: RepeatChoice; label: string }[] = [
    { value: 'none', label: t('calendar.editor.repeatNone') },
    { value: 'daily', label: t('calendar.editor.repeatDaily') },
    { value: 'weekly', label: t('calendar.editor.repeatWeekly', { weekday: formatWeekdayLong(startDate) }) },
    { value: 'monthly', label: t('calendar.editor.repeatMonthly', { day: startDate.getDate() }) },
    { value: 'yearly', label: t('calendar.editor.repeatYearly', { date: formatDayMonth(startDate) }) },
    { value: 'custom', label: t('calendar.editor.repeatCustom') },
  ]
  const reminderValues: (number | null)[] = REMINDERS.includes(draft.reminder as (typeof REMINDERS)[number])
    ? [...REMINDERS]
    : [...REMINDERS, draft.reminder].sort((a, b) => (a ?? -1) - (b ?? -1))
  const reminderItems = reminderValues.map((value) => ({ value: value === null ? 'none' : String(value), label: reminderLabel(t, value) }))
  const unitItems: { value: Freq; label: string }[] = [
    { value: 'daily', label: t('calendar.editor.days', { count: draft.interval }) },
    { value: 'weekly', label: t('calendar.editor.weeks', { count: draft.interval }) },
    { value: 'monthly', label: t('calendar.editor.months', { count: draft.interval }) },
    { value: 'yearly', label: t('calendar.editor.years', { count: draft.interval }) },
  ]
  const endsItems: { value: Ends; label: string }[] = [
    { value: 'never', label: t('calendar.editor.never') },
    { value: 'until', label: t('calendar.editor.onDate') },
    { value: 'count', label: t('calendar.editor.after') },
  ]
  const accountItems = targets.map((entry) => ({ value: entry.sourceId, label: entry.address }))
  const calendarItems = (calendars ?? []).map((calendar) => ({ value: calendarKey(sourceId, calendar.id), label: calendar.name }))

  return (
    <form id={formId} className="flex flex-col gap-4" onSubmit={onSubmit} noValidate>
      <Field label={t('calendar.editor.title')} htmlFor={id('title')}>
        <Input
          id={id('title')}
          autoFocus
          dir="auto"
          maxLength={500}
          value={draft.title}
          disabled={disabled}
          aria-invalid={errors.title !== undefined || undefined}
          aria-describedby={errorFor('title')}
          onChange={(event) => set('title', event.target.value)}
        />
        <FieldError id={id('title-error')} text={errors.title} />
      </Field>

      <div className="flex items-center gap-2">
        <Switch
          id={id('all-day')}
          checked={draft.allDay}
          disabled={disabled}
          onCheckedChange={(checked) =>
            // All-day events carry no reminder; an event turned back to timed gets the usual one.
            setDraft((prev) => ({
              ...prev,
              allDay: checked,
              reminder: checked ? null : (prev.reminder ?? NEW_EVENT_REMINDER),
            }))
          }
        />
        <Label htmlFor={id('all-day')} className="font-normal">
          {t('calendar.allDay')}
        </Label>
      </div>

      <fieldset className="flex flex-col gap-1.5">
        <legend className="mb-1.5 text-sm font-medium">{t('calendar.editor.starts')}</legend>
        <div className="flex gap-2">
          <Input
            type="date"
            aria-label={t('calendar.editor.startDate')}
            className="min-w-0 flex-1"
            value={draft.startDay}
            disabled={disabled}
            onChange={(event) => {
              if (event.target.value !== '') setDraft((prev) => moveStart(prev, event.target.value, prev.startMinutes))
            }}
          />
          {!draft.allDay && (
            <TimeSelect
              label={t('calendar.editor.startTime')}
              value={draft.startMinutes}
              disabled={disabled}
              clock={clock}
              onChange={(minutes) => setDraft((prev) => moveStart(prev, prev.startDay, minutes))}
            />
          )}
        </div>
        <FieldError id={id('start-error')} text={errors.start} />
      </fieldset>

      <fieldset className="flex flex-col gap-1.5">
        <legend className="mb-1.5 text-sm font-medium">{t('calendar.editor.ends')}</legend>
        <div className="flex gap-2">
          <Input
            type="date"
            aria-label={t('calendar.editor.endDate')}
            className="min-w-0 flex-1"
            value={draft.endDay}
            disabled={disabled}
            aria-invalid={errors.end !== undefined || undefined}
            aria-describedby={errorFor('end')}
            onChange={(event) => {
              if (event.target.value !== '') set('endDay', event.target.value)
            }}
          />
          {!draft.allDay && (
            <TimeSelect
              label={t('calendar.editor.endTime')}
              value={draft.endMinutes}
              disabled={disabled}
              clock={clock}
              onChange={(minutes) => set('endMinutes', minutes)}
            />
          )}
        </div>
        <FieldError id={id('end-error')} text={errors.end} />
      </fieldset>

      {!draft.allDay &&
        (zoneOpen ? (
          <Field label={t('calendar.editor.timeZone')}>
            <TimeZoneBox value={draft.timeZone} disabled={disabled} onChange={(zone) => set('timeZone', zone)} />
            <FieldError id={id('timeZone-error')} text={errors.timeZone} />
          </Field>
        ) : (
          <Button
            type="button"
            variant="link"
            size="sm"
            className="h-auto self-start p-0"
            disabled={disabled}
            onClick={() => setZoneOpen(true)}
          >
            {t('calendar.editor.timeZone')}
          </Button>
        ))}

      {draft.repeat === 'kept' ? (
        <Field label={t('calendar.editor.repeat')}>
          <p className="text-sm text-muted-foreground">{t('calendar.editor.repeatsCustomRule')}</p>
        </Field>
      ) : (
        <Field label={t('calendar.editor.repeat')} htmlFor={id('repeat')}>
          <Select
            value={draft.repeat}
            disabled={disabled}
            items={repeatItems}
            onValueChange={(value: RepeatChoice | null) => {
              if (value === null) return
              setDraft((prev) => ({
                ...prev,
                repeat: value,
                freq: value === 'none' || value === 'custom' || value === 'kept' ? prev.freq : value,
              }))
            }}
          >
            <SelectTrigger id={id('repeat')} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {repeatItems.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {draft.repeat === 'custom' && (
            <div className="flex flex-col gap-2 pt-1">
              <div className="flex items-center gap-2">
                <Label htmlFor={id('interval')} className="w-14 shrink-0 font-normal">
                  {t('calendar.editor.every')}
                </Label>
                <Input
                  id={id('interval')}
                  type="number"
                  min={1}
                  max={999}
                  className="w-20 tabular-nums"
                  value={draft.interval}
                  disabled={disabled}
                  onChange={(event) => set('interval', Math.min(999, Math.max(1, Number(event.target.value) || 1)))}
                />
                <Select
                  value={draft.freq}
                  disabled={disabled}
                  items={unitItems}
                  onValueChange={(value: Freq | null) => value !== null && set('freq', value)}
                >
                  <SelectTrigger aria-label={t('calendar.editor.unit')} className="min-w-0 flex-1">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {unitItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="flex items-center gap-2">
                <Label htmlFor={id('ends')} className="w-14 shrink-0 font-normal">
                  {t('calendar.editor.repeatEnds')}
                </Label>
                <Select
                  value={draft.ends}
                  disabled={disabled}
                  items={endsItems}
                  onValueChange={(value: Ends | null) => value !== null && set('ends', value)}
                >
                  <SelectTrigger id={id('ends')} className="w-28 shrink-0">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {endsItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {draft.ends === 'until' && (
                  <Input
                    type="date"
                    aria-label={t('calendar.editor.onDate')}
                    className="min-w-0 flex-1"
                    value={draft.until}
                    disabled={disabled}
                    onChange={(event) => set('until', event.target.value)}
                  />
                )}
                {draft.ends === 'count' && (
                  <span className="flex min-w-0 flex-1 items-center gap-2">
                    <Input
                      type="number"
                      min={1}
                      max={999}
                      aria-label={t('calendar.editor.after')}
                      className="w-20 tabular-nums"
                      value={draft.count}
                      disabled={disabled}
                      onChange={(event) => set('count', Math.min(999, Math.max(1, Number(event.target.value) || 1)))}
                    />
                    <span className="text-sm">{t('calendar.editor.times', { count: draft.count })}</span>
                  </span>
                )}
              </div>
            </div>
          )}
          <FieldError id={id('repeat-error')} text={errors.repeat} />
        </Field>
      )}

      {showAccount && (
        <Field label={t('calendar.editor.account')} htmlFor={id('account')}>
          <Select
            value={sourceId}
            disabled={disabled}
            items={accountItems}
            onValueChange={(value: string | null) => {
              // Another account's new event goes to that account's default calendar.
              const target = targets.find((entry) => entry.sourceId === value)
              if (target !== undefined) set('calendar', target.key)
            }}
          >
            <SelectTrigger id={id('account')} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {targets.map((entry) => (
                <SelectItem key={entry.sourceId} value={entry.sourceId}>
                  <span dir="auto" className="truncate">
                    {entry.address}
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {calendars === null && <FieldError id={id('calendarId-error')} text={errors.calendarId} />}
        </Field>
      )}

      {subscriptionName !== null && (
        <Field label={t('calendar.editor.calendar')}>
          <p dir="auto" className="truncate text-sm">
            {subscriptionName}
          </p>
        </Field>
      )}

      {calendars !== null && (
        <Field label={t('calendar.editor.calendar')} htmlFor={id('calendar')}>
          <Select
            value={draft.calendar}
            disabled={disabled}
            items={calendarItems}
            onValueChange={(value: string | null) => value !== null && set('calendar', value)}
          >
            <SelectTrigger id={id('calendar')} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {calendars.map((calendar) => (
                <SelectItem key={calendar.id} value={calendarKey(sourceId, calendar.id)}>
                  <span aria-hidden="true" className="size-2.5 shrink-0 self-center rounded-full" style={{ backgroundColor: eventColour(calendar.color) }} />
                  <span dir="auto" className="truncate">
                    {calendar.name}
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <FieldError id={id('calendarId-error')} text={errors.calendarId} />
        </Field>
      )}

      <fieldset disabled={disabled} className="flex flex-col gap-1.5">
        <legend className="mb-1.5 text-sm font-medium">{t('calendar.editor.colour')}</legend>
        <div className="flex flex-wrap gap-2">
          {SWATCHES.map((swatch) => (
            <label
              key={swatch.name}
              className="relative flex size-7 cursor-pointer items-center justify-center rounded-full ring-offset-2 ring-offset-popover has-checked:ring-2 has-checked:ring-foreground has-focus-visible:ring-2 has-focus-visible:ring-ring has-disabled:cursor-default pointer-coarse:size-11"
            >
              <input
                type="radio"
                name={id('color')}
                value={swatch.name}
                // No colour draws in the calendar's (blue without one), so that reads as chosen.
                checked={(draft.color ?? calendarColor ?? 'blue') === swatch.name}
                onChange={() => set('color', swatch.name)}
                className="sr-only"
              />
              <span aria-hidden="true" className="size-6 rounded-full" style={{ backgroundColor: swatch.colour }} />
              <span className="sr-only">{t(swatch.label)}</span>
            </label>
          ))}
        </div>
        <FieldError id={id('color-error')} text={errors.color} />
      </fieldset>

      <Field label={t('calendar.editor.location')} htmlFor={id('location')}>
        <Input
          id={id('location')}
          dir="auto"
          maxLength={500}
          value={draft.location}
          disabled={disabled}
          onChange={(event) => set('location', event.target.value)}
        />
        <FieldError id={id('location-error')} text={errors.location} />
      </Field>

      <Field label={t('calendar.editor.notes')} htmlFor={id('notes')}>
        <Textarea
          id={id('notes')}
          dir="auto"
          maxLength={10_000}
          className="max-h-[calc(6lh+1rem)]"
          value={draft.notes}
          disabled={disabled}
          onChange={(event) => set('notes', event.target.value)}
        />
        <FieldError id={id('notes-error')} text={errors.notes} />
      </Field>

      <Field label={t('calendar.editor.reminder')} htmlFor={id('reminder')}>
        <Select
          value={draft.reminder === null ? 'none' : String(draft.reminder)}
          disabled={disabled}
          items={reminderItems}
          onValueChange={(value: string | null) => {
            if (value !== null) set('reminder', value === 'none' ? null : Number(value))
          }}
        >
          <SelectTrigger id={id('reminder')} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {reminderItems.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldError id={id('reminderMinutes-error')} text={errors.reminderMinutes} />
      </Field>

      {guestsReadOnly ? (
        <Field label={t('calendar.editor.guests')}>
          <GuestList guests={attendees} />
        </Field>
      ) : mailAccountId === null && sourceId !== '' ? (
        // A linked account has no mail to invite with: its server keeps the guests it holds.
        <Field label={t('calendar.editor.guests')} htmlFor={id('guests')}>
          {attendees.length > 0 && <GuestList guests={attendees} />}
          <Unavailable reason={t('calendar.editor.needsMailAccount')}>
            <Input id={id('guests')} readOnly />
          </Unavailable>
        </Field>
      ) : (
        sourceId !== '' && (
          <Field label={t('calendar.editor.guests')} htmlFor={id('guests')}>
            <GuestsField
              // The suggestions are the account's; another account starts the field again.
              key={sourceId}
              id={id('guests')}
              accountId={mailAccountId}
              guests={draft.guests}
              attendees={attendees}
              disabled={disabled}
              onChange={(guests) => set('guests', guests)}
            />
            <FieldError id={id('attendees-error')} text={errors.attendees} />
          </Field>
        )
      )}
    </form>
  )
}

/** The guests as compose's address field, with the people from the account's mail suggested; each
 * chip shows the guest's answer. */
function GuestsField({
  id,
  accountId,
  guests,
  attendees,
  disabled,
  onChange,
}: {
  id: string
  /** Whose mail suggests guests; a linked account has none, so only contacts are suggested. */
  accountId: string | null
  guests: CalendarPerson[]
  attendees: CalendarEvent['attendees']
  disabled: boolean
  onChange: (guests: CalendarPerson[]) => void
}) {
  const t = useT()
  const recent = useCorrespondents(accountId)
  const contacts = useContacts()
  const correspondents = useMemo(() => withContactsFirst(contacts, recent), [contacts, recent])
  const title = useGuestTitle()
  const [initial] = useState(() => formatAddressList(guests.map((guest) => ({ name: guest.name, email: guest.address }))))
  const statuses = useMemo(
    () => new Map(attendees.map((attendee) => [attendee.address.toLowerCase(), attendee.status])),
    [attendees],
  )
  // A guest added here hasn't been asked yet.
  const statusOf = (address: string): AttendeeStatus => statuses.get(address.toLowerCase()) ?? 'needs_action'
  return (
    <div className="flex min-h-8 items-center gap-1 rounded-lg border border-input px-1.5 transition-colors focus-within:border-ring focus-within:ring-2 focus-within:ring-ring has-disabled:cursor-not-allowed has-disabled:opacity-50 dark:bg-input/30 pointer-coarse:min-h-11">
      <AddressField
        id={id}
        defaultValue={initial}
        correspondents={correspondents}
        contacts={contacts}
        label={t('calendar.editor.guests')}
        disabled={disabled}
        chipStart={(chip) => <GuestStatusIcon status={statusOf(chip.email)} />}
        chipTitle={(chip) => title({ address: chip.email, name: chip.name }, statusOf(chip.email))}
        onChange={(value) =>
          onChange(
            parseAddressList(value)
              .filter((address) => address.email.includes('@'))
              .map((address) => ({ address: address.email, name: address.name })),
          )
        }
      />
    </div>
  )
}

function reminderLabel(t: ReturnType<typeof useT>, minutes: number | null): string {
  if (minutes === null) return t('calendar.editor.reminderNone')
  if (minutes === 0) return t('calendar.editor.reminderAtStart')
  if (minutes % 1440 === 0) return t('calendar.editor.reminderDays', { count: minutes / 1440 })
  if (minutes % 60 === 0) return t('calendar.editor.reminderHours', { count: minutes / 60 })
  return t('calendar.editor.reminderMinutes', { count: minutes })
}

/** A time of day in quarter hours, printed with the person's clock; an off-quarter time is kept. */
function TimeSelect({
  label,
  value,
  disabled,
  clock,
  onChange,
}: {
  label: string
  value: number
  disabled: boolean
  clock: ReturnType<typeof useClock>
  onChange: (minutes: number) => void
}) {
  const base = new Date(2000, 0, 1)
  const quarters = Array.from({ length: 96 }, (_, i) => i * 15)
  const values = quarters.includes(value) ? quarters : [...quarters, value].sort((a, b) => a - b)
  const items = values.map((minutes) => ({ value: String(minutes), label: formatTime(atMinutes(base, minutes), clock) }))
  return (
    <Select
      value={String(value)}
      disabled={disabled}
      items={items}
      onValueChange={(next: string | null) => next !== null && onChange(Number(next))}
    >
      <SelectTrigger aria-label={label} className="w-32 shrink-0 tabular-nums">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value} className="tabular-nums">
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function zones(): string[] {
  try {
    return Intl.supportedValuesOf('timeZone')
  } catch (err) {
    console.warn('Listing time zones failed', err)
    return [localTimeZone()]
  }
}

function TimeZoneBox({ value, disabled, onChange }: { value: string; disabled: boolean; onChange: (zone: string) => void }) {
  const t = useT()
  const [all] = useState(() => {
    const list = zones()
    return list.includes(value) ? list : [value, ...list]
  })
  return (
    <Combobox items={all} value={value} disabled={disabled} onValueChange={(zone: string | null) => zone !== null && onChange(zone)}>
      <ComboboxInput className="w-full" aria-label={t('calendar.editor.timeZone')} autoComplete="off" spellCheck={false} />
      <ComboboxContent>
        <ComboboxEmpty>{t('calendar.editor.noZone')}</ComboboxEmpty>
        <ComboboxList>
          {(zone: string) => (
            <ComboboxItem key={zone} value={zone}>
              {zone}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
