import { describe, expect, it } from 'vitest'
import { dateChoiceOf, dayOf, patchFilters, presetRange } from './filter-values'

// A fixed local day, so presets read the same whenever the test runs.
const NOW = new Date(2026, 10, 27, 15, 30)

describe('patchFilters', () => {
  it('adds to the filters that are on', () => {
    expect(patchFilters({ unread: true }, { from: 'alice' })).toEqual({ unread: true, from: 'alice' })
  })

  it('drops values that turn a filter off', () => {
    expect(
      patchFilters({ unread: true, flagged: true, from: 'alice', since: '2026-11-01', largerMb: 5 }, {
        flagged: false,
        from: '',
        since: '',
        largerMb: 0,
      }),
    ).toEqual({ unread: true })
  })

  it('is undefined once nothing is left on', () => {
    expect(patchFilters({ unread: true }, { unread: false })).toBeUndefined()
    expect(patchFilters(undefined, { from: '' })).toBeUndefined()
  })
})

describe('presetRange', () => {
  it('counts today as one of the days', () => {
    expect(presetRange('today', NOW)).toEqual({ since: '2026-11-27', until: '2026-11-27' })
    expect(presetRange('last7', NOW)).toEqual({ since: '2026-11-21', until: '2026-11-27' })
    expect(presetRange('last30', NOW)).toEqual({ since: '2026-10-29', until: '2026-11-27' })
  })

  it('crosses a year', () => {
    expect(presetRange('last7', new Date(2027, 0, 3))).toEqual({ since: '2026-12-28', until: '2027-01-03' })
  })

  it('writes local days', () => {
    expect(dayOf(new Date(2026, 0, 5, 23, 59))).toBe('2026-01-05')
  })
})

describe('dateChoiceOf', () => {
  it('is any without dates', () => {
    expect(dateChoiceOf(undefined, NOW)).toBe('any')
    expect(dateChoiceOf({ unread: true }, NOW)).toBe('any')
  })

  it("reads a preset's days back as that preset", () => {
    expect(dateChoiceOf(presetRange('today', NOW), NOW)).toBe('today')
    expect(dateChoiceOf(presetRange('last7', NOW), NOW)).toBe('last7')
    expect(dateChoiceOf(presetRange('last30', NOW), NOW)).toBe('last30')
  })

  it("reads a preset's days as custom once they are no longer today's", () => {
    const tomorrow = new Date(2026, 10, 28, 9)
    expect(dateChoiceOf(presetRange('last7', NOW), tomorrow)).toBe('custom')
  })

  it('reads one end alone as custom', () => {
    expect(dateChoiceOf({ since: '2026-11-27' }, NOW)).toBe('custom')
    expect(dateChoiceOf({ until: '2026-11-27' }, NOW)).toBe('custom')
  })
})
