import { describe, expect, it } from 'vitest'
import { ApiError } from '@/lib/api'
import { describeActionError } from './helpers'

describe('describeActionError', () => {
  it("says an unanswered request reached nobody, not fetch's own words", () => {
    expect(describeActionError(new TypeError('Failed to fetch'))).toBe('Server unreachable')
  })

  it('names the server saying so the same way', () => {
    expect(describeActionError(new ApiError({ status: 502, code: 'imap_unavailable', message: 'x' }))).toBe('Server unreachable')
  })

  it('keeps any other error its message', () => {
    expect(describeActionError(new Error('Nope'))).toBe('Nope')
  })
})
