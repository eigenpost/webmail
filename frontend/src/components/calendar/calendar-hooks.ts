/** What the sheet's calendar and the expanded page share: the moving clock, whether an event can
 * be made, a new event's times, the days that carry a dot, and the person's calendar preferences
 * (week start, default and hidden calendars, colours). */
import { useCallback, useContext, useEffect, useState } from 'react'
import type { Calendar, EventColor } from '@eigenpost/api/types'
import { useCalendar } from '@/context/calendar-context'
import { PreferencesContext } from '@/context/preferences-context'
import { usePreference } from '@/hooks/use-preference'
import { useT } from '@/i18n'
import { addDays, dayKey, eventEnd, eventStart, startOfDay, weekStartDay, type DayKey } from '@/lib/calendar-dates'
import { calendarDefaultOf, calendarHiddenOf, type Preferences } from '@/lib/preferences'
import { eventColour } from './colours'

/** The time now, moved on each minute while shown: "Now" and the week's line follow it. */
export function useMinute(): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    let timer = 0
    const wait = () => {
      const current = new Date()
      timer = window.setTimeout(() => {
        setNow(new Date())
        wait()
      }, 60_000 - (current.getSeconds() * 1000 + current.getMilliseconds()))
    }
    wait()
    return () => window.clearTimeout(timer)
  }, [])
  return now
}

/** Why no event can be made, or undefined when one can. */
export function useCreateReason(): string | undefined {
  const t = useT()
  const { sources } = useCalendar()
  // Subscriptions are read-only; an event goes to an account's or a link's calendar.
  const writable = sources.some((source) => source.kind !== 'subscription' && source.calendars.some((calendar) => !calendar.readOnly))
  return writable ? undefined : t('calendar.sheet.unavailable')
}

/** A new event's times on `day`: the next whole hour today, else 09:00, lasting `minutes`. */
export function newEventTimes(day: Date, now: Date, minutes: number): { start: Date; end: Date } {
  const today = startOfDay(now).getTime() === startOfDay(day).getTime()
  const start = today
    ? new Date(day.getFullYear(), day.getMonth(), day.getDate(), Math.min(now.getHours() + 1, 23))
    : new Date(day.getFullYear(), day.getMonth(), day.getDate(), 9)
  return { start, end: new Date(start.getTime() + minutes * 60_000) }
}

/** The day weeks start on, 0 for Sunday, from the person's choice. */
export function useFirstDay(): number {
  return weekStartDay(usePreference('calendarWeekStart'))
}

/** A new event lasts an hour; it is changed in the editor, not in Settings. */
export const NEW_EVENT_MINUTES = 60

/** A new timed event reminds 10 minutes before. */
export const NEW_EVENT_REMINDER = 10

const EMPTY: Preferences = {}

/** The document, or none outside a `PreferencesProvider` (components rendered alone). */
function usePreferencesDocument(): Preferences {
  return useContext(PreferencesContext)?.preferences ?? EMPTY
}

/** Where new events of a source go: the stored default while it exists and takes events, else the
 * first calendar that does. */
export function defaultCalendar(calendars: readonly Calendar[], storedId: string | null): Calendar | undefined {
  const writable = calendars.filter((calendar) => !calendar.readOnly)
  return writable.find((calendar) => calendar.id === storedId) ?? writable[0]
}

/** Each source's default calendar, by the person's choice. */
export function useDefaultCalendar(): (sourceId: string, calendars: readonly Calendar[]) => Calendar | undefined {
  const preferences = usePreferencesDocument()
  return useCallback(
    (sourceId, calendars) => defaultCalendar(calendars, calendarDefaultOf(preferences, sourceId)),
    [preferences],
  )
}

/** Whether a calendar's events are hidden. */
export function useHiddenCalendar(): (sourceId: string, calendarId: string) => boolean {
  const preferences = usePreferencesDocument()
  return useCallback(
    (sourceId, calendarId) => calendarHiddenOf(preferences, sourceId).includes(calendarId),
    [preferences],
  )
}

/** The shade an event is drawn in: its own colour, else its calendar's, else blue. */
export function useEventColour(): (event: { sourceId: string; calendarId: string; color: EventColor | null }) => string {
  const { calendarOf } = useCalendar()
  return useCallback(
    (event) => eventColour(event.color ?? calendarOf(event.sourceId, event.calendarId)?.color ?? null),
    [calendarOf],
  )
}

/** Most dots a day shows in the small month. */
const MOST_DOTS = 3

/** The local days the events touch, each with its dots' shades: the distinct event colours in the
 * order the events come (they arrive sorted by start), at most three. */
export function daysWithEvents<E extends { start: string; end: string; allDay: boolean }>(
  events: E[],
  colourOf: (event: E) => string,
): Map<DayKey, string[]> {
  const days = new Map<DayKey, string[]>()
  for (const event of events) {
    const shade = colourOf(event)
    const start = startOfDay(eventStart(event))
    const end = eventEnd(event)
    for (let day = start; day < end || day.getTime() === start.getTime(); day = addDays(day, 1)) {
      const key = dayKey(day)
      const shades = days.get(key) ?? []
      if (shades.length < MOST_DOTS && !shades.includes(shade)) shades.push(shade)
      days.set(key, shades)
      // A long event marks at most six weeks of days.
      if (days.size > 400) break
    }
  }
  return days
}
