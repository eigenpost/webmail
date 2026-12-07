import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import type { ScheduledState } from '@eigenpost/api/types'
import { isSchedulable, mondayMorning, readsAsSending, tomorrowMorning } from '@/lib/schedule-times'

/** A local date and time. */
const local = (year: number, month: number, day: number, hour = 0, minute = 0, second = 0) =>
  new Date(year, month - 1, day, hour, minute, second)

describe('tomorrowMorning', () => {
  it('is 08:00 the next day, whatever the time now', () => {
    expect(tomorrowMorning(local(2026, 11, 25, 14, 30))).toEqual(local(2026, 11, 26, 8))
    expect(tomorrowMorning(local(2026, 11, 25, 0, 1))).toEqual(local(2026, 11, 26, 8))
    expect(tomorrowMorning(local(2026, 11, 25, 23, 59))).toEqual(local(2026, 11, 26, 8))
  })

  it('crosses the end of a month and a year', () => {
    expect(tomorrowMorning(local(2026, 11, 30, 9))).toEqual(local(2026, 12, 1, 8))
    expect(tomorrowMorning(local(2026, 12, 31, 18))).toEqual(local(2027, 1, 1, 8))
  })

  it('leaves `now` alone', () => {
    const now = local(2026, 11, 25, 14, 30)
    tomorrowMorning(now)
    expect(now).toEqual(local(2026, 11, 25, 14, 30))
  })
})

describe('mondayMorning', () => {
  it.each<[string, Date, Date]>([
    ['Tuesday', local(2026, 11, 24, 10), local(2026, 11, 30, 8)],
    ['Wednesday', local(2026, 11, 25, 14, 30), local(2026, 11, 30, 8)],
    ['Friday', local(2026, 11, 27, 17), local(2026, 11, 30, 8)],
    ['Saturday', local(2026, 11, 28, 9), local(2026, 11, 30, 8)],
    ['Sunday', local(2026, 11, 29, 20), local(2026, 11, 30, 8)],
  ])('from a %s is the coming Monday', (_, now, expected) => {
    expect(mondayMorning(now)).toEqual(expected)
  })

  it('on a Monday is the one a week on, even before 08:00', () => {
    expect(mondayMorning(local(2026, 11, 30, 10))).toEqual(local(2026, 12, 7, 8))
    expect(mondayMorning(local(2026, 11, 30, 6))).toEqual(local(2026, 12, 7, 8))
  })

  it('on a Sunday is the same morning as tomorrow', () => {
    const sunday = local(2026, 11, 29, 20)
    expect(mondayMorning(sunday).getTime()).toBe(tomorrowMorning(sunday).getTime())
  })
})

describe('isSchedulable', () => {
  const now = local(2026, 11, 25, 14, 30)
  const later = (ms: number) => new Date(now.getTime() + ms)

  it('needs at least a minute ahead', () => {
    expect(isSchedulable(later(59_000), now)).toBe(false)
    expect(isSchedulable(later(60_000), now)).toBe(true)
    expect(isSchedulable(later(61_000), now)).toBe(true)
  })

  it('refuses now and the past', () => {
    expect(isSchedulable(now, now)).toBe(false)
    expect(isSchedulable(later(-60_000), now)).toBe(false)
  })

  it('takes up to a year ahead and no further', () => {
    const yearOn = local(2027, 11, 25, 14, 30)
    expect(isSchedulable(yearOn, now)).toBe(true)
    expect(isSchedulable(new Date(yearOn.getTime() + 1), now)).toBe(false)
    expect(isSchedulable(local(2027, 11, 26, 8), now)).toBe(false)
  })

  it('takes the quick times', () => {
    expect(isSchedulable(tomorrowMorning(now), now)).toBe(true)
    expect(isSchedulable(mondayMorning(now), now)).toBe(true)
  })
})

describe('readsAsSending', () => {
  it.each<[ScheduledState, boolean, boolean]>([
    ['waiting', false, false],
    ['waiting', true, true],
    ['sending', false, true],
    ['sending', true, true],
    ['failed', false, false],
    ['failed', true, false],
  ])('%s, time passed %s: %s', (state, passed, expected) => {
    expect(readsAsSending(state, passed)).toBe(expected)
  })
})

describe('across a daylight-saving change', () => {
  let saved: string | undefined
  beforeAll(() => {
    saved = process.env.TZ
    process.env.TZ = 'Europe/Berlin'
  })
  afterAll(() => {
    if (saved === undefined) delete process.env.TZ
    else process.env.TZ = saved
  })

  it('lands on 08:00 on the clock when the clocks go forward overnight', () => {
    // Clocks go forward at 02:00 on Sunday 29 March 2026: 08:00 that day is 06:00 UTC.
    const saturdayEvening = local(2026, 3, 28, 22)
    expect(saturdayEvening.toISOString()).toBe('2026-03-28T21:00:00.000Z')
    const sunday = tomorrowMorning(saturdayEvening)
    expect(sunday.getHours()).toBe(8)
    expect(sunday.toISOString()).toBe('2026-03-29T06:00:00.000Z')
    // Ten hours on the clock, nine of them real.
    expect(sunday.getTime() - saturdayEvening.getTime()).toBe(9 * 3_600_000)
    expect(mondayMorning(saturdayEvening).toISOString()).toBe('2026-03-30T06:00:00.000Z')
  })

  it('lands on 08:00 on the clock when the clocks go back', () => {
    // Clocks go back at 03:00 on Sunday 25 October 2026: 08:00 the next day is 07:00 UTC.
    const friday = local(2026, 10, 23, 12)
    expect(friday.toISOString()).toBe('2026-10-23T10:00:00.000Z')
    const monday = mondayMorning(friday)
    expect(monday.getHours()).toBe(8)
    expect(monday.toISOString()).toBe('2026-10-26T07:00:00.000Z')
    expect(tomorrowMorning(local(2026, 10, 24, 20)).toISOString()).toBe('2026-10-25T07:00:00.000Z')
  })
})
