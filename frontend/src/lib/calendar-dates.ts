/**
 * Calendar arithmetic on local days and the events the server sends. Days are local calendar days
 * (`YYYY-MM-DD`), as a person reads them on their own clock; timed events arrive in UTC and all-day
 * ones as days with an exclusive end (docs/api/calendar.md).
 */
import type { CalendarEvent } from '@eigenpost/api/types'

/** A local calendar day, `YYYY-MM-DD`. */
export type DayKey = string

/** Where calendars come from: a mail account, a linked calendar account or a subscription. */
export type SourceKind = 'account' | 'link' | 'subscription'

/** One occurrence with the source it came from: events carry their calendar but not their source. */
export interface SourceEvent extends CalendarEvent {
  sourceId: string
  sourceKind: SourceKind
}

const pad = (n: number) => String(n).padStart(2, '0')

export function dayKey(date: Date): DayKey {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** A `YYYY-MM-DD` day at its local midnight, or `null` when it isn't one. A year before 1000 is a
 * year still being typed: a date field reports 0002, 0020 and 0202 on the way to 2026. */
export function parseDayKey(day: string): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (match === null || Number(match[1]) < 1000) return null
  return new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
}

export function startOfDay(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate())
}

/** Whole days added by the calendar, so a summer-time change never shifts the hour. */
export function addDays(date: Date, days: number): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days, date.getHours(), date.getMinutes())
}

export function startOfMonth(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), 1)
}

export function addMonths(date: Date, months: number): Date {
  return new Date(date.getFullYear(), date.getMonth() + months, 1)
}

export function sameDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
}

/** The first day of `date`'s week; `firstDay` is 0 for Sunday to 6 for Saturday. */
export function startOfWeek(date: Date, firstDay: number): Date {
  const back = (date.getDay() - firstDay + 7) % 7
  return addDays(startOfDay(date), -back)
}

export function weekDays(date: Date, firstDay: number): Date[] {
  const start = startOfWeek(date, firstDay)
  return Array.from({ length: 7 }, (_, i) => addDays(start, i))
}

/** Six weeks from the week holding the 1st, so every month draws the same height. */
export function monthGrid(month: Date, firstDay: number): Date[] {
  const start = startOfWeek(startOfMonth(month), firstDay)
  return Array.from({ length: 42 }, (_, i) => addDays(start, i))
}

/** The day weeks start on for the person's choice, 0 for Sunday. */
export function weekStartDay(choice: 'monday' | 'sunday' | 'saturday'): number {
  if (choice === 'sunday') return 0
  if (choice === 'saturday') return 6
  return 1
}

/** When the occurrence starts: an all-day one at its first day's local midnight. */
export function eventStart(event: Pick<CalendarEvent, 'start' | 'allDay'>): Date {
  return event.allDay ? (parseDayKey(event.start) ?? new Date(event.start)) : new Date(event.start)
}

/** When it ends (exclusive). */
export function eventEnd(event: Pick<CalendarEvent, 'end' | 'allDay'>): Date {
  return event.allDay ? (parseDayKey(event.end) ?? new Date(event.end)) : new Date(event.end)
}

/** Whether the occurrence touches local day `day`. */
export function occursOn(event: Pick<CalendarEvent, 'start' | 'end' | 'allDay'>, day: Date): boolean {
  const from = startOfDay(day)
  const to = addDays(from, 1)
  const start = eventStart(event)
  const end = eventEnd(event)
  // A zero-length event still shows on its day.
  return start < to && (end > from || (end.getTime() === start.getTime() && start >= from))
}

/** All-day first, then by start, then by title. */
export function compareEvents(a: CalendarEvent, b: CalendarEvent): number {
  if (a.allDay !== b.allDay) return a.allDay ? -1 : 1
  const byStart = eventStart(a).getTime() - eventStart(b).getTime()
  if (byStart !== 0) return byStart
  return a.title.localeCompare(b.title)
}

/** One occurrence, across sources. */
export function occurrenceKey(event: SourceEvent): string {
  return `${event.sourceId}|${event.eventId}|${event.occurrence ?? ''}`
}

/** How the editor names a calendar: `sourceId/calendarId`. */
export function calendarKey(sourceId: string, calendarId: string): string {
  return `${sourceId}/${calendarId}`
}

/** Minutes since local midnight of `day`, clamped to the day. */
export function minutesInto(date: Date, day: Date): number {
  const minutes = (date.getTime() - startOfDay(day).getTime()) / 60_000
  return Math.max(0, Math.min(24 * 60, minutes))
}

/** `minutes` after local midnight of `day`, counted on the clock (a summer-time day keeps its hours). */
export function atMinutes(day: Date, minutes: number): Date {
  return new Date(day.getFullYear(), day.getMonth(), day.getDate(), Math.floor(minutes / 60), minutes % 60)
}

export interface PlacedEvent {
  event: SourceEvent
  /** Minutes from the day's start. */
  top: number
  /** Minutes long, at least 15 so a short event can still be grabbed. */
  length: number
  /** Its place among the events it overlaps, and how many share the width. */
  lane: number
  lanes: number
}

/** The day's timed events side by side where they overlap: each cluster of overlapping events is
 * split into as many lanes as it needs, and each event takes the first free lane. */
export function placeDay(events: SourceEvent[], day: Date): PlacedEvent[] {
  const items = events
    .filter((event) => !event.allDay && occursOn(event, day))
    .map((event) => {
      const top = minutesInto(eventStart(event), day)
      const bottom = minutesInto(eventEnd(event), day)
      return { event, top, length: Math.max(bottom - top, 15) }
    })
    .sort((a, b) => a.top - b.top || b.length - a.length)
  const placed: PlacedEvent[] = []
  let cluster: PlacedEvent[] = []
  let clusterEnd = -1
  let laneEnds: number[] = []
  const closeCluster = () => {
    for (const item of cluster) item.lanes = laneEnds.length
    cluster = []
    laneEnds = []
  }
  for (const item of items) {
    if (item.top >= clusterEnd) closeCluster()
    let lane = laneEnds.findIndex((end) => end <= item.top)
    if (lane === -1) {
      lane = laneEnds.length
      laneEnds.push(0)
    }
    laneEnds[lane] = item.top + item.length
    const entry: PlacedEvent = { ...item, lane, lanes: 1 }
    cluster.push(entry)
    placed.push(entry)
    clusterEnd = Math.max(clusterEnd, item.top + item.length)
  }
  closeCluster()
  return placed
}

/** The person's own time zone. */
export function localTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}

/** The wall-clock reading of `date` in `timeZone`. */
export function zonedParts(date: Date, timeZone: string): { year: number; month: number; day: number; hour: number; minute: number } {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone,
    hourCycle: 'h23',
    year: 'numeric',
    month: 'numeric',
    day: 'numeric',
    hour: 'numeric',
    minute: 'numeric',
  }).formatToParts(date)
  const get = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((part) => part.type === type)?.value ?? 0)
  return { year: get('year'), month: get('month'), day: get('day'), hour: get('hour') % 24, minute: get('minute') }
}

/** The instant a wall clock in `timeZone` reads `day` at `minutes` past midnight. A time skipped by a
 * summer-time change lands just after it. */
export function fromZoned(day: Date, minutes: number, timeZone: string): Date {
  const wanted = Date.UTC(day.getFullYear(), day.getMonth(), day.getDate(), Math.floor(minutes / 60), minutes % 60)
  let guess = wanted
  // Two rounds settle the zone's offset at that instant.
  for (let i = 0; i < 2; i++) {
    const seen = zonedParts(new Date(guess), timeZone)
    const shown = Date.UTC(seen.year, seen.month - 1, seen.day, seen.hour, seen.minute)
    guess += wanted - shown
  }
  return new Date(guess)
}
