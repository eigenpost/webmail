import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { formatCompactTimestamp } from '@/lib/format-date'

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
