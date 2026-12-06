/** Calendar arithmetic on local days: the month grid by week start, typed dates, and days across
 * the summer-time changes. Run in a zone that has them. */
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest'
import {
  addDays,
  dayKey,
  fromZoned,
  monthGrid,
  parseDayKey,
  startOfDay,
  weekDays,
  weekStartDay,
} from '@/lib/calendar-dates'

beforeAll(() => {
  vi.stubEnv('TZ', 'Europe/Paris')
})

afterAll(() => {
  vi.unstubAllEnvs()
})

const keys = (days: Date[]) => days.map(dayKey)

describe('week start', () => {
  it('starts on Monday unless Sunday or Saturday is chosen', () => {
    expect(weekStartDay('monday')).toBe(1)
    expect(weekStartDay('sunday')).toBe(0)
    expect(weekStartDay('saturday')).toBe(6)
  })

  it.each([
    ['monday', '2026-11-30', '2027-01-10'],
    ['sunday', '2026-11-29', '2027-01-09'],
    ['saturday', '2026-11-28', '2027-01-08'],
  ] as const)('draws December 2026 as six weeks from the week holding the 1st (%s)', (choice, first, last) => {
    const grid = monthGrid(new Date(2026, 11, 17), weekStartDay(choice))
    expect(grid).toHaveLength(42)
    expect(dayKey(grid[0])).toBe(first)
    expect(dayKey(grid[41])).toBe(last)
    expect(keys(grid)).toContain('2026-12-01')
  })

  it('starts a month whose 1st is the first weekday on the 1st', () => {
    // 1 June 2026 is a Monday.
    expect(dayKey(monthGrid(new Date(2026, 5, 1), 1)[0])).toBe('2026-06-01')
    expect(dayKey(monthGrid(new Date(2026, 5, 1), 0)[0])).toBe('2026-05-31')
  })
})

describe('parseDayKey', () => {
  it('reads a whole date as its local midnight', () => {
    const day = parseDayKey('2026-05-20')
    expect(day).not.toBeNull()
    expect(day?.getTime()).toBe(new Date(2026, 4, 20).getTime())
  })

  it.each(['0002-05-20', '0020-05-20', '0202-05-20', '0999-05-20'])('rejects %s, a year still being typed', (typed) => {
    expect(parseDayKey(typed)).toBeNull()
  })

  it.each(['', '2026-5-20', '20260520', '2026-05-20T09:00'])('rejects %j, not a day', (text) => {
    expect(parseDayKey(text)).toBeNull()
  })
})

describe('days across summer time', () => {
  it('runs in a zone with summer time', () => {
    expect(new Date(2026, 2, 28).getTimezoneOffset()).not.toBe(new Date(2026, 2, 30).getTimezoneOffset())
  })

  it('counts whole days over the spring change, keeping the hour', () => {
    const before = new Date(2026, 2, 28, 9, 30)
    const after = addDays(before, 2)
    expect(dayKey(after)).toBe('2026-03-30')
    expect(after.getHours()).toBe(9)
    expect(after.getMinutes()).toBe(30)
  })

  it('counts whole days over the autumn change from midnight', () => {
    const next = addDays(startOfDay(new Date(2026, 9, 25)), 1)
    expect(dayKey(next)).toBe('2026-10-26')
    expect(next.getHours()).toBe(0)
  })

  it.each([
    [new Date(2026, 2, 1), '2026-03'],
    [new Date(2026, 9, 1), '2026-10'],
  ])('lists every day of %s once, in order', (month) => {
    const grid = keys(monthGrid(month, 1))
    expect(new Set(grid).size).toBe(42)
    for (let i = 1; i < grid.length; i++) {
      const prev = parseDayKey(grid[i - 1])
      const next = parseDayKey(grid[i])
      expect(prev).not.toBeNull()
      expect(next).not.toBeNull()
      expect(dayKey(addDays(prev as Date, 1))).toBe(grid[i])
    }
  })

  it('keeps the week holding the change seven days long', () => {
    expect(keys(weekDays(new Date(2026, 2, 29, 12), 1))).toEqual([
      '2026-03-23',
      '2026-03-24',
      '2026-03-25',
      '2026-03-26',
      '2026-03-27',
      '2026-03-28',
      '2026-03-29',
    ])
    expect(keys(weekDays(new Date(2026, 9, 25, 12), 0))).toEqual([
      '2026-10-25',
      '2026-10-26',
      '2026-10-27',
      '2026-10-28',
      '2026-10-29',
      '2026-10-30',
      '2026-10-31',
    ])
  })

  it('keeps a 09:00 Paris time at 09:00 on either side of the change', () => {
    expect(fromZoned(new Date(2026, 2, 23), 9 * 60, 'Europe/Paris').toISOString()).toBe('2026-03-23T08:00:00.000Z')
    expect(fromZoned(new Date(2026, 2, 30), 9 * 60, 'Europe/Paris').toISOString()).toBe('2026-03-30T07:00:00.000Z')
  })
})
