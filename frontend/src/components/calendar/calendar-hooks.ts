/** What the sheet's calendar and the expanded page share: the moving clock, whether an event can
 * be made, a new event's times and the days that carry a dot. */
import { useEffect, useState } from 'react'
import type { EventColor } from '@imapio/api/types'
import { useCalendar } from '@/context/calendar-context'
import { useT } from '@/i18n'
import { addDays, dayKey, eventEnd, eventStart, startOfDay, type DayKey } from '@/lib/calendar-dates'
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
  const { accounts } = useCalendar()
  const writable = accounts.some((account) => account.calendars.some((calendar) => !calendar.readOnly))
  return writable ? undefined : t('calendar.sheet.unavailable')
}

/** A new event's times on `day`: the next whole hour today, else 09:00, for an hour. */
export function newEventTimes(day: Date, now: Date): { start: Date; end: Date } {
  const today = startOfDay(now).getTime() === startOfDay(day).getTime()
  const start = today
    ? new Date(day.getFullYear(), day.getMonth(), day.getDate(), Math.min(now.getHours() + 1, 23))
    : new Date(day.getFullYear(), day.getMonth(), day.getDate(), 9)
  return { start, end: new Date(start.getTime() + 60 * 60_000) }
}

/** Most dots a day shows in the small month. */
const MOST_DOTS = 3

/** The local days the events touch, each with its dots' shades: the distinct event colours in the
 * order the events come (they arrive sorted by start), at most three. */
export function daysWithEvents(
  events: { start: string; end: string; allDay: boolean; color: EventColor | null }[],
): Map<DayKey, string[]> {
  const days = new Map<DayKey, string[]>()
  for (const event of events) {
    const shade = eventColour(event.color)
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
