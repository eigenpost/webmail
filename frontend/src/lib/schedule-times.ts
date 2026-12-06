/** The quick times compose offers for scheduling, as pure functions of `now`. Each works in the
 * browser's local time through the Date setters, so a daylight-saving change between now and then
 * still lands on 08:00 on the clock; the server only ever sees the resulting instant. Also when a
 * scheduled message reads as sending. */
import type { ScheduledState } from '@eigenpost/api/types'

/** Local hour a "morning" choice sends at. */
const MORNING_HOUR = 8
/** The server refuses a time closer than this. */
const MIN_LEAD_MS = 60_000
const MONDAY = 1

/** 08:00 local time on the day `days` after `now`'s. */
function morningAfter(now: Date, days: number): Date {
  const date = new Date(now)
  // Setting the day before the hour keeps the hour from shifting across a DST change.
  date.setDate(date.getDate() + days)
  date.setHours(MORNING_HOUR, 0, 0, 0)
  return date
}

/** 08:00 tomorrow, local time. */
export function tomorrowMorning(now: Date): Date {
  return morningAfter(now, 1)
}

/** 08:00 next Monday, local time; on a Monday, the one a week on. */
export function mondayMorning(now: Date): Date {
  const days = (MONDAY - now.getDay() + 7) % 7 || 7
  return morningAfter(now, days)
}

/** Whether the server will take `date`: at least a minute after `now` and at most a year. */
export function isSchedulable(date: Date, now: Date): boolean {
  const latest = new Date(now)
  latest.setFullYear(latest.getFullYear() + 1)
  return date.getTime() - now.getTime() >= MIN_LEAD_MS && date.getTime() <= latest.getTime()
}

/** Whether a scheduled message reads as on its way: the sender has it, or its time has come and it
 * still waits, since the server picks due messages up only every few seconds. */
export function readsAsSending(state: ScheduledState, sendTimePassed: boolean): boolean {
  return state === 'sending' || (state === 'waiting' && sendTimePassed)
}
