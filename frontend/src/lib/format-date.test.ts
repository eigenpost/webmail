import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { formatCompactTimestamp, formatFullDate, formatMessageDate, formatSendTime } from '@/lib/format-date'

// A fixed "now" (local time) so today/this-year/prior-year buckets are deterministic
// regardless of the machine running the suite.
const NOW = new Date(2026, 6, 31, 14, 30, 0) // Jul 31 2026, 2:30 PM local

describe('formatCompactTimestamp', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(NOW)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('formats a date from earlier today as a time-only compact format', () => {
    const earlierToday = new Date(2026, 6, 31, 9, 41, 0)
    const result = formatCompactTimestamp(earlierToday.toISOString())

    // Locale-formatted time (e.g. "9:41 AM") — assert the shape rather than hardcoding
    // one locale's exact string, and that it does NOT include a date at all.
    expect(result).toMatch(/^\d{1,2}:\d{2}(\s?[AP]M)?$/i)
    expect(result).not.toMatch(/\d{4}/)
  })

  it('formats a date from earlier this calendar year as a short month+day', () => {
    const earlierThisYear = new Date(2026, 0, 15, 8, 0, 0) // Jan 15 2026
    const result = formatCompactTimestamp(earlierThisYear.toISOString())

    expect(result).toMatch(/^[A-Za-z]{3,}\.?\s\d{1,2}$/)
    expect(result).not.toMatch(/2026/)
  })

  it('formats a date from a prior calendar year with month, day, and year', () => {
    const priorYear = new Date(2025, 6, 31, 8, 0, 0) // Jul 31 2025
    const result = formatCompactTimestamp(priorYear.toISOString())

    expect(result).toMatch(/^[A-Za-z]{3,}\.?\s\d{1,2},\s2025$/)
  })

  it('falls back to the raw input string when it does not parse as a valid date', () => {
    expect(formatCompactTimestamp('not-a-real-date')).toBe('not-a-real-date')
    expect(formatCompactTimestamp('')).toBe('')
  })

  it('independently disambiguates the year for two messages from different years', () => {
    const thisYear = new Date(2026, 2, 1, 8, 0, 0)
    const lastYear = new Date(2025, 2, 1, 8, 0, 0)

    expect(formatCompactTimestamp(thisYear.toISOString())).not.toMatch(/2026/)
    expect(formatCompactTimestamp(lastYear.toISOString())).toMatch(/2025/)
  })
})

/** Intl prints a narrow no-break space before AM/PM in newer ICU; compare with plain spaces. */
const plain = (text: string) => text.replace(/\s/g, ' ')

/** A local date and time, as an ISO string (what an envelope's `date` parses to). */
const at = (year: number, month: number, day: number, hour: number, minute: number) =>
  new Date(year, month - 1, day, hour, minute).toISOString()

// These cases pin how a message's date shows.
describe('formatMessageDate', () => {
  const now = new Date(2026, 9, 22, 15, 0)

  it.each<[string, string]>([
    [at(2026, 10, 22, 11, 21), 'Today 11:21'],
    [at(2026, 10, 21, 9, 2), 'Yesterday 09:02'],
    [at(2026, 10, 20, 14, 5), 'Tue 14:05'],
    [at(2026, 10, 12, 8, 0), '12 Oct'],
    [at(2025, 10, 12, 8, 0), '12 Oct 2025'],
    ['not a date', 'not a date'],
  ])('%s → %s', (date, label) => {
    expect(formatMessageDate(date, now, 'en-GB', '24h')).toBe(label)
  })

  it('returns unparseable input unchanged for any now', () => {
    expect(formatMessageDate('not a date', new Date(2001, 0, 1), 'en-GB')).toBe('not a date')
  })

  it('uses the weekday for up to 6 days back, then the date', () => {
    expect(formatMessageDate(at(2026, 10, 16, 10, 0), now, 'en-GB', '24h')).toBe('Fri 10:00')
    expect(formatMessageDate(at(2026, 10, 15, 10, 0), now, 'en-GB', '24h')).toBe('15 Oct')
  })

  it('counts calendar days, not 24-hour spans', () => {
    const justAfterMidnight = new Date(2026, 9, 22, 0, 5)
    expect(formatMessageDate(at(2026, 10, 21, 23, 55), justAfterMidnight, 'en-GB', '24h')).toBe('Yesterday 23:55')
  })
})

describe('Clock', () => {
  const now = new Date(2026, 9, 22, 15, 0)
  const morning = at(2026, 10, 21, 9, 2)

  it('formatMessageDate: 24h pads the hour, 12h does not, in both locales', () => {
    expect(formatMessageDate(morning, now, 'en-GB', '24h')).toBe('Yesterday 09:02')
    expect(formatMessageDate(morning, now, 'en-US', '24h')).toBe('Yesterday 09:02')
    expect(plain(formatMessageDate(morning, now, 'en-GB', '12h'))).toBe('Yesterday 9:02 am')
    expect(plain(formatMessageDate(morning, now, 'en-US', '12h'))).toBe('Yesterday 9:02 AM')
    expect(plain(formatMessageDate(at(2026, 10, 22, 14, 5), now, 'en-GB', '12h'))).toBe('Today 2:05 pm')
  })

  it('formatMessageDate: no clock follows the locale, padding included', () => {
    expect(formatMessageDate(morning, now, 'en-GB')).toBe('Yesterday 09:02')
    expect(plain(formatMessageDate(morning, now, 'en-US'))).toBe('Yesterday 9:02 AM')
  })

  it('formatFullDate: the clock applies to the full date too', () => {
    const date = at(2026, 10, 21, 9, 2)
    expect(formatFullDate(date, 'en-GB', '24h')).toMatch(/^Wednesday,? 21 October 2026( at|,) 09:02$/)
    expect(plain(formatFullDate(date, 'en-GB', '12h'))).toMatch(/^Wednesday,? 21 October 2026( at|,) 9:02 am$/)
    expect(plain(formatFullDate(date, 'en-US', '12h'))).toMatch(/^Wednesday, October 21, 2026( at|,) 9:02 AM$/)
    expect(formatFullDate(date, 'en-US', '24h')).toMatch(/^Wednesday, October 21, 2026( at|,) 09:02$/)
  })

  it('formatFullDate: no clock follows the locale', () => {
    const date = at(2026, 10, 21, 9, 2)
    expect(formatFullDate(date, 'en-GB')).toMatch(/09:02$/)
    expect(plain(formatFullDate(date, 'en-US'))).toMatch(/ 9:02 AM$/)
    expect(formatFullDate('not a date', 'en-GB', '24h')).toBe('not a date')
  })

  describe('formatCompactTimestamp', () => {
    beforeEach(() => {
      vi.useFakeTimers()
      vi.setSystemTime(new Date(2026, 9, 21, 15, 0))
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it("prints today's time on the chosen clock", () => {
      expect(formatCompactTimestamp(morning, '24h')).toBe('09:02')
      expect(plain(formatCompactTimestamp(morning, '12h'))).toMatch(/^9:02 [ap]m$/i)
      expect(plain(formatCompactTimestamp(at(2026, 10, 21, 14, 5), '12h'))).toMatch(/^2:05 pm$/i)
      expect(formatCompactTimestamp(at(2026, 10, 21, 14, 5), '24h')).toBe('14:05')
    })

    it('leaves older dates without a time whatever the clock', () => {
      expect(formatCompactTimestamp(at(2026, 1, 15, 9, 2), '24h')).not.toMatch(/\d:\d/)
      expect(formatCompactTimestamp(at(2026, 1, 15, 9, 2), '12h')).not.toMatch(/\d:\d/)
    })
  })
})

describe('formatSendTime', () => {
  // Thursday 22 October 2026, 15:00 local.
  const now = new Date(2026, 9, 22, 15, 0)

  it.each<[string, string, string]>([
    ['later today', at(2026, 10, 22, 18, 30), 'Today 18:30'],
    ['tomorrow', at(2026, 10, 23, 8, 0), 'Tomorrow 08:00'],
    ['two days on', at(2026, 10, 24, 9, 5), 'Sat 09:05'],
    ['six days on', at(2026, 10, 28, 8, 0), 'Wed 08:00'],
  ])('%s: %s → %s', (_, date, label) => {
    expect(formatSendTime(date, now, 'en-GB', '24h')).toBe(label)
  })

  it('gives the date and time from a week on, with no year this year', () => {
    const label = formatSendTime(at(2026, 10, 29, 8, 0), now, 'en-GB', '24h')
    expect(label).toMatch(/^29 Oct,? 08:00$/)
    expect(label).not.toMatch(/2026/)
  })

  it('gives the year when it is another one', () => {
    expect(formatSendTime(at(2027, 1, 5, 8, 0), now, 'en-GB', '24h')).toMatch(/^5 Jan 2027,? 08:00$/)
  })

  it('counts calendar days, not 24-hour spans', () => {
    const lateEvening = new Date(2026, 9, 22, 23, 55)
    expect(formatSendTime(at(2026, 10, 23, 0, 5), lateEvening, 'en-GB', '24h')).toBe('Tomorrow 00:05')
    const earlyMorning = new Date(2026, 9, 22, 0, 5)
    expect(formatSendTime(at(2026, 10, 23, 23, 55), earlyMorning, 'en-GB', '24h')).toBe('Tomorrow 23:55')
  })

  it('prints a time already past with its date, never as a weekday ahead', () => {
    expect(formatSendTime(at(2026, 10, 21, 8, 0), now, 'en-GB', '24h')).toMatch(/^21 Oct,? 08:00$/)
  })

  it('follows the clock: 12h does not pad the hour, 24h does', () => {
    const tomorrow = at(2026, 10, 23, 8, 0)
    expect(plain(formatSendTime(tomorrow, now, 'en-GB', '12h'))).toBe('Tomorrow 8:00 am')
    expect(plain(formatSendTime(tomorrow, now, 'en-US', '12h'))).toBe('Tomorrow 8:00 AM')
    expect(formatSendTime(tomorrow, now, 'en-US', '24h')).toBe('Tomorrow 08:00')
    expect(plain(formatSendTime(at(2026, 10, 22, 18, 30), now, 'en-GB', '12h'))).toBe('Today 6:30 pm')
    expect(plain(formatSendTime(at(2026, 10, 26, 20, 0), now, 'en-US', '12h'))).toBe('Mon 8:00 PM')
    expect(plain(formatSendTime(at(2027, 1, 5, 20, 0), now, 'en-US', '12h'))).toMatch(/^Jan 5, 2027,? 8:00 PM$/)
  })

  it('follows the locale with no clock', () => {
    const tomorrow = at(2026, 10, 23, 8, 0)
    expect(formatSendTime(tomorrow, now, 'en-GB')).toBe('Tomorrow 08:00')
    expect(plain(formatSendTime(tomorrow, now, 'en-US'))).toBe('Tomorrow 8:00 AM')
  })

  it('returns unparseable input unchanged', () => {
    expect(formatSendTime('not a date', now, 'en-GB', '24h')).toBe('not a date')
  })
})
